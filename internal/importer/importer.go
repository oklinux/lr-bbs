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
	return RunBatch(st, kind, path, 500)
}

// RunBatch 与 Run 相同，只是能指定多少行提交一次。批量导入时把批次放大，
// 能显著减少 commit 与 checkpoint 次数（导入慢大半是卡在刷盘上）。
func RunBatch(st *store.Store, kind, path string, batch int) (Result, error) {
	if batch <= 0 {
		batch = 500
	}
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
	c, err := loadCache(tx)
	if err != nil {
		tx.Rollback()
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
		if err := apply(tx, c, kind, rec, &res); err != nil {
			res.Skipped++
			fmt.Fprintf(os.Stderr, "跳过一行(%s): %v\n", str(rec, "kind"), err)
			continue
		}
		lines++
		// 每两万行报一次，省得盯着空白的日志猜它在干嘛。写 stderr，不进库。
		if lines%20000 == 0 {
			fmt.Fprintf(os.Stderr, "[%s] 已处理 %d 条：内容 %d / 回复 %d / 用户 %d / 跳过 %d\n",
				time.Now().Format("15:04:05"), lines, res.Contents, res.Replies, res.Users, res.Skipped)
		}
		if lines%batch == 0 {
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
	// 板块列表上的「帖子数」是 categories 上的冗余列，导入不会自己维护，
	// 不回算的话每个版块都显示 0 帖。
	if err := refreshCategoryCounts(st.DB); err != nil {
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

func refreshCategoryCounts(db *sql.DB) error {
	_, err := db.Exec(`UPDATE categories SET post_count = (
		SELECT count(*) FROM content WHERE content.category_id = categories.id AND content.status = 'published')`)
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
	// 门户文章的 aid 与论坛 tid 是两套自增序列，都从 1 开始，同一个前缀直接对撞:
	// 实测 1612 篇文章里 1327 篇的 source 被同号主题占掉，整条被当成重复静默跳过。
	// wiki 的 page / revision 同理。所以除主题和回复外，一律加类型后缀分开命名空间。
	switch str(rec, "kind") {
	case "article":
		site += "-a"
	case "page":
		site += "-w"
	case "revision":
		site += "-r"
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

// cache 把导入期反复要查的东西一次性读进内存。
// 原来每行都要 SELECT 一次（作者、版块、去重、楼层号、最大楼层），46 万条的量级上这是致命的：
// 实测跳过 11 万行就要六分钟，而同样的库在本地 3000 行只要 0.38 秒，慢的既不是渲染也不是磁盘。
type cache struct {
	userByName   map[string]int64
	userByID     map[int64]bool
	catBySlug    map[string]int64 // "forum\x00<slug>"
	catByName    map[string]int64 // "forum\x00<name>"
	catFirst     map[string]int64 // 类型 -> 最小 id
	catByID      map[int64]bool
	contentBySrc map[string]int64
	// 回复只能给 tid，给不出 site 前缀，而 content.source 是 <site>:<tid>。
	// 旧代码拿 "discuz:<tid>" 去比 "linren:<tid>"，永远对不上，全部退回标题匹配——
	// 两个版块有同名主题时就会把楼挂到别人的主题上。这里按数字建一份论坛主题索引。
	topicByID    map[int64]int64
	replyBySrc   map[string]bool
	revBySrc     map[string]bool
	replyMaxPos  map[int64]int64
}

func catKey(typ, val string) string { return typ + "\x00" + val }

func loadCache(tx *sql.Tx) (*cache, error) {
	c := &cache{
		userByName:   make(map[string]int64, 90000),
		userByID:     make(map[int64]bool, 90000),
		catBySlug:    make(map[string]int64, 64),
		catByName:    make(map[string]int64, 64),
		catFirst:     make(map[string]int64, 8),
		catByID:      make(map[int64]bool, 64),
		contentBySrc: make(map[string]int64, 500000),
		topicByID:    make(map[int64]int64, 70000),
		replyBySrc:   make(map[string]bool, 400000),
		revBySrc:     make(map[string]bool, 60000),
		replyMaxPos:  make(map[int64]int64, 70000),
	}
	rows, err := tx.Query(`SELECT id, username FROM users`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			rows.Close()
			return nil, err
		}
		c.userByName[name] = id
		c.userByID[id] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = tx.Query(`SELECT id, type, name, slug FROM categories ORDER BY id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var typ, name, slug string
		if err := rows.Scan(&id, &typ, &name, &slug); err != nil {
			rows.Close()
			return nil, err
		}
		c.catByID[id] = true
		if _, ok := c.catFirst[typ]; !ok {
			c.catFirst[typ] = id
		}
		if _, ok := c.catByName[catKey(typ, name)]; !ok {
			c.catByName[catKey(typ, name)] = id
		}
		if _, ok := c.catBySlug[catKey(typ, slug)]; !ok {
			c.catBySlug[catKey(typ, slug)] = id
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = tx.Query(`SELECT id, type, source FROM content WHERE source <> ''`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var typ, s string
		if err := rows.Scan(&id, &typ, &s); err != nil {
			rows.Close()
			return nil, err
		}
		c.contentBySrc[s] = id
		if typ == "forum" {
			if i := strings.LastIndexByte(s, ':'); i >= 0 {
				if n, err := strconv.ParseInt(s[i+1:], 10, 64); err == nil {
					c.topicByID[n] = id
				}
			}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = tx.Query(`SELECT source FROM reply WHERE source <> ''`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			rows.Close()
			return nil, err
		}
		c.replyBySrc[s] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = tx.Query(`SELECT source FROM revision WHERE source <> ''`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			rows.Close()
			return nil, err
		}
		c.revBySrc[s] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = tx.Query(`SELECT content_id, COALESCE(MAX(position),0) FROM reply GROUP BY content_id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var cid, pos int64
		if err := rows.Scan(&cid, &pos); err != nil {
			rows.Close()
			return nil, err
		}
		c.replyMaxPos[cid] = pos
	}
	rows.Close()
	return c, rows.Err()
}

func apply(tx *sql.Tx, c *cache, kind string, rec map[string]any, res *Result) error {
	rk := str(rec, "kind")
	if kind == "discuz" {
		switch rk {
		case "user":
			name := strings.TrimSpace(str(rec, "username"))
			if name == "" {
				return fmt.Errorf("empty username")
			}
			if _, ok := c.userByName[name]; ok {
				return nil
			}
			// 导入的账号不给可用密码：老站是 Discuz 的 md5+salt，迁不过来也没必要迁，
			// 而且 8 万多用户逐个算 PBKDF2（12 万次迭代）要跑几个小时。
			// 留空 hash，登录时提示走「忘记密码」重置；后台 TUI 里 p 也能重置。
			r, err := tx.Exec(`INSERT INTO users(username,email,pass_hash,salt,group_id,status,created_at,last_seen_at,email_verified) VALUES(?,?,?,?,3,'active',?,0,1)`,
				name, str(rec, "email"), "", "", num(rec, "regdate"))
			if err != nil {
				return err
			}
			if id, err := r.LastInsertId(); err == nil {
				c.userByName[name] = id
				c.userByID[id] = true
			}
			res.Users++
			return nil
		case "forum":
			name := strings.TrimSpace(str(rec, "name"))
			if name == "" {
				return fmt.Errorf("empty forum")
			}
			slug := render.Slugify(name)
			if slug == "" {
				slug = "f" + str(rec, "id")
			}
			if _, ok := c.catBySlug[catKey("forum", slug)]; ok {
				return nil
			}
			// 源站的 parentid 是源库 fid，直接搬过来会指到目标库的另一个分类上
			// （实测「内核与驱动」的父被指成它自己）。导出侧改传父版块名，这里按名找 id。
			var parentID int64
			if pn := strings.TrimSpace(str(rec, "parent_name")); pn != "" && pn != name {
				parentID = c.catByName[catKey("forum", pn)]
				if parentID == 0 {
					fmt.Fprintf(os.Stderr, "版块 %q 的父级 %q 还没导入，先挂到顶级\n", name, pn)
				}
			}
			r, err := tx.Exec(`INSERT INTO categories(type,parent_id,name,slug,description,sort_no) VALUES('forum',?,?,?,?,?)`,
				parentID, name, slug, str(rec, "description"), num(rec, "displayorder"))
			if err != nil {
				return err
			}
			if id, err := r.LastInsertId(); err == nil {
				c.catBySlug[catKey("forum", slug)] = id
				c.catByName[catKey("forum", name)] = id
				c.catByID[id] = true
				if _, ok := c.catFirst["forum"]; !ok {
					c.catFirst["forum"] = id
				}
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
			catID := c.catBySlug[catKey("blog", catSlug)]
			if catID == 0 {
				r, err := tx.Exec(`INSERT INTO categories(type,name,slug,description,sort_no,is_system) VALUES('blog',?,?,'',99,1)`, name, catSlug)
				if err != nil {
					return err
				}
				res.Categories++
				if catID, err = r.LastInsertId(); err != nil {
					return err
				}
				c.catBySlug[catKey("blog", catSlug)] = catID
				c.catByName[catKey("blog", name)] = catID
				c.catByID[catID] = true
				if _, ok := c.catFirst["blog"]; !ok {
					c.catFirst["blog"] = catID
				}
			}
			// 分类根要真挂到文章上；此前这里传 0，category_id 悬空，门户文章全归不到「旧站编辑稿」
			return insertContent(tx, c, "blog", str(rec, "title"), str(rec, "body"), authorID(c, str(rec, "author")), catID, num(rec, "dateline"), render.Slugify(str(rec, "title")), srcTag(kind, rec), res)
		case "topic":
			body := str(rec, "firstpost_body")
			author := authorID(c, str(rec, "author"))
			catID := c.catByName[catKey("forum", str(rec, "forum"))]
			return insertContent(tx, c, "forum", str(rec, "title"), body, author, catID, num(rec, "dateline"), "", srcTag(kind, rec), res)
		case "reply":
			// 先按源站 tid 找主题（content.source = discuz:<tid>），找不到再退回标题匹配。
			// 标题只是兜底，遇到两版块同名主题就靠不住。
			var cid int64
			if tid := num(rec, "topic_id"); tid > 0 {
				cid = c.topicByID[tid]
				if cid == 0 {
					cid = c.contentBySrc[fmt.Sprintf("%s:%d", kind, tid)]
				}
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
			author, err := userFor(tx, c, authorID(c, str(rec, "author")))
			if err != nil {
				return err
			}
			ts := num(rec, "dateline")
			if ts == 0 {
				ts = time.Now().Unix()
			}
			// 幂等键是源站 pid；没有 id 的旧 JSONL 才退回（主题 + 作者 + 时间）
			src := srcTag(kind, rec)
			if src != "" {
				if c.replyBySrc[src] {
					return nil
				}
			} else {
				var dup int
				if err := tx.QueryRow(`SELECT count(*) FROM reply WHERE content_id=? AND author_id=? AND created_at=?`, cid, author, ts).Scan(&dup); err != nil {
					return err
				}
				if dup > 0 {
					return nil
				}
			}
			// 楼层号取内存里的最大值 +1，别每条都 MAX() 一次全表
			pos := c.replyMaxPos[cid] + 1
			body := str(rec, "body")
			if _, err := tx.Exec(`INSERT INTO reply(content_id,position,is_first,body,body_html,author_id,invisible,created_at,source) VALUES(?,?,0,?,?,?,0,?,?)`,
				cid, pos, body, render.ToHTML(body, "bbcode", "forum"), author, ts, src); err != nil {
				return err
			}
			c.replyMaxPos[cid] = pos
			if src != "" {
				c.replyBySrc[src] = true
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
			catID := c.catFirst["wiki"]
			return insertContent(tx, c, "wiki", title, str(rec, "text"), 1, catID, num(rec, "timestamp"), render.Slugify(title), srcTag(kind, rec), res)
		case "revision":
			var cid int64
			tx.QueryRow(`SELECT id FROM content WHERE type='wiki' AND slug=? LIMIT 1`, render.Slugify(str(rec, "title"))).Scan(&cid)
			if cid == 0 {
				return fmt.Errorf("revision without page")
			}
			// 用源站 rev_id 做幂等键，重复导入不会把同一版历史追加两遍
			mark := "导入 #" + str(rec, "id")
			rsrc := srcTag(kind, rec)
			if rsrc != "" {
				if c.revBySrc[rsrc] {
					return nil
				}
			} else {
				var dup int
				if err := tx.QueryRow(`SELECT count(*) FROM revision WHERE content_id=? AND comment=?`, cid, mark).Scan(&dup); err != nil {
					return err
				}
				if dup > 0 {
					return nil
				}
			}
			editor, err := userFor(tx, c, 1)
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
				c.revBySrc[rsrc] = true
				res.Revisions++
			}
			return err
		}
	}
	return fmt.Errorf("unknown kind %q", rk)
}

func insertContent(tx *sql.Tx, c *cache, typ, title, body string, author, cat, ts int64, slug, source string, res *Result) error {
	if strings.TrimSpace(title) == "" {
		return fmt.Errorf("empty title")
	}
	var err error
	if cat, err = categoryFor(tx, c, typ, cat); err != nil {
		return err
	}
	// content.author_id 有外键指到 users；源库作者名对不上时不能就这么插，否则整条被拒
	if author, err = userFor(tx, c, author); err != nil {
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
	if source != "" {
		if _, ok := c.contentBySrc[source]; ok {
			return nil
		}
	} else {
		var dup int
		if err := tx.QueryRow(`SELECT count(*) FROM content WHERE type=? AND title=? AND slug=?`, typ, title, slug).Scan(&dup); err != nil {
			return err
		}
		if dup > 0 {
			return nil
		}
	}
	r, err := tx.Exec(`INSERT INTO content(type,slug,title,body,body_html,format,author_id,category_id,status,created_at,updated_at,last_reply_at,source)
		VALUES(?,?,?,?,?,?,?,?,'published',?,?,?,?)`,
		typ, slug, title, body, render.ToHTML(body, format, typ), format, author, cat, ts, ts, ts, source)
	if err != nil {
		return err
	}
	if id, err := r.LastInsertId(); err == nil {
		if source != "" {
			c.contentBySrc[source] = id
		}
		if typ == "forum" && source != "" {
			if i := strings.LastIndexByte(source, ':'); i >= 0 {
				if n, err := strconv.ParseInt(source[i+1:], 10, 64); err == nil {
					c.topicByID[n] = id
				}
			}
		}
	}
	res.Contents++
	return nil
}

func authorID(c *cache, name string) int64 {
	if name == "" {
		return 1
	}
	return c.userByName[name]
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
func categoryFor(tx *sql.Tx, c *cache, typ string, cat int64) (int64, error) {
	if cat > 0 && c.catByID[cat] {
		return cat, nil
	}
	if id, ok := c.catFirst[typ]; ok && id > 0 {
		return id, nil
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
	id, err := r.LastInsertId()
	if err != nil {
		return 0, err
	}
	c.catFirst[typ] = id
	c.catByID[id] = true
	c.catByName[catKey(typ, name)] = id
	c.catBySlug[catKey(typ, "old-"+typ)] = id
	return id, nil
}

// userFor 保证作者外键有效。名字对不上时落到一个 imported 占位账号，
// 而不是硬塞 id=1——新库上 id=1 往往还不存在，那样 content.author_id 会被外键拒掉。
func userFor(tx *sql.Tx, c *cache, author int64) (int64, error) {
	if author > 0 && c.userByID[author] {
		return author, nil
	}
	const placeholder = "imported"
	if id, ok := c.userByName[placeholder]; ok {
		return id, nil
	}
	hash, salt := auth.HashPassword(randPw())
	r, err := tx.Exec(`INSERT INTO users(username,email,pass_hash,salt,group_id,status,created_at,last_seen_at)
		VALUES(?,?,?,?,3,'active',?,0)`, placeholder, "", hash, salt, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	id, err := r.LastInsertId()
	if err != nil {
		return 0, err
	}
	c.userByName[placeholder] = id
	c.userByID[id] = true
	return id, nil
}
