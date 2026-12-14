#!/usr/bin/env python3
"""MediaWiki 导出：把 wiki 页面与历史版本读成 JSONL，交给 `ofm import mediawiki` 入库。

设计取舍：
- 只用源站机器上已有的 `mysql` 命令行客户端，不装 Python 驱动；密码走 ~/.my.cnf 或 MYSQL_PWD，
  不进命令行（否则会出现在 ps 里）。只读，不对源库做任何 DDL/DML。
- 正文与页面元信息在同一条 SQL 里 JOIN 出来。这点很要紧：若按页面逐条回查正文，
  一万个页面就是一万次 mysql 进程启动，从几十秒变成十几分钟。

兼容两代 MediaWiki 存储：
- 1.35+ 用 slots + content（content_text 存正文）
- 1.34 及更早用 text 表（old_text 存正文）

用法：
    MW_DB=wiki python3 tools/mediawiki_export.py

可选环境变量：
    MW_HOST MW_PORT MW_USER MW_PASS MW_DB(必填) MW_PREFIX(默认空)
    MW_OUT(默认 mediawiki.jsonl) MW_BATCH(默认 1000)
    MW_ALL_NS=1(连模板/帮助等命名空间一起导，默认只导主条目)
    MW_HISTORY=0(不导历史版本，默认导)
"""

import json
import os
import subprocess
import sys
from datetime import datetime, timezone

ENV = os.environ
HOST = ENV.get("MW_HOST", "")   # 留空走 mysql 客户端的默认连接（socket 或 my.cnf）
PORT = ENV.get("MW_PORT", "3306")
USER = ENV.get("MW_USER", "root")
PASS = ENV.get("MW_PASS", "")
DB = ENV.get("MW_DB", "")
PREFIX = ENV.get("MW_PREFIX", "")
OUT = ENV.get("MW_OUT", "mediawiki.jsonl")
BATCH = int(ENV.get("MW_BATCH", "1000"))
ALL_NS = ENV.get("MW_ALL_NS", "") == "1"
HISTORY = ENV.get("MW_HISTORY", "1") != "0"

if not DB:
    sys.exit("缺少 MW_DB（源库名）。用法：MW_DB=wiki python3 tools/mediawiki_export.py")

stats = {}


def bump(k, n=1):
    stats[k] = stats.get(k, 0) + n


def unescape_field(v):
    """还原 mysql -B 的字段转义（\\t \\n \\r \\\\ \\0）。batch 模式里 NULL 是字面 NULL。"""
    if v == "NULL":
        return ""
    if "\\" not in v:
        return v
    out, i = [], 0
    while i < len(v):
        c = v[i]
        if c == "\\" and i + 1 < len(v):
            n = v[i + 1]
            if n == "t":
                out.append("\t"); i += 2; continue
            if n == "n":
                out.append("\n"); i += 2; continue
            if n == "r":
                out.append("\r"); i += 2; continue
            if n == "0":
                out.append("\0"); i += 2; continue
            if n == "\\":
                out.append("\\"); i += 2; continue
            out.append(n); i += 2; continue
        out.append(c)
        i += 1
    return "".join(out)


def query(sql):
    cmd = ["mysql"]
    if HOST:
        # 显式给 -h 时 mysql 客户端会走 TCP；本机 root 常常只配了 unix_socket，
        # 那样会直接 Access denied，所以 HOST 留空时干脆不传，让它走 socket。
        cmd += ["-h", HOST, "-P", PORT]
    cmd += ["-u", USER, "--default-character-set=utf8mb4",
            "-B", "-N", "--skip-column-names", DB, "-e", sql]
    env = dict(os.environ)
    if PASS:
        env["MYSQL_PWD"] = PASS
    p = subprocess.run(cmd, capture_output=True, env=env, text=True)
    if p.returncode != 0:
        return None  # 表不存在等情况交给调用方回退
    rows = []
    for line in p.stdout.split("\n"):
        if line == "":
            continue
        rows.append([unescape_field(x) for x in line.split("\t")])
    return rows


def to_int(v):
    try:
        return int(str(v).split(".")[0])
    except (ValueError, AttributeError):
        return 0


def mw_ts_to_unix(s):
    """rev_timestamp 是 UTC 的 YYYYMMDDHHMMSS；导出成 Unix 秒，导入器直接用。"""
    s = (s or "").strip()
    if len(s) < 14 or not s[:14].isdigit():
        return 0
    dt = datetime.strptime(s[:14], "%Y%m%d%H%M%S").replace(tzinfo=timezone.utc)
    return int(dt.timestamp())


def norm_title(t):
    """MediaWiki 标题里的下划线等价于空格。"""
    return (t or "").strip().replace("_", " ")


def emit(fh, obj):
    # 带上源库名：不同源站的 page_id / tid 都从 1 起，导入侧靠 site:id 才不会互相顶掉
    obj.setdefault("site", DB)
    fh.write(json.dumps(obj, ensure_ascii=False) + "\n")


def has_slots():
    r = query("SHOW TABLES LIKE '%sslots'" % PREFIX)
    return bool(r)


def body_join(slots):
    """把「版本 → 正文」这段 JOIN 抽出来，两代结构各一份。"""
    if slots:
        return ("LEFT JOIN %sslots s ON s.slot_revision_id = r.rev_id AND s.slot_role = 'main' "
                "LEFT JOIN %scontent c ON c.content_id = s.slot_content_id " % (PREFIX, PREFIX),
                "c.content_text")
    return ("LEFT JOIN %stext t ON t.old_id = r.rev_text_id " % PREFIX, "t.old_text")


def main():
    print("导出 %s@%s:%s/%s → %s" % (USER, HOST, PORT, DB, OUT), file=sys.stderr)
    slots = has_slots()
    print("  存储结构：%s" % ("slots + content" if slots else "text"), file=sys.stderr)
    join_sql, body_col = body_join(slots)

    with open(OUT, "w", encoding="utf-8") as fh:
        # 先推当前版本正文，再推历史；导入器按 title 找页面，顺序不能反
        last = 0
        while True:
            rows = query(
                "SELECT p.page_id, p.page_title, %s, r.rev_timestamp FROM %spage p "
                "LEFT JOIN %srevision r ON r.rev_id = p.page_latest %s"
                "WHERE p.page_id > %d %sORDER BY p.page_id LIMIT %d"
                % (body_col, PREFIX, PREFIX, join_sql, last,
                   ("AND p.page_namespace = 0 " if not ALL_NS else ""), BATCH))
            if rows is None:
                sys.exit("读不到 %spage 表" % PREFIX)
            if not rows:
                break
            for pid, title, text, ts in rows:
                last = max(last, to_int(pid))
                title = norm_title(title)
                if not title:
                    bump("标题为空跳过")
                    continue
                emit(fh, {"kind": "page", "id": to_int(pid), "title": title,
                          "text": text or "", "timestamp": mw_ts_to_unix(ts)})
                bump("page")
            if len(rows) < BATCH:
                break
        print("  页面 %d" % stats.get("page", 0), file=sys.stderr)
        if not ALL_NS:
            print("  只导了主条目（命名空间 0）；模板/帮助页要导请设 MW_ALL_NS=1", file=sys.stderr)

        if HISTORY:
            last = 0
            prev = -1
            while True:
                rows = query(
                    "SELECT r.rev_id, p.page_title, %s, r.rev_timestamp FROM %srevision r "
                    "JOIN %spage p ON p.page_id = r.rev_page %s"
                    "WHERE r.rev_id > %d %sORDER BY r.rev_id LIMIT %d"
                    % (body_col, PREFIX, PREFIX, join_sql, last,
                       ("AND p.page_namespace = 0 " if not ALL_NS else ""), BATCH))
                if not rows:
                    break
                page_max = last
                for rid, title, text, ts in rows:
                    last = max(last, to_int(rid))
                    page_max = last
                    t = norm_title(title)
                    if not t:
                        continue
                    emit(fh, {"kind": "revision", "id": to_int(rid), "title": t,
                              "text": text or "", "timestamp": mw_ts_to_unix(ts)})
                    bump("revision")
                if len(rows) < BATCH:
                    break
                if page_max == prev:
                    print("  警告：rev_id 游标没有推进，停止分页（检查源库）", file=sys.stderr)
                    break
                prev = page_max
            print("  历史版本 %d" % stats.get("revision", 0), file=sys.stderr)

    total = stats.get("page", 0) + stats.get("revision", 0)
    print("完成：%d 条记录写入 %s" % (total, OUT), file=sys.stderr)
    for k, v in sorted(stats.items()):
        if k not in ("page", "revision"):
            print("  注意：%s %d" % (k, v), file=sys.stderr)
    print("下一步：ofm import mediawiki %s" % OUT, file=sys.stderr)


if __name__ == "__main__":
    main()