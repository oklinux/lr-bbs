package httpapi

import (
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"lr-bbs/internal/attach"
	"lr-bbs/internal/model"
	"lr-bbs/internal/render"
)

// 后台接口统一要求 staff 组。判定走 groups.is_staff，不写死 uid。
func (s *Server) requireStaff(w http.ResponseWriter, r *http.Request) *model.User {
	u := s.requireLogin(w, r)
	if u == nil {
		return nil
	}
	g, err := s.Auth.Group(u.GroupID)
	if err != nil || !g.IsStaff {
		s.fail(w, http.StatusForbidden, "需要管理员权限")
		return nil
	}
	return u
}

func pageArgs(r *http.Request) (page, size int) {
	page, _ = strconv.Atoi(r.URL.Query().Get("page"))
	size, _ = strconv.Atoi(r.URL.Query().Get("size"))
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 200 {
		size = 30
	}
	return
}

func (s *Server) handleAdminOverview(w http.ResponseWriter, r *http.Request) {
	if s.requireStaff(w, r) == nil {
		return
	}
	byType := map[string]map[string]int64{}
	rows, err := s.Store.DB.Query(`SELECT type, status, count(*) FROM content GROUP BY type, status`)
	if err != nil {
		s.fail(w, 500, err.Error())
		return
	}
	defer rows.Close()
	var total, pending int64
	for rows.Next() {
		var typ, status string
		var n int64
		if rows.Scan(&typ, &status, &n) != nil {
			continue
		}
		if byType[typ] == nil {
			byType[typ] = map[string]int64{}
		}
		byType[typ][status] = n
		if status != "deleted" {
			total += n
		}
		if status == "pending" {
			pending += n
		}
	}
	var users, replies, deleted int64
	s.Store.DB.QueryRow(`SELECT count(*) FROM users`).Scan(&users)
	s.Store.DB.QueryRow(`SELECT count(*) FROM reply`).Scan(&replies)
	s.Store.DB.QueryRow(`SELECT count(*) FROM content WHERE status='deleted'`).Scan(&deleted)
	s.ok(w, map[string]any{
		"total": total, "pending": pending, "users": users,
		"replies": replies, "deleted": deleted, "by_type": byType,
	})
}

type adminContentRow struct {
	ID          int64  `json:"id"`
	Type        string `json:"type"`
	Title       string `json:"title"`
	Slug        string `json:"slug"`
	Status      string `json:"status"`
	IsPinned    bool   `json:"is_pinned"`
	ReplyCount  int64  `json:"reply_count"`
	ViewCount   int64  `json:"view_count"`
	CreatedAt   int64  `json:"created_at"`
	Author      string `json:"author"`
	AuthorID    int64  `json:"author_id"`
	Category    string `json:"category"`
	CategoryID  int64  `json:"category_id"`
}

func (s *Server) handleAdminContentList(w http.ResponseWriter, r *http.Request) {
	if s.requireStaff(w, r) == nil {
		return
	}
	q := r.URL.Query()
	typ, status := q.Get("type"), q.Get("status")
	kw := strings.TrimSpace(q.Get("q"))
	page, size := pageArgs(r)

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
	s.Store.DB.QueryRow(`SELECT count(*) FROM content c WHERE `+cond, args...).Scan(&total)

	rows, err := s.Store.DB.Query(`SELECT c.id,c.type,c.title,c.slug,c.status,c.is_pinned,c.reply_count,c.view_count,
		c.created_at,COALESCE(u.username,''),c.author_id,COALESCE(cat.name,''),c.category_id
		FROM content c
		LEFT JOIN users u ON u.id=c.author_id
		LEFT JOIN categories cat ON cat.id=c.category_id
		WHERE `+cond+` ORDER BY c.created_at DESC LIMIT ? OFFSET ?`, append(args, size, (page-1)*size)...)
	if err != nil {
		s.fail(w, 500, err.Error())
		return
	}
	defer rows.Close()
	out := []adminContentRow{}
	for rows.Next() {
		var x adminContentRow
		var pinned int64
		if rows.Scan(&x.ID, &x.Type, &x.Title, &x.Slug, &x.Status, &pinned, &x.ReplyCount,
			&x.ViewCount, &x.CreatedAt, &x.Author, &x.AuthorID, &x.Category, &x.CategoryID) == nil {
			x.IsPinned = pinned == 1
			out = append(out, x)
		}
	}
	s.ok(w, map[string]any{"items": out, "total": total, "page": page, "size": size})
}

// 审核、下架、恢复都走这一个口，只允许四个合法值。
func (s *Server) handleAdminContentStatus(w http.ResponseWriter, r *http.Request) {
	if s.requireStaff(w, r) == nil {
		return
	}
	if !s.checkCSRF(w, r) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var req struct {
		Status string `json:"status"`
	}
	if decode(r, &req) != nil {
		s.fail(w, 400, "参数错误")
		return
	}
	switch req.Status {
	case "published", "pending", "draft", "deleted":
	default:
		s.fail(w, 400, "状态只能是 published / pending / draft / deleted")
		return
	}
	if _, err := s.Store.DB.Exec(`UPDATE content SET status=?, updated_at=? WHERE id=?`,
		req.Status, time.Now().Unix(), id); err != nil {
		s.fail(w, 500, err.Error())
		return
	}
	s.Store.DB.Exec(`UPDATE reply SET invisible=1 WHERE content_id=? AND ?='deleted'`, id, req.Status)
	s.ok(w, map[string]any{"ok": true, "id": id, "status": req.Status})
}

func (s *Server) handleAdminContentPin(w http.ResponseWriter, r *http.Request) {
	if s.requireStaff(w, r) == nil {
		return
	}
	if !s.checkCSRF(w, r) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var req struct {
		Pinned bool `json:"is_pinned"`
	}
	if decode(r, &req) != nil {
		s.fail(w, 400, "参数错误")
		return
	}
	if _, err := s.Store.DB.Exec(`UPDATE content SET is_pinned=?, updated_at=? WHERE id=?`,
		req.Pinned, time.Now().Unix(), id); err != nil {
		s.fail(w, 500, err.Error())
		return
	}
	s.ok(w, map[string]any{"ok": true, "id": id, "is_pinned": req.Pinned})
}

// 硬删只给后台用。先前台一律软删（status='deleted'），要彻底清走再按一次。
func (s *Server) handleAdminContentPurge(w http.ResponseWriter, r *http.Request) {
	if s.requireStaff(w, r) == nil {
		return
	}
	if !s.checkCSRF(w, r) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if id == 0 {
		s.fail(w, 400, "缺少 id")
		return
	}
	tx, err := s.Store.DB.Begin()
	if err != nil {
		s.fail(w, 500, err.Error())
		return
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM reply WHERE content_id=?`,
		`DELETE FROM revision WHERE content_id=?`,
		`DELETE FROM content_fts WHERE rowid=?`,
		`DELETE FROM content WHERE id=?`,
	} {
		if _, err := tx.Exec(q, id); err != nil {
			s.fail(w, 500, err.Error())
			return
		}
	}
	// 这个帖子的附件记录一并清掉，提交后再把 data/<id>/ 整目录删掉
	if _, err := tx.Exec(`DELETE FROM attachments WHERE path LIKE ?`, fmt.Sprintf("%d/%%", id)); err != nil {
		s.fail(w, 500, err.Error())
		return
	}
	if err := tx.Commit(); err != nil {
		s.fail(w, 500, err.Error())
		return
	}
	if err := os.RemoveAll(attach.Dir(s.Cfg.Upload, id)); err != nil {
		log.Printf("清附件目录失败 id=%d: %v", id, err)
	}
	s.ok(w, map[string]any{"ok": true, "purged": id})
}

func (s *Server) handleAdminUsers(w http.ResponseWriter, r *http.Request) {
	if s.requireStaff(w, r) == nil {
		return
	}
	kw := strings.TrimSpace(r.URL.Query().Get("q"))
	page, size := pageArgs(r)
	where, args := "1=1", []any{}
	if kw != "" {
		where = "(u.username LIKE ? OR u.email LIKE ?)"
		args = append(args, "%"+kw+"%", "%"+kw+"%")
	}
	var total int64
	s.Store.DB.QueryRow(`SELECT count(*) FROM users u WHERE `+where, args...).Scan(&total)
	rows, err := s.Store.DB.Query(`SELECT u.id,u.username,u.email,u.group_id,COALESCE(g.title,''),u.status,u.created_at,COALESCE(u.avatar,''),u.email_verified
		FROM users u LEFT JOIN groups g ON g.id=u.group_id WHERE `+where+`
		ORDER BY u.id LIMIT ? OFFSET ?`, append(args, size, (page-1)*size)...)
	if err != nil {
		s.fail(w, 500, err.Error())
		return
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var id, gid, created, verified int64
		var name, email, gtitle, status, avatar string
		if rows.Scan(&id, &name, &email, &gid, &gtitle, &status, &created, &avatar, &verified) == nil {
			items = append(items, map[string]any{"id": id, "username": name, "email": email,
				"group_id": gid, "group_title": gtitle, "status": status, "created_at": created,
				"avatar": avatar, "email_verified": verified == 1})
		}
	}
	s.ok(w, map[string]any{"items": items, "total": total, "page": page, "size": size})
}

// 改组与封停。不许把自己踢出 staff，免得后台变成没人能进的状态。
func (s *Server) handleAdminUserUpdate(w http.ResponseWriter, r *http.Request) {
	me := s.requireStaff(w, r)
	if me == nil {
		return
	}
	if !s.checkCSRF(w, r) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var req struct {
		GroupID int64  `json:"group_id"`
		Status  string `json:"status"`
	}
	if decode(r, &req) != nil {
		s.fail(w, 400, "参数错误")
		return
	}
	// 两条都要挡：封停自己会立刻把当前会话删掉，降出 staff 会没人能进后台
	if id == me.ID && req.Status == "banned" {
		s.fail(w, 400, "不能封停自己")
		return
	}
	sets, args := []string{}, []any{}
	if req.GroupID > 0 {
		var n int
		s.Store.DB.QueryRow(`SELECT count(*) FROM groups WHERE id=?`, req.GroupID).Scan(&n)
		if n == 0 {
			s.fail(w, 400, "组不存在")
			return
		}
		if id == me.ID {
			g, _ := s.Auth.Group(req.GroupID)
			if g == nil || !g.IsStaff {
				s.fail(w, 400, "不能把自己降出管理员组")
				return
			}
		}
		sets = append(sets, "group_id=?")
		args = append(args, req.GroupID)
	}
	if req.Status != "" {
		if req.Status != "active" && req.Status != "banned" {
			s.fail(w, 400, "状态只能是 active / banned")
			return
		}
		sets = append(sets, "status=?")
		args = append(args, req.Status)
	}
	if len(sets) == 0 {
		s.fail(w, 400, "没有要改的字段")
		return
	}
	args = append(args, id)
	if _, err := s.Store.DB.Exec(`UPDATE users SET `+strings.Join(sets, ",")+` WHERE id=?`, args...); err != nil {
		s.fail(w, 500, err.Error())
		return
	}
	if req.Status == "banned" {
		s.Store.DB.Exec(`DELETE FROM sessions WHERE user_id=?`, id)
	}
	s.ok(w, map[string]any{"ok": true, "id": id})
}

func (s *Server) handleAdminCategories(w http.ResponseWriter, r *http.Request) {
	if s.requireStaff(w, r) == nil {
		return
	}
	rows, err := s.Store.DB.Query(`SELECT c.id,c.type,c.parent_id,c.name,c.slug,c.description,c.sort_no,
		(SELECT count(*) FROM content x WHERE x.category_id=c.id AND x.status<>'deleted')
		FROM categories c ORDER BY c.type, c.sort_no, c.id`)
	if err != nil {
		s.fail(w, 500, err.Error())
		return
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var id, pid, sort, used int64
		var typ, name, slug, desc string
		if rows.Scan(&id, &typ, &pid, &name, &slug, &desc, &sort, &used) == nil {
			items = append(items, map[string]any{"id": id, "type": typ, "parent_id": pid, "name": name,
				"slug": slug, "description": desc, "sort_no": sort, "used": used})
		}
	}
	s.ok(w, map[string]any{"items": items})
}

func (s *Server) handleAdminCategoryCreate(w http.ResponseWriter, r *http.Request) {
	if s.requireStaff(w, r) == nil {
		return
	}
	if !s.checkCSRF(w, r) {
		return
	}
	var req struct {
		Type        string `json:"type"`
		Name        string `json:"name"`
		ParentID    int64  `json:"parent_id"`
		SortNo      int64  `json:"sort_no"`
		Description string `json:"description"`
	}
	if decode(r, &req) != nil {
		s.fail(w, 400, "参数错误")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		s.fail(w, 400, "名称不能为空")
		return
	}
	switch req.Type {
	case "forum", "blog", "wiki", "novel":
	default:
		s.fail(w, 400, "类型只能是 forum / blog / wiki / novel")
		return
	}
	slug := render.Slugify(req.Name)
	if slug == "" {
		slug = req.Type + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	base := slug
	for i := 2; ; i++ {
		var dup int
		s.Store.DB.QueryRow(`SELECT count(*) FROM categories WHERE type=? AND slug=?`, req.Type, slug).Scan(&dup)
		if dup == 0 {
			break
		}
		slug = base + "-" + strconv.Itoa(i)
	}
	res, err := s.Store.DB.Exec(`INSERT INTO categories(type,parent_id,name,slug,description,sort_no) VALUES(?,?,?,?,?,?)`,
		req.Type, req.ParentID, req.Name, slug, req.Description, req.SortNo)
	if err != nil {
		s.fail(w, 500, err.Error())
		return
	}
	id, _ := res.LastInsertId()
	s.ok(w, map[string]any{"ok": true, "id": id, "slug": slug})
}

func (s *Server) handleAdminCategoryUpdate(w http.ResponseWriter, r *http.Request) {
	if s.requireStaff(w, r) == nil {
		return
	}
	if !s.checkCSRF(w, r) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var req struct {
		Name        string `json:"name"`
		ParentID    int64  `json:"parent_id"`
		SortNo      int64  `json:"sort_no"`
		Description string `json:"description"`
	}
	if decode(r, &req) != nil {
		s.fail(w, 400, "参数错误")
		return
	}
	if id == req.ParentID {
		s.fail(w, 400, "父级不能是自己")
		return
	}
	if _, err := s.Store.DB.Exec(`UPDATE categories SET name=?, parent_id=?, sort_no=?, description=? WHERE id=?`,
		strings.TrimSpace(req.Name), req.ParentID, req.SortNo, req.Description, id); err != nil {
		s.fail(w, 500, err.Error())
		return
	}
	s.ok(w, map[string]any{"ok": true, "id": id})
}

// 版块下还有内容就拒绝删除，避免把帖子变成孤儿（category_id 指空）。
func (s *Server) handleAdminCategoryDelete(w http.ResponseWriter, r *http.Request) {
	if s.requireStaff(w, r) == nil {
		return
	}
	if !s.checkCSRF(w, r) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var used, kids int64
	s.Store.DB.QueryRow(`SELECT count(*) FROM content WHERE category_id=? AND status<>'deleted'`, id).Scan(&used)
	s.Store.DB.QueryRow(`SELECT count(*) FROM categories WHERE parent_id=?`, id).Scan(&kids)
	if used > 0 {
		s.fail(w, 400, "这个分类下还有 "+strconv.FormatInt(used, 10)+" 篇内容，先移走再删")
		return
	}
	if kids > 0 {
		s.fail(w, 400, "下面还有子分类，先删子分类")
		return
	}
	if _, err := s.Store.DB.Exec(`DELETE FROM categories WHERE id=?`, id); err != nil {
		s.fail(w, 500, err.Error())
		return
	}
	s.ok(w, map[string]any{"ok": true, "deleted": id})
}

func (s *Server) handleAdminGroups(w http.ResponseWriter, r *http.Request) {
	if s.requireStaff(w, r) == nil {
		return
	}
	rows, err := s.Store.DB.Query(`SELECT id,name,title,wiki_writable,blog_writable,is_staff FROM groups ORDER BY id`)
	if err != nil {
		s.fail(w, 500, err.Error())
		return
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var id, wiki, blog, staff int64
		var name, title string
		if rows.Scan(&id, &name, &title, &wiki, &blog, &staff) == nil {
			items = append(items, map[string]any{"id": id, "name": name, "title": title,
				"wiki_writable": wiki == 1, "blog_writable": blog == 1, "is_staff": staff == 1})
		}
	}
	s.ok(w, map[string]any{"items": items})
}

var _ = sql.ErrNoRows
// ---- 域名 ----

// cleanHost 收一下用户手输的域名：可能贴了 https://、带了路径或端口。
func cleanHost(v string) string {
	v = strings.TrimSpace(strings.ToLower(v))
	for _, p := range []string{"https://", "http://"} {
		v = strings.TrimPrefix(v, p)
	}
	if i := strings.IndexAny(v, "/?#"); i >= 0 {
		v = v[:i]
	}
	return normHost(v)
}

func validHost(h string) bool {
	if len(h) < 3 || len(h) > 253 || !strings.Contains(h, ".") {
		return false
	}
	for _, r := range h {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '-' {
			continue
		}
		return false
	}
	return !strings.HasPrefix(h, ".") && !strings.HasSuffix(h, ".") && !strings.Contains(h, "..")
}

func (s *Server) handleAdminDomains(w http.ResponseWriter, r *http.Request) {
	if s.requireStaff(w, r) == nil {
		return
	}
	rows, err := s.Store.DB.Query(`SELECT id,host,is_primary,note,created_at FROM domains ORDER BY is_primary DESC, id`)
	if err != nil {
		s.fail(w, 500, err.Error())
		return
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var id, prim, created int64
		var host, note string
		if rows.Scan(&id, &host, &prim, &note, &created) == nil {
			items = append(items, map[string]any{"id": id, "host": host, "is_primary": prim == 1,
				"note": note, "created_at": created})
		}
	}
	_, primary := s.hosts.get()
	s.ok(w, map[string]any{"items": items, "primary": primary, "tls": s.Cfg.TLSMode})
}

func (s *Server) handleAdminDomainCreate(w http.ResponseWriter, r *http.Request) {
	if s.requireStaff(w, r) == nil {
		return
	}
	if !s.checkCSRF(w, r) {
		return
	}
	var req struct {
		Host      string `json:"host"`
		Note      string `json:"note"`
		IsPrimary bool   `json:"is_primary"`
	}
	if decode(r, &req) != nil {
		s.fail(w, 400, "参数错误")
		return
	}
	host := cleanHost(req.Host)
	if !validHost(host) {
		s.fail(w, 400, "域名格式不对，只填主机名，例如 bbs.example.com")
		return
	}
	var dup int
	s.Store.DB.QueryRow(`SELECT count(*) FROM domains WHERE host=?`, host).Scan(&dup)
	if dup > 0 {
		s.fail(w, 400, "这个域名已经登记过了")
		return
	}
	// 第一条自动成为主域名，省得加完还得再点一下
	var total int
	s.Store.DB.QueryRow(`SELECT count(*) FROM domains`).Scan(&total)
	prim := 0
	if req.IsPrimary || total == 0 {
		s.Store.DB.Exec(`UPDATE domains SET is_primary=0`)
		prim = 1
	}
	res, err := s.Store.DB.Exec(`INSERT INTO domains(host,is_primary,note,created_at) VALUES(?,?,?,?)`,
		host, prim, strings.TrimSpace(req.Note), time.Now().Unix())
	if err != nil {
		s.fail(w, 500, err.Error())
		return
	}
	id, _ := res.LastInsertId()
	s.loadHosts()
	s.ok(w, map[string]any{"ok": true, "id": id, "host": host, "is_primary": prim == 1})
}

func (s *Server) handleAdminDomainPrimary(w http.ResponseWriter, r *http.Request) {
	if s.requireStaff(w, r) == nil {
		return
	}
	if !s.checkCSRF(w, r) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var host string
	if err := s.Store.DB.QueryRow(`SELECT host FROM domains WHERE id=?`, id).Scan(&host); err != nil {
		s.fail(w, 404, "没有这个域名")
		return
	}
	tx, err := s.Store.DB.Begin()
	if err != nil {
		s.fail(w, 500, err.Error())
		return
	}
	defer tx.Rollback()
	// 部分唯一索引只允许一条主域名，必须先清再设，否则第二条会撞索引
	if _, err := tx.Exec(`UPDATE domains SET is_primary=0`); err != nil {
		s.fail(w, 500, err.Error())
		return
	}
	if _, err := tx.Exec(`UPDATE domains SET is_primary=1 WHERE id=?`, id); err != nil {
		s.fail(w, 500, err.Error())
		return
	}
	if err := tx.Commit(); err != nil {
		s.fail(w, 500, err.Error())
		return
	}
	s.loadHosts()
	s.ok(w, map[string]any{"ok": true, "primary": host})
}

// 删主域名时把第二条顶上来，否则跳转没目标、auto 模式签证书也没对象。
func (s *Server) handleAdminDomainDelete(w http.ResponseWriter, r *http.Request) {
	if s.requireStaff(w, r) == nil {
		return
	}
	if !s.checkCSRF(w, r) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var host string
	var prim int64
	if err := s.Store.DB.QueryRow(`SELECT host,is_primary FROM domains WHERE id=?`, id).Scan(&host, &prim); err != nil {
		s.fail(w, 404, "没有这个域名")
		return
	}
	if _, err := s.Store.DB.Exec(`DELETE FROM domains WHERE id=?`, id); err != nil {
		s.fail(w, 500, err.Error())
		return
	}
	if prim == 1 {
		s.Store.DB.Exec(`UPDATE domains SET is_primary=1 WHERE id=(SELECT id FROM domains ORDER BY id LIMIT 1)`)
	}
	s.loadHosts()
	s.ok(w, map[string]any{"ok": true, "deleted": host})
}

// ---- 邮件 ----

func (s *Server) handleAdminMail(w http.ResponseWriter, r *http.Request) {
	if s.requireStaff(w, r) == nil {
		return
	}
	rows, err := s.Store.DB.Query(`SELECT id,to_addr,subject,kind,ok,err,created_at FROM mail_log ORDER BY id DESC LIMIT 50`)
	if err != nil {
		s.fail(w, 500, err.Error())
		return
	}
	defer rows.Close()
	logs := []map[string]any{}
	for rows.Next() {
		var id, ok, created int64
		var to, subject, kind, msg string
		if rows.Scan(&id, &to, &subject, &kind, &ok, &msg, &created) == nil {
			logs = append(logs, map[string]any{"id": id, "to": to, "subject": subject, "kind": kind,
				"ok": ok == 1, "err": msg, "created_at": created})
		}
	}
	var unverified int64
	s.Store.DB.QueryRow(`SELECT count(*) FROM users WHERE email_verified=0 AND email<>''`).Scan(&unverified)
	s.ok(w, map[string]any{
		"enabled":   s.Mail.Enabled(),
		"mode":      s.Cfg.MailMode,
		"host":      s.Cfg.MailHost,
		"port":      s.Cfg.MailPort,
		"from":      s.Cfg.MailFrom,
		"from_name": s.Cfg.MailFromName,
		"security":  s.Cfg.MailSecurity,
		// 口令不回传，只说明配没配
		"has_pass":           s.Cfg.MailPass != "",
		"require_activation": s.Cfg.RequireAct == 1,
		"unverified":         unverified,
		"logs":               logs,
	})
}

func (s *Server) handleAdminMailTest(w http.ResponseWriter, r *http.Request) {
	if s.requireStaff(w, r) == nil {
		return
	}
	if !s.checkCSRF(w, r) {
		return
	}
	var req struct {
		To string `json:"to"`
	}
	if decode(r, &req) != nil {
		s.fail(w, 400, "参数错误")
		return
	}
	to := strings.TrimSpace(req.To)
	if to == "" || !strings.Contains(to, "@") {
		s.fail(w, 400, "收件地址不对")
		return
	}
	body := "这是一封测试邮件。能收到说明 SMTP 配置是通的。\n\n发信时间：" +
		time.Now().Format("2006-01-02 15:04:05") + "\n站点：" + s.Cfg.SiteName + "\n"
	if err := s.sendMail(to, "["+s.Cfg.SiteName+"] 测试邮件", body, "test"); err != nil {
		s.fail(w, 400, "发送失败："+err.Error())
		return
	}
	s.ok(w, map[string]any{"ok": true, "msg": "已发出，去收件箱看看（也查一下垃圾箱）"})
}

// 手动把人标成已验证：邮件实在发不出去时留个口子。
func (s *Server) handleAdminVerifyEmail(w http.ResponseWriter, r *http.Request) {
	if s.requireStaff(w, r) == nil {
		return
	}
	if !s.checkCSRF(w, r) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if _, err := s.Store.DB.Exec(`UPDATE users SET email_verified=1 WHERE id=?`, id); err != nil {
		s.fail(w, 500, err.Error())
		return
	}
	s.ok(w, map[string]any{"ok": true, "id": id})
}
