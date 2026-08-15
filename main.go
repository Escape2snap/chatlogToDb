// chatlog2db — 将微信聊天记录 xlsx 转换为 SQLite 数据库。
//
// 用法:
//
//	chatlog2db 聊天记录.xlsx              # 生成同目录下的 聊天记录.db
//	chatlog2db 聊天记录.xlsx -out out.db  # 指定输出路径
//	chatlog2db 聊天记录.xlsx -sheet 聊天记录 -tz Asia/Shanghai
//
// 行为说明:
//   - 输入文件为位置参数; 输出默认取输入文件同目录同名、扩展名改为 .db,
//     可用 -out 覆盖; 已存在的输出文件会被覆盖;
//   - 表头中文列名映射为英文列名(见 headerMap), 未知列保留原列名并作为 TEXT 存储;
//   - "时间"列("YYYY/MM/DD HH:MM:SS")解析后转为 ISO-8601 文本 "YYYY-MM-DD HH:MM:SS" 存储,
//     解析失败则原样保留; "时间戳"列保持 Unix 整数(UTC 秒), 不做转换;
//   - 若同行的"时间"与"时间戳"按 -tz 时区换算不一致, 会在结束时给出警告统计;
//   - 序号列作为 INTEGER PRIMARY KEY; 空单元格存 NULL;
//   - 全部数据在一个事务内批量写入, 最后创建常用索引。
package main

import (
	"database/sql"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"
	_ "modernc.org/sqlite"
)

// headerMap 将 xlsx 中文表头映射为数据库英文列名。
// 键为表头单元格的原始文本, 值为数据库列名。
var headerMap = map[string]string{
	"序号":     "seq",
	"时间":     "time",
	"日期":     "date",
	"时刻":     "clock",
	"星期":     "weekday",
	"发送者":    "sender",
	"微信ID":   "wxid",
	"消息类型":   "msg_type",
	"消息内容":   "content",
	"原始类型代码": "raw_type",
	"时间戳":    "timestamp",
	"头像链接":   "avatar_url",
	"聊天记录详情": "detail",
}

// intColumns 这些列(按数据库列名)总是按 INTEGER 存储。
var intColumns = map[string]bool{
	"seq":       true,
	"raw_type":  true,
	"timestamp": true,
}

// timeParseLayouts 时间列可能出现的解析格式, 按优先级尝试。
var timeParseLayouts = []string{
	"2006/01/02 15:04:05",
	"2006-01-02 15:04:05",
	"2006/1/2 15:04:05",
	"2006/1/2 15:4:5",
	"2006-01-02T15:04:05Z07:00",
	time.RFC3339,
}

func main() {
	outPath := flag.String("out", "", "输出的 SQLite 数据库文件路径(默认: 输入文件同名 .db)")
	sheetName := flag.String("sheet", "", "要转换的工作表名(默认取第一个工作表)")
	tzName := flag.String("tz", "Asia/Shanghai", "解释'时间'列文本所用时区(默认中国时区)")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(),
			"用法: chatlog2db <输入.xlsx> [输入2.xlsx ...] [选项]\n\n")
		flag.PrintDefaults()
	}

	for _, a := range os.Args[1:] {
		if a == "-h" || a == "--help" {
			flag.Usage()
			os.Exit(0)
		}
	}
	if err := flag.CommandLine.Parse(reorderArgs(os.Args[1:])); err != nil {
		os.Exit(2)
	}

	inputs := flag.Args()
	if len(inputs) == 0 {
		flag.Usage()
		os.Exit(2)
	}
	if *outPath != "" && len(inputs) > 1 {
		log.Fatalf("-out 只能与单个输入文件一起使用")
	}

	loc, err := loadLocation(*tzName)
	if err != nil {
		log.Fatalf("无效时区 %q: %v", *tzName, err)
	}

	for _, in := range inputs {
		out := *outPath
		if out == "" {
			out = strings.TrimSuffix(in, filepath.Ext(in)) + ".db"
		}
		if filepath.Clean(in) == filepath.Clean(out) {
			log.Fatalf("输出与输入路径相同: %s", in)
		}
		if err := convert(in, out, *sheetName, loc); err != nil {
			log.Fatalf("转换失败: %v", err)
		}
		fmt.Printf("完成: %s -> %s\n", in, out)
	}
}

// reorderArgs 把选项(及其值)移动到位置参数之前, 使选项可以出现在位置参数之后。
// 支持 "-flag value" 与 "-flag=value" 两种写法。
func reorderArgs(argv []string) []string {
	valueFlags := map[string]bool{"-out": true, "-sheet": true, "-tz": true}
	var flags, pos []string
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		if strings.HasPrefix(a, "-") && a != "-" {
			flags = append(flags, a)
			if !strings.Contains(a, "=") && valueFlags[a] &&
				i+1 < len(argv) && !strings.HasPrefix(argv[i+1], "-") {
				i++
				flags = append(flags, argv[i])
			}
			continue
		}
		pos = append(pos, a)
	}
	return append(flags, pos...)
}

// loadLocation 加载时区; tzdata 缺失时回退到固定 +08:00 偏移。
func loadLocation(name string) (*time.Location, error) {
	if loc, err := time.LoadLocation(name); err == nil {
		return loc, nil
	}
	if name == "Asia/Shanghai" {
		return time.FixedZone("UTC+8", 8*3600), nil
	}
	return nil, fmt.Errorf("无法加载时区 %q", name)
}

func convert(inPath, outPath, sheetName string, loc *time.Location) error {
	f, err := excelize.OpenFile(inPath)
	if err != nil {
		return fmt.Errorf("打开 xlsx: %w", err)
	}
	defer f.Close()

	if sheetName == "" {
		sheetName = f.GetSheetName(0)
	}
	if sheetName == "" {
		return fmt.Errorf("xlsx 中没有工作表")
	}
	rows, err := f.Rows(sheetName)
	if err != nil {
		return fmt.Errorf("读取工作表 %q: %w", sheetName, err)
	}

	// ---- 读取表头, 确定列映射 ----
	if !rows.Next() {
		return fmt.Errorf("工作表 %q 为空", sheetName)
	}
	headerCells, err := rows.Columns()
	if err != nil {
		return fmt.Errorf("读取表头: %w", err)
	}
	var colNames []string
	for _, h := range headerCells {
		h = strings.TrimSpace(h)
		if n, ok := headerMap[h]; ok {
			colNames = append(colNames, n)
		} else if h != "" {
			colNames = append(colNames, h) // 未知列: 保留原表头
		} else {
			colNames = append(colNames, fmt.Sprintf("col_%d", len(colNames)+1))
		}
	}
	if len(colNames) == 0 {
		return fmt.Errorf("表头为空")
	}
	tsIdx := -1
	for i, name := range colNames {
		if name == "timestamp" {
			tsIdx = i
			break
		}
	}

	// ---- 建表 ----
	if err := os.Remove(outPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("删除旧数据库 %s: %w", outPath, err)
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return fmt.Errorf("创建输出目录: %w", err)
	}

	db, err := sql.Open("sqlite", outPath)
	if err != nil {
		return fmt.Errorf("打开数据库: %w", err)
	}
	defer db.Close()

	if _, err := db.Exec(`PRAGMA journal_mode=WAL`); err != nil {
		return fmt.Errorf("设置 WAL: %w", err)
	}

	createSQL := buildCreateSQL(colNames)
	if _, err := db.Exec(createSQL); err != nil {
		return fmt.Errorf("建表失败: %w\nSQL: %s", err, createSQL)
	}

	// ---- 批量写入 ----
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(colNames)), ",")
	insertSQL := fmt.Sprintf("INSERT INTO messages (%s) VALUES (%s)",
		strings.Join(colNames, ","), placeholders)
	stmt, err := db.Prepare(insertSQL)
	if err != nil {
		return fmt.Errorf("准备插入语句: %w\nSQL: %s", err, insertSQL)
	}
	defer stmt.Close()

	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("开启事务: %w", err)
	}
	defer tx.Rollback() // 提交后调用是无害的 no-op

	txStmt := tx.Stmt(stmt)

	var n, timeParseFail, timeMismatch int
	for rows.Next() {
		cells, err := rows.Columns()
		if err != nil {
			return fmt.Errorf("读取第 %d 行: %w", n+2, err)
		}
		values := make([]any, len(colNames))
		var parsedLocal *time.Time
		for i, name := range colNames {
			var raw string
			if i < len(cells) {
				raw = cells[i]
			}
			switch {
			case intColumns[name]:
				values[i] = toIntOrRaw(raw)
			case name == "time":
				if t, ok := parseTime(raw, loc); ok {
					values[i] = t.Format("2006-01-02 15:04:05")
					parsedLocal = &t
				} else {
					timeParseFail++
					values[i] = raw
				}
			case raw == "":
				values[i] = nil
			default:
				values[i] = raw
			}
		}
		// 一致性校验: 时间列(按 -tz 解释) 应等于 时间戳列(UTC 秒)
		if parsedLocal != nil && tsIdx >= 0 {
			if ts, ok := values[tsIdx].(int64); ok && ts != parsedLocal.Unix() {
				timeMismatch++
			}
		}
		if _, err := txStmt.Exec(values...); err != nil {
			return fmt.Errorf("插入第 %d 行失败: %w", n+2, err)
		}
		n++
	}
	if err := rows.Error(); err != nil {
		return fmt.Errorf("遍历 xlsx: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交事务: %w", err)
	}

	// ---- 索引 ----
	for _, idx := range []string{
		"CREATE INDEX IF NOT EXISTS idx_messages_time ON messages(time)",
		"CREATE INDEX IF NOT EXISTS idx_messages_timestamp ON messages(timestamp)",
		"CREATE INDEX IF NOT EXISTS idx_messages_sender ON messages(sender)",
		"CREATE INDEX IF NOT EXISTS idx_messages_wxid ON messages(wxid)",
		"CREATE INDEX IF NOT EXISTS idx_messages_msg_type ON messages(msg_type)",
	} {
		if _, err := db.Exec(idx); err != nil {
			return fmt.Errorf("创建索引失败: %w\nSQL: %s", err, idx)
		}
	}

	fmt.Printf("工作表: %s | 表: messages | 写入行数: %d\n", sheetName, n)
	if timeParseFail > 0 {
		fmt.Printf("警告: %d 行时间格式无法解析, 已按原文保留\n", timeParseFail)
	}
	if timeMismatch > 0 {
		fmt.Printf("警告: %d 行 时间列(按%s解释)与时间戳列不一致\n", timeMismatch, loc)
	}
	return nil
}

// buildCreateSQL 依据列名生成建表语句。
func buildCreateSQL(colNames []string) string {
	var sb strings.Builder
	sb.WriteString("CREATE TABLE messages (")
	for i, name := range colNames {
		if i > 0 {
			sb.WriteString(", ")
		}
		typ := "TEXT"
		switch {
		case name == "seq":
			typ = "INTEGER PRIMARY KEY"
		case intColumns[name]:
			typ = "INTEGER"
		}
		sb.WriteString(fmt.Sprintf("%q %s", name, typ))
	}
	sb.WriteString(")")
	return sb.String()
}

// parseTime 尝试用多种布局解析时间文本。
// 对不含时区偏移的布局, 按 loc 时区解释墙钟时间; 含偏移的布局以字符串自带偏移为准。
func parseTime(raw string, loc *time.Location) (time.Time, bool) {
	for _, layout := range timeParseLayouts {
		if t, err := time.ParseInLocation(layout, raw, loc); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// toIntOrRaw 把文本转为 int64, 失败时保留原文。
func toIntOrRaw(raw string) any {
	if raw == "" {
		return nil
	}
	var v int64
	if _, err := fmt.Sscanf(raw, "%d", &v); err == nil {
		return v
	}
	return raw
}
