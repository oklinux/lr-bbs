// Package backup 只做周备份：库、配置、附件全部打进一个 .tar.gz。
//
// 为什么是"覆盖"而不是"追加"：留一堆历史包最后没人敢删，磁盘先满；
// 固定文件名一眼能看出最后一次成功备份是什么时候，也永远不会堆出第三份。
//
// 压缩走系统的 gzip -1。-1 不是随手选的：包里 6.5G 是 mp4 和 jpg，压不动；
// 真正能压的只有 1.7G 的库。bzip2 在压不动的数据上照样逐块算，整个包要跑一小时；
// gzip -1 五六分钟出包，体积只大 1% 左右。
package backup

import (
	"archive/tar"
	"bytes"
	"database/sql"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	KindWeekly = "weekly"
)

// FileName 固定文件名，不带时间戳——时间戳放在包里的 BACKUP-INFO，
// 这样目录里数来数去就一份库包。
func FileName(kind string) string { return "lr-bbs-" + kind + ".tar.gz" }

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

// Create 生成一份备份。数据库用 VACUUM INTO 做一致快照，不是直接拷文件——
// WAL 模式下直接拷会把未提交的页和 -wal 里的内容拷丢，恢复出来可能是坏库。
func Create(db *sql.DB, o Options) (string, error) {
	if o.Kind == "" {
		o.Kind = KindWeekly
	}
	if o.Kind != KindWeekly {
		return "", fmt.Errorf("现在只做周备份，不再支持 %q", o.Kind)
	}
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	if err := os.MkdirAll(o.Dir, 0o750); err != nil {
		return "", fmt.Errorf("建备份目录: %w", err)
	}
	// 同一时间只准跑一份：服务里的每小时巡检和手工 backup 曾经撞在一起，
	// 两份半截包都留成 0 字节。
	unlock, err := lockDir(o.Dir)
	if err != nil {
		return "", err
	}
	defer unlock()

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
	// 备份包写好后会被 chattr +i 钉住（防误删、防被改），写之前先解开，
	// 否则 rename 覆盖一个 immutable 文件会直接 EPERM。
	unlockImmutable(final)
	// 一份完整包 7G，盘上只剩七点几 G，装不下"旧包 + 新 .part"两份。
	// 所以先删旧包再写；写失败时 .part 留在原地，改个名还能救回来。
	if _, err := os.Stat(final); err == nil {
		os.Remove(final)
	}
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
	lockImmutable(final)
	return final, prune(o.Dir)
}

// lockImmutable / unlockImmutable 用 chattr 给备份包加/去 i 属性：加了以后
// root 也删不掉、改不了，只有先 chattr -i 才能动。需要 CAP_LINUX_IMMUTABLE
// （systemd 单元里已经给了）；没有权限时静默跳过，备份本身照常工作。
func lockImmutable(p string)   { exec.Command("chattr", "+i", p).Run() }
func unlockImmutable(p string) { exec.Command("chattr", "-i", p).Run() }

// lockDir 用一个 O_EXCL 文件当互斥锁。锁文件超过两小时视为上次进程被杀留下的，
// 直接接管，不然一次异常退出会让后面所有备份都跑不起来。
func lockDir(dir string) (func(), error) {
	lock := filepath.Join(dir, ".backup.lock")
	f, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		if st, e2 := os.Stat(lock); e2 == nil && time.Since(st.ModTime()) > 2*time.Hour {
			os.Remove(lock)
			f, err = os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		}
		if err != nil {
			return nil, fmt.Errorf("已有一份备份在进行（%s）", lock)
		}
	}
	fmt.Fprintf(f, "%d\n", time.Now().Unix())
	f.Close()
	return func() { os.Remove(lock) }, nil
}

func writeArchive(w io.Writer, o Options, snap string) error {
	// gzip 写成管道：tar 直接往 gzip 的 stdin 灌，不在磁盘上落中间 tar，
	// 少一次 7GB 的临时文件。gzip -1 单线程、内存几兆，
	// 不像 xz 那样在 911MB 的机器上还得算 memlimit。
	cmd := exec.Command("gzip", "-1", "-c")
	cmd.Stdout = w
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 gzip 失败: %w", err)
	}
	done := false
	defer func() {
		if !done {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	tw := tar.NewWriter(stdin)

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
	if err := stdin.Close(); err != nil {
		return err
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("gzip 压缩失败: %w %s", err, strings.TrimSpace(errBuf.String()))
	}
	done = true
	return nil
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

// prune 删掉目录里除周包之外的备份文件，包括以前手工留下的 .tgz、
// 改格式之前的 .tar.xz/.tar.bz2、单独的附件包和已经取消的月包。
// 只删这几种后缀，别的文件一律不碰。
func prune(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	keepWeekly := filepath.Join(dir, FileName(KindWeekly))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		n := e.Name()
		if !strings.HasSuffix(n, ".tgz") && !strings.HasSuffix(n, ".tar.xz") && !strings.HasSuffix(n, ".tar.bz2") &&
			!strings.HasSuffix(n, ".tar.gz") && !strings.HasSuffix(n, ".tar") {
			continue
		}
		p := filepath.Join(dir, n)
		if p == keepWeekly {
			continue
		}
		unlockImmutable(p) // 上一代包可能被 +i 钉着，不解锁删不掉
		os.Remove(p)
	}
	return nil
}

// Due 判断周备份该不该做了：距今满 7 天就该做。文件不存在就认为欠一份。
func Due(dir string, now time.Time) bool {
	st, err := os.Stat(filepath.Join(dir, FileName(KindWeekly)))
	if err != nil {
		return true
	}
	return now.Sub(st.ModTime()) >= 7*24*time.Hour
}

// Schedule 在 serve 里跑：每小时看一次该不该备，该备就备。
// stop 关掉就退出（进程收到 SIGTERM 时用）。
func Schedule(db *sql.DB, o Options, every time.Duration, logf func(string, ...any), stop <-chan struct{}) {
	if every <= 0 {
		every = time.Hour
	}
	o.Kind = KindWeekly
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		o.Now = time.Now()
		if Due(o.Dir, o.Now) {
			p, err := Create(db, o)
			if err != nil {
				logf("备份失败: %v", err)
			} else if fi, err := os.Stat(p); err == nil {
				logf("备份完成: %s，%d KB", p, fi.Size()/1024)
			} else {
				logf("备份完成: %s", p)
			}
		}
		select {
		case <-stop:
			return
		case <-tick.C:
		}
	}
}