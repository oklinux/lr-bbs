package attach

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidPath(t *testing.T) {
	ok := []string{"3f2a9c1b4d5e6f70.png", "tmp/3f2a9c1b4d5e6f70.png", "12/3f2a9c1b4d5e6f70.gif"}
	bad := []string{"", "../etc/passwd", "12/../3f2a9c1b4d5e6f70.png", "x/3f2a9c1b4d5e6f70.png", "012/3f2a9c1b4d5e6f70.png", "0/3f2a9c1b4d5e6f70.png", "12/short.png", "12/3f2a9c1b4d5e6f70.png/"}
	for _, p := range ok {
		if !ValidPath(p) {
			t.Errorf("应通过: %q", p)
		}
	}
	for _, p := range bad {
		if ValidPath(p) {
			t.Errorf("应拒绝: %q", p)
		}
	}
}

func TestMove(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, TmpDir), 0o755); err != nil {
		t.Fatal(err)
	}
	name := "3f2a9c1b4d5e6f70.png"
	if err := os.WriteFile(filepath.Join(root, TmpDir, name), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	body := "看图\n[img]/uploads/tmp/" + name + "[/img]"
	got, moved, err := Move(root, 7, body)
	if err != nil {
		t.Fatal(err)
	}
	if len(moved) != 1 || moved[0] != name {
		t.Fatalf("moved=%v", moved)
	}
	want := "看图\n[img]/uploads/7/" + name + "[/img]"
	if got != want {
		t.Fatalf("body=%q want %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(root, "7", name)); err != nil {
		t.Fatalf("文件没搬到位: %v", err)
	}
	// 同一张图再被另一篇引用：源已不在，只改地址，不能报错
	if _, _, err := Move(root, 8, body); err != nil {
		t.Fatalf("二次引用不该失败: %v", err)
	}
	if _, _, err := Move(root, 0, body); err != nil {
		t.Fatal(err)
	}
}
