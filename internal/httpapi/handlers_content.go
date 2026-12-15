package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"lr-bbs/internal/attach"
	"lr-bbs/internal/model"
	"lr-bbs/internal/render"
)

func queryInt(r *http.Request, key string, def int) int {
	v := r.URL.Query().Get(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func (s *Server) handleCategories(w http.ResponseWriter, r *http.Request) {
	typ := r.URL.Query().Get("type")
	cats, err := s.Store.Categories(typ)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "读取分类失败")
		return
	}
	s.ok(w, map[string]any{"categories": cats})
}

func (s *Server) handleContentList(w http.ResponseWriter, r *http.Request) {
	typ := r.URL.Query().Get("type")
	cat := r.URL.Query().Get("cat")
	page := queryInt(r, "page", 1)
	size := queryInt(r, "size", 20)
	includeDrafts := false
	if u := s.currentUser(r); u != nil {
		g, _ := s.Auth.Group(u.GroupID)
		if g != nil && g.IsStaff && r.URL.Query().Get("drafts") == "1" {
			includeDrafts = true
		}
	}
	list, total, err := s.Store.ContentList(typ, cat, page, size, includeDrafts)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "读取列表失败: "+err.Error())
		return
	}
	s.ok(w, map[string]any{"items": list, "total": total, "page": page, "size": size})
}

// canSeeStatus 判断这份内容能不能给当前访问者看。
// 已删、草稿、待审只有作者本人和 staff 能翻，别人一律当不存在，
// 否则软删或草稿挂了外链就能被直接读到。
func (s *Server) canSeeStatus(r *http.Request, c *model.Content) bool {
	if c.Status == "" || c.Status == "published" {
		return true
	}
	u := s.currentUser(r)
	if u == nil {
		return false
	}
	if u.ID == c.AuthorID {
		return true
	}
	if g, err := s.Auth.Group(u.GroupID); err == nil && g != nil && g.IsStaff {
		return true
	}
	return false
}

func (s *Server) handleContentGet(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusBadRequest, "id 无效")
		return
	}
	c, err := s.Store.ContentGet(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "内容不存在")
		return
	}
	if !s.canSeeStatus(r, c) {
		s.fail(w, http.StatusNotFound, "内容不存在")
		return
	}
	resp := s.detailPayload(r, c)
	s.ok(w, resp)
}

func (s *Server) handlePageBySlug(w http.ResponseWriter, r *http.Request) {
	typ := r.URL.Query().Get("type")
	slug := r.URL.Query().Get("slug")
	if typ == "" || slug == "" {
		s.fail(w, http.StatusBadRequest, "缺少 type 或 slug")
		return
	}
	c, err := s.Store.ContentBySlug(typ, slug)
	if err != nil {
		s.fail(w, http.StatusNotFound, "内容不存在")
		return
	}
	if !s.canSeeStatus(r, c) {
		s.fail(w, http.StatusNotFound, "内容不存在")
		return
	}
	s.ok(w, s.detailPayload(r, c))
}

// detailPayload 组装详情：论坛带楼层、wiki 带版本、登录者带权限标记。
func (s *Server) detailPayload(r *http.Request, c *model.Content) map[string]any {
	s.Store.DB.Exec(`UPDATE content SET view_count=view_count+1 WHERE id=?`, c.ID)
	c.ViewCount++
	resp := map[string]any{"content": c}
	if c.Type == "forum" {
		replies, _ := s.Store.Replies(c.ID)
		resp["replies"] = replies
	}
	if c.Type == "wiki" {
		revs, _ := s.Store.Revisions(c.ID)
		if len(revs) > 20 {
			revs = revs[:20]
		}
		resp["revisions"] = revs
	}
	if u := s.currentUser(r); u != nil {
		resp["can_write"] = s.Auth.CanWrite(u, c.Type)
		resp["is_author"] = u.ID == c.AuthorID
	}
	if sess := s.session(r); sess != nil {
		resp["csrf"] = sess.CSRF
	}
	return resp
}

type contentReq struct {
	Type       string `json:"type"`
	Title      string `json:"title"`
	Body       string `json:"body"`
	Slug       string `json:"slug"`
	CategoryID int64  `json:"category_id"`
	Tags       string `json:"tags"`
	Status     string `json:"status"`
	IsPinned   bool   `json:"is_pinned"`
	Comment    string `json:"comment"`
}

func (s *Server) handleContentCreate(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	u := s.requireLogin(w, r)
	if u == nil {
		return
	}
	var req contentReq
	if err := decode(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, "请求格式不对")
		return
	}
	req.Type = strings.TrimSpace(req.Type)
	req.Title = strings.TrimSpace(req.Title)
	if req.Type != "forum" && req.Type != "blog" && req.Type != "wiki" {
		s.fail(w, http.StatusBadRequest, "type 只能是 forum/blog/wiki")
		return
	}
	if !s.Auth.CanWrite(u, req.Type) {
		s.fail(w, http.StatusForbidden, "当前组没有该入口的发文权限")
		return
	}
	if req.Title == "" || len([]rune(req.Title)) > 120 {
		s.fail(w, http.StatusBadRequest, "标题不能为空，最多 120 字")
		return
	}
	status := "published"
	if req.Status == "draft" || req.Status == "pending" {
		status = req.Status
	}
	c := &model.Content{
		Type: req.Type, Title: req.Title, Body: req.Body, CategoryID: req.CategoryID,
		Tags: req.Tags, Status: status, IsPinned: req.IsPinned, AuthorID: u.ID,
	}
	g, _ := s.Auth.Group(u.GroupID)
	if req.IsPinned && g != nil && !g.IsStaff {
		c.IsPinned = false
	}
	if req.Slug != "" {
		c.Slug = render.Slugify(req.Slug)
	} else if req.Type != "forum" {
		c.Slug = s.uniqueSlug(req.Type, render.Slugify(req.Title))
	}
	if err := s.Store.ContentCreate(c); err != nil {
		s.fail(w, http.StatusInternalServerError, "写入失败: "+err.Error())
		return
	}
	// 正文里的附件可能还是发帖前传的 tmp 文件，现在有 ID 了，搬进该帖目录
	if body, moved, err := attach.Move(s.Cfg.Upload, c.ID, c.Body); err != nil {
		log.Printf("附件归位失败 id=%d: %v", c.ID, err)
	} else if body != c.Body {
		if err := s.Store.UpdateBody(c.ID, body); err != nil {
			log.Printf("改正文附件路径失败 id=%d: %v", c.ID, err)
		}
		c.Body = body
		for _, name := range moved {
			s.Store.DB.Exec(`UPDATE attachments SET path=? WHERE path=?`,
				strconv.FormatInt(c.ID, 10)+"/"+name, attach.TmpDir+"/"+name)
		}
	}
	if req.Type == "wiki" {
		s.Store.RevisionCreate(c.ID, u.ID, c.Body, c.Format, "创建")
	}
	s.Store.DB.Exec(`UPDATE categories SET post_count=post_count+1 WHERE id=?`, req.CategoryID)
	s.ok(w, map[string]any{"id": c.ID, "slug": c.Slug})
}

func (s *Server) uniqueSlug(typ, base string) string {
	if base == "" {
		base = "p"
	}
	slug := base
	for i := 2; i < 1000; i++ {
		var n int
		s.Store.DB.QueryRow(`SELECT count(*) FROM content WHERE type=? AND slug=?`, typ, slug).Scan(&n)
		if n == 0 {
			return slug
		}
		slug = fmt.Sprintf("%s-%d", base, i)
	}
	return base + "-" + strconv.FormatInt(time.Now().Unix(), 10)
}

func (s *Server) handleContentUpdate(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	u := s.requireLogin(w, r)
	if u == nil {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusBadRequest, "id 无效")
		return
	}
	c, err := s.Store.ContentGet(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "内容不存在")
		return
	}
	g, _ := s.Auth.Group(u.GroupID)
	if !(u.ID == c.AuthorID || (g != nil && g.IsStaff) || s.Auth.CanWrite(u, c.Type)) {
		s.fail(w, http.StatusForbidden, "没有修改权限")
		return
	}
	var req contentReq
	if err := decode(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, "请求格式不对")
		return
	}
	if strings.TrimSpace(req.Title) != "" {
		c.Title = strings.TrimSpace(req.Title)
	}
	if req.Body != "" || r.URL.Query().Get("body") == "1" {
		c.Body = req.Body
	}
	if req.CategoryID > 0 {
		c.CategoryID = req.CategoryID
	}
	if req.Tags != "" {
		c.Tags = req.Tags
	}
	if req.Slug != "" {
		c.Slug = render.Slugify(req.Slug)
	}
	if req.Status == "draft" || req.Status == "published" || req.Status == "pending" {
		c.Status = req.Status
	}
	if req.IsPinned {
		c.IsPinned = true
	}
	if body, moved, err := attach.Move(s.Cfg.Upload, c.ID, c.Body); err != nil {
		log.Printf("附件归位失败 id=%d: %v", c.ID, err)
	} else if body != c.Body {
		c.Body = body
		for _, name := range moved {
			s.Store.DB.Exec(`UPDATE attachments SET path=? WHERE path=?`,
				strconv.FormatInt(c.ID, 10)+"/"+name, attach.TmpDir+"/"+name)
		}
	}
	if err := s.Store.ContentUpdate(c); err != nil {
		s.fail(w, http.StatusInternalServerError, "保存失败")
		return
	}
	if c.Type == "wiki" && req.Body != "" {
		comment := req.Comment
		if comment == "" {
			comment = "编辑"
		}
		s.Store.RevisionCreate(c.ID, u.ID, c.Body, c.Format, comment)
	}
	s.ok(w, map[string]any{"ok": true, "id": c.ID, "slug": c.Slug})
}

func (s *Server) handleContentDelete(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	u := s.requireLogin(w, r)
	if u == nil {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	c, err := s.Store.ContentGet(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "内容不存在")
		return
	}
	g, _ := s.Auth.Group(u.GroupID)
	if !(u.ID == c.AuthorID || (g != nil && g.IsStaff)) {
		s.fail(w, http.StatusForbidden, "没有删除权限")
		return
	}
	if err := s.Store.ContentDelete(id); err != nil {
		s.fail(w, http.StatusInternalServerError, "删除失败")
		return
	}
	s.ok(w, map[string]any{"ok": true})
}

// ---- 楼层 ----

func (s *Server) handleReplyList(w http.ResponseWriter, r *http.Request) {
	cid, _ := strconv.ParseInt(r.URL.Query().Get("content_id"), 10, 64)
	list, err := s.Store.Replies(cid)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "读取楼层失败")
		return
	}
	s.ok(w, map[string]any{"replies": list})
}

type replyReq struct {
	ContentID int64  `json:"content_id"`
	Body      string `json:"body"`
}

func (s *Server) handleReplyCreate(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	u := s.requireLogin(w, r)
	if u == nil {
		return
	}
	var req replyReq
	if err := decode(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, "请求格式不对")
		return
	}
	if strings.TrimSpace(req.Body) == "" {
		s.fail(w, http.StatusBadRequest, "回复不能为空")
		return
	}
	c, err := s.Store.ContentGet(req.ContentID)
	if err != nil || c.Type != "forum" {
		s.fail(w, http.StatusBadRequest, "只能回复论坛主题")
		return
	}
	if c.Status == "deleted" {
		s.fail(w, http.StatusBadRequest, "主题已删除")
		return
	}
	body := req.Body
	if nb, moved, err := attach.Move(s.Cfg.Upload, req.ContentID, body); err != nil {
		log.Printf("回复附件归位失败 id=%d: %v", req.ContentID, err)
	} else if nb != body {
		body = nb
		for _, name := range moved {
			s.Store.DB.Exec(`UPDATE attachments SET path=? WHERE path=?`,
				strconv.FormatInt(req.ContentID, 10)+"/"+name, attach.TmpDir+"/"+name)
		}
	}
	if err := s.Store.ReplyCreate(&model.Reply{ContentID: req.ContentID, Body: body, AuthorID: u.ID}, c.Type); err != nil {
		s.fail(w, http.StatusInternalServerError, "回复失败")
		return
	}
	s.ok(w, map[string]any{"ok": true})
}

// ---- 版本 ----

func (s *Server) handleRevisionList(w http.ResponseWriter, r *http.Request) {
	cid, _ := strconv.ParseInt(r.URL.Query().Get("content_id"), 10, 64)
	list, err := s.Store.Revisions(cid)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "读取版本失败")
		return
	}
	s.ok(w, map[string]any{"revisions": list})
}

type revisionReq struct {
	ContentID int64  `json:"content_id"`
	Body      string `json:"body"`
	Comment   string `json:"comment"`
}

func (s *Server) handleRevisionCreate(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	u := s.requireLogin(w, r)
	if u == nil {
		return
	}
	if !s.Auth.CanWrite(u, "wiki") {
		s.fail(w, http.StatusForbidden, "Wiki 编辑只对开发者组开放")
		return
	}
	var req revisionReq
	if err := decode(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, "请求格式不对")
		return
	}
	no, err := s.Store.RevisionCreate(req.ContentID, u.ID, req.Body, "wikitext", req.Comment)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "写入版本失败")
		return
	}
	s.ok(w, map[string]any{"rev_no": no})
}

type rollbackReq struct {
	ContentID int64 `json:"content_id"`
	RevNo     int64 `json:"rev_no"`
}

func (s *Server) handleRevisionRollback(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	u := s.requireLogin(w, r)
	if u == nil {
		return
	}
	if !s.Auth.CanWrite(u, "wiki") {
		s.fail(w, http.StatusForbidden, "Wiki 回滚只对开发者组开放")
		return
	}
	var req rollbackReq
	if err := decode(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, "请求格式不对")
		return
	}
	var body, format string
	err := s.Store.DB.QueryRow(`SELECT body,format FROM revision WHERE content_id=? AND rev_no=?`, req.ContentID, req.RevNo).Scan(&body, &format)
	if err != nil {
		s.fail(w, http.StatusNotFound, "版本不存在")
		return
	}
	c, err := s.Store.ContentGet(req.ContentID)
	if err != nil {
		s.fail(w, http.StatusNotFound, "页面不存在")
		return
	}
	c.Body = body
	c.Format = format
	if err := s.Store.ContentUpdate(c); err != nil {
		s.fail(w, http.StatusInternalServerError, "回滚失败")
		return
	}
	s.Store.RevisionCreate(req.ContentID, u.ID, body, format, fmt.Sprintf("回滚到 r%d", req.RevNo))
	s.ok(w, map[string]any{"ok": true})
}

// ---- 搜索、统计、RSS、上传 ----

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		s.ok(w, map[string]any{"items": []model.Content{}, "total": 0, "q": q})
		return
	}
	items, err := s.Store.Search(q, 30)
	if err == nil && len(items) == 0 {
		items, err = s.Store.LikeSearch(q, 30)
	}
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "搜索失败")
		return
	}
	s.ok(w, map[string]any{"items": items, "total": len(items), "q": q})
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	out := map[string]int64{}
	for _, typ := range []string{"forum", "blog", "wiki", "reply", "user"} {
		var n int64
		switch typ {
		case "reply":
			s.Store.DB.QueryRow(`SELECT count(*) FROM reply`).Scan(&n)
		case "user":
			s.Store.DB.QueryRow(`SELECT count(*) FROM users`).Scan(&n)
		default:
			s.Store.DB.QueryRow(`SELECT count(*) FROM content WHERE type=? AND status='published'`, typ).Scan(&n)
		}
		out[typ] = n
	}
	// 前端要显示"单文件最大多少"，写死一处容易和配置对不上
	if s.Cfg.MaxUploadMB > 0 {
		out["max_upload_mb"] = s.Cfg.MaxUploadMB
	} else {
		out["max_upload_mb"] = 2
	}
	s.ok(w, map[string]any{"stats": out})
}

func (s *Server) handleFeed(w http.ResponseWriter, r *http.Request) {
	items, _, err := s.Store.ContentList("blog", "", 1, 20, false)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "生成 RSS 失败")
		return
	}
	base := s.Cfg.BaseURL
	if base == "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		base = scheme + "://" + r.Host
	}
	w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
	fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>%s</title><link>%s/blog</link><description>%s 的博客</description>`,
		s.Cfg.SiteName, base, s.Cfg.SiteName)
	for _, it := range items {
		fmt.Fprintf(w, `<item><title>%s</title><link>%s/blog/%s</link><guid>%s/blog/%s</guid><pubDate>%s</pubDate><description>%s</description></item>`,
			escapeXML(it.Title), base, it.Slug, base, it.Slug, time.Unix(it.CreatedAt, 0).Format(time.RFC1123Z), escapeXML(it.BodyHTML))
	}
	io.WriteString(w, `</channel></rss>`)
}

func escapeXML(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
	return r.Replace(s)
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	u := s.requireLogin(w, r)
	if u == nil {
		return
	}
	maxMB := s.Cfg.MaxUploadMB
	if maxMB <= 0 {
		maxMB = 32
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxMB<<20)
	if err := r.ParseMultipartForm(maxMB << 20); err != nil {
		s.fail(w, http.StatusBadRequest, "文件过大")
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		s.fail(w, http.StatusBadRequest, "缺少文件")
		return
	}
	defer file.Close()
	// cid 有值说明是在已有帖子里补图（编辑或回帖），直接落到该帖目录；
	// 新建帖子时还没有 ID，先进 tmp，正文落库那一刻再搬。
	var cid int64
	if v := strings.TrimSpace(r.FormValue("cid")); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err == nil && n > 0 {
			var cnt int
			if err := s.Store.DB.QueryRow(`SELECT count(*) FROM content WHERE id=?`, n).Scan(&cnt); err == nil && cnt > 0 {
				cid = n
			}
		}
	}
	dir := attach.Dir(s.Cfg.Upload, cid)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		s.fail(w, http.StatusInternalServerError, "上传目录不可写")
		return
	}
	ext := strings.ToLower(filepath.Ext(hdr.Filename))
	allow := map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".pdf": true, ".zip": true, ".txt": true, ".md": true}
	if !allow[ext] {
		s.fail(w, http.StatusBadRequest, "不支持的文件类型")
		return
	}
	buf := make([]byte, 8)
	rand.Read(buf)
	name := hex.EncodeToString(buf) + ext
	dst, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "保存失败")
		return
	}
	defer dst.Close()
	n, err := io.Copy(dst, file)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "写入失败")
		return
	}
	rel := name
	if cid > 0 {
		rel = strconv.FormatInt(cid, 10) + "/" + name
	} else {
		rel = attach.TmpDir + "/" + name
	}
	s.Store.DB.Exec(`INSERT INTO attachments(name,path,size,mime,uploader,created_at) VALUES(?,?,?,?,?,?)`,
		hdr.Filename, rel, n, hdr.Header.Get("Content-Type"), u.ID, time.Now().Unix())
	s.ok(w, map[string]any{"url": "/uploads/" + rel, "name": hdr.Filename, "size": n})
}
