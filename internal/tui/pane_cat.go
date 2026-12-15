package tui

import (
	"strconv"
	"strings"
	"time"

	"lr-bbs/internal/render"
)

// 版块窗口：一屏看全，靠类型分组显示。新建时先选类型。
type catPane struct {
	rows   []catRow
	sel    int
	off    int
	typ    string // 新建时用
	status string
}

func (p *catPane) name() string { return "版块" }
func (p *catPane) hints() []hint {
	return []hint{{"n", "新建"}, {"e", "改名"}, {"d", "删除"}, {"t", "类型"}}
}

func (p *catPane) load(a *App) error {
	rows, err := scanCats(a)
	if err != nil {
		p.status = "读取失败：" + err.Error()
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

func (p *catPane) cur() *catRow {
	if len(p.rows) == 0 || p.sel < 0 || p.sel >= len(p.rows) {
		return nil
	}
	return &p.rows[p.sel]
}

func (p *catPane) key(a *App, k keyEvent) bool {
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
		case 't':
			p.typ = nextIn([]string{"forum", "blog", "wiki", "novel"}, p.typ)
			if p.typ == "" {
				p.typ = "forum"
			}
			a.flash("新建时的类型："+p.typ, stDim)
		case 'n':
			p.create(a)
		case 'e':
			p.rename(a)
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

func (p *catPane) create(a *App) {
	typ := p.typ
	if typ == "" {
		typ = "forum"
	}
	a.prompt("新建版块（"+typ+"）", "名称", "", false, func(v string) string {
		name := strings.TrimSpace(v)
		if name == "" {
			return "名称不能为空"
		}
		slug := render.Slugify(name)
		if slug == "" {
			slug = typ + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
		}
		// 同类型下 slug 唯一，撞了就加序号，和网页后台一个做法
		base := slug
		for i := 2; ; i++ {
			var dup int
			a.Store.DB.QueryRow(`SELECT count(*) FROM categories WHERE type=? AND slug=?`, typ, slug).Scan(&dup)
			if dup == 0 {
				break
			}
			slug = base + "-" + itoa(i)
		}
		var sortNo int64 = 0
		a.Store.DB.QueryRow(`SELECT COALESCE(MAX(sort_no),0)+1 FROM categories WHERE type=?`, typ).Scan(&sortNo)
		if _, err := a.Store.DB.Exec(`INSERT INTO categories(type,parent_id,name,slug,description,sort_no)
			VALUES(?,0,?,?,'',?)`, typ, name, slug, sortNo); err != nil {
			return "插入失败：" + err.Error()
		}
		_ = p.load(a)
		a.flash("已新建版块："+name+"（"+typ+"）", stOK)
		return ""
	})
}

func (p *catPane) rename(a *App) {
	c := p.cur()
	if c == nil {
		return
	}
	a.prompt("改名", "新名称（slug 不变，老链接不会断）", c.Name, false, func(v string) string {
		name := strings.TrimSpace(v)
		if name == "" {
			return "名称不能为空"
		}
		if _, err := a.Store.DB.Exec(`UPDATE categories SET name=? WHERE id=?`, name, c.ID); err != nil {
			return "改名失败：" + err.Error()
		}
		_ = p.load(a)
		a.flash("已改名："+name, stOK)
		return ""
	})
}

// 有内容或子版块就拒绝删除，避免帖子变孤儿——和网页后台同一口径。
func (p *catPane) remove(a *App) {
	c := p.cur()
	if c == nil {
		return
	}
	if c.Used > 0 {
		a.flash("「"+c.Name+"」下还有 "+itoa(int(c.Used))+" 篇内容，先移走再删", stWarn)
		return
	}
	if c.Kids > 0 {
		a.flash("「"+c.Name+"」下面还有子版块，先删子版块", stWarn)
		return
	}
	a.confirm("删除版块", "删除「"+c.Name+"」？", func() {
		if _, err := a.Store.DB.Exec(`DELETE FROM categories WHERE id=?`, c.ID); err != nil {
			a.flash("删除失败："+err.Error(), stDanger)
			return
		}
		_ = p.load(a)
		a.flash("已删除版块："+c.Name, stOK)
	})
}

func (p *catPane) draw(a *App, s *screen, x, y, w, h int) {
	s.box(x, y, w, h, "版块 · 共 "+itoa(len(p.rows)), stDim)
	inner := h - 2
	if len(p.rows) == 0 {
		s.put(x+2, y+1, "还没有版块，按 n 新建", stDim)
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
	lastType := ""
	for i := 0; i < inner; i++ {
		idx := p.off + i
		if idx >= len(p.rows) {
			break
		}
		c := p.rows[idx]
		st := style(stNone)
		if idx == p.sel {
			st = stReverse
		}
		tag := ""
		if c.Type != lastType {
			tag = c.Type
			lastType = c.Type
		}
		s.put(x+1, y+1+i, padRight(tag, 7), st|stDim)
		s.put(x+9, y+1+i, padRight(truncate(c.Name, 16), 16), st|stBold)
		s.put(x+27, y+1+i, padRight(truncate(c.Slug, 18), 18), st|stDim)
		s.put(x+47, y+1+i, padLeft(itoa(int(c.Used)), 5)+" 篇", st)
		if w > 70 {
			s.put(x+60, y+1+i, "排序 "+itoa(int(c.Sort)), st|stDim)
		}
	}
}
