# chatlog2db

将微信聊天记录 xlsx 转换为 SQLite 数据库的 Go 命令行工具。

## 构建

```bash
go build -o chatlog2db .
```

依赖：`github.com/xuri/excelize/v2`（xlsx 解析）、`modernc.org/sqlite`（纯 Go SQLite 驱动，免 CGO，交叉编译方便）。

## 使用

```bash
./chatlog2db 聊天记录.xlsx                # 直接生成同目录下的 聊天记录.db
./chatlog2db 聊天记录.xlsx -out out.db    # 指定输出路径
./chatlog2db 聊天记录.xlsx -tz Asia/Shanghai
./chatlog2db a.xlsx b.xlsx            # 批量转换, 各自生成 a.db / b.db
```

- 输入文件为**位置参数**（一个或多个）；输出默认取输入文件同目录、同名、扩展名改为 `.db`，可用 `-out` 覆盖（仅限单个输入）。
- 选项与位置参数可任意顺序混排（支持 `-out out.db` 与 `-out=out.db` 两种写法）。

参数：

| 参数 | 默认值 | 说明 |
|---|---|---|
| `-out` | 输入同名 `.db` | 输出 SQLite 路径（已存在则覆盖） |
| `-sheet` | 第一个工作表 | 要转换的工作表名 |
| `-tz` | `Asia/Shanghai` | 解释"时间"列文本的时区 |

## 转换规则

- **表头映射**：中文列名映射为英文列名（`序号→seq`、`时间→time`、`日期→date`、`时刻→clock`、`星期→weekday`、`发送者→sender`、`微信ID→wxid`、`消息类型→msg_type`、`消息内容→content`、`原始类型代码→raw_type`、`时间戳→timestamp`、`头像链接→avatar_url`、`聊天记录详情→detail`）；未识别的表头列保留原名，按 TEXT 存储。
- **时间存储（方案 A）**：
  - `time` 列：解析 `YYYY/MM/DD HH:MM:SS` 后转为 ISO-8601 文本 `YYYY-MM-DD HH:MM:SS`（SQLite 官方推荐格式，可被 `datetime()`/`strftime()` 直接处理，字典序即时间序）；解析失败则原样保留并给出警告。
  - `timestamp` 列：保持 Unix 整数秒（UTC 瞬间）不变，可被 `datetime(ts,'unixepoch')` 还原。
  - 转换后自动校验两列一致性（按 `-tz` 时区解释 `time`，与 `timestamp` 对比），不一致行数会在结束时报告。
- **主键**：`seq` 作为 `INTEGER PRIMARY KEY`。
- **空值**：空单元格存 `NULL`。
- **写入**：单事务批量插入，完成后创建 `time`/`timestamp`/`sender`/`wxid`/`msg_type` 索引。

## 结果表结构

```sql
CREATE TABLE messages (
  "seq" INTEGER PRIMARY KEY,   -- 序号
  "time" TEXT,                 -- 时间 (ISO-8601, 如 2025-01-24 20:30:08)
  "date" TEXT,                 -- 日期
  "clock" TEXT,                -- 时刻
  "weekday" TEXT,              -- 星期
  "sender" TEXT,               -- 发送者
  "wxid" TEXT,                 -- 微信ID
  "msg_type" TEXT,             -- 消息类型
  "content" TEXT,              -- 消息内容
  "raw_type" INTEGER,          -- 原始类型代码
  "timestamp" INTEGER,         -- 时间戳 (Unix 秒, UTC)
  "avatar_url" TEXT,           -- 头像链接
  "detail" TEXT                -- 聊天记录详情
);
```

## 常用查询示例

```sql
-- 按天统计消息数
SELECT substr(time,1,10) AS day, COUNT(*) FROM messages GROUP BY day ORDER BY day;

-- 时间范围查询(ISO 文本字典序=时间序)
SELECT * FROM messages WHERE time >= '2025-01-25' AND time < '2025-02-01';

-- 用时间戳列做算术(如找相隔 60 秒内的连续消息)
SELECT * FROM messages WHERE timestamp BETWEEN 1737721800 AND 1737721860;

-- 时间戳还原为可读时间
SELECT datetime(timestamp,'unixepoch','localtime') FROM messages LIMIT 1;

-- 某人的消息
SELECT * FROM messages WHERE wxid = 'wxid_nk6nboagjfk022' ORDER BY seq;
```

## 验证

`verify.py` 可将生成的数据库与源 xlsx 逐行逐列对比（仅允许"时间列 ISO 化"与"空串→NULL"两处有意变更）：

```bash
python3 verify.py 聊天记录.db 聊天记录.xlsx
```
