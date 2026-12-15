package tui

import (
	"fmt"
	"strings"
)

// 样式位。渲染时按位拼 SGR，相邻同风格的字符合并输出，减少转义体积。
type style uint8

const (
	stNone style = 0
	stBold style = 1 << iota
	stDim
	stReverse
	stAccent // 蓝底白字，用在标题栏与选中行
	stWarn   // 黄
	stDanger // 红
	stOK     // 绿
)

type cell struct {
	r  rune
	st style
	// 宽字符的右半格：占位但不出字，避免把一个汉字劈成两半
	cont bool
}

// screen 是一块字符矩阵。先写到矩阵再整帧输出，中文宽度和对齐就不会错。
type screen struct {
	w, h int
	buf  []cell
}

func newScreen(w, h int) *screen {
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	s := &screen{w: w, h: h, buf: make([]cell, w*h)}
	for i := range s.buf {
		s.buf[i] = cell{r: ' '}
	}
	return s
}

func (s *screen) at(x, y int) *cell {
	if x < 0 || y < 0 || x >= s.w || y >= s.h {
		return nil
	}
	return &s.buf[y*s.w+x]
}

// put 写一串文本，超出宽度自动截断，不换行（换行由调用方负责）。
func (s *screen) put(x, y int, text string, st style) int {
	if y < 0 || y >= s.h {
		return x
	}
	cx := x
	for _, r := range text {
		rw := runeWidth(r)
		if rw == 0 {
			continue
		}
		if cx+rw > s.w {
			break
		}
		if c := s.at(cx, y); c != nil {
			*c = cell{r: r, st: st}
		}
		if rw == 2 {
			if c := s.at(cx+1, y); c != nil {
				*c = cell{r: 0, st: st, cont: true}
			}
		}
		cx += rw
	}
	return cx
}

// putClip 在 [x0,x1) 区间内写文本，超出部分截断并补省略号。
func (s *screen) putClip(x, y, w int, text string, st style) {
	s.put(x, y, padRight(truncate(text, w), w), st)
}

func (s *screen) fill(x, y, w, h int, ch rune, st style) {
	for j := y; j < y+h; j++ {
		for i := x; i < x+w; i++ {
			if c := s.at(i, j); c != nil {
				if ch == ' ' {
					*c = cell{r: ' ', st: st}
				} else {
					*c = cell{r: ch, st: st}
				}
			}
		}
	}
}

// box 画一个带标题的框。标题反色贴在左上边框上，像 tmux 的 pane 标题。
func (s *screen) box(x, y, w, h int, title string, st style) {
	if w < 2 || h < 2 {
		return
	}
	s.put(x, y, "┌"+strings.Repeat("─", w-2)+"┐", st)
	for j := y + 1; j < y+h-1; j++ {
		s.put(x, j, "│", st)
		s.put(x+w-1, j, "│", st)
	}
	s.put(x, y+h-1, "└"+strings.Repeat("─", w-2)+"┘", st)
	if title != "" {
		t := " " + title + " "
		if strWidth(t) > w-2 {
			t = truncate(t, w-2)
		}
		s.put(x+1, y, t, st|stReverse)
	}
}

func (s *screen) hline(x, y, w int, st style) {
	for i := 0; i < w; i++ {
		s.put(x+i, y, "─", st)
	}
}

// 把矩阵拼成一次输出。整帧重绘 + 行首定位，比 diff 简单，也不会残留。
func (s *screen) render() string {
	var b strings.Builder
	b.Grow(s.w * s.h * 2)
	b.WriteString("\x1b[H")
	for y := 0; y < s.h; y++ {
		var cur style = 255
		for x := 0; x < s.w; x++ {
			c := s.buf[y*s.w+x]
			if c.cont {
				continue
			}
			if c.st != cur {
				b.WriteString("\x1b[0m")
				b.WriteString(sgr(c.st))
				cur = c.st
			}
			if c.r == 0 {
				b.WriteRune(' ')
			} else {
				b.WriteRune(c.r)
			}
		}
		b.WriteString("\x1b[0m\x1b[K")
		if y != s.h-1 {
			b.WriteString("\r\n")
		}
	}
	return b.String()
}

func sgr(st style) string {
	var p []string
	if st&stBold != 0 {
		p = append(p, "1")
	}
	if st&stDim != 0 {
		p = append(p, "2")
	}
	if st&stReverse != 0 {
		p = append(p, "7")
	}
	switch {
	case st&stAccent != 0:
		p = append(p, "44", "97")
	case st&stDanger != 0:
		p = append(p, "31")
	case st&stWarn != 0:
		p = append(p, "33")
	case st&stOK != 0:
		p = append(p, "32")
	}
	if len(p) == 0 {
		return ""
	}
	return "\x1b[" + strings.Join(p, ";") + "m"
}

func itoa(n int) string { return fmt.Sprintf("%d", n) }
