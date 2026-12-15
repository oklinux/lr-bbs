package tui

type overviewPane struct {
	c   counts
	err string
}

func (p *overviewPane) name() string { return "概览" }

func (p *overviewPane) load(a *App) error {
	c, err := scanCounts(a)
	if err != nil {
		p.err = err.Error()
		return err
	}
	p.c, p.err = c, ""
	return nil
}

func (p *overviewPane) hints() []hint {
	return []hint{{"^S", "刷新"}}
}

func (p *overviewPane) key(a *App, k keyEvent) bool { return false }

func (p *overviewPane) draw(a *App, s *screen, x, y, w, h int) {
	if p.err != "" {
		s.put(x+1, y, "读取统计失败："+p.err, stDanger)
		return
	}
	// 左边数字块，右边按类型拆开，和网页后台概览一个意思
	lw := w / 2
	if lw > 34 {
		lw = 34
	}
	if lw < 22 {
		lw = 22
	}
	boxH := 7
	if h < 12 {
		boxH = h / 2
	}
	s.box(x, y, lw, boxH, "总览", stDim)
	items := [][2]string{
		{"内容", itoa(int(p.c.Total))},
		{"待审", itoa(int(p.c.Pending))},
		{"回复", itoa(int(p.c.Replies))},
		{"用户", itoa(int(p.c.Users))},
	}
	// 两列两行，固定网格；按 i 算坐标，不要用递增的 col，否则一列一列歪
	colW := (lw - 4) / 2
	for i, it := range items {
		cx := x + 2 + (i%2)*colW
		cy := y + 1 + (i/2)*2
		s.put(cx, cy, padRight(it[0], 4), stDim)
		st := style(stBold)
		if it[0] == "待审" && p.c.Pending > 0 {
			st |= stWarn
		}
		s.put(cx+5, cy, padLeft(it[1], 3), st)
	}
	if p.c.Deleted > 0 || p.c.Draft > 0 {
		s.put(x+2, y+boxH-2, "已删除 "+itoa(int(p.c.Deleted))+" · 草稿 "+itoa(int(p.c.Draft)), stDim)
	}

	rx := x + lw + 1
	rw := w - lw - 1
	if rw > 8 {
		s.box(rx, y, rw, boxH, "各类型", stDim)
		line := y + 1
		for _, typ := range []string{"forum", "blog", "wiki", "novel"} {
			m := p.c.ByType[typ]
			if m == nil {
				m = map[string]int64{}
			}
			if line >= y+boxH-1 {
				break
			}
			s.put(rx+2, line, padRight(typ, 6), stBold)
			s.put(rx+9, line, "发布 "+left(m["published"], 3)+
				" 待审 "+left(m["pending"], 3)+
				" 草稿 "+left(m["draft"], 3), stDim)
			line++
		}
		if p.c.Unverified > 0 {
			s.put(rx+2, line, "待验证邮箱 "+itoa(int(p.c.Unverified))+" 人", stWarn)
		}
	}

	// 下半屏放最近的待审，方便一眼看到要处理的
	ly := y + boxH + 1
	if ly >= y+h-2 {
		return
	}
	rows, err := a.Store.DB.Query(`SELECT c.id,c.type,c.title,c.created_at,COALESCE(u.username,'')
		FROM content c LEFT JOIN users u ON u.id=c.author_id
		WHERE c.status='pending' ORDER BY c.created_at DESC LIMIT ?`, h-boxH-2)
	if err != nil {
		return
	}
	defer rows.Close()
	lh := y + h - ly
	s.box(x, ly, w, lh, "待审队列", stDim)
	line := ly + 1
	n := 0
	for rows.Next() {
		var id, created int64
		var typ, title, author string
		if rows.Scan(&id, &typ, &title, &created, &author) != nil {
			continue
		}
		if line >= ly+lh-1 {
			break
		}
		s.put(x+2, line, padRight(typ, 6), stDim)
		s.put(x+9, line, truncate(title, w-28), stNone)
		s.put(x+w-16, line, truncate(author, 8), stDim)
		line++
		n++
	}
	if n == 0 {
		s.put(x+2, ly+1, "没有待审内容", stDim)
	}
}

// left 是给数字对齐用的小工具，和 padLeft 不同：这里不截断，纯补空格。
func left(n int64, w int) string {
	s := itoa(int(n))
	for len(s) < w {
		s = " " + s
	}
	return s
}
