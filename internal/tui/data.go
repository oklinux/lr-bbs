package tui

import (
	"strings"
	"time"
)

// 数据读取集中在这里，六个窗口共用。全都是只读查询，
// 写操作在各窗口的 key() 里，改完立刻重新 load 一遍。

type contentRow struct {
	ID        int64
	Type      string
	Title     string
	Status    string
	Pinned    bool
	Replies   int64
	Views     int64
	Author    string
	Category  string
	CreatedAt int64
	Format    string
	Body      string
}

type userRow struct {
	ID       int64
	Name     string
	Email    string
	GroupID  int64
	Group    string
	Status   string
	Verified bool
	Created  int64
	Posts    int64
}

type catRow struct {
	ID   int64
	Type string
	Name string
	Slug string
	Sort int64
	Used int64
	Kids int64
	Desc string
}

type domainRow struct {
	ID      int64
	Host    string
	Primary bool
	Note    string
	Created int64
}

type mailRow struct {
	ID      int64
	To      string
	Subject string
	Kind    string
	OK      bool
	Err     string
	Created int64
}

func scanContent(a *App, typ, status, kw string, limit int) ([]contentRow, int64, error) {
	where := []string{"1=1"}
	args := []any{}
	if typ != "" {
		where = append(where, "c.type=?")
		args = append(args, typ)
	}
	if status != "" {
		where = append(where, "c.status=?")
		args = append(args, status)
	} else {
		where = append(where, "c.status<>'deleted'")
	}
	if kw != "" {
		where = append(where, "c.title LIKE ?")
		args = append(args, "%"+kw+"%")
	}
	cond := strings.Join(where, " AND ")
	var total int64
	if err := a.Store.DB.QueryRow(`SELECT count(*) FROM content c WHERE `+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := a.Store.DB.Query(`SELECT c.id,c.type,c.title,c.status,c.is_pinned,c.reply_count,c.view_count,
		c.created_at,COALESCE(u.username,''),COALESCE(cat.name,''),c.format
		FROM content c LEFT JOIN users u ON u.id=c.author_id LEFT JOIN categories cat ON cat.id=c.category_id
		WHERE `+cond+` ORDER BY c.created_at DESC, c.id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []contentRow
	for rows.Next() {
		var x contentRow
		var pinned int64
		if rows.Scan(&x.ID, &x.Type, &x.Title, &x.Status, &pinned, &x.Replies, &x.Views,
			&x.CreatedAt, &x.Author, &x.Category, &x.Format) == nil {
			x.Pinned = pinned == 1
			out = append(out, x)
		}
	}
	return out, total, rows.Err()
}

func contentBody(a *App, id int64) (string, int64) {
	var body string
	var n int64
	a.Store.DB.QueryRow(`SELECT body FROM content WHERE id=?`, id).Scan(&body)
	a.Store.DB.QueryRow(`SELECT count(*) FROM reply WHERE content_id=?`, id).Scan(&n)
	return body, n
}

func scanUsers(a *App, kw string) ([]userRow, error) {
	where, args := "1=1", []any{}
	if kw != "" {
		where = "(u.username LIKE ? OR u.email LIKE ?)"
		args = append(args, "%"+kw+"%", "%"+kw+"%")
	}
	rows, err := a.Store.DB.Query(`SELECT u.id,u.username,u.email,u.group_id,COALESCE(g.title,''),
		u.status,u.created_at,u.email_verified,
		(SELECT count(*) FROM content c WHERE c.author_id=u.id)
		FROM users u LEFT JOIN groups g ON g.id=u.group_id WHERE `+where+` ORDER BY u.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []userRow
	for rows.Next() {
		var u userRow
		var v int64
		if rows.Scan(&u.ID, &u.Name, &u.Email, &u.GroupID, &u.Group, &u.Status, &u.Created, &v, &u.Posts) == nil {
			u.Verified = v == 1
			out = append(out, u)
		}
	}
	return out, rows.Err()
}

func scanCats(a *App) ([]catRow, error) {
	rows, err := a.Store.DB.Query(`SELECT c.id,c.type,c.name,c.slug,c.sort_no,COALESCE(c.description,''),
		(SELECT count(*) FROM content x WHERE x.category_id=c.id AND x.status<>'deleted'),
		(SELECT count(*) FROM categories y WHERE y.parent_id=c.id)
		FROM categories c ORDER BY c.type, c.sort_no, c.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []catRow
	for rows.Next() {
		var c catRow
		if rows.Scan(&c.ID, &c.Type, &c.Name, &c.Slug, &c.Sort, &c.Desc, &c.Used, &c.Kids) == nil {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

func scanDomains(a *App) ([]domainRow, error) {
	rows, err := a.Store.DB.Query(`SELECT id,host,is_primary,COALESCE(note,''),created_at FROM domains ORDER BY is_primary DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domainRow
	for rows.Next() {
		var d domainRow
		var p int64
		if rows.Scan(&d.ID, &d.Host, &p, &d.Note, &d.Created) == nil {
			d.Primary = p == 1
			out = append(out, d)
		}
	}
	return out, rows.Err()
}

func scanMailLog(a *App, limit int) ([]mailRow, error) {
	rows, err := a.Store.DB.Query(`SELECT id,to_addr,subject,kind,ok,COALESCE(err,''),created_at
		FROM mail_log ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []mailRow
	for rows.Next() {
		var m mailRow
		var ok int64
		if rows.Scan(&m.ID, &m.To, &m.Subject, &m.Kind, &ok, &m.Err, &m.Created) == nil {
			m.OK = ok == 1
			out = append(out, m)
		}
	}
	return out, rows.Err()
}

type counts struct {
	Total, Pending, Deleted, Draft, Replies, Users, Unverified int64
	ByType                                                     map[string]map[string]int64
}

func scanCounts(a *App) (counts, error) {
	c := counts{ByType: map[string]map[string]int64{}}
	rows, err := a.Store.DB.Query(`SELECT type,status,count(*) FROM content GROUP BY type,status`)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	for rows.Next() {
		var typ, st string
		var n int64
		if rows.Scan(&typ, &st, &n) != nil {
			continue
		}
		if c.ByType[typ] == nil {
			c.ByType[typ] = map[string]int64{}
		}
		c.ByType[typ][st] = n
		if st != "deleted" {
			c.Total += n
		}
		switch st {
		case "pending":
			c.Pending += n
		case "deleted":
			c.Deleted += n
		case "draft":
			c.Draft += n
		}
	}
	a.Store.DB.QueryRow(`SELECT count(*) FROM reply`).Scan(&c.Replies)
	a.Store.DB.QueryRow(`SELECT count(*) FROM users`).Scan(&c.Users)
	a.Store.DB.QueryRow(`SELECT count(*) FROM users WHERE email_verified=0 AND email<>''`).Scan(&c.Unverified)
	return c, nil
}

func ts(unix int64) string {
	if unix <= 0 {
		return "-"
	}
	return time.Unix(unix, 0).Format("01-02 15:04")
}

func tsFull(unix int64) string {
	if unix <= 0 {
		return "-"
	}
	return time.Unix(unix, 0).Format("2006-01-02 15:04:05")
}
