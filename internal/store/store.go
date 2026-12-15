package store

import (
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"lr-bbs/internal/model"
	"lr-bbs/internal/render"
)

//go:embed all:migrations
var migrationsFS embed.FS

type Store struct {
	DB *sql.DB
}

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // 单写者：整个进程一条连接，避免 SQLITE_BUSY 抖动
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	if err := db.Ping(); err != nil {
		return nil, err
	}
	return &Store{DB: db}, nil
}

// Close 先把 WAL 合并回主库再关连接。
// 不 checkpoint 就退出的话，磁盘上会留一个 -wal，下次启动重放虽然也能恢复，
// 但停服务那一刻的库文件不是"完整的一份"，备份和拷贝容易踩坑。
func (s *Store) Close() error {
	_, _ = s.DB.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	return s.DB.Close()
}

func (s *Store) Migrate() (int, error) {
	if _, err := s.DB.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY, applied_at INTEGER NOT NULL)`); err != nil {
		return 0, err
	}
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return 0, err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	applied := 0
	for _, name := range names {
		var exists int
		if err := s.DB.QueryRow(`SELECT count(*) FROM schema_migrations WHERE version=?`, name).Scan(&exists); err != nil {
			return applied, err
		}
		if exists > 0 {
			continue
		}
		body, err := migrationsFS.ReadFile("migrations/" + name)
		if err != nil {
			return applied, err
		}
		if _, err := s.DB.Exec(string(body)); err != nil {
			return applied, fmt.Errorf("%s: %w", name, err)
		}
		if _, err := s.DB.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(?,?)`, name, time.Now().Unix()); err != nil {
			return applied, err
		}
		applied++
	}
	return applied, nil
}

// Seed 只在空库时写入演示内容，保证第一次启动就有东西可看。
func (s *Store) Seed() error {
	var n int
	if err := s.DB.QueryRow(`SELECT count(*) FROM users`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	_ = time.Now()
	cats := []model.Category{
		{Type: "forum", Name: "综合讨论", Slug: "general", Description: "什么都聊", SortNo: 1},
		{Type: "forum", Name: "技术交流", Slug: "tech", Description: "编译、内核、网络", SortNo: 2},
		{Type: "forum", Name: "站务", Slug: "meta", Description: "公告与反馈", SortNo: 3},
		{Type: "blog", Name: "技术随笔", Slug: "notes", Description: "开发记录", SortNo: 1},
		{Type: "blog", Name: "编辑手记", Slug: "editorial", Description: "旧站编辑稿", SortNo: 2, IsSystem: true},
		{Type: "wiki", Name: "文档", Slug: "docs", Description: "项目文档", SortNo: 1},
	}
	for _, c := range cats {
		if _, err := s.DB.Exec(`INSERT INTO categories(type,parent_id,name,slug,description,sort_no,is_system) VALUES(?,?,?,?,?,?,?)`,
			c.Type, c.ParentID, c.Name, c.Slug, c.Description, c.SortNo, boolInt(c.IsSystem)); err != nil {
			return err
		}
	}
	return nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ---- 分类 ----

func (s *Store) Categories(typ string) ([]model.Category, error) {
	q := `SELECT id,type,parent_id,name,slug,description,sort_no,post_count,is_system FROM categories`
	args := []any{}
	if typ != "" {
		q += ` WHERE type=?`
		args = append(args, typ)
	}
	q += ` ORDER BY sort_no,id`
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Category{}
	for rows.Next() {
		var c model.Category
		var sys int
		if err := rows.Scan(&c.ID, &c.Type, &c.ParentID, &c.Name, &c.Slug, &c.Description, &c.SortNo, &c.PostCount, &sys); err != nil {
			return nil, err
		}
		c.IsSystem = sys == 1
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) CategoryBySlug(typ, slug string) (*model.Category, error) {
	var c model.Category
	var sys int
	err := s.DB.QueryRow(`SELECT id,type,parent_id,name,slug,description,sort_no,post_count,is_system FROM categories WHERE type=? AND slug=?`, typ, slug).
		Scan(&c.ID, &c.Type, &c.ParentID, &c.Name, &c.Slug, &c.Description, &c.SortNo, &c.PostCount, &sys)
	if err != nil {
		return nil, err
	}
	c.IsSystem = sys == 1
	return &c, nil
}

// ---- 内容 CRUD ----

const contentColsAuthor = `c.id,c.type,c.parent_id,c.sort_no,c.slug,c.title,c.body,c.body_html,c.format,c.author_id,c.category_id,c.status,c.is_pinned,c.view_count,c.reply_count,c.tags,c.created_at,c.updated_at,c.last_reply_at,u.username`

const contentCols = `id,type,parent_id,sort_no,slug,title,body,body_html,format,author_id,category_id,status,is_pinned,view_count,reply_count,tags,created_at,updated_at,last_reply_at`

func (s *Store) scanContent(sc interface{ Scan(...any) error }) (*model.Content, error) {
	var c model.Content
	var pinned int
	if err := sc.Scan(&c.ID, &c.Type, &c.ParentID, &c.SortNo, &c.Slug, &c.Title, &c.Body, &c.BodyHTML, &c.Format,
		&c.AuthorID, &c.CategoryID, &c.Status, &pinned, &c.ViewCount, &c.ReplyCount, &c.Tags,
		&c.CreatedAt, &c.UpdatedAt, &c.LastReplyAt); err != nil {
		return nil, err
	}
	c.IsPinned = pinned == 1
	return &c, nil
}

func (s *Store) scanContentAuthor(sc interface{ Scan(...any) error }) (*model.Content, error) {
	c, err := s.scanContent(sc)
	if err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) ContentList(typ, cat string, page, size int, includeDrafts bool) ([]model.Content, int64, error) {
	where := ` WHERE 1=1`
	args := []any{}
	if typ != "" {
		where += ` AND c.type=?`
		args = append(args, typ)
	}
	if cat != "" {
		where += ` AND (c.category_id = (SELECT id FROM categories WHERE type=c.type AND slug=? LIMIT 1) OR c.parent_id=(SELECT id FROM categories WHERE type=c.type AND slug=? LIMIT 1))`
		args = append(args, cat, cat)
	}
	if !includeDrafts {
		where += ` AND c.status='published'`
	}
	var total int64
	if err := s.DB.QueryRow(`SELECT count(*) FROM content c`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 100 {
		size = 20
	}
	q := `SELECT ` + contentColsAuthor + ` FROM content c LEFT JOIN users u ON u.id=c.author_id` + where +
		` ORDER BY c.is_pinned DESC, CASE WHEN c.last_reply_at>0 THEN c.last_reply_at ELSE c.created_at END DESC LIMIT ? OFFSET ?`
	args = append(args, size, (page-1)*size)
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []model.Content{}
	for rows.Next() {
		var c model.Content
		var pinned int
		var uname string
		if err := rows.Scan(&c.ID, &c.Type, &c.ParentID, &c.SortNo, &c.Slug, &c.Title, &c.Body, &c.BodyHTML, &c.Format,
			&c.AuthorID, &c.CategoryID, &c.Status, &pinned, &c.ViewCount, &c.ReplyCount, &c.Tags,
			&c.CreatedAt, &c.UpdatedAt, &c.LastReplyAt, &uname); err != nil {
			return nil, 0, err
		}
		c.IsPinned = pinned == 1
		c.AuthorName = uname
		out = append(out, c)
	}
	return out, total, rows.Err()
}

func (s *Store) ContentGet(id int64) (*model.Content, error) {
	c, err := s.scanContent(s.DB.QueryRow(`SELECT `+contentCols+` FROM content WHERE id=?`, id))
	if err != nil {
		return nil, err
	}
	s.DB.QueryRow(`SELECT username FROM users WHERE id=?`, c.AuthorID).Scan(&c.AuthorName)
	return c, nil
}

func (s *Store) ContentBySlug(typ, slug string) (*model.Content, error) {
	c, err := s.scanContent(s.DB.QueryRow(`SELECT `+contentCols+` FROM content WHERE type=? AND slug=? ORDER BY id DESC LIMIT 1`, typ, slug))
	if err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) ContentCreate(c *model.Content) error {
	now := time.Now().Unix()
	c.CreatedAt, c.UpdatedAt = now, now
	if c.LastReplyAt == 0 {
		c.LastReplyAt = now
	}
	if c.Format == "" {
		c.Format = defaultFormat(c.Type)
	}
	if c.Status == "" {
		c.Status = "published"
	}
	if c.Slug == "" && c.Type != "forum" {
		c.Slug = render.Slugify(c.Title)
	}
	c.BodyHTML = render.ToHTML(c.Body, c.Format, c.Type)
	res, err := s.DB.Exec(`INSERT INTO content(type,parent_id,sort_no,slug,title,body,body_html,format,author_id,category_id,status,is_pinned,view_count,reply_count,tags,created_at,updated_at,last_reply_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,0,0,?,?,?,?)`,
		c.Type, c.ParentID, c.SortNo, c.Slug, c.Title, c.Body, c.BodyHTML, c.Format, c.AuthorID, c.CategoryID,
		c.Status, boolInt(c.IsPinned), c.Tags, c.CreatedAt, c.UpdatedAt, c.LastReplyAt)
	if err != nil {
		return err
	}
	c.ID, err = res.LastInsertId()
	if err != nil {
		return err
	}
	s.reindex(c.ID, c.Title, c.Body)
	return nil
}

func (s *Store) ContentUpdate(c *model.Content) error {
	c.Format = defaultFormat(c.Type)
	c.BodyHTML = render.ToHTML(c.Body, c.Format, c.Type)
	_, err := s.DB.Exec(`UPDATE content SET title=?,slug=?,body=?,body_html=?,format=?,category_id=?,status=?,is_pinned=?,tags=?,updated_at=? WHERE id=?`,
		c.Title, c.Slug, c.Body, c.BodyHTML, c.Format, c.CategoryID, c.Status, boolInt(c.IsPinned), c.Tags, time.Now().Unix(), c.ID)
	if err != nil {
		return err
	}
	s.reindex(c.ID, c.Title, c.Body)
	return nil
}

// UpdateBody 只换正文，顺带重算 HTML 与检索索引。
// 附件从 tmp 搬进帖子目录后地址会变，需要用这个把正文改过来。
func (s *Store) UpdateBody(id int64, body string) error {
	var typ, title string
	if err := s.DB.QueryRow(`SELECT type,title FROM content WHERE id=?`, id).Scan(&typ, &title); err != nil {
		return err
	}
	html := render.ToHTML(body, defaultFormat(typ), typ)
	if _, err := s.DB.Exec(`UPDATE content SET body=?, body_html=?, updated_at=? WHERE id=?`, body, html, time.Now().Unix(), id); err != nil {
		return err
	}
	s.reindex(id, title, body)
	return nil
}

func (s *Store) ContentDelete(id int64) error {
	_, err := s.DB.Exec(`UPDATE content SET status='deleted', updated_at=? WHERE id=?`, time.Now().Unix(), id)
	return err
}

func defaultFormat(typ string) string {
	switch typ {
	case "forum":
		return "bbcode"
	case "wiki":
		return "wikitext"
	default:
		return "md"
	}
}

func (s *Store) reindex(id int64, title, body string) {
	s.DB.Exec(`DELETE FROM content_fts WHERE rowid=?`, id)
	s.DB.Exec(`INSERT INTO content_fts(rowid,title,body) VALUES(?,?,?)`, id, title, body)
}

// FastMode 只给批量导入用：关掉每事务的刷盘、放宽 checkpoint 频率、放大页缓存。
// 中途断了最多丢当前那一批，重跑会被 source 去重跳过，所以这个取舍在导入场景是安全的。
func (s *Store) FastMode() {
	for _, q := range []string{
		`PRAGMA synchronous=OFF`,
		`PRAGMA wal_autocheckpoint=20000`,
		`PRAGMA cache_size=-200000`,
		`PRAGMA temp_store=MEMORY`,
	} {
		s.DB.Exec(q)
	}
}

// ReindexAll 重灌检索索引：先清空再一次性灌入。
// 导入时为了速度不逐条写索引（46 万条逐条写会让导入从分钟级变成小时级），
// 导完跑一次这个，比逐条 DELETE+INSERT 快一个数量级。
func (s *Store) ReindexAll() (int64, error) {
	if _, err := s.DB.Exec(`DELETE FROM content_fts`); err != nil {
		return 0, err
	}
	r, err := s.DB.Exec(`INSERT INTO content_fts(rowid,title,body) SELECT id,title,body FROM content`)
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

// RebuildHTML 按当前渲染规则重算所有正文 HTML，改转换器后跑一次即可。
func (s *Store) RebuildHTML() (int, error) {
	rows, err := s.DB.Query(`SELECT id,type,body,format FROM content`)
	if err != nil {
		return 0, err
	}
	var types = map[int64]string{}
	var bodies = map[int64][3]string{}
	n := 0
	for rows.Next() {
		var id int64
		var typ, body, format string
		if err := rows.Scan(&id, &typ, &body, &format); err != nil {
			rows.Close()
			return n, err
		}
		types[id] = typ
		bodies[id] = [3]string{body, format, typ}
	}
	rows.Close()
	for id, v := range bodies {
		html := render.ToHTML(v[0], v[1], v[2])
		if _, err := s.DB.Exec(`UPDATE content SET body_html=? WHERE id=?`, html, id); err != nil {
			return n, err
		}
		s.reindex(id, "", v[0])
		n++
	}
	rrows, err := s.DB.Query(`SELECT r.id,r.body,c.type FROM reply r JOIN content c ON c.id=r.content_id`)
	if err != nil {
		return n, err
	}
	defer rrows.Close()
	type pair struct {
		id        int64
		body, typ string
	}
	var reps []pair
	for rrows.Next() {
		var p pair
		if err := rrows.Scan(&p.id, &p.body, &p.typ); err != nil {
			return n, err
		}
		reps = append(reps, p)
	}
	for _, p := range reps {
		if _, err := s.DB.Exec(`UPDATE reply SET body_html=? WHERE id=?`, render.ToHTML(p.body, defaultFormat(p.typ), p.typ), p.id); err != nil {
			return n, err
		}
		n++
	}
	_ = types
	return n, nil
}

// ---- 回复 ----

func (s *Store) Replies(contentID int64) ([]model.Reply, error) {
	rows, err := s.DB.Query(`SELECT r.id,r.content_id,r.position,r.is_first,r.body,r.body_html,r.author_id,
		COALESCE(u.username,''),COALESCE(u.avatar,''),r.invisible,r.created_at
		FROM reply r LEFT JOIN users u ON u.id=r.author_id WHERE r.content_id=? ORDER BY r.position`, contentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Reply{}
	for rows.Next() {
		var r model.Reply
		var first, inv int
		if err := rows.Scan(&r.ID, &r.ContentID, &r.Position, &first, &r.Body, &r.BodyHTML, &r.AuthorID, &r.Author, &r.Avatar, &inv, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.IsFirst, r.Invisible = first == 1, inv == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) ReplyCreate(r *model.Reply, typ string) error {
	now := time.Now().Unix()
	var pos int64
	if err := s.DB.QueryRow(`SELECT COALESCE(MAX(position),0)+1 FROM reply WHERE content_id=?`, r.ContentID).Scan(&pos); err != nil {
		return err
	}
	r.Position, r.CreatedAt = pos, now
	r.BodyHTML = render.ToHTML(r.Body, defaultFormat(typ), typ)
	_, err := s.DB.Exec(`INSERT INTO reply(content_id,position,is_first,body,body_html,author_id,invisible,created_at) VALUES(?,?,0,?,?,?,?,?)`,
		r.ContentID, r.Position, r.Body, r.BodyHTML, r.AuthorID, boolInt(r.Invisible), r.CreatedAt)
	if err != nil {
		return err
	}
	s.DB.Exec(`UPDATE content SET reply_count=reply_count+1, last_reply_at=? WHERE id=?`, now, r.ContentID)
	return nil
}

// ---- 版本 ----

func (s *Store) Revisions(contentID int64) ([]model.Revision, error) {
	rows, err := s.DB.Query(`SELECT v.id,v.content_id,v.rev_no,v.body,v.format,v.editor_id,COALESCE(u.username,''),v.comment,v.created_at
		FROM revision v LEFT JOIN users u ON u.id=v.editor_id WHERE v.content_id=? ORDER BY v.rev_no DESC`, contentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Revision{}
	for rows.Next() {
		var v model.Revision
		if err := rows.Scan(&v.ID, &v.ContentID, &v.RevNo, &v.Body, &v.Format, &v.EditorID, &v.Editor, &v.Comment, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) RevisionCreate(contentID, editorID int64, body, format, comment string) (int64, error) {
	var no int64
	if err := s.DB.QueryRow(`SELECT COALESCE(MAX(rev_no),0)+1 FROM revision WHERE content_id=?`, contentID).Scan(&no); err != nil {
		return 0, err
	}
	_, err := s.DB.Exec(`INSERT INTO revision(content_id,rev_no,body,format,editor_id,comment,created_at) VALUES(?,?,?,?,?,?,?)`,
		contentID, no, body, format, editorID, comment, time.Now().Unix())
	return no, err
}

// ---- 搜索 ----

func (s *Store) Search(q string, limit int) ([]model.Content, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	rows, err := s.DB.Query(`SELECT `+contentColsAuthor+` FROM content c LEFT JOIN users u ON u.id=c.author_id WHERE c.status='published' AND c.id IN (
		SELECT rowid FROM content_fts WHERE content_fts MATCH ?) ORDER BY c.updated_at DESC LIMIT ?`, ftsQuery(q), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Content{}
	for rows.Next() {
		var c model.Content
		var pinned int
		var uname string
		if err := rows.Scan(&c.ID, &c.Type, &c.ParentID, &c.SortNo, &c.Slug, &c.Title, &c.Body, &c.BodyHTML, &c.Format,
			&c.AuthorID, &c.CategoryID, &c.Status, &pinned, &c.ViewCount, &c.ReplyCount, &c.Tags,
			&c.CreatedAt, &c.UpdatedAt, &c.LastReplyAt, &uname); err != nil {
			return nil, err
		}
		c.IsPinned = pinned == 1
		c.AuthorName = uname
		out = append(out, c)
	}
	return out, rows.Err()
}

// trigram 分词器要求查询串长度 >= 3 个字符，短词退化为 LIKE。
func ftsQuery(q string) string {
	q = strings.ReplaceAll(q, `"`, `""`)
	if len([]rune(q)) < 3 {
		return `"` + q + `"*`
	}
	return `"` + q + `"`
}

func (s *Store) LikeSearch(q string, limit int) ([]model.Content, error) {
	rows, err := s.DB.Query(`SELECT `+contentColsAuthor+` FROM content c LEFT JOIN users u ON u.id=c.author_id WHERE c.status='published' AND (c.title LIKE ? OR c.body LIKE ?) ORDER BY c.updated_at DESC LIMIT ?`,
		"%"+q+"%", "%"+q+"%", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Content{}
	for rows.Next() {
		var c model.Content
		var pinned int
		var uname string
		if err := rows.Scan(&c.ID, &c.Type, &c.ParentID, &c.SortNo, &c.Slug, &c.Title, &c.Body, &c.BodyHTML, &c.Format,
			&c.AuthorID, &c.CategoryID, &c.Status, &pinned, &c.ViewCount, &c.ReplyCount, &c.Tags,
			&c.CreatedAt, &c.UpdatedAt, &c.LastReplyAt, &uname); err != nil {
			return nil, err
		}
		c.IsPinned = pinned == 1
		c.AuthorName = uname
		out = append(out, c)
	}
	return out, rows.Err()
}
