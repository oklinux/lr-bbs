// Package backup 做周/月两档备份，目录里永远只留两个 .tgz。
//
// 为什么是"覆盖"而不是"追加"：站点数据量不大，留一堆历史包最后没人敢删，
// 磁盘先满；固定两个名字（lr-bbs-weekly.tgz / lr-bbs-monthly.tgz）一眼能看出
// 最后一次成功备份是什么时候，也永远不会堆出第三份。
package backup

import (
	"archive/tar"
	"compress/gzip"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	KindWeekly  = "weekly"
	KindMonthly = "monthly"
)

// FileName 固定文件名，不带时间戳——时间戳放在包里的 BACKUP-INFO，
// 这样目录里数来数去就两份。
func FileName(kind string) string { return "lr-bbs-" + kind + ".tgz" }

// Options 是一次备份需要的现场信息。
type Options struct {
	DBPath    string // 库文件路径，只用于写进 INFO 和判断
	UploadDir string // 附件目录，整个打进包里
	ConfPath  string // 配置文件，一起进去（恢复时省得猜配置）
	Dir       string // 备份落在哪
	SiteName  string
	Kind      string
	Now       time.Time
}

// Create 生成一份备份，成功后目录里只剩 weekly / monthly 两个 .tgz。
// 数据库用 VACUUM INTO 做一致快照，不是直接拷文件——WAL 模式下直接拷
// 会把未提交的页和 -wal 里的内容拷丢，恢复出来可能是坏库。
func Create(db *sql.DB, o Options) (string, error) {
	if o.Kind != KindWeekly && o.Kind != KindMonthly {
		return "", fmt.Errorf("备份类型只能是 weekly 或 monthly，当前 %q", o.Kind)
	}
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	if err := os.MkdirAll(o.Dir, 0o750); err != nil {
		return "", fmt.Errorf("建备份目录: %w", err)
	}

	tmp, err := os.MkdirTemp(o.Dir, ".snap-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)

	snap := filepath.Join(tmp, "lr-bbs.db")
	// VACUUM INTO 的目标是字符串字面量，路径里有单引号就双写
	q := "VACUUM INTO '" + strings.ReplaceAll(snap, "'", "''") + "'"
	if _, err := db.Exec(q); err != nil {
		return "", fmt.Errorf("快照数据库: %w", err)
	}

	final := filepath.Join(o.Dir, FileName(o.Kind))
	part := final + ".part"
	f, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	if err := writeArchive(f, o, snap); err != nil {
		f.Close()
		os.Remove(part)
		return "", err
	}
	if err := f.Close(); err != nil {
		os.Remove(part)
		return "", err
	}
	// 先写 .part 再 rename：中途失败不会毁掉上一份好的备份
	if err := os.Rename(part, final); err != nil {
		os.Remove(part)
		return "", err
	}
	return final, prune(o.Dir, final)
}

func writeArchive(w io.Writer, o Options, snap string) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)

	info := fmt.Sprintf(`kind=%s
time=%s
site=%s
db=%s
upload=%s
config=%s
`, o.Kind, o.Now.Format(time.RFC3339), o.SiteName, o.DBPath, o.UploadDir, o.ConfPath)
	if err := addBytes(tw, "BACKUP-INFO", []byte(info)); err != nil {
		return err
	}
	if err := addFile(tw, "db/lr-bbs.db", snap); err != nil {
		return err
	}
	if o.ConfPath != "" {
		if _, err := os.Stat(o.ConfPath); err == nil {
			if err := addFile(tw, "config/"+filepath.Base(o.ConfPath), o.ConfPath); err != nil {
				return err
			}
		}
	}
	if o.UploadDir != "" {
		err := filepath.Walk(o.UploadDir, func(p string, fi os.FileInfo, err error) error {
			if err != nil {
				return err // 附件目录读不了就别装作备份成功了
			}
			if fi.IsDir() {
				return nil
			}
			if !fi.Mode().IsRegular() {
				return nil // 符号链接、设备文件一概不打包
			}
			rel, err := filepath.Rel(o.UploadDir, p)
			if err != nil {
				return err
			}
			return addFile(tw, "uploads/"+filepath.ToSlash(rel), p)
		})
		if err != nil {
			return err
		}
	}

	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

func addBytes(tw *tar.Writer, name string, b []byte) error {
	h := &tar.Header{Name: name, Mode: 0o600, Size: int64(len(b)), ModTime: time.Now()}
	if err := tw.WriteHeader(h); err != nil {
		return err
	}
	_, err := tw.Write(b)
	return err
}

func addFile(tw *tar.Writer, name, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	h := &tar.Header{Name: name, Mode: 0o600, Size: fi.Size(), ModTime: fi.ModTime()}
	if err := tw.WriteHeader(h); err != nil {
		return err
	}
	_, err = io.Copy(tw, f)
	return err
}

// prune 删掉目录里除这两个名字之外的 .tgz，包括以前手工留下的。
// 只删 .tgz，别的文件一律不碰。
func prune(dir, keep string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	keepWeekly := filepath.Join(dir, FileName(KindWeekly))
	keepMonthly := filepath.Join(dir, FileName(KindMonthly))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".tgz") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if p == keep || p == keepWeekly || p == keepMonthly {
			continue
		}
		os.Remove(p)
	}
	return nil
}

// Due 判断这份备份该不该做了：周备份看距今是否满 7 天，
// 月备份看是否跨了自然月。文件不存在就认为欠一份。
func Due(kind, dir string, now time.Time) bool {
	st, err := os.Stat(filepath.Join(dir, FileName(kind)))
	if err != nil {
		return true
	}
	if kind == KindWeekly {
		return now.Sub(st.ModTime()) >= 7*24*time.Hour
	}
	last := st.ModTime()
	return last.Year() != now.Year() || last.Month() != now.Month()
}

// Schedule 在 serve 里跑：每小时看一次该不该备，该备就备。
// stop 关掉就退出（进程收到 SIGTERM 时用）。
func Schedule(db *sql.DB, o Options, every time.Duration, logf func(string, ...any), stop <-chan struct{}) {
	if every <= 0 {
		every = time.Hour
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		for _, kind := range []string{KindMonthly, KindWeekly} {
			o.Kind = kind
			o.Now = time.Now()
			if !Due(kind, o.Dir, o.Now) {
				continue
			}
			p, err := Create(db, o)
			if err != nil {
				logf("备份（%s）失败: %v", kind, err)
				continue
			}
			if fi, err := os.Stat(p); err == nil {
				logf("备份（%s）完成: %s，%d KB", kind, p, fi.Size()/1024)
			} else {
				logf("备份（%s）完成: %s", kind, p)
			}
		}
		select {
		case <-stop:
			return
		case <-tick.C:
		}
	}
}
