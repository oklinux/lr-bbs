package render

import (
	"strings"
	"testing"
)

func TestWikiTextImage(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"[[File:abc.png]]", []string{`src="/uploads/abc.png"`, "<img"}},
		{"[[文件:abc.png|示意图]]", []string{`src="/uploads/abc.png"`, `alt="示意图"`}},
		{"[[Image:http://x.test/y.png]]", []string{`src="http://x.test/y.png"`}},
		// 普通内链不能被图片规则吃掉
		{"[[首页|回首页]]", []string{`href="/wiki/`, "回首页"}},
	}
	for _, c := range cases {
		got := WikiText(c.in)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("WikiText(%q) = %q，缺少 %q", c.in, got, w)
			}
		}
	}
}

func TestBBCodeImage(t *testing.T) {
	got := BBCode("[img]/uploads/a.png[/img]")
	if !strings.Contains(got, `<img class="post-image" src="/uploads/a.png"`) {
		t.Fatalf("BBCode 图片没渲染：%s", got)
	}
	// 图片标签里的脚本不能原样出去
	bad := BBCode(`[img]"><script>alert(1)</script>[/img]`)
	if strings.Contains(bad, "<script>") {
		t.Fatalf("BBCode 图片没转义：%s", bad)
	}
}

func TestMarkdownImage(t *testing.T) {
	got := Markdown("![图](/uploads/a.png)")
	if !strings.Contains(got, `src="/uploads/a.png"`) {
		t.Fatalf("Markdown 图片没渲染：%s", got)
	}
}