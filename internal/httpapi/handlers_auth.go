package httpapi

import (
	"errors"
	"log"
	"net/http"
	"strings"

	"lr-bbs/internal/auth"
	"lr-bbs/internal/model"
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
		if errors.Is(err, auth.ErrNoPassword) {
			s.fail(w, http.StatusForbidden, "这个账号是从旧站导过来的，还没有密码，请用「忘记密码」重置一次再登录")
			return
		}
		s.fail(w, http.StatusUnauthorized, "用户名或密码错误")
		return
	}
	if s.Cfg.RequireAct == 1 && !u.EmailVerified {
		s.fail(w, http.StatusForbidden, "邮箱还没验证，去邮件里点一下激活链接")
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
	// require_activation=1：注册完先不发会话，等点了邮件里的链接再说
	if s.Cfg.RequireAct == 1 {
		if serr := s.sendActivation(r, u.ID, u.Username, u.Email); serr != nil {
			log.Printf("激活信没发出去（%s）：%v", u.Email, serr)
		}
		s.ok(w, map[string]any{"need_activate": true, "email": u.Email,
			"msg": "注册成功，激活链接已发到邮箱，点开之后再登录"})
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
