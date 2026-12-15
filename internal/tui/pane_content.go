package tui

import (
	"fmt"
	"os"
	"strings"
	"time"

	"lr-bbs/internal/attach"
)

// 内容窗口：左边列表，右边选中项的详情。审核动作全在这一屏里完成。
type contentPane struct {
	rows    []contentRow
	total   int64
	sel     int
	off     int
	typ     string // 空 = 全部
	status  string
	kw      string
	body    string
	replies int64
	errMsg  string
}

func (p *contentPane) name() string { return "内容" }

func (p *contentPane) load(a *App) error {
	rows, total, err := scanContent(a, p.typ, p.status, p.kw, 500)
	if err != nil {
		p.errMsg = err.Error()
		return err
	}
	p.rows, p.total, p.errMsg = rows, total, ""
	if p.sel >= len(p.rows) {
		p.sel = len(p.rows) - 1
	}
	if p.sel < 0 {
		p.sel = 0
	}
	p.loadBody(a)
	return nil
}

func (p *contentPane) loadBody(a *App) {
	if len(p.rows) == 0 {
		p.body, p.replies = "", 0
		return
	}
	p.body, p.replies = contentBody(a, p.rows[p.sel].ID)
}

func (p *contentPane) hints() []hint {
	return []hint{
		{"a", "通过"}, {"p", "待审"}, {"o", "下架"}, {"t", "置顶"},
		{"D", "彻底删除"}, {"f", "类型"}, {"s", "状态"}, {"/", "搜索"},
	}
}

func (p *contentPane) key(a *App, k keyEvent) bool {
	switch k.kind {
	case keyUp:
		p.move(-1)
	case keyDown:
		p.move(1)
	case keyPgUp:
		p.move(-10)
	case keyPgDn:
		p.move(10)
	case keyHome:
		p.sel = 0
	case keyEnd:
		p.sel = len(p.rows) - 1
	case keyEnter:
		if len(p.rows) > 0 {
			r := p.rows[p.sel]
			a.flash("编号 "+itoa(int(r.ID))+" · "+r.Type+" · "+tsFull(r.CreatedAt)+" · "+r.Author, stDim)
		}
	case keyRune:
		switch k.r {
		case 'j':
			p.move(1)
		case 'k':
			p.move(-1)
		case 'g':
			p.sel = 0
			p.loadBody(a)
		case 'G':
			p.sel = len(p.rows) - 1
			p.loadBody(a)
		case 'f':
			p.typ = nextIn([]string{"", "forum", "blog", "wiki", "novel"}, p.typ)
			p.sel, p.off = 0, 0
			p.load(a)
			a.flash("类型筛选："+orAll(p.typ), stDim)
		case 's':
			p.status = nextIn([]string{"", "pending", "published", "draft", "deleted"}, p.status)
			p.sel, p.off = 0, 0
			p.load(a)
			a.flash("状态筛选："+orAll(p.status), stDim)
		case '/':
			a.prompt("搜索标题", "关键词（空 = 清除）", p.kw, false, func(v string) string {
				p.kw = strings.TrimSpace(v)
				p.sel, p.off = 0, 0
				_ = p.load(a)
				a.flash("搜索："+orAll(p.kw), stDim)
				return ""
			})
		case 'a':
			p.setStatus(a, "published", "已通过")
		case 'p':
			p.setStatus(a, "pending", "已转待审")
		case 'o':
			p.setStatus(a, "draft", "已下架（转草稿）")
		case 't':
			p.togglePin(a)
		case 'D':
			p.purge(a)
		default:
			return false
		}
	default:
		return false
	}
	return true
}

func (p *contentPane) move(d int) {
	p.sel += d
	if p.sel < 0 {
		p.sel = 0
	}
	if p.sel > len(p.rows)-1 {
		p.sel = len(p.rows) - 1
	}
}

func (p *contentPane) cur() *contentRow {
	if len(p.rows) == 0 || p.sel < 0 || p.sel >= len(p.rows) {
		return nil
	}
	return &p.rows[p.sel]
}

func (p *contentPane) setStatus(a *App, st, msg string) {
	r := p.cur()
	if r == nil {
		return
	}
	if r.Status == st {
		a.flash("已经是这个状态了", stWarn)
		return
	}
	if _, err := a.Store.DB.Exec(`UPDATE content SET status=?, updated_at=? WHERE id=?`, st, time.Now().Unix(), r.ID); err != nil {
		a.flash("改状态失败："+err.Error(), stDanger)
		return
	}
	// 和网页后台一致：下架时把楼层一起藏起来，避免回复还挂在外面
	a.Store.DB.Exec(`UPDATE reply SET invisible=1 WHERE content_id=? AND ?='deleted'`, r.ID, st)
	_ = p.load(a)
	a.flash(msg+"："+truncate(r.Title, 30), stOK)
}

func (p *contentPane) togglePin(a *App) {
	r := p.cur()
	if r == nil {
		return
	}
	v := !r.Pinned
	if _, err := a.Store.DB.Exec(`UPDATE content SET is_pinned=?, updated_at=? WHERE id=?`, boolInt(v), time.Now().Unix(), r.ID); err != nil {
		a.flash("置顶失败："+err.Error(), stDanger)
		return
	}
	_ = p.load(a)
	if v {
		a.flash("已置顶："+truncate(r.Title, 30), stOK)
	} else {
		a.flash("已取消置顶："+truncate(r.Title, 30), stOK)
	}
}

func (p *contentPane) purge(a *App) {
	r := p.cur()
	if r == nil {
		return
	}
	// 硬删不可逆，务必二次确认；连回复和版本一起清，和网页后台一个口径
	a.confirm("彻底删除", "删掉《"+truncate(r.Title, 18)+"》及全部回复与版本？不可恢复", func() {
		tx, err := a.Store.DB.Begin()
		if err != nil {
			a.flash("开事务失败："+err.Error(), stDanger)
			return
		}
		defer tx.Rollback()
		for _, q := range []string{
			`DELETE FROM reply WHERE content_id=?`,
			`DELETE FROM revision WHERE content_id=?`,
			`DELETE FROM content_fts WHERE rowid=?`,
			`DELETE FROM content WHERE id=?`,
		} {
			if _, err := tx.Exec(q, r.ID); err != nil {
				a.flash("删除失败："+err.Error(), stDanger)
				return
			}
		}
		if _, err := tx.Exec(`DELETE FROM attachments WHERE path LIKE ?`, fmt.Sprintf("%d/%%", r.ID)); err != nil {
			a.flash("删附件记录失败："+err.Error(), stDanger)
			return
		}
		if err := tx.Commit(); err != nil {
			a.flash("提交失败："+err.Error(), stDanger)
			return
		}
		if err := os.RemoveAll(attach.Dir(a.Cfg.Upload, r.ID)); err != nil {
			a.flash("清附件目录失败："+err.Error(), stWarn)
			return
		}
		_ = p.load(a)
		a.flash("已彻底删除："+truncate(r.Title, 30), stOK)
	})
}

func (p *contentPane) draw(a *App, s *screen, x, y, w, h int) {
	lw := w * 55 / 100
	if lw > 62 {
		lw = 62
	}
	if lw < 30 {
		lw = w / 2
	}
	title := "内容 · " + orAll(p.typ) + " / " + orAll(p.status) + " · 共 " + itoa(int(p.total))
	if p.kw != "" {
		title += " · 搜索「" + p.kw + "」"
	}
	s.box(x, y, lw, h, title, stDim)
	p.drawList(s, x, y, lw, h)

	rx := x + lw + 1
	rw := w - lw - 1
	if rw > 12 {
		p.drawDetail(s, rx, y, rw, h)
	}
}

func (p *contentPane) drawList(s *screen, x, y, w, h int) {
	inner := h - 2
	if p.errMsg != "" {
		s.put(x+2, y+1, truncate(p.errMsg, w-4), stDanger)
		return
	}
	if len(p.rows) == 0 {
		s.put(x+2, y+1, "没有内容", stDim)
		return
	}
	// 让选中项留在可视区
	if p.sel < p.off {
		p.off = p.sel
	}
	if p.sel >= p.off+inner {
		p.off = p.sel - inner + 1
	}
	if p.off < 0 {
		p.off = 0
	}
	showBadge := w >= 52
	for i := 0; i < inner; i++ {
		idx := p.off + i
		if idx >= len(p.rows) {
			break
		}
		r := p.rows[idx]
		st := style(stNone)
		if idx == p.sel {
			st = stReverse
		}
		mark := "  "
		switch r.Status {
		case "pending":
			mark = "◌ "
		case "draft":
			mark = "· "
		case "published":
			mark = "● "
		}
		// 列宽固定：标记 2 + 时间 11 + 空格 + 类型缩写 3
		head := mark + ts(r.CreatedAt) + " " + typeAbbr(r.Type)
		s.put(x+1, y+1+i, padRight(head, 18), st)
		tw := w - 18 - 1
		if showBadge {
			tw = w - 18 - 8
		}
		if tw < 6 {
			tw = 6
		}
		s.put(x+19, y+1+i, padRight(truncate(r.Title, tw), tw), st|stBold)
		if !showBadge {
			continue
		}
		badge := ""
		bst := st
		if r.Pinned {
			badge, bst = "置顶", st|stWarn
		} else {
			switch r.Status {
			case "pending":
				badge, bst = "待审", st|stWarn
			case "draft":
				badge, bst = "草稿", st|stDim
			case "published":
				badge, bst = "已发", st|stOK
			}
		}
		s.put(x+w-8, y+1+i, padLeft(badge, 6), bst)
	}
}

// 类型缩写，列表里省地方；详情页仍显示全名。
func typeAbbr(t string) string {
	switch t {
	case "forum":
		return "for"
	case "blog":
		return "blg"
	case "wiki":
		return "wik"
	case "novel":
		return "nov"
	}
	if len(t) > 3 {
		return t[:3]
	}
	return t
}

func (p *contentPane) drawDetail(s *screen, x, y, w, h int) {
	s.box(x, y, w, h, "详情", stDim)
	r := p.cur()
	if r == nil {
		s.put(x+2, y+1, "左边没有选中项", stDim)
		return
	}
	line := y + 1
	put := func(k, v string, st style) {
		if line >= y+h-1 {
			return
		}
		kw := 8
		if w < 40 {
			kw = 6
		}
		s.put(x+2, line, padRight(k, kw), stDim)
		s.put(x+2+kw, line, truncate(v, w-4-kw), st)
		line++
	}
	put("标题", r.Title, stBold)
	put("编号", itoa(int(r.ID))+"  "+r.Type, stNone)
	put("作者", r.Author, stNone)
	put("版块", fallback(r.Category, "未分类"), stNone)
	put("状态", r.Status+"（"+statusCN(r.Status)+"）", statusStyle(r.Status))
	put("格式", r.Format, stNone)
	put("回复", itoa(int(r.Replies))+" 条，浏览 "+itoa(int(r.Views)), stNone)
	put("发布", tsFull(r.CreatedAt), stNone)
	if line < y+h-1 {
		line++
	}
	// 正文预览：把换行压成空格，只留一段，正文再长也不挤爆版面
	body := strings.Join(strings.Fields(p.body), " ")
	if line < y+h-1 {
		s.put(x+2, line, "正文", stDim)
		line++
	}
	maxLines := y + h - 2 - line
	if maxLines < 1 {
		return
	}
	bw := w - 4
	written := 0
	for _, chunk := range wrapRunes(body, bw) {
		if written >= maxLines {
			break
		}
		s.put(x+2, line, chunk, stDim)
		line++
		written++
	}
}

// wrapRunes 按显示宽度折行，给正文预览用。
func wrapRunes(s string, w int) []string {
	if w <= 0 {
		return nil
	}
	var out []string
	var cur strings.Builder
	cw := 0
	for _, r := range s {
		rw := runeWidth(r)
		if cw+rw > w {
			out = append(out, cur.String())
			cur.Reset()
			cw = 0
		}
		cur.WriteRune(r)
		cw += rw
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func orAll(s string) string {
	if s == "" {
		return "全部"
	}
	return s
}

func fallback(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

func statusCN(s string) string {
	switch s {
	case "published":
		return "已发布"
	case "pending":
		return "待审核"
	case "draft":
		return "草稿 / 已下架"
	case "deleted":
		return "已删除"
	}
	return s
}

func statusStyle(s string) style {
	switch s {
	case "published":
		return stOK
	case "pending":
		return stWarn
	case "deleted":
		return stDanger
	}
	return stDim
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func nextIn(list []string, cur string) string {
	for i, v := range list {
		if v == cur {
			return list[(i+1)%len(list)]
		}
	}
	return list[0]
}
