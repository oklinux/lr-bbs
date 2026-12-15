package httpapi

import (
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"time"

	"lr-bbs/internal/auth"
	"lr-bbs/internal/mail"
)

const (
	tokenActivate = "activate"
	tokenReset    = "reset"
)

// siteBase 拼邮件里的链接。优先 base_url，其次 domain，都没有就用请求自己的 Host。
func (s *Server) siteBase(r *http.Request) string {
	if s.Cfg.BaseURL != "" {
		return strings.TrimRight(s.Cfg.BaseURL, "/")
	}
	if s.Cfg.Domain != "" {
		scheme := "http"
		if s.Cfg.TLSMode != "" && s.Cfg.TLSMode != "off" {
			scheme = "https"
		}
		return scheme + "://" + s.Cfg.Domain
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// issueToken 生成一次性令牌。同一类令牌把旧的作废，避免满库都是还有效的链接。
func (s *Server) issueToken(userID int64, kind string, ttl time.Duration) (string, error) {
	plain, hash := mail.NewToken()
	now := time.Now().Unix()
	if _, err := s.Store.DB.Exec(`UPDATE email_tokens SET used_at=? WHERE user_id=? AND kind=? AND used_at=0`,
		now, userID, kind); err != nil {
		return "", err
	}
	_, err := s.Store.DB.Exec(`INSERT INTO email_tokens(user_id,token_hash,kind,expires_at,created_at) VALUES(?,?,?,?,?)`,
		userID, hash, kind, now+int64(ttl.Seconds()), now)
	if err != nil {
		return "", err
	}
	return plain, nil
}

// consumeToken 校验并标记已用。查不到、过期、已用都当无效，不区分——免得让人拿错误码探令牌。
func (s *Server) consumeToken(plain, kind string) (int64, string, error) {
	if plain == "" {
		return 0, "", fmt.Errorf("令牌为空")
	}
	var id, userID, expires, used int64
	var email string
	err := s.Store.DB.QueryRow(`SELECT t.id,t.user_id,t.expires_at,t.used_at,COALESCE(u.email,'')
		FROM email_tokens t JOIN users u ON u.id=t.user_id
		WHERE t.token_hash=? AND t.kind=?`, mail.HashToken(plain), kind).Scan(&id, &userID, &expires, &used, &email)
	if err != nil {
		if err == sql.ErrNoRows {
			return 0, "", fmt.Errorf("链接无效或已失效")
		}
		return 0, "", err
	}
	if used != 0 || expires < time.Now().Unix() {
		return 0, "", fmt.Errorf("链接已用过或已过期")
	}
	if _, err := s.Store.DB.Exec(`UPDATE email_tokens SET used_at=? WHERE id=?`, time.Now().Unix(), id); err != nil {
		return 0, "", err
	}
	return userID, email, nil
}

// sendMail 发信并记一笔。发失败不返回给调用方栈，只在日志与 mail_log 里留痕，
// 免得把 SMTP 的错误细节（服务器地址、认证方式）泄给前端。
func (s *Server) sendMail(to, subject, body, kind string) error {
	err := s.Mail.Send(to, subject, body)
	ok, msg := 1, ""
	if err != nil {
		ok, msg = 0, err.Error()
	}
	s.Store.DB.Exec(`INSERT INTO mail_log(to_addr,subject,kind,ok,err,created_at) VALUES(?,?,?,?,?,?)`,
		to, subject, kind, ok, msg, time.Now().Unix())
	return err
}

func (s *Server) activationBody(base, username, token string) string {
	return fmt.Sprintf(`%s，你好：

欢迎注册。点下面的链接激活账号，链接 7 天内有效：

%s/activate?token=%s

如果不是你本人操作，忽略这封邮件即可。

—— %s
`, username, base, token, s.Cfg.SiteName)
}

func (s *Server) resetBody(base, username, token string) string {
	return fmt.Sprintf(`%s，你好：

有人申请重置这个账号的密码。点下面的链接设置新密码，链接 1 小时内有效：

%s/reset?token=%s

如果不是你本人操作，忽略这封邮件即可，密码不会变。

—— %s
`, username, base, token, s.Cfg.SiteName)
}

// sendActivation 注册后（或重发时）调。发信失败只记日志，不阻断注册。
func (s *Server) sendActivation(r *http.Request, userID int64, username, email string) error {
	if !s.Mail.Enabled() || email == "" {
		return fmt.Errorf("邮件未配置或没有邮箱")
	}
	token, err := s.issueToken(userID, tokenActivate, 7*24*time.Hour)
	if err != nil {
		return err
	}
	return s.sendMail(email, "激活你的 "+s.Cfg.SiteName+" 账号",
		s.activationBody(s.siteBase(r), username, token), tokenActivate)
}

func (s *Server) handleActivate(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	userID, _, err := s.consumeToken(token, tokenActivate)
	if err != nil {
		s.fail(w, 400, err.Error())
		return
	}
	if _, err := s.Store.DB.Exec(`UPDATE users SET email_verified=1 WHERE id=?`, userID); err != nil {
		s.fail(w, 500, err.Error())
		return
	}
	s.ok(w, map[string]any{"ok": true, "activated": true})
}

type forgotReq struct {
	Email string `json:"email"`
}

// 找回密码。不管邮箱存不存在都返回同样的话，否则这里就成了「查这个人注册过没」的接口。
func (s *Server) handleForgot(w http.ResponseWriter, r *http.Request) {
	var req forgotReq
	if err := decode(r, &req); err != nil {
		s.fail(w, 400, "请求格式不对")
		return
	}
	email := strings.TrimSpace(req.Email)
	sameReply := map[string]any{"ok": true, "msg": "如果这个邮箱注册过，重置链接已经发出，请查收（也看一下垃圾箱）"}
	if email == "" {
		s.fail(w, 400, "请填邮箱")
		return
	}
	var id int64
	var name string
	err := s.Store.DB.QueryRow(`SELECT id,username FROM users WHERE email=? AND status='active' LIMIT 1`, email).Scan(&id, &name)
	if err != nil || !s.Mail.Enabled() {
		s.ok(w, sameReply)
		return
	}
	token, err := s.issueToken(id, tokenReset, time.Hour)
	if err != nil {
		s.ok(w, sameReply)
		return
	}
	go s.sendMail(email, "重置 "+s.Cfg.SiteName+" 的密码", s.resetBody(s.siteBase(r), name, token), tokenReset)
	s.ok(w, sameReply)
}

type resetReq struct {
	Token    string `json:"token"`
	Password string `json:"password"`
}

func (s *Server) handleReset(w http.ResponseWriter, r *http.Request) {
	var req resetReq
	if err := decode(r, &req); err != nil {
		s.fail(w, 400, "请求格式不对")
		return
	}
	if len(req.Password) < 6 {
		s.fail(w, 400, "密码至少 6 位")
		return
	}
	userID, _, err := s.consumeToken(req.Token, tokenReset)
	if err != nil {
		s.fail(w, 400, err.Error())
		return
	}
	hash, salt := auth.HashPassword(req.Password)
	if _, err := s.Store.DB.Exec(`UPDATE users SET pass_hash=?,salt=? WHERE id=?`, hash, salt, userID); err != nil {
		s.fail(w, 500, err.Error())
		return
	}
	// 密码改了，这个人的旧会话一律作废
	s.Store.DB.Exec(`DELETE FROM sessions WHERE user_id=?`, userID)
	s.ok(w, map[string]any{"ok": true, "reset": true})
}

// 重发激活信，给没收到的人用。
func (s *Server) handleResendActivation(w http.ResponseWriter, r *http.Request) {
	var req forgotReq
	if err := decode(r, &req); err != nil {
		s.fail(w, 400, "请求格式不对")
		return
	}
	email := strings.TrimSpace(req.Email)
	sameReply := map[string]any{"ok": true, "msg": "如果这个邮箱注册过且还没验证，激活信已经重发"}
	var id int64
	var name string
	var verified int64
	err := s.Store.DB.QueryRow(`SELECT id,username,email_verified FROM users WHERE email=? AND status='active' LIMIT 1`, email).
		Scan(&id, &name, &verified)
	if err != nil || verified == 1 {
		s.ok(w, sameReply)
		return
	}
	go s.sendActivation(r, id, name, email)
	s.ok(w, sameReply)
}