package pkgmeta

import (
	"strings"
	"testing"
	"unicode/utf8"
)

var xssVectors = []string{
	`<script>alert(1)</script>`,
	`<SCRIPT SRC=https://evil.example/x.js></SCRIPT>`,
	`<img src=x onerror=alert(1)>`,
	`<img src="https://ok.example/a.png" onload="alert(1)">`,
	`<svg onload=alert(1)><circle r=1 /></svg>`,
	`<svg><script>alert(1)</script></svg>`,
	`<math><mtext><table><mglyph><style><img src=x onerror=alert(1)>`,
	`<iframe src="https://evil.example"></iframe>`,
	`<iframe srcdoc="<script>alert(1)</script>"></iframe>`,
	`<object data="https://evil.example/x.swf"></object>`,
	`<embed src="https://evil.example/x.swf">`,
	`<form action="https://evil.example"><input name=q><button>go</button></form>`,
	`<input autofocus onfocus=alert(1)>`,
	`<textarea autofocus onfocus=alert(1)>x</textarea>`,
	`<select onchange=alert(1)><option>x</option></select>`,
	`<details open ontoggle=alert(1)><summary>x</summary></details>`,
	`<a href="javascript:alert(1)">click</a>`,
	`<a href="JaVaScRiPt:alert(1)">click</a>`,
	`<a href="&#106;avascript:alert(1)">click</a>`,
	`<a href="&#x6A;&#x61;&#x76;&#x61;&#x73;&#x63;&#x72;&#x69;&#x70;&#x74;:alert(1)">click</a>`,
	`<a href="java&#x09;script:alert(1)">click</a>`,
	`<a href=" javascript:alert(1)">click</a>`,
	`<a href="vbscript:msgbox(1)">click</a>`,
	`<a href="data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==">click</a>`,
	`<a href="https://ok.example" onclick="alert(1)">click</a>`,
	`<a href="https://ok.example" onmouseover=alert(1)>hover</a>`,
	`[click](javascript:alert(1))`,
	`[click](JAVASCRIPT:alert(1))`,
	`[click](javascript&#58;alert(1))`,
	`[click](<javascript:alert(1)>)`,
	`[click](data:text/html,<script>alert(1)</script>)`,
	`[click][ref]` + "\n\n" + `[ref]: javascript:alert(1)`,
	`![x](javascript:alert(1))`,
	`![x](data:image/svg+xml;base64,PHN2ZyBvbmxvYWQ9YWxlcnQoMSk+)`,
	`<img src="data:image/svg+xml;base64,PHN2ZyBvbmxvYWQ9YWxlcnQoMSk+">`,
	`<div style="background:url(javascript:alert(1))">x</div>`,
	`<p style="position:fixed;top:0">x</p>`,
	`<style>body{display:none}</style>`,
	`<link rel=stylesheet href="https://evil.example/x.css">`,
	`<meta http-equiv="refresh" content="0;url=https://evil.example">`,
	`<base href="https://evil.example/">`,
	`<body onload=alert(1)>`,
	`<video><source onerror=alert(1)></video>`,
	`<audio src=x onerror=alert(1)>`,
	`<marquee onstart=alert(1)>x</marquee>`,
	`<isindex action=javascript:alert(1) type=image>`,
	`<table background="javascript:alert(1)"><tr><td>x</td></tr></table>`,
	`<div id="x" class="danger" data-x="1">x</div>`,
	`<h1 id="login">fake</h1>`,
	`<code class="x onmouseover=alert(1)">x</code>`,
	`<img src="https://ok.example/a.png" style="width:9999px">`,
	`<a href="https://ok.example" target="_self">x</a>`,
	`<scr<script>ipt>alert(1)</script>`,
	`<!--<script>alert(1)</script>-->`,
	`<![CDATA[<script>alert(1)</script>]]>`,
	"```html\n<script>alert(1)</script>\n```",
	"`<script>alert(1)</script>`",
	`<noscript><p title="</noscript><img src=x onerror=alert(1)>"></noscript>`,
	`<template><script>alert(1)</script></template>`,
	`<a href="//evil.example">proto-relative</a>`,
	`[rel](//evil.example)`,
}

var forbidden = []string{
	"<script", "</script", "onerror", "onload", "onclick", "onmouseover", "onfocus", "ontoggle", "onchange", "onstart",
	"javascript:", "vbscript:", "data:", "<iframe", "<object", "<embed", "<form", "<input", "<textarea", "<select",
	"<button", "style=", "<style", "<link", "<meta", "<base", "<svg", "<math", "<video", "<audio", "<source",
	"<marquee", "<isindex", "background=", "srcdoc", "<noscript", "<template", `class="danger"`, `id="login"`, `id="x"`,
	"data-x", `target="_self"`, "evil.example",
}

func TestRenderReadmeStripsXSSVectors(t *testing.T) {
	for _, v := range xssVectors {
		out := strings.ToLower(RenderReadme([]byte(v), "https://git.example.com/team/lib", "").HTML)
		for _, bad := range forbidden {
			if !strings.Contains(out, bad) {
				continue
			}
			if bad == "<script" || bad == "</script" {
				if strings.Contains(out, "&lt;script") && !strings.Contains(strings.ReplaceAll(out, "&lt;script", ""), "<script") {
					continue
				}
			}
			t.Errorf("vector %q rendered %q, which contains %q", v, out, bad)
		}
	}
}

func TestRenderReadmeKeepsSafeMarkup(t *testing.T) {
	src := "# Title\n\nSome *text* and `code`.\n\n```go\nfmt.Println(1)\n```\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n- [x] done\n- [ ] todo\n\n" +
		"[docs](https://docs.example.com/x) [top](#title) <https://auto.example.com>\n\n![logo](https://img.example.com/logo.png)\n\n" +
		"<p align=\"center\"><img src=\"https://img.example.com/badge.svg\" width=\"100\"></p>\n"
	out := RenderReadme([]byte(src), "", "").HTML
	for _, want := range []string{
		`<h1 id="readme-title">Title</h1>`, `<em>text</em>`, `<code>code</code>`, `<code class="language-go">`, `<table>`, `<td>1</td>`,
		"\u2611 done", "\u2610 todo", `href="https://docs.example.com/x"`, `href="#readme-title"`, `rel="nofollow noreferrer noopener"`,
		`target="_blank"`, `src="https://img.example.com/logo.png"`, `alt="logo"`, `<p align="center">`, `width="100"`, `href="https://auto.example.com"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered README lacks %q:\n%s", want, out)
		}
	}
}

func TestRenderReadmeRewritesRelativeLinks(t *testing.T) {
	src := "[guide](docs/guide.md) [root](/LICENSE) [up](../secret) ![shot](./img/a.png) ![http](http://img.example.com/a.png) [q](docs/a.md?x=1#s)"
	out := RenderReadme([]byte(src), "https://git.example.com/team/lib", "").HTML
	for _, want := range []string{
		`href="https://git.example.com/team/lib/blob/HEAD/docs/guide.md"`,
		`href="https://git.example.com/team/lib/blob/HEAD/LICENSE"`,
		`src="https://git.example.com/team/lib/raw/HEAD/img/a.png"`,
		`href="https://git.example.com/team/lib/blob/HEAD/docs/a.md?x=1#s"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered README lacks %q:\n%s", want, out)
		}
	}
	for _, bad := range []string{"secret\"", "http://img.example.com", "<img alt=\"http\""} {
		if strings.Contains(out, bad) {
			t.Errorf("rendered README contains %q:\n%s", bad, out)
		}
	}
	if !strings.Contains(out, "up") || !strings.Contains(out, "http") {
		t.Errorf("dropped links must keep their text:\n%s", out)
	}
	sub := RenderReadme([]byte("[a](a.md) [b](../b.md) [c](../../../c.md)"), "https://git.example.com/mono", "packages/ui").HTML
	for _, want := range []string{"/mono/blob/HEAD/packages/ui/a.md", "/mono/blob/HEAD/packages/b.md"} {
		if !strings.Contains(sub, want) {
			t.Errorf("monorepo README lacks %q:\n%s", want, sub)
		}
	}
	if strings.Contains(sub, "c.md\"") {
		t.Errorf("links above the repository root must be dropped:\n%s", sub)
	}
	none := RenderReadme([]byte("[guide](docs/guide.md) ![a](a.png)"), "http://insecure.example.com/x", "").HTML
	if strings.Contains(none, "href") || strings.Contains(none, "<img") {
		t.Errorf("relative links without an https repository must be dropped:\n%s", none)
	}
}

func TestRenderBundledReadmeLinksFilesOfThePackage(t *testing.T) {
	files := map[string]bool{"docs/guide.md": true, "img/logo.png": true, "LICENSE": true, "img/diagram.svg": true, "notes.bin": true}
	links := func(name string, image bool) (string, bool) {
		if !files[name] || (image && !BundledImage(name)) {
			return "", false
		}
		return BundledFileURL(7, "v1.2.0+incompatible", name), true
	}
	src := "[guide](docs/guide.md#usage) [license](/LICENSE) [missing](docs/none.md) [up](../x) ![logo](./img/logo.png) " +
		"![diagram](img/diagram.svg) ![bin](notes.bin) ![gone](img/gone.png) ![ext](https://img.example.com/a.png)\n\n" +
		`<img src="/api/v1/components/7/versions/v1/files?path=img%2Flogo.png"> <img src="/api/v1/users"> <a href="/api/v1/tokens">t</a>`
	out := RenderBundledReadme([]byte(src), links).HTML
	for _, want := range []string{
		`href="/api/v1/components/7/versions/v1.2.0+incompatible/files?path=docs%2Fguide.md"`,
		`href="/api/v1/components/7/versions/v1.2.0+incompatible/files?path=LICENSE"`,
		`src="/api/v1/components/7/versions/v1.2.0+incompatible/files?path=img%2Flogo.png"`,
		`src="/api/v1/components/7/versions/v1.2.0+incompatible/files?path=img%2Fdiagram.svg"`,
		`src="/api/v1/components/7/versions/v1/files?path=img%2Flogo.png"`,
		`src="https://img.example.com/a.png"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered README lacks %q:\n%s", want, out)
		}
	}
	for _, bad := range []string{"none.md", "notes.bin", "gone.png", "/api/v1/users", "/api/v1/tokens", `href="../x"`} {
		if strings.Contains(out, bad) {
			t.Errorf("rendered README contains %q:\n%s", bad, out)
		}
	}
	for _, text := range []string{"missing", "up", " t</p>"} {
		if !strings.Contains(out, text) {
			t.Errorf("unlinked references must keep their text %q:\n%s", text, out)
		}
	}
	plain := RenderBundledReadme([]byte("[guide](docs/guide.md) ![a](a.png)"), nil).HTML
	if strings.Contains(plain, "href") || strings.Contains(plain, "<img") {
		t.Errorf("without file links relative references must be dropped:\n%s", plain)
	}
}

func TestBundledFileType(t *testing.T) {
	for name, want := range map[string]string{
		"img/a.PNG": "image/png", "a.jpeg": "image/jpeg", "a.svg": "image/svg+xml", "LICENSE": "text/plain; charset=utf-8",
		"docs/x.md": "text/plain; charset=utf-8", "main.go": "text/plain; charset=utf-8", "tool.exe": "application/octet-stream",
	} {
		got, inline := BundledFileType(name)
		if got != want || inline != (want != "application/octet-stream") {
			t.Errorf("BundledFileType(%q) = %q, %v", name, got, inline)
		}
	}
	if BundledImage("a.md") || !BundledImage("a.webp") {
		t.Error("BundledImage must accept images only")
	}
}

func TestRenderReadmeTruncates(t *testing.T) {
	line := strings.Repeat("é", 50) + "\n"
	src := []byte(strings.Repeat(line, MaxReadme/len(line)+10))
	r := RenderReadme(src, "", "")
	if !r.Truncated || r.HTML == "" || !utf8.ValidString(r.HTML) {
		t.Fatalf("truncated=%v valid=%v", r.Truncated, utf8.ValidString(r.HTML))
	}
	cut, truncated := truncate([]byte(strings.Repeat("é", MaxReadme)), MaxReadme)
	if !truncated || len(cut) > MaxReadme || !utf8.Valid(cut) {
		t.Fatalf("truncate without newlines: len=%d valid=%v", len(cut), utf8.Valid(cut))
	}
	if small := RenderReadme([]byte("hi"), "", ""); small.Truncated || small.HTML != "<p>hi</p>" {
		t.Fatalf("small README = %+v", small)
	}
	if empty := RenderReadme([]byte("\xef\xbb\xbf  \n"), "", ""); empty.HTML != "" {
		t.Fatalf("blank README = %+v", empty)
	}
}
