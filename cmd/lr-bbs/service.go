package main

import (
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"lr-bbs/internal/config"
	"lr-bbs/internal/systemd"
)

const unitDir = "/etc/systemd/system"

// serviceCmd 管 systemd：打印 unit、安装、卸载、看状态。
// 不做"生成一个模板让别人手改"这种事——现场路径一改就错，
// 这里直接按当前二进制位置和当前配置算出来。
func serviceCmd(cfg config.Config, args []string) {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(`用法: lr-bbs service <print|install|uninstall|status> [选项]

  print      把 unit 内容打到标准输出，不写盘
  install    写 /etc/systemd/system、daemon-reload、enable、启动（要 root）
  uninstall  停服务、取消开机自启、删 unit（要 root）
  status     systemctl status 一眼看状态

选项:
  -dir string       工作目录，默认当前目录（配置里的相对路径都相对它）
  -name string      unit 名，默认 lr-bbs
  -user string      运行用户，默认不写（跟随 systemd，通常是 root）
  -watchdog int     看门狗秒数，0 表示不开
  -no-start         只安装，不启动
  -dry-run          只打印要执行的动作
`)
		return
	}

	action := args[0]
	fs := flag.NewFlagSet("service", flag.ExitOnError)
	dir := fs.String("dir", "", "工作目录，默认当前目录")
	name := fs.String("name", "lr-bbs", "unit 名")
	user := fs.String("user", "", "运行用户，空表示跟随启动者")
	watchdog := fs.Int("watchdog", 0, "看门狗秒数，0 关闭")
	noStart := fs.Bool("no-start", false, "只安装不启动")
	dry := fs.Bool("dry-run", false, "只打印动作不执行")
	_ = fs.Parse(args[1:])

	workdir := *dir
	if workdir == "" {
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintln(os.Stderr, "取不到当前目录:", err)
			os.Exit(1)
		}
		workdir = wd
	}
	workdir, err := filepath.Abs(workdir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "工作目录不合法:", err)
		os.Exit(1)
	}

	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "取不到自身路径:", err)
		os.Exit(1)
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}

	opts := systemd.UnitOptions{
		Name:        *name,
		Exe:         exe,
		WorkDir:     workdir,
		User:        *user,
		SiteName:    cfg.SiteName,
		ReadPaths:   writablePaths(cfg, workdir),
		WatchdogSec: *watchdog,
		BindLow:     bindsLowPort(cfg),
	}
	unit, err := opts.Render()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	switch action {
	case "print":
		fmt.Print(unit)
		return

	case "install":
		if !*dry {
			needRoot()
		}
		path := filepath.Join(unitDir, opts.Name+".service")
		old, readErr := os.ReadFile(path)
		changed := readErr != nil || string(old) != unit

		if changed {
			if *dry {
				fmt.Printf("[dry-run] 写入 %s：\n%s\n", path, unit)
			} else {
				if err := os.WriteFile(path, []byte(unit), 0o644); err != nil {
					fmt.Fprintln(os.Stderr, "写 unit 失败:", err)
					os.Exit(1)
				}
				fmt.Printf("已写入 %s\n", path)
			}
		} else {
			fmt.Printf("%s 内容没变，不重写\n", path)
		}

		run(*dry, "systemctl", "daemon-reload")
		run(*dry, "systemctl", "enable", opts.Name+".service")

		wasActive := isActive(opts.Name)
		if *noStart {
			fmt.Printf("已安装（未启动）。手动起：systemctl start %s\n", opts.Name)
			return
		}
		if wasActive && changed {
			// unit 变了才需要重启，否则 restart 会平白断一次服务
			run(*dry, "systemctl", "restart", opts.Name+".service")
		} else if !wasActive {
			run(*dry, "systemctl", "start", opts.Name+".service")
		}
		if *dry {
			fmt.Println("[dry-run] 结束，实际执行会把服务拉起来")
			return
		}
		fmt.Printf("服务已在跑。看状态：systemctl status %s / 看日志：journalctl -u %s -f\n", opts.Name, opts.Name)

	case "uninstall":
		if !*dry {
			needRoot()
		}
		run(*dry, "systemctl", "stop", opts.Name+".service")
		run(*dry, "systemctl", "disable", opts.Name+".service")
		path := filepath.Join(unitDir, opts.Name+".service")
		if *dry {
			fmt.Println("[dry-run] 删除", path)
		} else if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			fmt.Fprintln(os.Stderr, "删 unit 失败:", err)
			os.Exit(1)
		} else {
			fmt.Println("已删除", path)
		}
		run(*dry, "systemctl", "daemon-reload")
		fmt.Println("注意：程序目录、数据库、配置都没动，只撤了服务注册。")

	case "status":
		c := exec.Command("systemctl", "status", "--no-pager", "-l", opts.Name+".service")
		c.Stdout = os.Stdout
		c.Stderr = os.Stderr
		_ = c.Run()

	default:
		fmt.Fprintf(os.Stderr, "不认识的子命令 %q，可用: print / install / uninstall / status\n", action)
		os.Exit(2)
	}
}

// writablePaths 算出工作目录之外还得能写的目录：
// 库、附件、会话密钥可能在配置里指到别处，tls=auto 还要写 data/certs。
// 这些不列进 ReadWritePaths，ProtectSystem=full 一开就会写失败。
func writablePaths(cfg config.Config, workdir string) []string {
	abs := func(p string) string {
		if p == "" {
			return ""
		}
		if filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(workdir, p)
	}
	var out []string
	for _, p := range []string{abs(cfg.DB), abs(cfg.Upload), abs(cfg.SessionKey)} {
		if p != "" {
			out = append(out, filepath.Dir(p))
		}
	}
	if cfg.TLSMode == "auto" {
		out = append(out, filepath.Join(workdir, "data", "certs"))
	}
	return out
}

// bindsLowPort 判断是否需要 <1024 端口；非 root 跑的时候 unit 里要补 capability。
func bindsLowPort(cfg config.Config) bool {
	addr := cfg.Listen
	if cfg.TLSMode == "file" || cfg.TLSMode == "auto" {
		return portBelow1024(addr) || portBelow1024(cfg.ListenTLS)
	}
	return portBelow1024(addr)
}

func portBelow1024(addr string) bool {
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	n, err := strconv.Atoi(p)
	return err == nil && n > 0 && n < 1024
}

func needRoot() {
	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "写 /etc/systemd/system 需要 root，用 sudo 或切到 root 再跑")
		os.Exit(1)
	}
}

func isActive(name string) bool {
	return exec.Command("systemctl", "is-active", "--quiet", name+".service").Run() == nil
}

// run 执行一条命令并把输出接过去；失败就退出，别留下半装状态。
func run(dry bool, prog string, args ...string) {
	line := prog + " " + strings.Join(args, " ")
	if dry {
		fmt.Println("[dry-run]", line)
		return
	}
	fmt.Println("$", line)
	c := exec.Command(prog, args...)
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	if err := c.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "%s 失败: %v\n", line, err)
		os.Exit(1)
	}
}