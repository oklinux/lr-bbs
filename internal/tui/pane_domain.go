package tui

import (
	"strings"
	"time"
)

// 域名窗口。规则和网页后台一致：第一条自动主域名、主域名只有一个、
// 删主域名时第二条顶上来。这里改的是库，服务端有缓存，
// 所以改完要提示一句「重启 lr-bbs 生效」——那是 web 进程里的内存缓存，不是库。
type domainPane struct {
	rows []domainRow
	sel  int
}

func (p *domainPane) name() string { return "域名" }
func (p *domainPane) hints() []hint {
	return []hint{{"n", "新增"}, {"m", "设为主域名"}, {"d", "删除"}}
}

func (p *domainPane) load(a *App) error {
	rows, err := scanDomains(a)
	if err != nil {
		return err
	}
	p.rows = rows
	if p.sel >= len(p.rows) {
		p.sel = len(p.rows) - 1
	}
	if p.sel < 0 {
		p.sel = 0
	}
	return nil
}

func (p *domainPane) cur() *domainRow {
	if len(p.rows) == 0 || p.sel < 0 || p.sel >= len(p.rows) {
		return nil
	}
	return &p.rows[p.sel]
}

func (p *domainPane) key(a *App, k keyEvent) bool {
	switch k.kind {
	case keyUp:
		p.sel--
	case keyDown:
		p.sel++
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
		case 'n':
			p.create(a)
		case 'm':
			p.setPrimary(a)
		case 'd':
			p.remove(a)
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

func (p *domainPane) create(a *App) {
	a.prompt("新增域名", "主机名，例如 bbs.example.com", "", false, func(v string) string {
		host := cleanHost(v)
		if !validHost(host) {
			return "格式不对，只填主机名，不要带 http:// 和路径"
		}
		var dup int
		a.Store.DB.QueryRow(`SELECT count(*) FROM domains WHERE host=?`, host).Scan(&dup)
		if dup > 0 {
			return "这个域名已经登记过了"
		}
		var total int
		a.Store.DB.QueryRow(`SELECT count(*) FROM domains`).Scan(&total)
		prim := 0
		if total == 0 {
			prim = 1
		}
		if _, err := a.Store.DB.Exec(`INSERT INTO domains(host,is_primary,note,created_at) VALUES(?,?,'',?)`,
			host, prim, time.Now().Unix()); err != nil {
			return "插入失败：" + err.Error()
		}
		_ = p.load(a)
		if prim == 1 {
			a.flash("已登记 "+host+"，并成为主域名", stOK)
		} else {
			a.flash("已登记 "+host, stOK)
		}
		return ""
	})
}

func (p *domainPane) setPrimary(a *App) {
	d := p.cur()
	if d == nil {
		return
	}
	if d.Primary {
		a.flash(d.Host+" 已经是主域名", stWarn)
		return
	}
	// 部分唯一索引只允许一条主域名，必须先清再设
	tx, err := a.Store.DB.Begin()
	if err != nil {
		a.flash("开事务失败："+err.Error(), stDanger)
		return
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE domains SET is_primary=0`); err != nil {
		a.flash("清除旧主域名失败："+err.Error(), stDanger)
		return
	}
	if _, err := tx.Exec(`UPDATE domains SET is_primary=1 WHERE id=?`, d.ID); err != nil {
		a.flash("设置失败："+err.Error(), stDanger)
		return
	}
	if err := tx.Commit(); err != nil {
		a.flash("提交失败："+err.Error(), stDanger)
		return
	}
	_ = p.load(a)
	a.flash("主域名改为 "+d.Host, stOK)
}

func (p *domainPane) remove(a *App) {
	d := p.cur()
	if d == nil {
		return
	}
	a.confirm("删除域名", "删除 "+d.Host+"？", func() {
		if _, err := a.Store.DB.Exec(`DELETE FROM domains WHERE id=?`, d.ID); err != nil {
			a.flash("删除失败："+err.Error(), stDanger)
			return
		}
		// 删的正好是主域名，就把最早那条顶上来，别让跳转没有目标
		if d.Primary {
			a.Store.DB.Exec(`UPDATE domains SET is_primary=1 WHERE id=(SELECT id FROM domains ORDER BY id LIMIT 1)`)
		}
		_ = p.load(a)
		a.flash("已删除 "+d.Host, stOK)
	})
}

func (p *domainPane) draw(a *App, s *screen, x, y, w, h int) {
	s.box(x, y, w, h, "域名 · HTTPS 模式 "+a.Cfg.TLSMode, stDim)
	if len(p.rows) == 0 {
		s.put(x+2, y+1, "还没有登记域名，按 n 新增（空表时不做域名校验，IP 直连照旧）", stDim)
		return
	}
	for i := 0; i < h-2 && i < len(p.rows); i++ {
		d := p.rows[i]
		st := style(stNone)
		if i == p.sel {
			st = stReverse
		}
		mark := "  "
		if d.Primary {
			mark = "★ "
		}
		s.put(x+1, y+1+i, padRight(mark+d.Host, 34), st|stBold)
		if d.Primary {
			s.put(x+36, y+1+i, "主域名", st|stWarn)
		}
		s.put(x+44, y+1+i, truncate(d.Note, w-46), st|stDim)
	}
	// 底部两条提醒：缓存和证书都跟域名有关，容易踩
	if h > 5 {
		foot := "改完重启 lr-bbs 生效；tls=auto 只给这里登记过的域名签证书"
		s.put(x+2, y+h-1, truncate(foot, w-4), stDim)
	}
}

// cleanHost 和 validHost 与网页后台保持同一套规则。
func cleanHost(s string) string {
	h := strings.TrimSpace(strings.ToLower(s))
	h = strings.TrimPrefix(h, "http://")
	h = strings.TrimPrefix(h, "https://")
	if i := strings.IndexAny(h, "/:"); i >= 0 && !strings.Contains(h, "://") {
		// 带路径或端口的只留主机名；IPv6 的 [] 形式另有判断
		if !strings.HasPrefix(h, "[") {
			h = h[:i]
		}
	}
	return strings.TrimSuffix(h, "/")
}

func validHost(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		return true
	}
	for _, part := range strings.Split(h, ".") {
		if part == "" || len(part) > 63 {
			return false
		}
		for _, c := range part {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return false
			}
		}
	}
	return strings.Contains(h, ".")
}
