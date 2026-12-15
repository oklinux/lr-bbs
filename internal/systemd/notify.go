// Package systemd 做两件事：跟 systemd 说话（sd_notify），以及生成/安装 unit 文件。
// 不引任何外部依赖，systemd 那套协议本身就只有十几行。
package systemd

import (
	"net"
	"os"
	"strconv"
	"sync"
	"time"
)

// Notify 按 sd_notify(3) 给 $NOTIFY_SOCKET 发状态行。
// 不是 systemd 拉起来的进程（没有这个环境变量）时静默返回，
// 所以在终端里手跑 lr-bbs serve 也不会因为"没人收"而报错。
func Notify(state string) {
	sock := os.Getenv("NOTIFY_SOCKET")
	if sock == "" || state == "" {
		return
	}
	conn, err := net.Dial("unixgram", sock)
	if err != nil {
		return
	}
	defer conn.Close()
	_, _ = conn.Write([]byte(state))
}

// Abstract 判断 socket 是否在抽象命名空间（Linux 上 @ 开头）。
// net 包自己认 @ 前缀，这里只是留着给日志和测试看。
func Abstract(sock string) bool { return len(sock) > 0 && sock[0] == '@' }

// Ready 告诉 systemd：端口已经监听了，可以对外服务。
// 带上 MAINPID，unit 里不必再写猜测 pid 的逻辑。
func Ready() {
	Notify("READY=1\nMAINPID=" + strconv.Itoa(os.Getpid()))
}

// Stopping 告诉 systemd：开始收尾了，别急着 SIGKILL。
func Stopping() { Notify("STOPPING=1") }

// Watchdog 若 unit 配了 WatchdogSec（systemd 会传 $WATCHDOG_USEC），
// 就按三分之一的周期报活；没配就返回一个空的 stop。
// 挂住不报活会被 systemd 直接重启，这对"卡死但没崩"的进程正好。
func Watchdog() (stop func()) {
	usec := os.Getenv("WATCHDOG_USEC")
	if usec == "" {
		return func() {}
	}
	n, err := strconv.ParseInt(usec, 10, 64)
	if err != nil || n <= 0 {
		return func() {}
	}
	d := time.Duration(n/3) * time.Microsecond
	if d < time.Second {
		d = time.Second
	}
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(d)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				Notify("WATCHDOG=1")
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(done) }) }
}
