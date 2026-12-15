package tui

// 终端里对齐中文全靠这里：东亚宽字符占两格，组合符不占格。
// 标准库没有 wcwidth，自己按区间判一遍，够用就行。

func runeWidth(r rune) int {
	switch {
	case r == 0:
		return 0
	case r < 32 || (r >= 0x7f && r < 0xa0):
		return 0
	case r >= 0x0300 && r <= 0x036f: // 组合用变音符
		return 0
	case r >= 0x1100 && r <= 0x115f: // 谚文字母
		return 2
	case r >= 0x2e80 && r <= 0x303e: // 中日韩部首、标点
		return 2
	case r >= 0x3041 && r <= 0x33ff: // 假名、注音、兼容字符
		return 2
	case r >= 0x3400 && r <= 0x4dbf: // 扩展 A
		return 2
	case r >= 0x4e00 && r <= 0x9fff: // 基本汉字
		return 2
	case r >= 0xa000 && r <= 0xa4cf: // 彝文
		return 2
	case r >= 0xac00 && r <= 0xd7a3: // 谚文音节
		return 2
	case r >= 0xf900 && r <= 0xfaff: // 兼容汉字
		return 2
	case r >= 0xfe30 && r <= 0xfe6f: // 兼容标点
		return 2
	case r >= 0xff00 && r <= 0xff60: // 全角
		return 2
	case r >= 0xffe0 && r <= 0xffe6:
		return 2
	case r >= 0x1f300 && r <= 0x1f64f: // emoji
		return 2
	case r >= 0x1f900 && r <= 0x1f9ff:
		return 2
	case r >= 0x20000 && r <= 0x3fffd: // 扩展 B 以后
		return 2
	}
	return 1
}

func strWidth(s string) int {
	w := 0
	for _, r := range s {
		w += runeWidth(r)
	}
	return w
}

// 按显示宽度截断，超出补省略号（省略号本身也是宽字符，所以要留位置）。
func truncate(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if strWidth(s) <= max {
		return s
	}
	w := 0
	var b []rune
	for _, r := range s {
		rw := runeWidth(r)
		if w+rw > max-1 {
			break
		}
		b = append(b, r)
		w += rw
	}
	return string(b) + "…"
}

// 右侧补空格到指定显示宽度。
func padRight(s string, max int) string {
	w := strWidth(s)
	if w >= max {
		return truncate(s, max)
	}
	out := s
	for i := w; i < max; i++ {
		out += " "
	}
	return out
}

// 数字靠右。
func padLeft(s string, max int) string {
	w := strWidth(s)
	if w >= max {
		return truncate(s, max)
	}
	out := ""
	for i := w; i < max; i++ {
		out += " "
	}
	return out + s
}
