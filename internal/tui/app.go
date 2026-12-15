package tui

import (
	"strings"
	"time"

	"lr-bbs/internal/auth"
	"lr-bbs/internal/config"
	"lr-bbs/internal/mail"
	"lr-bbs/internal/model"
	"lr-bbs/internal/store"
)

// App 是交互式后台的根。
// 布局学 nano：正文占满，倒数第二行给提示，最后一行永远是快捷键。
// 分页学 tmux：编号切窗口，主体再切成左右两个 pane，标题贴在边框上。
type App struct {
	Store   *store.Store
	Auth    *auth.Service
	Cfg     config.Config
	MailCfg mail.Config

	t   *term
	me  *model.User
	pan []pane
	cur int

	status   string
	statusSt style

	// 弹窗：输入框 / 二次确认 / 帮助
	modal *modal

	// 登录表单
	loginUser  string
	loginPass  string
	loginField int
	loginErr   string

	quitting bool
}

type hint struct{ key, desc string }

type pane interface {
	name() string
	load(a *App) error
	draw(a *App, s *screen, x, y, w, h int)
	key(a *App, k keyEvent) bool
	hints() []hint
}

type modalKind int

const (
	modalPrompt modalKind = iota
	modalConfirm
	modalHelp
)

type modal struct {
	kind   modalKind
	title  string
	label  string
	value  string
	mask   bool
	msg    string
	help   string
	onOK   func(string)
	onYes  func()
	onNo   func()
	errMsg string
}

// Run 是入口。返回后终端一定被还原。
func Run(st *store.Store, au *auth.Service, cfg config.Config, mc mail.Config) error {
	t, err := openTerm()
	if err != nil {
		return err
	}
	a := &App{Store: st, Auth: au, Cfg: cfg, MailCfg: mc, t: t}
	a.pan = []pane{
		&overviewPane{}, &contentPane{}, &userPane{},
		&catPane{}, &domainPane{}, &mailPane{},
	}
	t.enter()
	defer t.restore()

	sigCh, stopWatch := t.watch()
	defer stopWatch()

	keys := make(chan keyEvent, 8)
	go func() {
		for {
			k := t.readKey()
			if k.kind == keyEOF {
				close(keys)
				return
			}
			keys <- k
		}
	}()

	a.draw()
	for {
		var k keyEvent
		var ok bool
		select {
		case k, ok = <-keys:
			if !ok {
				return nil
			}
		case k = <-sigCh:
		}
		if k.kind == keyEOF {
			// 收到 SIGTERM / SIGHUP，或者是 stdin 断了：必须走 defer 把终端还原
			return nil
		}
		a.handle(k)
		if a.quitting {
			return nil
		}
		a.draw()
	}
}

func (a *App) flash(msg string, st style) {
	a.status, a.statusSt = msg, st
}

func (a *App) pane() pane { return a.pan[a.cur] }

func (a *App) reload() {
	if err := a.pane().load(a); err != nil {
		a.flash("读取失败："+err.Error(), stDanger)
	}
}

// ---- 绘制 ----

func (a *App) draw() {
	w, h := a.t.size()
	if w < 60 || h < 16 {
		s := newScreen(w, h)
		s.put(1, 0, "终端太小了，至少 60×16", stDanger)
		s.put(1, 2, itoa(w)+"×"+itoa(h), stDim)
		a.t.write(s.render())
		return
	}
	s := newScreen(w, h)
	a.drawHeader(s, w)
	if a.me == nil {
		a.drawLogin(s, w, h)
		a.t.write(s.render())
		return
	}
	a.drawTabs(s, w)
	// 主体：y=2 起，到倒数两行之前
	bodyY, bodyH := 2, h-4
	if bodyH < 3 {
		bodyH = 3
	}
	a.pane().draw(a, s, 0, bodyY, w, bodyH)
	a.drawStatus(s, w, h)
	a.drawKeys(s, w, h)
	if a.modal != nil {
		a.drawModal(s, w, h)
	}
	a.t.write(s.render())
}

func (a *App) drawHeader(s *screen, w int) {
	s.fill(0, 0, w, 1, ' ', stAccent)
	left := " lr-bbs 后台 · " + a.Cfg.SiteName
	s.put(1, 0, left, stAccent|stBold)
	right := time.Now().Format("15:04:05")
	if a.me != nil {
		right = a.me.Username + " · " + a.me.GroupName + " · " + right
	}
	x := w - strWidth(right) - 2
	if x > strWidth(left)+2 {
		s.put(x, 0, right, stAccent)
	}
}

func (a *App) drawTabs(s *screen, w int) {
	x := 1
	for i, p := range a.pan {
		label := " " + itoa(i+1) + " " + p.name() + " "
		st := style(stDim)
		if i == a.cur {
			st = stReverse | stBold
		}
		if x+strWidth(label) > w-1 {
			break
		}
		s.put(x, 1, label, st)
		x += strWidth(label) + 1
	}
}

func (a *App) drawStatus(s *screen, w, h int) {
	y := h - 2
	s.fill(0, y, w, 1, ' ', stNone)
	if a.status != "" {
		s.put(1, y, truncate(a.status, w-2), a.statusSt)
	}
}

func (a *App) drawKeys(s *screen, w, h int) {
	y := h - 1
	s.fill(0, y, w, 1, ' ', stReverse)
	base := []hint{{"Tab", "切窗口"}, {"^G", "帮助"}, {"^X", "退出"}}
	paneHints := a.pane().hints()

	// 窄屏先砍自己的描述、保住全局那三个（否则用户找不到怎么退出）
	fit := func(withDesc bool) (int, []hint) {
		total := 1
		out := make([]hint, 0, len(paneHints)+len(base))
		for _, hh := range paneHints {
			lab := hh.key
			if withDesc {
				lab = hh.key + " " + hh.desc
			}
			out = append(out, hint{lab, ""})
			total += strWidth(lab) + 2
		}
		for _, hh := range base {
			lab := hh.key + " " + hh.desc
			out = append(out, hint{lab, ""})
			total += strWidth(lab) + 2
		}
		return total, out
	}
	total, list := fit(true)
	if total > w {
		total, list = fit(false)
		// 键名还是放不下，就只保留全局三项，至少能退出
		if total > w {
			list = []hint{{"^G 帮助", ""}, {"^X 退出", ""}}
		}
	}
	x := 1
	for _, hh := range list {
		if x+strWidth(hh.key)+1 > w-1 {
			break
		}
		x = s.put(x, y, hh.key, stReverse) + 2
	}
}

func (a *App) drawLogin(s *screen, w, h int) {
	bw, bh := 46, 9
	if bw > w-4 {
		bw = w - 4
	}
	x, y := (w-bw)/2, (h-bh)/2
	if y < 2 {
		y = 2
	}
	s.box(x, y, bw, bh, "登录", stDim)
	s.put(x+3, y+2, "需要管理员账号才能进入后台", stDim)
	s.put(x+3, y+4, "用户名", stDim)
	s.put(x+3+10, y+4, padRight(a.loginUser, bw-16), stBold)
	s.put(x+3, y+5, "口  令", stDim)
	s.put(x+3+10, y+5, strings.Repeat("*", len([]rune(a.loginPass))), stBold)
	cx := x + 3 + 10 + strWidth(a.loginPass)
	if a.loginField == 0 {
		cx = x + 3 + 10 + strWidth(a.loginUser)
	}
	if c := s.at(cx, y+4+a.loginField); c != nil {
		c.st |= stReverse
	}
	if a.loginErr != "" {
		s.put(x+3, y+7, truncate(a.loginErr, bw-6), stDanger)
	} else {
		s.put(x+3, y+7, "Tab 切换字段 · Enter 登录 · ^C 退出", stDim)
	}
}

// ---- 弹窗 ----

func (a *App) drawModal(s *screen, w, h int) {
	m := a.modal
	switch m.kind {
	case modalHelp:
		bw, bh := 62, 22
		if bw > w-4 {
			bw = w - 4
		}
		if bh > h-2 {
			bh = h - 2
		}
		x, y := (w-bw)/2, (h-bh)/2
		if y < 1 {
			y = 1
		}
		s.fill(x, y, bw, bh, ' ', stNone)
		s.box(x, y, bw, bh, "帮助", stDim)
		line := y + 2
		for _, ln := range strings.Split(m.help, "\n") {
			if line >= y+bh-2 {
				break
			}
			st := style(stNone)
			if strings.HasPrefix(ln, "## ") {
				ln = strings.TrimPrefix(ln, "## ")
				st = stBold
			}
			s.put(x+2, line, truncate(ln, bw-4), st)
			line++
		}
		s.put(x+2, y+bh-2, "任意键关闭", stDim)
	case modalConfirm:
		msg := m.msg
		bw := strWidth(msg) + 8
		if bw < 30 {
			bw = 30
		}
		if bw > w-4 {
			bw = w - 4
		}
		bh := 6
		x, y := (w-bw)/2, (h-bh)/2
		s.fill(x, y, bw, bh, ' ', stNone)
		s.box(x, y, bw, bh, m.title, stWarn)
		s.put(x+2, y+2, truncate(msg, bw-4), stNone)
		s.put(x+2, y+4, "y 确认 · 其他键取消", stDim)
	case modalPrompt:
		bw := 50
		if bw > w-4 {
			bw = w - 4
		}
		bh := 7
		x, y := (w-bw)/2, (h-bh)/2
		if y < 1 {
			y = 1
		}
		s.fill(x, y, bw, bh, ' ', stNone)
		s.box(x, y, bw, bh, m.title, stDim)
		s.put(x+2, y+2, truncate(m.label, bw-4), stDim)
		shown := m.value
		if m.mask {
			shown = strings.Repeat("*", len([]rune(m.value)))
		}
		s.put(x+2, y+3, padRight(truncate(shown, bw-6), bw-4), stBold)
		if c := s.at(x+2+strWidth(shown), y+3); c != nil {
			c.st |= stReverse
		}
		if m.errMsg != "" {
			s.put(x+2, y+5, truncate(m.errMsg, bw-4), stDanger)
		} else {
			s.put(x+2, y+5, "Enter 确定 · Esc 取消", stDim)
		}
	}
}

// ---- 交互 ----

func (a *App) handle(k keyEvent) {
	if a.modal != nil {
		a.handleModal(k)
		return
	}
	if a.me == nil {
		a.handleLogin(k)
		return
	}
	switch k.kind {
	case keyCtrlC, keyCtrlX:
		a.quitting = true
		return
	case keyCtrlL:
		// 重画一遍，救回乱掉的一屏
		a.t.write("\x1b[2J")
		return
	case keyCtrlG:
		a.openHelp()
		return
	case keyCtrlS:
		a.flash("已刷新", stOK)
		for _, p := range a.pan {
			_ = p.load(a)
		}
		return
	case keyResize:
		return
	case keyTab:
		a.nextTab(1)
		return
	}
	if a.pane().key(a, k) {
		return
	}
	// 全局兜底：数字键直接跳窗口
	if k.kind == keyRune && k.r >= '1' && k.r <= '9' {
		idx := int(k.r - '1')
		if idx < len(a.pan) {
			a.cur = idx
			a.reload()
			a.flash("", stNone)
		}
	}
}

func (a *App) nextTab(d int) {
	n := len(a.pan)
	a.cur = (a.cur + d + n) % n
	a.reload()
	a.flash("", stNone)
}

func (a *App) handleModal(k keyEvent) {
	m := a.modal
	switch m.kind {
	case modalHelp:
		a.modal = nil
		return
	case modalConfirm:
		if k.kind == keyRune && (k.r == 'y' || k.r == 'Y') {
			a.modal = nil
			if m.onYes != nil {
				m.onYes()
			}
			return
		}
		a.modal = nil
		if m.onNo != nil {
			m.onNo()
		}
		return
	case modalPrompt:
		switch k.kind {
		case keyEsc, keyCtrlC:
			a.modal = nil
		case keyEnter:
			if m.onOK != nil {
				m.onOK(m.value)
			}
		case keyBackspace:
			rs := []rune(m.value)
			if len(rs) > 0 {
				m.value = string(rs[:len(rs)-1])
			}
			m.errMsg = ""
		case keyRune:
			if k.r >= 32 {
				m.value += string(k.r)
				m.errMsg = ""
			}
		}
	}
}

// prompt 打开单行输入框。onOK 返回错误字符串表示不关闭并提示。
func (a *App) prompt(title, label, initial string, mask bool, onOK func(string) string) {
	a.modal = &modal{kind: modalPrompt, title: title, label: label, value: initial, mask: mask,
		onOK: func(v string) {
			if msg := onOK(v); msg != "" {
				if a.modal != nil {
					a.modal.errMsg = msg
				}
				return
			}
			a.modal = nil
		}}
}

func (a *App) confirm(title, msg string, onYes func()) {
	a.modal = &modal{kind: modalConfirm, title: title, msg: msg, onYes: onYes}
}

func (a *App) openHelp() {
	a.modal = &modal{kind: modalHelp, title: "帮助", help: `## 窗口
  1..6 或 Tab       切窗口（概览 内容 用户 版块 域名 邮件）
  ↑ ↓ / j k         上下移动
  PgUp PgDn         翻页      g / G  首行 / 末行
  ^S 全部重读        ^L 重画屏幕

## 内容
  a 通过    p 转待审    o 下架    t 置顶
  D 彻底删除（连回复和版本一起清）
  f 切类型    s 切状态    / 搜标题

## 用户
  b 封停/解封    v 标记邮箱已验证    w 改组    / 搜索

## 版块
  n 新建    e 改名    d 删除    t 切新建时的类型

## 域名
  n 新增    m 设为主域名    d 删除

## 邮件
  t 发测试信    r 刷新记录

## 说明
  危险操作一律二次确认，看到 y 才算数。
  改完域名要重启 lr-bbs，web 进程才认新域名。`}
}

// ---- 登录 ----

func (a *App) handleLogin(k keyEvent) {
	switch k.kind {
	case keyCtrlC, keyCtrlX, keyEsc:
		a.quitting = true
	case keyTab, keyUp, keyDown:
		a.loginField = 1 - a.loginField
		a.loginErr = ""
	case keyEnter:
		a.doLogin()
	case keyBackspace:
		if a.loginField == 0 {
			rs := []rune(a.loginUser)
			if len(rs) > 0 {
				a.loginUser = string(rs[:len(rs)-1])
			}
		} else {
			rs := []rune(a.loginPass)
			if len(rs) > 0 {
				a.loginPass = string(rs[:len(rs)-1])
			}
		}
		a.loginErr = ""
	case keyRune:
		if k.r < 32 {
			return
		}
		if a.loginField == 0 {
			a.loginUser += string(k.r)
		} else {
			a.loginPass += string(k.r)
		}
		a.loginErr = ""
	}
}

func (a *App) doLogin() {
	u, err := a.Auth.Authenticate(strings.TrimSpace(a.loginUser), a.loginPass)
	if err != nil {
		a.loginErr = "用户名或口令不对"
		a.loginPass = ""
		return
	}
	g, err := a.Auth.Group(u.GroupID)
	if err != nil || !g.IsStaff {
		a.loginErr = "这个账号没有后台权限"
		a.loginPass = ""
		return
	}
	if u.Status != "active" {
		a.loginErr = "账号已被封停"
		a.loginPass = ""
		return
	}
	a.me = u
	a.loginPass = ""
	a.reload()
	a.flash("以 "+u.Username+" 身份进入，^G 看快捷键", stOK)
}
