#!/usr/bin/env python3
"""验证 chatlog2db 生成的 SQLite 数据库与源 xlsx 的一致性。"""
import sqlite3, sys, openpyxl

db_path, xlsx_path = sys.argv[1], sys.argv[2]
db = sqlite3.connect(db_path)
cur = db.cursor()

# 1. 表结构与行数
print("== 表结构 ==")
for row in cur.execute("SELECT sql FROM sqlite_master WHERE type='table'"):
    print(row[0])
print("== 索引 ==")
for row in cur.execute("SELECT name FROM sqlite_master WHERE type='index' AND name NOT LIKE 'sqlite_%'"):
    print(" ", row[0])
n_db = cur.execute("SELECT COUNT(*) FROM messages").fetchone()[0]
print("DB 行数:", n_db)

# 2. 与 xlsx 对比行数
wb = openpyxl.load_workbook(xlsx_path, read_only=True, data_only=True)
ws = wb[wb.sheetnames[0]]
n_xlsx = ws.max_row - 1
print("xlsx 数据行数:", n_xlsx, "| 一致:", n_db == n_xlsx)

# 3. 抽样对比 5 行内容
print("== 抽样对比(前5行) ==")
db_rows = list(cur.execute("SELECT * FROM messages ORDER BY seq LIMIT 5"))
xl_rows = list(ws.iter_rows(min_row=2, max_row=6, values_only=True))
for dr, xr in zip(db_rows, xl_rows):
    xl_time = xr[1].replace("/", "-")  # ISO 化对比
    ok = (dr[0] == xr[0] and dr[1] == xl_time and dr[5] == xr[5] and
          dr[6] == xr[6] and dr[7] == xr[7] and dr[8] == xr[8] and
          dr[9] == xr[9] and dr[10] == xr[10] and dr[11] == xr[11] and
          dr[12] == xr[12])
    print(f"seq={dr[0]} 一致={ok} | time={dr[1]} ts={dr[10]} type={dr[7]}")

# 4. 类型检查: 关键列的类型
print("== 关键列类型抽查 ==")
for col in ["seq", "raw_type", "timestamp", "time", "sender"]:
    t = cur.execute(f"SELECT typeof({col}) FROM messages WHERE {col} IS NOT NULL LIMIT 1").fetchone()[0]
    print(f"  {col}: {t}")
n_null_detail = cur.execute("SELECT COUNT(*) FROM messages WHERE detail IS NULL").fetchone()[0]
print(f"  detail 非空行数: {n_db - n_null_detail} (源文件为 11)")

# 5. 时间可被 SQLite 时间函数处理(方案A的验证)
print("== SQLite 时间函数处理验证 ==")
for row in cur.execute("SELECT time, datetime(timestamp,'unixepoch'), strftime('%Y-%m-%d %H:%M:%S', time) FROM messages LIMIT 3"):
    print(" ", row)
print("== 时间范围查询验证 ==")
for row in cur.execute("SELECT COUNT(*) FROM messages WHERE time >= '2025-01-25' AND time < '2025-01-26'"):
    print("  2025-01-25 当天消息数:", row[0])
db.close()
