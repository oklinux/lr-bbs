package importer

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"lr-bbs/internal/auth"
	"lr-bbs/internal/render"
	"lr-bbs/internal/store"
)

type Result struct {
	Users, Categories, Contents, Replies, Revisions int
	Skipped                                          int
	Kind                                             string
}

// Run 读 JSONL：每行一个对象，kind 区分记录类型。导出脚本在源库侧跑 SQL 生成 JSONL，
// 导入器只做字段映射与分批入库，不直连 MySQL。
func Run(st *store.Store, kind, path string) (Result, error) {
	res := Result{Kind: kind}
	f, err := os.Open(path)
	if err != nil {
		return res, err
	}
	defer f.Close()

	tx, err := st.DB.Begin()
	if err != nil {
		return res, err
	}
	lines := 0
	commit := func() error {
		if err := tx.Commit(); err != nil {
			return err
		}
		var e error
		tx, e = st.DB.Begin()
		return e
	}

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1024*1024), 8*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			res.Skipped++
			fmt.Fprintf(os.Stderr, "JSON 解析失败: %v\n", err)
			continue
		}
		if err := apply(tx, kind, rec, &res); err != nil {
			res.Skipped++
			fmt.Fprintf(os.Stderr, "跳过一行(%s): %v\n", str(rec, "kind"), err)
			continue
		}
		lines++
		if lines%500 == 0 {
			if err := commit(); err != nil {
				return res, err
			}
		}
	}
	if err := sc.Err(); err != nil {
		tx.Rollback()
		return res, err
	}
	if err := tx.Commit(); err != nil {
		return res, err
	}
	// 回复是一条条插的，content 上的 reply_count / last_reply_at 得统一回算一次，
	// 否则列表页会一直显示 0 回复。
	if err := refreshReplyCounts(st.DB); err != nil {
		return res, err
	}
	return res, nil
}

func refreshReplyCounts(db *sql.DB) error {
	_, err := db.Exec(`UPDATE content SET
		reply_count = (SELECT count(*) FROM reply r WHERE r.content_id = content.id AND r.invisible = 0),
		last_reply_at = COALESCE((SELECT max(r.created_at) FROM reply r WHERE r.content_id = content.id), created_at)
		WHERE type = 'forum'`)
	return err
}

// srcTag 把源站主键写成 <源站>:<id>。目标库自增 id 和源站 id 是两套体系，
// 只有这条字符串能让两边对上；靠标题对，同名就会挂错。
func srcTag(kind string, rec map[string]any) string {
	id := num(rec, "id")
	if id == 0 {
		return ""
	}
	// 优先用源库名：两个 MediaWiki 源的 page_id 都从 1 开始，只带 kind 会互相顶掉。
	// 老 JSONL 没有 site 字段，退回 kind，行为与之前一致。
	site := str(rec, "site")
	if site == "" {
		site = kind
	}
	return fmt.Sprintf("%s:%d", site, id)
}

func str(rec map[string]any, k string) string {
	if v, ok := rec[k]; ok {
		switch t := v.(type) {
		case string:
			return t
		case json.Number:
			return t.String()
		case float64:
			return strconv.FormatInt(int64(t), 10)
		}
	}
	return ""
}

func num(rec map[string]any, k string) int64 {
	s := str(rec, k)
	if s == "" {
		return 0
	}
	n, _ := strconv.ParseInt(strings.Split(s, ".")[0], 10, 64)
	return n
}

func apply(tx *sql.Tx, kind string, rec map[string]any, res *Result) error {
	rk := str(rec, "kind")
	if kind == "discuz" {
		switch rk {
		case "user":
			name := strings.TrimSpace(str(rec, "username"))
			if name == "" {
				return fmt.Errorf("empty username")
			}
			var exists int
			tx.QueryRow(` SELECT count(*) FROM users WHERE username=?`, name).Scan(&exists)
			if exists > 0 {
				return nil
			}
			hash, salt := auth.HashPassword(randPw())
			// 源站的老账号邮箱当已通过验证，导入的人不该被挡在激活门外
			_, err := tx.Exec(`INSERT INTO users(username,email,pass_hash,salt,group_id,status,created_at,last_seen_at,email_verified) VALUES(?,?,?,?,3,'active',?,0,1)`,
				name, str(rec, "email"), hash, salt, num(rec, "regdate"))
			if err == nil {
				res.Users++
			}
			return err
		case "forum":
			name := strings.TrimSpace(str(rec, "name"))
			if name == "" {
				return fmt.Errorf("empty forum")
			}
			slug := render.Slugify(name)
			if slug == "" {
				slug = "f" + str(rec, "id")
			}
			var exists int
			if err := tx.QueryRow(`SELECT count(*) FROM categories WHERE type='forum' AND slug=?`, slug).Scan(&exists); err != nil {
				return err
			}
			if exists > 0 {
				return nil
			}
			// 源站的 parentid 是源库 fid，直接搬过来会指到目标库的另一个分类上
			// （实测「内核与驱动」的父被指成它自己）。导出侧改传父版块名，这里按名找 id。
			var parentID int64
			if pn := strings.TrimSpace(str(rec, "parent_name")); pn != "" && pn != name {
				tx.QueryRow(`SELECT id FROM categories WHERE type='forum' AND name=? ORDER BY id LIMIT 1`, pn).Scan(&parentID)
				if parentID == 0 {
					fmt.Fprintf(os.Stderr, "版块 %q 的父级 %q 还没导入，先挂到顶级\n", name, pn)
				}
			}
			if _, err := tx.Exec(`INSERT INTO categories(type,parent_id,name,slug,description,sort_no) VALUES('forum',?,?,?,?,?)`,
				parentID, name, slug, str(rec, "description"), num(rec, "displayorder")); err != nil {
				return err
			}
			res.Categories++
			return nil
		case "article":
			name := strings.TrimSpace(str(rec, "category"))
			if name == "" {
				name = "旧站编辑稿"
			}
			catSlug := render.Slugify(name)
			if catSlug == "" {
				catSlug = "old-portal"
			}
			var catID int64
			err := tx.QueryRow(`SELECT id FROM categories WHERE type='blog' AND slug=?`, catSlug).Scan(&catID)
			if err == sql.ErrNoRows {
				if _, err := tx.Exec(`INSERT INTO categories(type,name,slug,description,sort_no,is_system) VALUES('blog',?,?,'',99,1)`, name, catSlug); err != nil {
					return err
				}
				res.Categories++
				if err := tx.QueryRow(`SELECT id FROM categories WHERE type='blog' AND slug=?`, catSlug).Scan(&catID); err != nil {
					return err
				}
			} else if err != nil {
				return err
			}
			// 分类根要真挂到文章上；此前这里传 0，category_id 悬空，门户文章全归不到「旧站编辑稿」
			return insertContent(tx, "blog", str(rec, "title"), str(rec, "body"), authorID(tx, str(rec, "author")), catID, num(rec, "dateline"), render.Slugify(str(rec, "title")), srcTag(kind, rec), res)
		case "topic":
			body := str(rec, "firstpost_body")
			author := authorID(tx, str(rec, "author"))
			var catID int64
			tx.QueryRow(`SELECT id FROM categories WHERE type='forum' AND name=? LIMIT 1`, str(rec, "forum")).Scan(&catID)
			return insertContent(tx, "forum", str(rec, "title"), body, author, catID, num(rec, "dateline"), "", srcTag(kind, rec), res)
		case "reply":
			// 先按源站 tid 找主题（content.source = discuz:<tid>），找不到再退回标题匹配。
			// 标题只是兜底，遇到两版块同名主题就靠不住。
			var cid int64
			if tid := num(rec, "topic_id"); tid > 0 {
				tx.QueryRow(`SELECT id FROM content WHERE type='forum' AND source=? LIMIT 1`, fmt.Sprintf("%s:%d", kind, tid)).Scan(&cid)
			}
			title := strings.TrimSpace(str(rec, "topic_title"))
			if cid == 0 && title != "" {
				tx.QueryRow(`SELECT id FROM content WHERE type='forum' AND title=? ORDER BY id LIMIT 1`, title).Scan(&cid)
				if cid != 0 {
					fmt.Fprintf(os.Stderr, "回复 #%s 的源主题 tid=%s 没对上，退回标题 %q 定位\n", str(rec, "id"), str(rec, "topic_id"), title)
				}
			}
			if cid == 0 {
				return fmt.Errorf("reply without topic: tid=%s title=%s", str(rec, "topic_id"), title)
			}
			author, err := userFor(tx, authorID(tx, str(rec, "author")))
			if err != nil {
				return err
			}
			ts := num(rec, "dateline")
			if ts == 0 {
				ts = time.Now().Unix()
			}
			// 幂等键是源站 pid；没有 id 的旧 JSONL 才退回（主题 + 作者 + 时间）
			src := srcTag(kind, rec)
			var dup int
			if src != "" {
				if err := tx.QueryRow(`SELECT count(*) FROM reply WHERE source=?`, src).Scan(&dup); err != nil {
					return err
				}
			} else if err := tx.QueryRow(`SELECT count(*) FROM reply WHERE content_id=? AND author_id=? AND created_at=?`, cid, author, ts).Scan(&dup); err != nil {
				return err
			}
			if dup > 0 {
				return nil
			}
			var pos int64
			if err := tx.QueryRow(`SELECT COALESCE(MAX(position),0)+1 FROM reply WHERE content_id=?`, cid).Scan(&pos); err != nil {
				return err
			}
			body := str(rec, "body")
			if _, err := tx.Exec(`INSERT INTO reply(content_id,position,is_first,body,body_html,author_id,invisible,created_at,source) VALUES(?,?,0,?,?,?,0,?,?)`,
				cid, pos, body, render.ToHTML(body, "bbcode", "forum"), author, ts, src); err != nil {
				return err
			}
			res.Replies++
			return nil
		}
	}
	if kind == "mediawiki" {
		switch rk {
		case "page":
			title := strings.TrimSpace(str(rec, "title"))
			if title == "" {
				return fmt.Errorf("empty title")
			}
			var catID int64
			tx.QueryRow(`SELECT id FROM categories WHERE type='wiki' LIMIT 1`).Scan(&catID)
			return insertContent(tx, "wiki", title, str(rec, "text"), 1, catID, num(rec, "timestamp"), render.Slugify(title), srcTag(kind, rec), res)
		case "revision":
			var cid int64
			tx.QueryRow(`SELECT id FROM content WHERE type='wiki' AND slug=? LIMIT 1`, render.Slugify(str(rec, "title"))).Scan(&cid)
			if cid == 0 {
				return fmt.Errorf("revision without page")
			}
			// 用源站 rev_id 做幂等键，重复导入不会把同一版历史追加两遍
			mark := "导入 #" + str(rec, "id")
			rsrc := srcTag(kind, rec)
			var dup int
			if rsrc != "" {
				if err := tx.QueryRow(`SELECT count(*) FROM revision WHERE source=?`, rsrc).Scan(&dup); err != nil {
					return err
				}
			} else if err := tx.QueryRow(`SELECT count(*) FROM revision WHERE content_id=? AND comment=?`, cid, mark).Scan(&dup); err != nil {
				return err
			}
			if dup > 0 {
				return nil
			}
			editor, err := userFor(tx, 1)
			if err != nil {
				return err
			}
			var no int64
			if err := tx.QueryRow(`SELECT COALESCE(MAX(rev_no),0)+1 FROM revision WHERE content_id=?`, cid).Scan(&no); err != nil {
				return err
			}
			_, err = tx.Exec(`INSERT INTO revision(content_id,rev_no,body,format,editor_id,comment,created_at,source) VALUES(?,?,?,?,?,?,?,?)`,
				cid, no, str(rec, "text"), "wikitext", editor, mark, num(rec, "timestamp"), rsrc)
			if err == nil {
				res.Revisions++
			}
			return err
		}
	}
	return fmt.Errorf("unknown kind %q", rk)
}

func insertContent(tx *sql.Tx, typ, title, body string, author, cat, ts int64, slug, source string, res *Result) error {
	if strings.TrimSpace(title) == "" {
		return fmt.Errorf("empty title")
	}
	var err error
	if cat, err = categoryFor(tx, typ, cat); err != nil {
		return err
	}
	// content.author_id 有外键指到 users；源库作者名对不上时不能就这么插，否则整条被拒
	if author, err = userFor(tx, author); err != nil {
		return err
	}
	if ts == 0 {
		ts = time.Now().Unix()
	}
	if slug == "" {
		slug = render.Slugify(title)
	}
	if slug == "" {
		slug = "p" + strconv.FormatInt(ts, 10)
	}
	format := "md"
	if typ == "forum" {
		format = "bbcode"
	} else if typ == "wiki" {
		format = "wikitext"
	}
	// 有源站主键就只认它。退回「类型+标题+slug」会把两版块的同名主题并成一条：
	// 后到的那个被当作重复静默跳过，它的回复就只能靠标题挂到前一个上。
	var dup int
	if source != "" {
		if err := tx.QueryRow(`SELECT count(*) FROM content WHERE source=?`, source).Scan(&dup); err != nil {
			return err
		}
	} else if err := tx.QueryRow(`SELECT count(*) FROM content WHERE type=? AND title=? AND slug=?`, typ, title, slug).Scan(&dup); err != nil {
		return err
	}
	if dup > 0 {
		return nil
	}
	_, err = tx.Exec(`INSERT INTO content(type,slug,title,body,body_html,format,author_id,category_id,status,created_at,updated_at,last_reply_at,source)
		VALUES(?,?,?,?,?,?,?,?,'published',?,?,?,?)`,
		typ, slug, title, body, render.ToHTML(body, format, typ), format, author, cat, ts, ts, ts, source)
	if err != nil {
		return err
	}
	res.Contents++
	return nil
}

func authorID(tx *sql.Tx, name string) int64 {
	if name == "" {
		return 1
	}
	var id int64
	tx.QueryRow(`SELECT id FROM users WHERE username=?`, name).Scan(&id)
	return id
}

func randPw() string {
	b := make([]byte, 12)
	for i := range b {
		b[i] = "abcdefghijkmnpqrstuvwxyz23456789"[int(b[i])%32]
	}
	return string(b)
}

// categoryFor 保证内容一定挂到一个真实存在的分类上。
// 源数据里版块名对不上、wiki 分类还没建，都会让 category_id 悬空，
// 接着被 content.category_id 的外键整条拒掉——所以这里兜一层：
// 传进来的 id 有效就用它，否则按类型取第一个分类，一个都没有就建一个「旧站*」根分类。
func categoryFor(tx *sql.Tx, typ string, cat int64) (int64, error) {
	if cat > 0 {
		var n int
		if err := tx.QueryRow(`SELECT count(*) FROM categories WHERE id=?`, cat).Scan(&n); err != nil {
			return 0, err
		}
		if n > 0 {
			return cat, nil
		}
	}
	var id int64
	err := tx.QueryRow(`SELECT id FROM categories WHERE type=? ORDER BY id LIMIT 1`, typ).Scan(&id)
	if err == nil {
		return id, nil
	}
	if err != sql.ErrNoRows {
		return 0, err
	}
	name := map[string]string{"forum": "旧站版块", "blog": "旧站编辑稿", "wiki": "文档"}[typ]
	if name == "" {
		name = "未分类"
	}
	r, err := tx.Exec(`INSERT INTO categories(type,name,slug,description,sort_no,is_system) VALUES(?,?,?,'',99,1)`,
		typ, name, "old-"+typ)
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}

// userFor 保证作者外键有效。名字对不上时落到一个 imported 占位账号，
// 而不是硬塞 id=1——新库上 id=1 往往还不存在，那样 content.author_id 会被外键拒掉。
func userFor(tx *sql.Tx, author int64) (int64, error) {
	if author > 0 {
		var n int
		if err := tx.QueryRow(`SELECT count(*) FROM users WHERE id=?`, author).Scan(&n); err != nil {
			return 0, err
		}
		if n > 0 {
			return author, nil
		}
	}
	const placeholder = "imported"
	var id int64
	err := tx.QueryRow(`SELECT id FROM users WHERE username=?`, placeholder).Scan(&id)
	if err == nil {
		return id, nil
	}
	if err != sql.ErrNoRows {
		return 0, err
	}
	hash, salt := auth.HashPassword(randPw())
	r, err := tx.Exec(`INSERT INTO users(username,email,pass_hash,salt,group_id,status,created_at,last_seen_at)
		VALUES(?,?,?,?,3,'active',?,0)`, placeholder, "", hash, salt, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}
