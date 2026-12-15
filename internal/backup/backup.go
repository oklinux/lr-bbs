// Package backup 做周/月两档备份，目录里永远只留两个 .tar.xz。
//
// 为什么是"覆盖"而不是"追加"：站点数据量不大，留一堆历史包最后没人敢删，
// 磁盘先满；固定两个名字（lr-bbs-weekly.tar.xz / lr-bbs-monthly.tar.xz）一眼能看出
// 最后一次成功备份是什么时候，也永远不会堆出第三份。
//
// 压缩用系统的 xz（-6 -T0），不用 gzip：库里有大段中文正文和 HTML，xz 能把
// 635MB 的 tgz 压到三分之一左右，代价是压的时候 CPU 跑满几分钟。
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
	KindWeekly  = "weekly"
	KindMonthly = "monthly"
	// legacyDir 是 upload 目录下旧站静态归档的子目录名，不参与周月备份。
	legacyDir = "legacy"
)

// FileName 固定文件名，不带时间戳——时间戳放在包里的 BACKUP-INFO，
// 这样目录里数来数去就两份。
func FileName(kind string) string { return "lr-bbs-" + kind + ".tar.xz" }

// FilesName 是旧站附件包的固定名字。它不压缩：里面 3G 是 mp4、2.4G 是 jpg，
// xz 在这些数据上基本不省体积，白烧 CPU。只跟周备份一起更新，月备份不动它。
func FilesName() string { return legacyDir + "-files.tar" }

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
	// 同一时间只准跑一份：服务里的每小时巡检和手工 backup 曾经撞在一起，
	// 两个 xz 抢内存，两份 .part 都留成 0 字节。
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
	// 附件只在周档更新：6.1G，每次重打一到两分钟，没必要月月再来一遍
	if o.Kind == KindWeekly {
		if err := createFilesTar(o); err != nil {
			return final, fmt.Errorf("库已备份，附件包失败: %w", err)
		}
	}
	return final, prune(o.Dir, final)
}

// createFilesTar 把 upload/legacy 整目录打成一份不压缩的 tar。
// 不放进库包是因为周月各一份的话 6.1G 要占 12G，磁盘根本放不下。
func createFilesTar(o Options) error {
	src := filepath.Join(o.UploadDir, legacyDir)
	if fi, err := os.Stat(src); err != nil || !fi.IsDir() {
		return nil // 没有旧站附件就当没这回事
	}
	final := filepath.Join(o.Dir, FilesName())
	unlockImmutable(final)
	part := final + ".part"
	f, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(f)
	walkErr := filepath.Walk(src, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(o.UploadDir, p)
		if err != nil {
			return err
		}
		h, err := tar.FileInfoHeader(fi, "")
		if err != nil {
			return err
		}
		h.Name = filepath.ToSlash(rel)
		if fi.IsDir() {
			h.Name += "/"
		}
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if fi.IsDir() || !fi.Mode().IsRegular() {
			return nil
		}
		src, err := os.Open(p)
		if err != nil {
			return err
		}
		defer src.Close()
		_, err = io.Copy(tw, src)
		return err
	})
	if walkErr != nil {
		tw.Close()
		f.Close()
		os.Remove(part)
		return walkErr
	}
	if err := tw.Close(); err != nil {
		f.Close()
		os.Remove(part)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(part)
		return err
	}
	if err := os.Rename(part, final); err != nil {
		os.Remove(part)
		return err
	}
	lockImmutable(final)
	return nil
}

// lockImmutable / unlockImmutable 用 chattr 给备份包加/去 i 属性：加了以后
// root 也删不掉、改不了，只有先 chattr -i 才能动。容器里要 CAP_LINUX_IMMUTABLE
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
	// xz 写成管道：tar 直接往 xz 的 stdin 灌，不在磁盘上落中间 tar。
	// 少一次 1.7GB 的临时文件，也省下那份空间。
	// 这台机器只有 911MB 内存，服务自己就占掉四百多，剩下的塞不下 xz -6 的 674MB。
	// 不设上限的话 xz 会被 OOM 杀掉，留下 0 字节的 .part（实测过）。
	// -3 在这台 2 核机器上约 8 分钟，-6 要 22 分钟而只多省 8%，备份是周任务，不差这点体积。
	cmd := exec.Command("xz", "-3", "-T1", "--memlimit=120MiB", "-c")
	cmd.Stdout = w
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 xz 失败（需要 xz-utils）: %w", err)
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
legacy=skipped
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
				// legacy 是旧站搬过来的 6.1G 静态归档（附件/视频），一次性资料，
				// 每份周月包都重打一遍会直接把磁盘顶满，这里跳过，需要时单独打。
				if filepath.Dir(p) == filepath.Clean(o.UploadDir) && fi.Name() == legacyDir {
					return filepath.SkipDir
				}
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
		return fmt.Errorf("xz 压缩失败: %w %s", err, strings.TrimSpace(errBuf.String()))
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

// prune 删掉目录里除这两个名字之外的备份包，包括以前手工留下的 .tgz 和
// 改格式之前的旧包。只删 .tgz / .tar.xz，别的文件一律不碰。
func prune(dir, keep string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	keepWeekly := filepath.Join(dir, FileName(KindWeekly))
	keepMonthly := filepath.Join(dir, FileName(KindMonthly))
	keepFiles := filepath.Join(dir, FilesName())
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if !strings.HasSuffix(e.Name(), ".tgz") && !strings.HasSuffix(e.Name(), ".tar.xz") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if p == keep || p == keepWeekly || p == keepMonthly || p == keepFiles {
			continue
		}
		unlockImmutable(p) // 上一代包可能被 +i 钉着，不解锁删不掉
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
