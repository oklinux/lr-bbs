package tui

import (
	"errors"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/sys/unix"
)

// 终端封装：raw 模式、窗口尺寸、按键读取。
// 全部走 x/sys/unix 的 ioctl，不引 x/term，go.mod 不再多一个依赖。

type term struct {
	f   *os.File
	old *unix.Termios
}

func openTerm() (*term, error) {
	t := &term{f: os.Stdin}
	fd := t.f.Fd()
	if !isatty(fd) {
		return nil, errors.New("当前不是终端（stdin 不是 tty），交互式后台必须在终端里跑")
	}
	old, err := unix.IoctlGetTermios(int(fd), unix.TCGETS)
	if err != nil {
		return nil, err
	}
	t.old = old
	raw := *old
	// 关掉行缓冲、回显、信号键：Ctrl-C 由我们自己当按键处理，和 nano 一致
	raw.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP |
		unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
	raw.Oflag &^= unix.OPOST
	raw.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	raw.Cflag &^= unix.CSIZE | unix.PARENB
	raw.Cflag |= unix.CS8
	raw.Cc[unix.VMIN] = 1
	raw.Cc[unix.VTIME] = 0
	if err := unix.IoctlSetTermios(int(fd), unix.TCSETS, &raw); err != nil {
		return nil, err
	}
	return t, nil
}

func isatty(fd uintptr) bool {
	_, err := unix.IoctlGetTermios(int(fd), unix.TCGETS)
	return err == nil
}

func (t *term) size() (w, h int) {
	ws, err := unix.IoctlGetWinsize(int(t.f.Fd()), unix.TIOCGWINSZ)
	if err != nil || ws.Col == 0 || ws.Row == 0 {
		return 80, 24
	}
	return int(ws.Col), int(ws.Row)
}

// 进备用屏、藏光标。退出时 restore 原样还回去。
func (t *term) enter() {
	os.Stdout.WriteString("\x1b[?1049h\x1b[?25l\x1b[2J\x1b[H")
}

func (t *term) restore() {
	if t.old != nil {
		unix.IoctlSetTermios(int(t.f.Fd()), unix.TCSETS, t.old)
		t.old = nil
	}
	os.Stdout.WriteString("\x1b[0m\x1b[?25h\x1b[?1049l")
}

func (t *term) write(s string) { os.Stdout.WriteString(s) }

type keyKind int

const (
	keyRune keyKind = iota
	keyEnter
	keyEsc
	keyBackspace
	keyTab
	keyUp
	keyDown
	keyLeft
	keyRight
	keyPgUp
	keyPgDn
	keyHome
	keyEnd
	keyDelete
	keyCtrlC
	keyCtrlD
	keyCtrlL
	keyCtrlS
	keyCtrlG
	keyCtrlX
	keyResize
	keyEOF
)

type keyEvent struct {
	kind keyKind
	r    rune
}

// 读一个按键。方向键、功能键是 ESC 序列，靠读到 '[' 还是别的来分辨。
func (t *term) readKey() keyEvent {
	var b [1]byte
	if _, err := t.f.Read(b[:]); err != nil {
		return keyEvent{kind: keyEOF}
	}
	c := b[0]
	switch c {
	case 0x03:
		return keyEvent{kind: keyCtrlC}
	case 0x18:
		return keyEvent{kind: keyCtrlX}
	case 0x04:
		return keyEvent{kind: keyCtrlD}
	case 0x0c:
		return keyEvent{kind: keyCtrlL}
	case 0x13:
		return keyEvent{kind: keyCtrlS}
	case 0x07:
		return keyEvent{kind: keyCtrlG}
	case 0x09:
		return keyEvent{kind: keyTab}
	case 0x0d, 0x0a:
		return keyEvent{kind: keyEnter}
	case 0x7f, 0x08:
		return keyEvent{kind: keyBackspace}
	case 0x1b:
		return t.readEsc()
	}
	if c < 0x20 {
		return keyEvent{kind: keyRune, r: rune(c)}
	}
	// UTF-8 多字节：按首字节算长度补齐
	n := 0
	switch {
	case c >= 0xf0:
		n = 3
	case c >= 0xe0:
		n = 2
	case c >= 0xc0:
		n = 1
	}
	buf := []byte{c}
	for i := 0; i < n; i++ {
		var nb [1]byte
		if _, err := t.f.Read(nb[:]); err != nil {
			break
		}
		buf = append(buf, nb[0])
	}
	rs := []rune(string(buf))
	if len(rs) == 0 {
		return keyEvent{kind: keyRune, r: '?'}
	}
	return keyEvent{kind: keyRune, r: rs[0]}
}

func (t *term) readEsc() keyEvent {
	// ESC 后面紧跟 '[' 或 'O' 才是序列；单独一个 ESC 就是 Esc 键。
	// 用 select+超时区分：真按 ESC 时后面不会有字节。
	fd := int(t.f.Fd())
	var b [1]byte
	if !readWithTimeout(fd, b[:], 30) {
		return keyEvent{kind: keyEsc}
	}
	if b[0] != '[' && b[0] != 'O' {
		return keyEvent{kind: keyEsc}
	}
	var seq [2]byte
	if !readWithTimeout(fd, seq[:1], 30) {
		return keyEvent{kind: keyEsc}
	}
	switch seq[0] {
	case 'A':
		return keyEvent{kind: keyUp}
	case 'B':
		return keyEvent{kind: keyDown}
	case 'C':
		return keyEvent{kind: keyRight}
	case 'D':
		return keyEvent{kind: keyLeft}
	case 'H':
		return keyEvent{kind: keyHome}
	case 'F':
		return keyEvent{kind: keyEnd}
	case 'Z':
		return keyEvent{kind: keyTab} // Shift-Tab 当上一个页签用
	}
	// 带参数的：ESC [ 5 ~ / 6 ~ / 3 ~
	if !readWithTimeout(fd, seq[1:], 30) {
		return keyEvent{kind: keyEsc}
	}
	switch seq[1] {
	case '~':
		switch seq[0] {
		case '5':
			return keyEvent{kind: keyPgUp}
		case '6':
			return keyEvent{kind: keyPgDn}
		case '3':
			return keyEvent{kind: keyDelete}
		case '1', '7':
			return keyEvent{kind: keyHome}
		case '4', '8':
			return keyEvent{kind: keyEnd}
		}
	}
	return keyEvent{kind: keyEsc}
}

func readWithTimeout(fd int, buf []byte, ms int) bool {
	tv := unix.NsecToTimeval(int64(ms) * 1e6)
	var set unix.FdSet
	set.Set(fd)
	n, err := unix.Select(fd+1, &set, nil, nil, &tv)
	if err != nil || n == 0 {
		return false
	}
	got, err := unix.Read(fd, buf)
	return err == nil && got > 0
}

// 窗口变化与外部终止信号。SIGTERM 时必须先还原终端再退，否则用户 shell 会留在 raw。
func (t *term) watch() (<-chan keyEvent, func()) {
	ch := make(chan keyEvent, 4)
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)

	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-winch:
				select {
				case ch <- keyEvent{kind: keyResize}:
				default:
				}
			case <-quit:
				select {
				case ch <- keyEvent{kind: keyEOF}:
				default:
				}
			case <-stop:
				return
			}
		}
	}()
	return ch, func() {
		signal.Stop(winch)
		signal.Stop(quit)
		close(stop)
	}
}
