package tui

import (
	"strings"
	"time"

	"lr-bbs/internal/auth"
)

// 用户窗口：改组、封停、手动标记邮箱已验证。
// 两条保护照抄网页后台：不能封停自己、不能把自己降出管理员组。
type userPane struct {
	rows   []userRow
	groups []struct {
		ID    int64
		Title string
		Staff bool
	}
	sel    int
	off    int
	kw     string
	errMsg string
}

func (p *userPane) name() string { return "用户" }

func (p *userPane) load(a *App) error {
	rows, err := scanUsers(a, p.kw)
	if err != nil {
		p.errMsg = err.Error()
		return err
	}
	p.rows, p.errMsg = rows, ""
	if p.sel >= len(p.rows) {
		p.sel = len(p.rows) - 1
	}
	if p.sel < 0 {
		p.sel = 0
	}
	p.groups = p.groups[:0]
	grows, err := a.Store.DB.Query(`SELECT id,title,is_staff FROM groups ORDER BY id`)
	if err == nil {
		defer grows.Close()
		for grows.Next() {
			var id, staff int64
			var title string
			if grows.Scan(&id, &title, &staff) == nil {
				p.groups = append(p.groups, struct {
					ID    int64
					Title string
					Staff bool
				}{id, title, staff == 1})
			}
		}
	}
	return nil
}

func (p *userPane) hints() []hint {
	return []hint{{"w", "改组"}, {"p", "重置密码"}, {"b", "封停/解封"}, {"v", "标记已验证"}, {"/", "搜索"}}
}

func (p *userPane) cur() *userRow {
	if len(p.rows) == 0 || p.sel < 0 || p.sel >= len(p.rows) {
		return nil
	}
	return &p.rows[p.sel]
}

func (p *userPane) key(a *App, k keyEvent) bool {
	switch k.kind {
	case keyUp:
		p.sel--
	case keyDown:
		p.sel++
	case keyPgUp:
		p.sel -= 10
	case keyPgDn:
		p.sel += 10
	case keyHome:
		p.sel = 0
	case keyEnd:
		p.sel = len(p.rows) - 1
	case keyRune:
		switch k.r {
		case 'j':
			p.sel++
		case 'k':
			p.sel--
		case 'g':
			p.sel = 0
		case 'G':
			p.sel = len(p.rows) - 1
		case '/':
			a.prompt("搜索用户", "用户名或邮箱（空 = 清除）", p.kw, false, func(v string) string {
				p.kw = strings.TrimSpace(v)
				p.sel, p.off = 0, 0
				_ = p.load(a)
				a.flash("搜索："+orAll(p.kw), stDim)
				return ""
			})
		case 'b':
			p.toggleBan(a)
		case 'v':
			p.verify(a)
		case 'w':
			p.changeGroup(a)
		case 'p':
			p.resetPassword(a)
		default:
			return false
		}
	default:
		return false
	}
	if p.sel < 0 {
		p.sel = 0
	}
	if p.sel > len(p.rows)-1 {
		p.sel = len(p.rows) - 1
	}
	return true
}

func (p *userPane) toggleBan(a *App) {
	u := p.cur()
	if u == nil {
		return
	}
	if u.ID == a.me.ID {
		a.flash("不能封停自己", stDanger)
		return
	}
	if u.Status == "banned" {
		if _, err := a.Store.DB.Exec(`UPDATE users SET status='active' WHERE id=?`, u.ID); err != nil {
			a.flash("解封失败："+err.Error(), stDanger)
			return
		}
		_ = p.load(a)
		a.flash("已解封："+u.Name, stOK)
		return
	}
	a.confirm("封停用户", "封停 "+u.Name+"？现有登录会话会被立即清掉", func() {
		if _, err := a.Store.DB.Exec(`UPDATE users SET status='banned' WHERE id=?`, u.ID); err != nil {
			a.flash("封停失败："+err.Error(), stDanger)
			return
		}
		a.Store.DB.Exec(`DELETE FROM sessions WHERE user_id=?`, u.ID)
		_ = p.load(a)
		a.flash("已封停："+u.Name, stOK)
	})
}

// resetPassword 给指定用户设新密码。导入的旧站账号没有可用密码，
// 邮件没配的时候这就是唯一能给用户开门的办法。
func (p *userPane) resetPassword(a *App) {
	u := p.cur()
	if u == nil {
		return
	}
	a.prompt("重置密码", "给 "+u.Name+" 设新密码（至少 8 位）", "", true, func(v string) string {
		v = strings.TrimSpace(v)
		if len([]rune(v)) < 8 {
			return "至少 8 位"
		}
		hash, salt := auth.HashPassword(v)
		if _, err := a.Store.DB.Exec(`UPDATE users SET pass_hash=?,salt=? WHERE id=?`, hash, salt, u.ID); err != nil {
			return "写入失败：" + err.Error()
		}
		a.Store.DB.Exec(`DELETE FROM sessions WHERE user_id=?`, u.ID)
		_ = p.load(a)
		a.flash("已重置密码："+u.Name, stOK)
		return ""
	})
}

func (p *userPane) verify(a *App) {
	u := p.cur()
	if u == nil {
		return
	}
	if u.Verified {
		a.flash(u.Name+" 已经是已验证状态", stWarn)
		return
	}
	if u.Email == "" {
		a.flash("这个账号没有邮箱，标了也没用", stWarn)
		return
	}
	if _, err := a.Store.DB.Exec(`UPDATE users SET email_verified=1 WHERE id=?`, u.ID); err != nil {
		a.flash("标记失败："+err.Error(), stDanger)
		return
	}
	_ = p.load(a)
	a.flash("已标记 "+u.Name+" 的邮箱为已验证", stOK)
}

// 改组用弹窗列组，回车确认。比自己记组号靠谱。
func (p *userPane) changeGroup(a *App) {
	u := p.cur()
	if u == nil || len(p.groups) == 0 {
		return
	}
	list := ""
	for i, g := range p.groups {
		tag := ""
		if g.Staff {
			tag = " [管理员]"
		}
		mark := "  "
		if g.ID == u.GroupID {
			mark = "→ "
		}
		list += mark + itoa(i+1) + ". " + g.Title + tag + "\n"
	}
	a.modal = &modal{kind: modalPrompt, title: "改组 · " + u.Name, label: strings.TrimRight(list, "\n"),
		value: "", onOK: func(v string) {
			n := 0
			for _, c := range strings.TrimSpace(v) {
				if c < '0' || c > '9' {
					return
				}
				n = n*10 + int(c-'0')
			}
			if n < 1 || n > len(p.groups) {
				if a.modal != nil {
					a.modal.errMsg = "序号超出范围"
				}
				return
			}
			g := p.groups[n-1]
			if u.ID == a.me.ID && !g.Staff {
				if a.modal != nil {
					a.modal.errMsg = "不能把自己降出管理员组"
				}
				return
			}
			if _, err := a.Store.DB.Exec(`UPDATE users SET group_id=? WHERE id=?`, g.ID, u.ID); err != nil {
				a.flash("改组失败："+err.Error(), stDanger)
				return
			}
			a.modal = nil
			_ = p.load(a)
			a.flash(u.Name+" 已改为 "+g.Title, stOK)
		}}
	// 组列表压成一行放提示位置，序号对应关系一眼能看到
}

func (p *userPane) draw(a *App, s *screen, x, y, w, h int) {
	lw := w * 55 / 100
	if lw > 60 {
		lw = 60
	}
	if lw < 30 {
		lw = w / 2
	}
	title := "用户 · 共 " + itoa(len(p.rows))
	if p.kw != "" {
		title += " · 搜索「" + p.kw + "」"
	}
	s.box(x, y, lw, h, title, stDim)
	inner := h - 2
	if len(p.rows) == 0 {
		s.put(x+2, y+1, "没有用户", stDim)
	}
	if p.sel < p.off {
		p.off = p.sel
	}
	if p.sel >= p.off+inner {
		p.off = p.sel - inner + 1
	}
	if p.off < 0 {
		p.off = 0
	}
	for i := 0; i < inner; i++ {
		idx := p.off + i
		if idx >= len(p.rows) {
			break
		}
		u := p.rows[idx]
		st := style(stNone)
		if idx == p.sel {
			st = stReverse
		}
		name := u.Name
		if u.ID == a.me.ID {
			name += "(我)"
		}
		s.put(x+1, y+1+i, padRight(truncate(name, 14), 14), st|stBold)
		s.put(x+16, y+1+i, padRight(truncate(u.Group, 10), 10), st|stDim)
		badge, bst := "正常", st|stOK
		if u.Status == "banned" {
			badge, bst = "封停", st|stDanger
		}
		s.put(x+27, y+1+i, padLeft(badge, 4), bst)
		if !u.Verified && u.Email != "" {
			s.put(x+32, y+1+i, "未验", st|stWarn)
		}
		if lw > 46 {
			s.put(x+37, y+1+i, truncate(u.Email, lw-38), st|stDim)
		}
	}
	rx := x + lw + 1
	rw := w - lw - 1
	if rw < 14 {
		return
	}
	s.box(rx, y, rw, h, "详情", stDim)
	u := p.cur()
	if u == nil {
		return
	}
	line := y + 1
	put := func(k, v string, st style) {
		if line >= y+h-1 {
			return
		}
		s.put(rx+2, line, padRight(k, 8), stDim)
		s.put(rx+10, line, truncate(v, rw-12), st)
		line++
	}
	put("用户名", u.Name, stBold)
	put("编号", itoa(int(u.ID)), stNone)
	put("邮箱", fallback(u.Email, "没填"), stNone)
	put("验证", yesNo(u.Verified), stOr(u.Verified, stOK, stWarn))
	put("用户组", u.Group, stNone)
	put("状态", u.Status, stOr(u.Status == "active", stOK, stDanger))
	put("注册", tsFull(u.Created), stNone)
	put("内容", itoa(int(u.Posts))+" 篇", stNone)
	if line < y+h-1 {
		line++
	}
	// 这个人的最近几篇，方便判断要不要封
	if line < y+h-2 {
		s.put(rx+2, line, "最近内容", stDim)
		line++
		rows, err := a.Store.DB.Query(`SELECT title,status,created_at FROM content
			WHERE author_id=? ORDER BY created_at DESC LIMIT 5`, u.ID)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var title, st string
				var created int64
				if rows.Scan(&title, &st, &created) != nil || line >= y+h-1 {
					continue
				}
				s.put(rx+2, line, ts(created), stDim)
				s.put(rx+13, line, truncate(title, rw-24), stNone)
				s.put(rx+rw-9, line, padLeft(statusCN(st), 6), statusStyle(st))
				line++
			}
		}
	}
}

func yesNo(b bool) string {
	if b {
		return "已验证"
	}
	return "未验证"
}

func stOr(cond bool, yes, no style) style {
	if cond {
		return yes
	}
	return no
}

var _ = time.Now
