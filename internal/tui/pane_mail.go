package tui

import (
	"strings"
	"time"

	"lr-bbs/internal/mail"
)

// 邮件窗口：上半是配置体检，下半是发送记录。
// 真正的开关在 lr-bbs.conf 里，这里只负责看和试发——和网页后台一致。
type mailPane struct {
	cfg    mail.Config
	ready  bool
	rows   []mailRow
	unread int64
	err    string
}

func (p *mailPane) name() string { return "邮件" }
func (p *mailPane) hints() []hint {
	return []hint{{"t", "发测试信"}, {"r", "刷新"}}
}

func (p *mailPane) load(a *App) error {
	p.cfg = a.MailCfg
	rows, err := scanMailLog(a, 100)
	if err != nil {
		p.err = err.Error()
		return err
	}
	p.rows, p.err = rows, ""
	a.Store.DB.QueryRow(`SELECT count(*) FROM users WHERE email_verified=0 AND email<>''`).Scan(&p.unread)
	p.ready = true
	return nil
}

func (p *mailPane) key(a *App, k keyEvent) bool {
	switch k.kind {
	case keyRune:
		switch k.r {
		case 't':
			p.test(a)
		case 'r':
			_ = p.load(a)
			a.flash("发送记录已刷新", stOK)
		case 'j', 'k':
			// 日志区不滚，最近 100 条够看
		default:
			return false
		}
	case keyCtrlS:
		return false
	default:
		return false
	}
	return true
}

func (p *mailPane) test(a *App) {
	if p.cfg.Mode == "" || p.cfg.Mode == "off" {
		a.flash("mail_mode=off，先改 lr-bbs.conf 再重启", stWarn)
		return
	}
	a.prompt("发测试信", "收件地址", "", false, func(v string) string {
		to := strings.TrimSpace(v)
		if !strings.Contains(to, "@") || strings.HasPrefix(to, "@") || strings.HasSuffix(to, "@") {
			return "收件地址不对"
		}
		m := mail.New(a.MailCfg)
		subject := "[" + a.Cfg.SiteName + "] 测试邮件"
		err := m.Send(to, subject, "这封是从命令行后台发出来的，收到就说明发信配置通了。")
		// 和网页后台一样落一条日志，否则两边的发送记录对不上
		ok, msg := 1, ""
		if err != nil {
			ok, msg = 0, err.Error()
		}
		a.Store.DB.Exec(`INSERT INTO mail_log(to_addr,subject,kind,ok,err,created_at) VALUES(?,?,?,?,?,?)`,
			to, subject, "test", ok, msg, time.Now().Unix())
		_ = p.load(a)
		if err != nil {
			return "发送失败：" + err.Error()
		}
		a.flash("已发出，去收件箱看看（也查一下垃圾箱）", stOK)
		return ""
	})
}

func (p *mailPane) draw(a *App, s *screen, x, y, w, h int) {
	cfgH := 8
	if h < 16 {
		cfgH = 6
	}
	s.box(x, y, w, cfgH, "发信配置（lr-bbs.conf）", stDim)
	line := y + 1
	put := func(k, v string, st style) {
		if line >= y+cfgH-1 {
			return
		}
		s.put(x+2, line, padRight(k, 10), stDim)
		s.put(x+13, line, truncate(v, w-16), st)
		line++
	}
	mode := p.cfg.Mode
	if mode == "" {
		mode = "off"
	}
	st := stOK
	if mode == "off" {
		st = stWarn
	}
	put("模式", mode+"（"+modeDesc(mode)+"）", st)
	host := p.cfg.Host
	if host == "" {
		host = "未配置"
	} else {
		host += ":" + itoa(p.cfg.Port)
	}
	put("服务器", host+"  "+p.cfg.Security, stNone)
	from := p.cfg.From
	if from == "" {
		from = "未配置"
	} else if p.cfg.FromName != "" {
		from = p.cfg.FromName + " <" + from + ">"
	}
	put("发件人", from, stNone)
	pw := "未设置"
	if p.cfg.Pass != "" {
		pw = "已设置"
	}
	put("口令", pw, stNone)
	req := "关闭（注册即用）"
	if a.MailCfg.RequireAct {
		req = "开启（注册后要点邮件里的链接）"
	}
	put("注册激活", req, stNone)
	put("待验证", itoa(int(p.unread))+" 人", stOr(p.unread == 0, stDim, stWarn))
	if line < y+cfgH-1 && p.cfg.Mode == "off" {
		s.put(x+2, line, "填好 mail_* 再重启，注册与找回密码才会有信", stDim)
	}

	ly := y + cfgH + 1
	lh := h - cfgH - 1
	if lh < 3 {
		return
	}
	s.box(x, ly, w, lh, "最近发送", stDim)
	if p.err != "" {
		s.put(x+2, ly+1, truncate(p.err, w-4), stDanger)
		return
	}
	if len(p.rows) == 0 {
		s.put(x+2, ly+1, "还没有发过信", stDim)
		return
	}
	for i := 0; i < lh-2 && i < len(p.rows); i++ {
		m := p.rows[i]
		st := style(stOK)
		badge := "成功"
		if !m.OK {
			st = stDanger
			badge = "失败"
		}
		s.put(x+2, ly+1+i, padRight(badge, 4), st)
		s.put(x+7, ly+1+i, padRight(ts(m.Created), 11), st|stDim)
		s.put(x+19, ly+1+i, padRight(truncate(m.To, 26), 26), stNone)
		sw := w - 48
		if sw > 10 {
			s.put(x+46, ly+1+i, truncate(m.Subject, sw), stNone)
		}
		if !m.OK && m.Err != "" && w > 90 {
			s.put(x+46, ly+1+i, truncate(m.Subject+"  ("+m.Err+")", sw), stDanger)
		}
	}
}

func modeDesc(m string) string {
	switch m {
	case "off":
		return "不发信"
	case "relay":
		return "走已有 SMTP 代发"
	case "direct":
		return "MX 直投，需 25 出口"
	}
	return ""
}
