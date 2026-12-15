package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"lr-bbs/internal/auth"
	"lr-bbs/internal/config"
	"lr-bbs/internal/mail"
	"lr-bbs/internal/attach"
	"lr-bbs/internal/model"
	"lr-bbs/internal/store"
)

type Server struct {
	Cfg   config.Config
	Store *store.Store
	Auth  *auth.Service
	Mail  *mail.Mailer
	hosts hostCache
}

const (
	sidCookie   = "lr_bbs_sid"
	csrfCookie  = "lr_bbs_csrf"
	sessionName = "lr_bbs_sid"
)

func New(cfg config.Config, st *store.Store, au *auth.Service) *Server {
	s := &Server{Cfg: cfg, Store: st, Auth: au}
	s.Mail = mail.New(mail.Config{
		Mode: cfg.MailMode, Host: cfg.MailHost, Port: int(cfg.MailPort),
		User: cfg.MailUser, Pass: cfg.MailPass, From: cfg.MailFrom,
		FromName: cfg.MailFromName, Security: cfg.MailSecurity,
		RequireAct: cfg.RequireAct == 1,
	})
	s.loadHosts()
	return s
}

// autoPurge 每 6 小时清一次过期会话；启动时先清一遍，
// 不然刚重启完那几小时里历史会话还挂在表里。
func (s *Server) autoPurge() {
	s.Store.DB.Exec(`DELETE FROM sessions WHERE expires_at<?`, time.Now().Unix())
	t := time.NewTicker(6 * time.Hour)
	for range t.C {
		s.Store.DB.Exec(`DELETE FROM sessions WHERE expires_at<?`, time.Now().Unix())
	}
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		s.ok(w, map[string]any{"ok": true, "site": s.Cfg.SiteName, "time": time.Now().Unix()})
	})

	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/logout", s.handleLogout)
	mux.HandleFunc("POST /api/auth/register", s.handleRegister)
	mux.HandleFunc("GET /api/auth/me", s.handleMe)
	mux.HandleFunc("GET /api/auth/activate", s.handleActivate)
	mux.HandleFunc("POST /api/auth/forgot", s.handleForgot)
	mux.HandleFunc("POST /api/auth/reset", s.handleReset)
	mux.HandleFunc("POST /api/auth/resend-activation", s.handleResendActivation)

	mux.HandleFunc("GET /api/categories", s.handleCategories)
	mux.HandleFunc("GET /api/content", s.handleContentList)
	mux.HandleFunc("POST /api/content", s.handleContentCreate)
	mux.HandleFunc("GET /api/content/{id}", s.handleContentGet)
	mux.HandleFunc("GET /api/page", s.handlePageBySlug)
	mux.HandleFunc("PUT /api/content/{id}", s.handleContentUpdate)
	mux.HandleFunc("DELETE /api/content/{id}", s.handleContentDelete)

	mux.HandleFunc("GET /api/reply", s.handleReplyList)
	mux.HandleFunc("POST /api/reply", s.handleReplyCreate)

	mux.HandleFunc("GET /api/revision", s.handleRevisionList)
	mux.HandleFunc("POST /api/revision", s.handleRevisionCreate)
	mux.HandleFunc("POST /api/revision/rollback", s.handleRevisionRollback)

	mux.HandleFunc("GET /api/search", s.handleSearch)
	mux.HandleFunc("GET /api/stats", s.handleStats)
	mux.HandleFunc("GET /api/feed", s.handleFeed)
	mux.HandleFunc("POST /api/upload", s.handleUpload)

	// 后台：全部走 requireStaff，判定是 groups.is_staff，不写死 uid
	mux.HandleFunc("GET /api/admin/overview", s.handleAdminOverview)
	mux.HandleFunc("GET /api/admin/content", s.handleAdminContentList)
	mux.HandleFunc("POST /api/admin/content/{id}/status", s.handleAdminContentStatus)
	mux.HandleFunc("POST /api/admin/content/{id}/pin", s.handleAdminContentPin)
	mux.HandleFunc("DELETE /api/admin/content/{id}", s.handleAdminContentPurge)
	mux.HandleFunc("GET /api/admin/users", s.handleAdminUsers)
	mux.HandleFunc("POST /api/admin/users/{id}", s.handleAdminUserUpdate)
	mux.HandleFunc("GET /api/admin/categories", s.handleAdminCategories)
	mux.HandleFunc("POST /api/admin/categories", s.handleAdminCategoryCreate)
	mux.HandleFunc("PUT /api/admin/categories/{id}", s.handleAdminCategoryUpdate)
	mux.HandleFunc("DELETE /api/admin/categories/{id}", s.handleAdminCategoryDelete)
	mux.HandleFunc("GET /api/admin/groups", s.handleAdminGroups)
	mux.HandleFunc("GET /api/admin/domains", s.handleAdminDomains)
	mux.HandleFunc("POST /api/admin/domains", s.handleAdminDomainCreate)
	mux.HandleFunc("POST /api/admin/domains/{id}/primary", s.handleAdminDomainPrimary)
	mux.HandleFunc("DELETE /api/admin/domains/{id}", s.handleAdminDomainDelete)
	mux.HandleFunc("GET /api/admin/mail", s.handleAdminMail)
	mux.HandleFunc("POST /api/admin/mail/test", s.handleAdminMailTest)
	mux.HandleFunc("POST /api/admin/users/{id}/verify-email", s.handleAdminVerifyEmail)

	mux.HandleFunc("/uploads/", s.serveUploads)
	mux.HandleFunc("/", s.serveSPA)

	return s.withLogging(s.withSession(mux))
}

// ---- 中间件 ----

type ctxKey string

const sessionKey ctxKey = "session"

func (s *Server) withSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(sidCookie); err == nil && c.Value != "" {
			if sess, err := s.Auth.Lookup(c.Value); err == nil {
				r = r.WithContext(context.WithValue(r.Context(), sessionKey, sess))
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, code: 200}
		next.ServeHTTP(sw, r)
		if strings.HasPrefix(r.URL.Path, "/api/") {
			log.Printf("%s %s %d %s", r.Method, r.URL.Path, sw.code, time.Since(start).Round(time.Millisecond))
		}
	})
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(code int) { w.code = code; w.ResponseWriter.WriteHeader(code) }

// ---- 会话与 JSON 工具 ----

func (s *Server) session(r *http.Request) *auth.Session {
	if v, ok := r.Context().Value(sessionKey).(*auth.Session); ok {
		return v
	}
	return nil
}

func (s *Server) currentUser(r *http.Request) *model.User {
	if sess := s.session(r); sess != nil {
		return sess.User
	}
	return nil
}

func (s *Server) requireLogin(w http.ResponseWriter, r *http.Request) *model.User {
	sess := s.session(r)
	if sess == nil {
		s.fail(w, http.StatusUnauthorized, "请先登录")
		return nil
	}
	return sess.User
}

// 写请求要带 X-CSRF 头；游客在浏览器里也挡掉跨站表单。
func (s *Server) checkCSRF(w http.ResponseWriter, r *http.Request) bool {
	sess := s.session(r)
	if sess == nil {
		return true // 未登录的写请求由 requireLogin 拦
	}
	got := r.Header.Get("X-CSRF")
	if got == "" {
		got = r.FormValue("_csrf")
	}
	if got == "" || got != sess.CSRF {
		s.fail(w, http.StatusForbidden, "CSRF 校验失败")
		return false
	}
	return true
}

func (s *Server) setSessionCookies(w http.ResponseWriter, sid, csrf string) {
	http.SetCookie(w, &http.Cookie{Name: sidCookie, Value: sid, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 30 * 24 * 3600})
	http.SetCookie(w, &http.Cookie{Name: csrfCookie, Value: csrf, Path: "/", SameSite: http.SameSiteLaxMode, MaxAge: 30 * 24 * 3600})
}

func (s *Server) clearSessionCookies(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: sidCookie, Value: "", Path: "/", HttpOnly: true, MaxAge: -1})
	http.SetCookie(w, &http.Cookie{Name: csrfCookie, Value: "", Path: "/", MaxAge: -1})
}

func (s *Server) ok(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(v)
}

func (s *Server) fail(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]any{"error": msg})
}

func decode(r *http.Request, v any) error {
	ct := r.Header.Get("Content-Type")
	if strings.Contains(ct, "application/json") {
		body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
		if err != nil {
			return err
		}
		if len(body) == 0 {
			return nil
		}
		return json.Unmarshal(body, v)
	}
	return r.ParseForm()
}

func clientIP(r *http.Request) string {
	if x := r.Header.Get("X-Forwarded-For"); x != "" {
		return strings.TrimSpace(strings.Split(x, ",")[0])
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// ---- 静态文件与 SPA 回退 ----

// serveUploads 只放行三种路径：老数据的裸文件名、tmp/<名>、<帖子ID>/<名>。
// 目录层数固定，越界和怪字符直接 404，不做 path 拼接猜测。
func (s *Server) serveUploads(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(r.URL.Path, "/uploads/")
	if !attach.ValidPath(rel) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=604800")
	http.ServeFile(w, r, filepath.Join(s.Cfg.Upload, filepath.FromSlash(rel)))
}

func (s *Server) serveSPA(w http.ResponseWriter, r *http.Request) {
	// 打错的接口路径不能回落到 index.html：客户端拿到 200 加一坨 HTML，
	// 排查时看到的是「接口返回了页面」，比 404 难查得多。
	if strings.HasPrefix(r.URL.Path, "/api/") {
		s.fail(w, http.StatusNotFound, "没有这个接口")
		return
	}
	if r.URL.Path == "/favicon.ico" {
		http.NotFound(w, r)
		return
	}
	dist := s.Cfg.Static
	rel := strings.TrimPrefix(filepath.Clean(r.URL.Path), "/")
	if rel != "." && rel != "" && !strings.HasPrefix(rel, "..") {
		full := filepath.Join(dist, rel)
		if fi, err := os.Stat(full); err == nil && !fi.IsDir() {
			if t := mime.TypeByExtension(filepath.Ext(full)); t != "" {
				w.Header().Set("Content-Type", t)
			}
			// vite 产物文件名带 hash，可以长缓存；其他静态文件退回常规缓存
			if strings.HasPrefix(rel, "assets"+string(filepath.Separator)) || strings.HasPrefix(rel, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "public, max-age=3600")
			}
			http.ServeFile(w, r, full)
			return
		}
	}
	index := filepath.Join(dist, "index.html")
	if _, err := os.Stat(index); err != nil {
		http.Error(w, "前端产物不存在：请先在 web/ 下执行 npm run build", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// index.html 不缓存，否则发版后用户还拿着旧引用去拉已删的 assets
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, index)
}

