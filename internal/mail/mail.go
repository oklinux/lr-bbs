package mail

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/smtp"
	"sort"
	"strings"
	"time"
)

// 三种投递方式：
//   relay  —— 用现成的 SMTP 账号中转（默认，最省事）
//   direct —— 直接查收件域的 MX、自己投过去（"自己当邮局"，需要 25 端口出站没被封）
//   off    —— 不发信
//
// 都用标准库 net/smtp，不引第三方邮件库。

type Config struct {
	Mode       string // off / relay / direct
	Host       string
	Port       int
	User       string
	Pass       string
	From       string
	FromName   string
	Security   string // starttls / ssl / plain
	Timeout    time.Duration
	RequireAct bool
}

type Mailer struct {
	Cfg Config
}

func New(c Config) *Mailer {
	if c.Timeout == 0 {
		c.Timeout = 20 * time.Second
	}
	if c.Security == "" {
		c.Security = "starttls"
	}
	return &Mailer{Cfg: c}
}

func (m *Mailer) Enabled() bool {
	return m.Cfg.Mode != "" && m.Cfg.Mode != "off" && m.Cfg.From != ""
}

// 消息头里的非 ASCII 要编码，否则客户端会显示乱码。
func encodeHeader(s string) string {
	for _, r := range s {
		if r > 127 {
			return mime.QEncoding.Encode("utf-8", s)
		}
	}
	return s
}

func buildMessage(from, fromName, to, subject, text string) []byte {
	var b strings.Builder
	if fromName != "" {
		from = fmt.Sprintf("%s <%s>", encodeHeader(fromName), from)
	}
	b.WriteString("From: " + from + "\r\n")
	b.WriteString("To: " + to + "\r\n")
	b.WriteString("Subject: " + encodeHeader(subject) + "\r\n")
	b.WriteString("Date: " + time.Now().Format(time.RFC1123Z) + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	b.WriteString("Content-Transfer-Encoding: 8bit\r\n")
	// 简单顺手补个 Message-ID，不加的话不少中转会判成可疑
	b.WriteString("Message-ID: <" + randHex(12) + "@" + domainOf(from) + ">\r\n")
	b.WriteString("\r\n")
	b.WriteString(strings.ReplaceAll(text, "\n", "\r\n"))
	b.WriteString("\r\n")
	return []byte(b.String())
}

func domainOf(addr string) string {
	if i := strings.LastIndex(addr, "@"); i >= 0 {
		return strings.Trim(addr[i+1:], "> ")
	}
	if i := strings.LastIndex(addr, "<"); i >= 0 {
		return domainOf(addr[i:])
	}
	return "localhost"
}

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// open 按加密方式建连并拿回 *smtp.Client。
func (m *Mailer) open(addr string) (*smtp.Client, error) {
	switch m.Cfg.Security {
	case "ssl":
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: m.Cfg.Timeout}, "tcp", addr,
			&tls.Config{ServerName: hostOnly(addr)})
		if err != nil {
			return nil, fmt.Errorf("TLS 连接 %s 失败：%w", addr, err)
		}
		c, err := smtp.NewClient(conn, hostOnly(addr))
		if err != nil {
			conn.Close()
			return nil, err
		}
		return c, nil

	case "plain":
		conn, err := net.DialTimeout("tcp", addr, m.Cfg.Timeout)
		if err != nil {
			return nil, fmt.Errorf("连接 %s 失败：%w", addr, err)
		}
		c, err := smtp.NewClient(conn, hostOnly(addr))
		if err != nil {
			conn.Close()
			return nil, err
		}
		return c, nil

	default: // starttls
		conn, err := net.DialTimeout("tcp", addr, m.Cfg.Timeout)
		if err != nil {
			return nil, fmt.Errorf("连接 %s 失败：%w", addr, err)
		}
		c, err := smtp.NewClient(conn, hostOnly(addr))
		if err != nil {
			conn.Close()
			return nil, err
		}
		if ok, _ := c.Extension("STARTTLS"); !ok {
			c.Close()
			return nil, fmt.Errorf("%s 不支持 STARTTLS，改 mail_security=ssl 或 plain", addr)
		}
		if err := c.StartTLS(&tls.Config{ServerName: hostOnly(addr)}); err != nil {
			c.Close()
			return nil, fmt.Errorf("STARTTLS 失败：%w", err)
		}
		return c, nil
	}
}

func hostOnly(addr string) string {
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}

func (m *Mailer) authIfNeeded(c *smtp.Client) error {
	if m.Cfg.User == "" {
		return nil
	}
	if ok, _ := c.Extension("AUTH"); !ok {
		return errors.New("服务器不支持 AUTH，检查 mail_user 与安全模式")
	}
	return c.Auth(smtp.PlainAuth("", m.Cfg.User, m.Cfg.Pass, hostOnly(m.Cfg.Host+":"+fmt.Sprint(m.Cfg.Port))))
}

func (m *Mailer) deliver(c *smtp.Client, from, to string, msg []byte) error {
	if err := c.Mail(from); err != nil {
		return fmt.Errorf("MAIL FROM 被拒：%w", err)
	}
	if err := c.Rcpt(to); err != nil {
		return fmt.Errorf("RCPT TO 被拒：%w", err)
	}
	wc, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := wc.Write(msg); err != nil {
		wc.Close()
		return err
	}
	if err := wc.Close(); err != nil {
		return err
	}
	return c.Quit()
}

// Send 发一封纯文本邮件。失败把原因带回去，后台要显示。
func (m *Mailer) Send(to, subject, body string) error {
	if !m.Enabled() {
		return errors.New("邮件未配置（mail_mode=off）")
	}
	to = strings.TrimSpace(to)
	if to == "" || !strings.Contains(to, "@") {
		return fmt.Errorf("收件地址不对：%q", to)
	}
	msg := buildMessage(m.Cfg.From, m.Cfg.FromName, to, subject, body)

	if m.Cfg.Mode == "direct" {
		return m.sendDirect(to, msg)
	}
	addr := fmt.Sprintf("%s:%d", m.Cfg.Host, m.Cfg.Port)
	c, err := m.open(addr)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := m.authIfNeeded(c); err != nil {
		return fmt.Errorf("认证失败：%w", err)
	}
	return m.deliver(c, m.Cfg.From, to, msg)
}

// sendDirect 自己查 MX 投递。云主机 25 端口基本都被封，能通的机器上才考虑用。
func (m *Mailer) sendDirect(to string, msg []byte) error {
	dom := domainOf(to)
	mx, err := net.LookupMX(dom)
	if err != nil || len(mx) == 0 {
		return fmt.Errorf("查不到 %s 的 MX 记录：%v", dom, err)
	}
	sort.Slice(mx, func(i, j int) bool { return mx[i].Pref < mx[j].Pref })
	var lastErr error
	for _, h := range mx {
		host := strings.TrimSuffix(h.Host, ".")
		addr := host + ":25"
		c, err := m.open(addr)
		if err != nil {
			lastErr = err
			continue
		}
		if err := m.deliver(c, m.Cfg.From, to, msg); err != nil {
			c.Close()
			lastErr = fmt.Errorf("%s: %w", host, err)
			continue
		}
		return nil
	}
	if lastErr == nil {
		lastErr = errors.New("所有 MX 都投递失败")
	}
	return lastErr
}

// 令牌：32 字节随机，落库只存 sha256。邮件里是原文，泄露数据库也换不出令牌。
func NewToken() (plain, hash string) {
	b := make([]byte, 32)
	rand.Read(b)
	plain = hex.EncodeToString(b)
	return plain, HashToken(plain)
}

func HashToken(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}