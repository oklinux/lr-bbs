package httpapi

import (
	"net/http"
	"strings"

	"ofm/internal/model"
)

type loginReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	var req loginReq
	if err := decode(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, "请求格式不对")
		return
	}
	if req.Username == "" {
		req.Username = r.FormValue("username")
		req.Password = r.FormValue("password")
	}
	u, err := s.Auth.Authenticate(strings.TrimSpace(req.Username), req.Password)
	if err != nil {
		s.fail(w, http.StatusUnauthorized, "用户名或密码错误")
		return
	}
	sid, csrf, err := s.Auth.NewSession(u.ID, clientIP(r), r.UserAgent())
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "会话创建失败")
		return
	}
	s.setSessionCookies(w, sid, csrf)
	s.ok(w, map[string]any{"user": u, "csrf": csrf})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	if sess := s.session(r); sess != nil {
		s.Auth.Destroy(sess.SID)
	}
	s.clearSessionCookies(w)
	s.ok(w, map[string]any{"ok": true})
}

type registerReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Email    string `json:"email"`
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	var req registerReq
	if err := decode(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, "请求格式不对")
		return
	}
	if req.Username == "" {
		req.Username, req.Password, req.Email = r.FormValue("username"), r.FormValue("password"), r.FormValue("email")
	}
	u, err := s.Auth.CreateUser(req.Username, req.Email, req.Password, 3) // 默认 member 组
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	sid, csrf, err := s.Auth.NewSession(u.ID, clientIP(r), r.UserAgent())
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "会话创建失败")
		return
	}
	s.setSessionCookies(w, sid, csrf)
	s.ok(w, map[string]any{"user": u, "csrf": csrf})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	if sess := s.session(r); sess != nil {
		g, _ := s.Auth.Group(sess.User.GroupID)
		s.ok(w, map[string]any{"user": sess.User, "csrf": sess.CSRF, "group": g})
		return
	}
	g, _ := s.Auth.Group(4)
	s.ok(w, map[string]any{"user": (*model.User)(nil), "group": g})
}
