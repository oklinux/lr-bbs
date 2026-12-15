package systemd

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// UnitOptions 生成一个 Type=notify 的 unit。
// 之所以不直接给一个写死的模板文件，是因为工作目录、可执行文件路径、
// 可写目录都取决于现场部署，写死必然要用户手改，手改就容易漏。
type UnitOptions struct {
	Name      string   // unit 文件名（不含 .service），默认 lr-bbs
	Exe       string   // 二进制的绝对路径
	WorkDir   string   // WorkingDirectory，配置里的相对路径都相对它
	User      string   // 指定运行用户；空表示跟启动 systemd 的一样（通常 root）
	SiteName  string   // 只出现在 Description 里
	ExtraArgs []string // 追加到 serve 后面的参数
	// ReadPaths 是工作目录之外还需要写的目录（库、附件、证书可能在别处）
	ReadPaths []string
	// WatchdogSec 大于 0 就开看门狗，进程得靠 sd_notify 定时报活
	WatchdogSec int
	// BindLow 表示要监听 80/443；非 root 用户时补 CAP_NET_BIND_SERVICE
	BindLow bool
}

func (o *UnitOptions) normalize() error {
	if o.Name == "" {
		o.Name = "lr-bbs"
	}
	if strings.ContainsAny(o.Name, "/ \t") {
		return fmt.Errorf("unit 名不能带空格或斜杠: %q", o.Name)
	}
	if o.Exe == "" {
		return fmt.Errorf("缺少可执行文件路径")
	}
	if !filepath.IsAbs(o.Exe) {
		return fmt.Errorf("可执行文件路径必须是绝对路径: %s", o.Exe)
	}
	if o.WorkDir == "" {
		o.WorkDir = filepath.Dir(o.Exe)
	}
	if !filepath.IsAbs(o.WorkDir) {
		return fmt.Errorf("工作目录必须是绝对路径: %s", o.WorkDir)
	}
	return nil
}

// writableDirs 把工作目录之外的额外可写目录收敛成一行 ReadWritePaths。
// 已经落在工作目录里的目录没必要重复列，systemd 会去重但读起来吵。
func (o *UnitOptions) writableDirs() []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range o.ReadPaths {
		if p == "" {
			continue
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			continue
		}
		if abs == o.WorkDir || strings.HasPrefix(abs, o.WorkDir+"/") {
			continue
		}
		if seen[abs] {
			continue
		}
		seen[abs] = true
		out = append(out, abs)
	}
	sort.Strings(out)
	return out
}

// Render 生成 unit 正文。Type=notify 而不是 simple：
// simple 的话 systemd 在进程刚 fork 完就认为起来了，端口可能还没监听，
// 紧接着的服务（或探活）会打空；notify 是等进程自己喊 READY=1。
func (o *UnitOptions) Render() (string, error) {
	if err := o.normalize(); err != nil {
		return "", err
	}
	desc := "lr-bbs 站点服务"
	if o.SiteName != "" {
		desc = o.SiteName + "（lr-bbs）"
	}
	exec := quoteArg(o.Exe)
	for _, a := range o.ExtraArgs {
		exec += " " + quoteArg(a)
	}
	exec += " serve"

	var b strings.Builder
	b.WriteString("[Unit]\n")
	b.WriteString("Description=" + desc + "\n")
	b.WriteString("After=network-online.target\n")
	b.WriteString("Wants=network-online.target\n")
	b.WriteString("\n[Service]\n")
	b.WriteString("Type=notify\n")
	b.WriteString("NotifyAccess=main\n")
	b.WriteString("WorkingDirectory=" + quoteArg(o.WorkDir) + "\n")
	b.WriteString("ExecStart=" + exec + "\n")
	b.WriteString("Restart=on-failure\n")
	b.WriteString("RestartSec=3s\n")
	// 收到 SIGTERM 后进程会把在处理的请求做完、把 WAL checkpoint 掉再退
	b.WriteString("KillSignal=SIGTERM\n")
	b.WriteString("TimeoutStopSec=20s\n")
	if o.WatchdogSec > 0 {
		b.WriteString(fmt.Sprintf("WatchdogSec=%ds\n", o.WatchdogSec))
	}
	if o.User != "" {
		b.WriteString("User=" + o.User + "\n")
		b.WriteString("Group=" + o.User + "\n")
		if o.BindLow {
			b.WriteString("AmbientCapabilities=CAP_NET_BIND_SERVICE\n")
			b.WriteString("CapabilityBoundingSet=CAP_NET_BIND_SERVICE\n")
		}
	}
	b.WriteString("NoNewPrivileges=true\n")
	// full：/usr 与启动文件只读，/etc 只读，/root /home 不动（程序常装在这下面）
	b.WriteString("ProtectSystem=full\n")
	b.WriteString("PrivateTmp=true\n")
	b.WriteString("LimitNOFILE=65535\n")
	if dirs := o.writableDirs(); len(dirs) > 0 {
		b.WriteString("ReadWritePaths=" + strings.Join(dirs, " ") + "\n")
	}
	b.WriteString("\n[Install]\n")
	b.WriteString("WantedBy=multi-user.target\n")
	return b.String(), nil
}

// quoteArg 给含空白的路径加引号，systemd 认双引号。
func quoteArg(s string) string {
	if s == "" {
		return `""`
	}
	if strings.ContainsAny(s, " \t") {
		return `"` + s + `"`
	}
	return s
}
