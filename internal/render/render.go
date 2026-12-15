package render

import (
	"bytes"
	"html"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

var md = goldmark.New(goldmark.WithExtensions(extension.Linkify, extension.GFM))

// ToHTML 按 format 把原始正文渲染成 HTML。三种格式各自独立，互不复用 bbs-go 的转换器。
func ToHTML(body, format, typ string) string {
	switch format {
	case "bbcode":
		return BBCode(body)
	case "wikitext":
		return WikiText(body)
	default:
		return Markdown(body)
	}
}

func Markdown(s string) string {
	var buf bytes.Buffer
	if err := md.Convert([]byte(s), &buf); err != nil {
		return "<p>" + html.EscapeString(s) + "</p>"
	}
	return buf.String()
}

var (
	reBold    = regexp.MustCompile(`(?is)\[b\](.*?)\[/b\]`)
	reItalic  = regexp.MustCompile(`(?is)\[i\](.*?)\[/i\]`)
	reUnder   = regexp.MustCompile(`(?is)\[u\](.*?)\[/u\]`)
	reStrike  = regexp.MustCompile(`(?is)\[s\](.*?)\[/s\]`)
	reQuote   = regexp.MustCompile(`(?is)\[quote(?:=([^\]]*))?\](.*?)\[/quote\]`)
	reCode    = regexp.MustCompile(`(?is)\[code(?:=([^\]]*))?\](.*?)\[/code\]`)
	reImg     = regexp.MustCompile(`(?is)\[img\](.*?)\[/img\]`)
	reURLAttr = regexp.MustCompile(`(?is)\[url=([^\]]+)\](.*?)\[/url\]`)
	reURL     = regexp.MustCompile(`(?is)\[url\](.*?)\[/url\]`)
	reColor   = regexp.MustCompile(`(?is)\[color=([#a-zA-Z0-9]+)\](.*?)\[/color\]`)
	reSize    = regexp.MustCompile(`(?is)\[size=(\d+)\](.*?)\[/size\]`)
	reList    = regexp.MustCompile(`(?is)\[list(?:=[^\]]*)?\](.*?)\[/list\]`)
	reStar    = regexp.MustCompile(`(?m)^\s*\[\*\]\s*(.+)$`)
)

// BBCode 先把整段转义，再做白名单替换；只有白名单标签会变成 HTML。
func BBCode(s string) string {
	out := html.EscapeString(s)
	out = reCode.ReplaceAllStringFunc(out, func(m string) string {
		sub := reCode.FindStringSubmatch(m)
		lang := strings.TrimSpace(sub[1])
		body := strings.Trim(sub[2], "\n")
		if lang != "" {
			return `<pre class="code" data-lang="` + lang + `"><code>` + body + `</code></pre>`
		}
		return `<pre class="code"><code>` + body + `</code></pre>`
	})
	out = reQuote.ReplaceAllStringFunc(out, func(m string) string {
		sub := reQuote.FindStringSubmatch(m)
		if sub[1] != "" {
			return `<blockquote><cite>` + sub[1] + `</cite>` + sub[2] + `</blockquote>`
		}
		return `<blockquote>` + sub[2] + `</blockquote>`
	})
	out = reImg.ReplaceAllString(out, `<img class="post-image" src="$1" alt="" loading="lazy">`)
	out = reURLAttr.ReplaceAllString(out, `<a href="$1" rel="nofollow noopener" target="_blank">$2</a>`)
	out = reURL.ReplaceAllString(out, `<a href="$1" rel="nofollow noopener" target="_blank">$1</a>`)
	out = reBold.ReplaceAllString(out, `<strong>$1</strong>`)
	out = reItalic.ReplaceAllString(out, `<em>$1</em>`)
	out = reUnder.ReplaceAllString(out, `<u>$1</u>`)
	out = reStrike.ReplaceAllString(out, `<del>$1</del>`)
	out = reColor.ReplaceAllString(out, `<span style="color:$1">$2</span>`)
	out = reSize.ReplaceAllString(out, `<span style="font-size:$1px">$2</span>`)
	out = reList.ReplaceAllStringFunc(out, func(m string) string {
		sub := reList.FindStringSubmatch(m)
		items := reStar.FindAllStringSubmatch(sub[1], -1)
		var b strings.Builder
		b.WriteString("<ul>")
		for _, it := range items {
			b.WriteString("<li>" + strings.TrimSpace(it[1]) + "</li>")
		}
		b.WriteString("</ul>")
		return b.String()
	})
	out = strings.ReplaceAll(out, "\r\n", "\n")
	// 块级标签后不走 <br>，其余换行保留
	var b strings.Builder
	for _, par := range strings.Split(out, "\n\n") {
		par = strings.TrimSpace(par)
		if par == "" {
			continue
		}
		b.WriteString(wrapParagraphs(par))
	}
	return b.String()
}

var (
	reH1     = regexp.MustCompile(`(?m)^=\s*([^=]+?)\s*=\s*$`)
	reH3     = regexp.MustCompile(`(?m)^===\s*(.+?)\s*===\s*$`)
	reH2     = regexp.MustCompile(`(?m)^==\s*(.+?)\s*==\s*$`)
	reWikiLn = regexp.MustCompile(`(?is)\[\[([^\]\|]+)(?:\|([^\]]+))?\]\]`)
	// [[File:xxx.png]] / [[文件:xxx.png|说明]]：附件图片。MediaWiki 的老写法，
	// 导入的页面里就有，现在也能直接写。
	reWkFile  = regexp.MustCompile(`(?is)\[\[\s*(?:file|image|文件|图片)\s*:\s*([^\]\|]+?)\s*(?:\|\s*([^\]]*))?\]\]`)
	reWkBold  = regexp.MustCompile(`(?is)'''(.+?)'''`)
	reWkItal  = regexp.MustCompile(`(?is)''(.+?)''`)
	reWkCode  = regexp.MustCompile("(?s)`([^`]+)`")
	reTmplRmv = regexp.MustCompile(`(?is)\{\{.*?\}\}`)
)

var reBlock = regexp.MustCompile(`(?s)<pre[^>]*>.*?</pre>|<blockquote>.*?</blockquote>|<ul>.*?</ul>`)

// wrapParagraphs 把段落里的块级标签切出来裸放，剩下的文字才包 <p>，
// 避免 <pre> 套在 <p> 里被浏览器强行断行。
func wrapParagraphs(par string) string {
	idx := reBlock.FindAllStringIndex(par, -1)
	if len(idx) == 0 {
		return "<p>" + strings.ReplaceAll(par, "\n", "<br>") + "</p>\n"
	}
	var b strings.Builder
	last := 0
	for _, r := range idx {
		if txt := strings.TrimSpace(par[last:r[0]]); txt != "" {
			b.WriteString("<p>" + strings.ReplaceAll(txt, "\n", "<br>") + "</p>\n")
		}
		b.WriteString(par[r[0]:r[1]] + "\n")
		last = r[1]
	}
	if txt := strings.TrimSpace(par[last:]); txt != "" {
		b.WriteString("<p>" + strings.ReplaceAll(txt, "\n", "<br>") + "</p>\n")
	}
	return b.String()
}

// WikiText 只做够用的子集：标题、粗斜、内链、行内代码、列表、段落。
func WikiText(s string) string {
	s = reTmplRmv.ReplaceAllString(s, "")
	// 只转 & < >，不转引号。wikitext 用三撇/两撇标记粗斜体，
	// 若走 html.EscapeString，单引号会变成 &#39;，正则就再也匹配不到了。
	s = escapeText(s)
	s = reH3.ReplaceAllString(s, "<h3>$1</h3>")
	s = reH2.ReplaceAllString(s, "<h2>$1</h2>")
	s = reH1.ReplaceAllString(s, "<h1>$1</h1>")
	s = reWkFile.ReplaceAllStringFunc(s, func(m string) string {
		sub := reWkFile.FindStringSubmatch(m)
		src := strings.TrimSpace(sub[1])
		if !strings.HasPrefix(src, "http://") && !strings.HasPrefix(src, "https://") {
			src = "/uploads/" + src
		}
		return `<img class="post-image" src="` + src + `" alt="` + strings.TrimSpace(sub[2]) + `" loading="lazy">`
	})
	s = reWikiLn.ReplaceAllStringFunc(s, func(m string) string {
		sub := reWikiLn.FindStringSubmatch(m)
		target := strings.TrimSpace(sub[1])
		label := strings.TrimSpace(sub[2])
		if label == "" {
			label = target
		}
		href := "/wiki/" + slugify(target)
		return `<a href="` + href + `">` + label + `</a>`
	})
	s = reWkBold.ReplaceAllString(s, "<strong>$1</strong>")
	s = reWkItal.ReplaceAllString(s, "<em>$1</em>")
	s = reWkCode.ReplaceAllString(s, "<code>$1</code>")

	var b strings.Builder
	inList := false
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "<h1>") || strings.HasPrefix(t, "<h2>") || strings.HasPrefix(t, "<h3>"):
			if inList {
				b.WriteString("</ul>\n")
				inList = false
			}
			b.WriteString(t + "\n")
		case strings.HasPrefix(t, "* "), strings.HasPrefix(t, "# "):
			if !inList {
				b.WriteString("<ul>")
				inList = true
			}
			b.WriteString("<li>" + strings.TrimSpace(t[2:]) + "</li>")
		case t == "":
			if inList {
				b.WriteString("</ul>\n")
				inList = false
			}
		default:
			if inList {
				b.WriteString("</ul>\n")
				inList = false
			}
			b.WriteString("<p>" + t + "</p>\n")
		}
	}
	if inList {
		b.WriteString("</ul>\n")
	}
	return b.String()
}

func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			prevDash = false
		case r < 128:
			if !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		default:
			b.WriteRune(r)
			prevDash = false
		}
	}
	return strings.Trim(b.String(), "-")
}

// Slugify 对外暴露，供建页面时生成 slug。
func Slugify(s string) string { return slugify(s) }

// escapeText 只处理 & < >，保留引号原样。wikitext 的粗体/斜体语法依赖单引号，
// 用 html.EscapeString 会先把它们变成 &#39;，导致标记失效、正文里露出一串实体。
func escapeText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
