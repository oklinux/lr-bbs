#!/usr/bin/env python3
"""Discuz X 导出：把源库读成 JSONL，交给 `ofm import discuz` 入库。

设计取舍：
- 不直连 MySQL，也不依赖 pymysql；只用源站机器上已有的 `mysql` 命令行客户端。
  这样在任意一台能 ssh 上生产库的机器上都能跑，不用装驱动。
- 密码不进命令行（会出现在 ps 里），走 ~/.my.cnf 或 MYSQL_PWD 环境变量。
- 零位置参数，全部走 DZ_* 环境变量。只读不写，不对源库做任何 DDL/DML。

用法：
    DZ_DB=discuz python3 tools/discuz_export.py
    DZ_DB=discuz DZ_HOST=db.example.com DZ_OUT=/tmp/dz.jsonl python3 tools/discuz_export.py

可选环境变量：
    DZ_HOST  DZ_PORT  DZ_USER  DZ_PASS  DZ_DB(必填)  DZ_PREFIX(默认 pre_)
    DZ_OUT(默认 discuz.jsonl)  DZ_ARTICLE_CAT(默认 旧站编辑稿)
    DZ_BATCH(分页大小，默认 2000)  DZ_INCLUDE_DELETED=1(含 displayorder=-1 的帖)
"""

import json
import os
import re
import subprocess
import sys

ENV = os.environ
HOST = ENV.get("DZ_HOST", "")   # 留空走 mysql 客户端的默认连接（socket 或 my.cnf）
PORT = ENV.get("DZ_PORT", "3306")
USER = ENV.get("DZ_USER", "root")
PASS = ENV.get("DZ_PASS", "")
DB = ENV.get("DZ_DB", "")
PREFIX = ENV.get("DZ_PREFIX", "pre_")
OUT = ENV.get("DZ_OUT", "discuz.jsonl")
ART_CAT = ENV.get("DZ_ARTICLE_CAT", "旧站编辑稿")
BATCH = int(ENV.get("DZ_BATCH", "2000"))
INCLUDE_DELETED = ENV.get("DZ_INCLUDE_DELETED", "") == "1"

if not DB:
    sys.exit("缺少 DZ_DB（源库名）。用法：DZ_DB=discuz python3 tools/discuz_export.py")

# Discuz 正文里这些标记在目标站无法表达，直接剥掉；其余 BBCode 原样保留。
RE_ATTACH = re.compile(r"\[(?:attach|attachimg|album|audio|video|flash|media)=\d+(?:,[^\]]*)?\].*?\[/(?:attach|attachimg|album|audio|video|flash|media)\]", re.S | re.I)
RE_ATTACH_MARK = re.compile(r"\[(?:attach|attachimg)\]\d+\[/(?:attach|attachimg)\]", re.I)
RE_SMILIE = re.compile(r"\{:\w+:\}")
RE_DZCODE = re.compile(r"\[(?:hide|free|only|password|post|pay|email|qq|code_lang)(?:=[^\]]*)?\]", re.I)
RE_DZCODE_END = re.compile(r"\[/(?:hide|free|only|password|post|pay|email|qq|code_lang)\]", re.I)
RE_TAGSTRIP = re.compile(r"<[^>]+>")
RE_BLANKS = re.compile(r"\n{3,}")
RE_WS = re.compile(r"[ \t\u3000]{2,}")


def clean_title(s):
    """标题里的 HTML 与连续空白（含制表符）都要收掉，否则进 URL 和列表都很脏。"""
    s = RE_TAGSTRIP.sub("", s or "")
    s = s.replace("\r", " ").replace("\n", " ").replace("\t", " ")
    return RE_WS.sub(" ", s).strip()

stats = {}


def bump(k, n=1):
    stats[k] = stats.get(k, 0) + n


def clean_body(s):
    """清理 Discuz 私货标记。有损，调用处会把计数报出来。"""
    if not s:
        return ""
    before = s
    s, n1 = RE_ATTACH.subn("", s)
    s, n2 = RE_ATTACH_MARK.subn("", s)
    s, n3 = RE_SMILIE.subn("", s)
    s = RE_DZCODE.sub("", s)
    s = RE_DZCODE_END.sub("", s)
    if n1 + n2:
        bump("剥掉附件标记", n1 + n2)
    if n3:
        bump("剥掉表情代码", n3)
    if s != before:
        bump("正文有清理")
    s = s.replace("\r\n", "\n").replace("\r", "\n")
    return RE_BLANKS.sub("\n\n", s).strip()


def unescape_field(v):
    """还原 mysql -B 的字段转义（\\t \\n \\\\ \\0）。NULL 在 batch 模式是字面 NULL。"""
    if v == "NULL":
        return ""
    if "\\" not in v:
        return v
    out = []
    i = 0
    while i < len(v):
        c = v[i]
        if c == "\\" and i + 1 < len(v):
            n = v[i + 1]
            if n == "t":
                out.append("\t")
                i += 2
                continue
            if n == "n":
                out.append("\n")
                i += 2
                continue
            if n == "0":
                out.append("\0")
                i += 2
                continue
            if n == "\\":
                out.append("\\")
                i += 2
                continue
            out.append(n)
            i += 2
            continue
        out.append(c)
        i += 1
    return "".join(out)


def query(sql):
    """跑一条 SELECT，返回 list[list[str]]。"""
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
    # 必须收字节再自己 decode：subprocess 的 text=True 会做换行归一化，
    # 而正文里残留的 CR（老帖子的 \r\n）在 mysql -B 里不会被转义，
    # 一归一化就把每条记录拆成好几行，后面按 \t 切字段自然对不上。
    p = subprocess.run(cmd, capture_output=True, env=env)
    if p.returncode != 0:
        raise SystemExit("查询失败：\n%s" % p.stderr.decode("utf-8", "replace").strip())
    out = p.stdout.decode("utf-8", "replace")
    rows = []
    for line in out.split("\n"):
        if line == "":
            continue
        rows.append([unescape_field(x) for x in line.split("\t")])
    return rows


def table_cols(t):
    """看源表实际有哪些列。Discuz 各版本字段名不一样（父版块 parentid / fup、
    版块简介有 / 没有），硬写死会在老站上直接报 Unknown column。"""
    rows = query("SELECT column_name FROM information_schema.columns "
                 "WHERE table_schema=DATABASE() AND table_name='%s'" % t)
    return {r[0] for r in rows}


def to_int(v):
    try:
        return int(str(v).split(".")[0])
    except (ValueError, AttributeError):
        return 0


def emit(fh, obj):
    # 带上源库名：不同源站的 page_id / tid 都从 1 起，导入侧靠 site:id 才不会互相顶掉
    obj.setdefault("site", DB)
    fh.write(json.dumps(obj, ensure_ascii=False) + "\n")


def export_users(fh):
    rows = query("SELECT uid, username, email, regdate FROM %scommon_member ORDER BY uid" % PREFIX)
    for uid, name, email, reg in rows:
        name = (name or "").strip()
        if not name:
            bump("用户名为空跳过")
            continue
        emit(fh, {"kind": "user", "id": to_int(uid), "username": name,
                  "email": email or "", "regdate": to_int(reg)})
        bump("user")
    print("  用户 %d" % stats.get("user", 0), file=sys.stderr)


def export_forums(fh):
    """版块带父名输出，父版块排在前面。

    源站的 parentid 是 fid，目标库的 parent_id 是另一套自增 id，直接搬会指错
    （实测把「内核与驱动」的父指成了它自己）。所以这里传父版块的名字，
    导入侧按名字找目标分类 id；同时保证父先于子输出，否则父还不存在。
    """
    cols = table_cols(PREFIX + "forum_forum")
    parent_col = "parentid" if "parentid" in cols else "fup"
    desc_expr = "description" if "description" in cols else "''"
    # 旧站没有 type 列的也算版块；有 type 的只取 forum/sub，跳过 group（只是分组壳，不是版块）
    type_filter = "AND type<>'group' " if "type" in cols else ""
    rows = query(
        "SELECT fid, name, %s, %s, displayorder FROM %sforum_forum "
        "WHERE status=1 %s" % (desc_expr, parent_col, PREFIX, type_filter))
    names = {to_int(r[0]): clean_title(r[1]) for r in rows}

    pending = list(rows)
    ordered, done = [], set()
    while pending:
        progressed = False
        for r in pending[:]:
            pid = to_int(r[3])
            if pid == 0 or pid not in names or pid in done:
                ordered.append(r)
                done.add(to_int(r[0]))
                pending.remove(r)
                progressed = True
        if not progressed:      # 源站有环，原样收尾，别在这里死循环
            ordered.extend(pending)
            break

    for fid, name, desc, pid, order in ordered:
        name = clean_title(name)
        if not name:
            bump("版块名为空跳过")
            continue
        pid = to_int(pid)
        # 目标站按"板块平铺"运营：父级只作为备注留着，导入侧不据此建层级，
        # 否则旧站那些分组壳会变成一层永远没人点的空分类。
        parent_name = names.get(pid, "") if pid and pid != to_int(fid) else ""
        emit(fh, {"kind": "forum", "id": to_int(fid), "name": name,
                  "description": clean_title(desc),
                  "parent_id": 0, "parent_name": "",
                  "upstream_parent": parent_name,
                  "displayorder": to_int(order)})
        bump("forum")
    print("  版块 %d（其中二级 %d）" % (
        stats.get("forum", 0),
        sum(1 for r in ordered if clean_title(r[1]) and to_int(r[3]) in names and to_int(r[3]) != to_int(r[0]))),
        file=sys.stderr)


def export_topics(fh):
    where = "" if INCLUDE_DELETED else "AND t.displayorder >= 0 AND p.invisible >= 0 "
    last = 0
    prev = -1
    while True:
        rows = query(
            "SELECT t.tid, t.subject, t.author, t.dateline, f.name, p.message "
            "FROM %sforum_thread t "
            "JOIN %sforum_post p ON p.tid = t.tid AND p.first = 1 "
            "LEFT JOIN %sforum_forum f ON f.fid = t.fid "
            "WHERE t.tid > %d %sORDER BY t.tid LIMIT %d"
            % (PREFIX, PREFIX, PREFIX, last, where, BATCH))
        if not rows:
            break
        page_max = last
        for tid, subject, author, dl, fname, msg in rows:
            last = max(last, to_int(tid))
            page_max = last
            title = clean_title(subject)
            if not title:
                bump("标题为空跳过")
                continue
            emit(fh, {"kind": "topic", "id": to_int(tid), "title": title,
                      "author": (author or "").strip(), "dateline": to_int(dl),
                      "forum": clean_title(fname),
                      "firstpost_body": clean_body(msg)})
            bump("topic")
        if len(rows) < BATCH:
            break
        if page_max == prev:
            print("  警告：tid 游标没有推进，停止分页（检查源库）", file=sys.stderr)
            break
        prev = page_max
    print("  主题 %d" % stats.get("topic", 0), file=sys.stderr)


def export_replies(fh):
    """主题下的回复楼层（first=0）。

    老论坛的价值大半在回复里，只导首帖等于把讨论丢光。
    带 tid（导入侧按源站主题 id 定位）和主题标题（tid 对不上时兜底）。
    """
    where = "" if INCLUDE_DELETED else "AND t.displayorder >= 0 AND p.invisible >= 0 "
    last = 0
    prev = -1
    while True:
        rows = query(
            "SELECT p.pid, t.tid, t.subject, f.name, p.author, p.dateline, p.message "
            "FROM %sforum_post p "
            "JOIN %sforum_thread t ON t.tid = p.tid "
            "LEFT JOIN %sforum_forum f ON f.fid = t.fid "
            "WHERE p.first = 0 AND p.pid > %d %sORDER BY p.pid LIMIT %d"
            % (PREFIX, PREFIX, PREFIX, last, where, BATCH))
        if not rows:
            break
        page_max = last
        for pid, tid, subject, fname, author, dl, msg in rows:
            last = max(last, to_int(pid))
            page_max = last
            title = clean_title(subject)
            if not title and not to_int(tid):
                bump("回复所属主题无 id 也无标题跳过")
                continue
            emit(fh, {"kind": "reply", "id": to_int(pid), "topic_id": to_int(tid),
                      "topic_title": title, "forum": clean_title(fname),
                      "author": (author or "").strip(), "dateline": to_int(dl),
                      "body": clean_body(msg)})
            bump("reply")
        if len(rows) < BATCH:
            break
        if page_max == prev:
            print("  警告：pid 游标没有推进，停止分页（检查源库）", file=sys.stderr)
            break
        prev = page_max
    print("  回复 %d" % stats.get("reply", 0), file=sys.stderr)


def export_articles(fh):
    last = 0
    while True:
        rows = query(
            "SELECT a.aid, a.title, a.username, a.dateline "
            "FROM %sportal_article_title a "
            "WHERE a.aid > %d ORDER BY a.aid LIMIT %d"
            % (PREFIX, last, BATCH))
        if not rows:
            break
        # 一篇文章可以有多页，只取 pageorder=1 会把后半截丢掉
        aids = [to_int(r[0]) for r in rows]
        pages = {}
        for aid, po, cont in query(
                "SELECT aid, pageorder, content FROM %sportal_article_content "
                "WHERE aid IN (%s) ORDER BY aid, pageorder"
                % (PREFIX, ",".join(str(a) for a in aids))):
            pages.setdefault(to_int(aid), []).append(cont or "")
        for aid, title, user, dl in rows:
            content = "\n\n".join(x for x in pages.get(to_int(aid), []) if x.strip())
            last = max(last, to_int(aid))
            title = clean_title(title)
            if not title:
                bump("文章标题为空跳过")
                continue
            emit(fh, {"kind": "article", "id": to_int(aid), "title": title,
                      "author": (user or "").strip(), "dateline": to_int(dl),
                      "category": ART_CAT, "body": clean_body(content)})
            bump("article")
        if len(rows) < BATCH:
            break
    print("  文章 %d" % stats.get("article", 0), file=sys.stderr)


def main():
    print("导出 %s@%s:%s/%s 前缀 %s → %s" % (USER, HOST, PORT, DB, PREFIX, OUT), file=sys.stderr)
    with open(OUT, "w", encoding="utf-8") as fh:
        # 顺序有意义：forum 必须早于 topic（导入时按版块名找分类），
        # user 必须早于内容（按作者名找 uid），reply 必须早于 topic 之后（按主题标题找回 content）
        export_users(fh)
        export_forums(fh)
        export_topics(fh)
        export_replies(fh)
        export_articles(fh)

    total = sum(v for k, v in stats.items() if k in ("user", "forum", "topic", "reply", "article"))
    print("完成：%d 条记录写入 %s" % (total, OUT), file=sys.stderr)
    for k, v in sorted(stats.items()):
        if k not in ("user", "forum", "topic", "reply", "article"):
            print("  注意：%s %d" % (k, v), file=sys.stderr)
    print("下一步：ofm import discuz %s" % OUT, file=sys.stderr)


if __name__ == "__main__":
    main()