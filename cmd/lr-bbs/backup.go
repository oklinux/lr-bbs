package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"lr-bbs/internal/backup"
	"lr-bbs/internal/config"
	"lr-bbs/internal/store"
)

// backupCmd 处理 `lr-bbs backup [weekly|monthly|status]`。
// 不带参数默认做一份周备份；status 只看看目录里那两个包是什么时候的。
func backupCmd(cfg config.Config, confPath string, args []string) {
	dir := backupDir(cfg)

	if len(args) > 0 && args[0] == "status" {
		fmt.Printf("备份目录：%s\n", dir)
		for _, kind := range []string{backup.KindWeekly, backup.KindMonthly} {
			p := filepath.Join(dir, backup.FileName(kind))
			fi, err := os.Stat(p)
			if err != nil {
				fmt.Printf("  %-8s 还没有\n", kind)
				continue
			}
			next := "已到期"
			if !backup.Due(kind, dir, time.Now()) {
				next = "未到期（按需覆盖）"
			}
			fmt.Printf("  %-8s %s  %s  %s\n", kind, p, fi.ModTime().Format("2006-01-02 15:04"), next)
			_ = fi
		}
		return
	}

	kind := backup.KindWeekly
	if len(args) > 0 {
		kind = args[0]
	}
	if kind != backup.KindWeekly && kind != backup.KindMonthly {
		fmt.Fprintln(os.Stderr, "用法: lr-bbs backup [weekly|monthly|status]")
		os.Exit(2)
	}

	st, err := store.Open(cfg.DB)
	if err != nil {
		fmt.Fprintln(os.Stderr, "打开数据库失败:", err)
		os.Exit(1)
	}
	defer st.Close()

	p, err := backup.Create(st.DB, backup.Options{
		DBPath:    cfg.DB,
		UploadDir: cfg.Upload,
		ConfPath:  confPath,
		Dir:       dir,
		SiteName:  cfg.SiteName,
		Kind:      kind,
		Now:       time.Now(),
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "备份失败:", err)
		os.Exit(1)
	}
	fi, _ := os.Stat(p)
	fmt.Printf("已生成 %s（%d KB）\n", p, fi.Size()/1024)
}

// backupDir 定了 backup_dir 就用它；没定就放在库文件旁边的 backup/，
// 就地跑的时候不用去动 /var/backups。
func backupDir(cfg config.Config) string {
	if cfg.BackupDir != "" {
		return cfg.BackupDir
	}
	return filepath.Join(filepath.Dir(cfg.DB), "backup")
}
