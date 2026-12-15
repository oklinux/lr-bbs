// Package attach 管附件的落盘位置：每个帖子的附件放在 data/<帖子ID>/ 下。
// 发帖前先上传的进 data/tmp/，正文落到具体帖子时再整体搬进该帖目录，
// 这样删帖就能整目录带走，也不会让所有附件挤在一个平铺目录里。
package attach

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// TmpDir 是"还没归属到某个帖子"的附件目录名。
const TmpDir = "tmp"

// 文件名形如 3f2a9c1b4d5e6f70.png：8 字节随机 hex 加扩展名。
var (
	reName = regexp.MustCompile(`^[A-Za-z0-9]{16}\.[a-z0-9]{2,5}$`)
	reRef  = regexp.MustCompile(`/uploads/tmp/([A-Za-z0-9]{16}\.[a-z0-9]{2,5})`)
)

// ValidPath 校验 URL 里 /uploads/ 后面的相对路径，只认三种形态：
// 老数据的裸文件名、tmp/<文件名>、<帖子ID>/<文件名>。
func ValidPath(p string) bool {
	if p == "" {
		return false
	}
	if reName.MatchString(p) {
		return true
	}
	dir, name, ok := strings.Cut(p, "/")
	if !ok || !reName.MatchString(name) {
		return false
	}
	if dir == TmpDir {
		return true
	}
	n, err := strconv.ParseInt(dir, 10, 64)
	if err != nil || n <= 0 {
		return false
	}
	return strconv.FormatInt(n, 10) == dir
}

// Dir 返回某帖子的附件目录；cid 不大于 0 时给临时目录。
func Dir(root string, cid int64) string {
	if cid <= 0 {
		return filepath.Join(root, TmpDir)
	}
	return filepath.Join(root, strconv.FormatInt(cid, 10))
}

// Move 把正文里还指向 tmp/ 的附件搬进 data/<cid>/，并把正文里的地址改掉。
// 第二个返回值是搬动的文件名，规则是"tmp 里还有这个文件"才搬；
// 源已经不在（同一张图被多篇引用过）就只改地址，不算失败。
func Move(root string, cid int64, body string) (string, []string, error) {
	if cid <= 0 {
		return body, nil, nil
	}
	hits := reRef.FindAllStringSubmatch(body, -1)
	if len(hits) == 0 {
		return body, nil, nil
	}
	dstDir := Dir(root, cid)
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return body, nil, err
	}
	idStr := strconv.FormatInt(cid, 10)
	var moved []string
	for _, h := range hits {
		name := h[1]
		src := filepath.Join(root, TmpDir, name)
		dst := filepath.Join(dstDir, name)
		if _, err := os.Stat(dst); err != nil {
			if err := os.Rename(src, dst); err != nil {
				if !os.IsNotExist(err) {
					return body, moved, fmt.Errorf("搬附件 %s: %w", name, err)
				}
			} else {
				moved = append(moved, name)
			}
		}
		body = strings.ReplaceAll(body, "/uploads/"+TmpDir+"/"+name, "/uploads/"+idStr+"/"+name)
	}
	return body, moved, nil
}
