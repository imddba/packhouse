package pkgmeta

import (
	"bytes"
	stdhtml "html"
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

const (
	MaxReadme      = 256 << 10
	headingPrefix  = "readme-"
	truncateWindow = 4 << 10
)

type Readme struct {
	HTML      string
	Truncated bool
}

var (
	baseKey  = parser.NewContextKey()
	markdown = goldmark.New(
		goldmark.WithExtensions(extension.Table, extension.Strikethrough, extension.Linkify, extension.TaskList),
		goldmark.WithParserOptions(parser.WithAutoHeadingID(), parser.WithASTTransformers(util.Prioritized(linkRewriter{}, 100))),
		goldmark.WithRendererOptions(html.WithUnsafe()),
	)
	sanitizer = newSanitizer()
)

func newSanitizer() *bluemonday.Policy {
	p := bluemonday.NewPolicy()
	p.AllowURLSchemes("http", "https", "mailto")
	p.AllowRelativeURLs(true)
	p.RequireNoFollowOnLinks(true)
	p.RequireNoReferrerOnLinks(true)
	p.AddTargetBlankToFullyQualifiedLinks(true)
	p.AllowElements("p", "br", "hr", "blockquote", "pre", "em", "strong", "b", "i", "del", "s", "ins", "sup", "sub", "kbd", "mark",
		"ul", "ol", "li", "dl", "dt", "dd", "table", "thead", "tbody", "tfoot", "tr", "caption", "details", "summary", "div", "span", "abbr")
	p.AllowAttrs("id").Matching(regexp.MustCompile(`^`+headingPrefix+`[\p{L}\p{N}_-]+$`)).OnElements("h1", "h2", "h3", "h4", "h5", "h6")
	p.AllowElements("h1", "h2", "h3", "h4", "h5", "h6")
	p.AllowAttrs("align").Matching(regexp.MustCompile(`^(?i:left|center|right)$`)).OnElements("p", "div", "h1", "h2", "h3", "h4", "h5", "h6", "img", "td", "th")
	p.AllowAttrs("class").Matching(regexp.MustCompile(`^language-[\w+#.-]+$`)).OnElements("code")
	p.AllowElements("code")
	p.AllowAttrs("start").Matching(bluemonday.Integer).OnElements("ol")
	p.AllowAttrs("colspan", "rowspan").Matching(bluemonday.Integer).OnElements("td", "th")
	p.AllowAttrs("title").Matching(bluemonday.Paragraph).OnElements("a", "img", "abbr")
	p.AllowAttrs("href").Matching(regexp.MustCompile(`^(?:https?://|mailto:|#|` + bundledPattern + `)`)).OnElements("a")
	p.AllowAttrs("src").Matching(regexp.MustCompile(`^(?:https://|` + bundledPattern + `)`)).OnElements("img")
	p.AllowAttrs("alt").Matching(bluemonday.Paragraph).OnElements("img")
	p.AllowAttrs("width", "height").Matching(bluemonday.NumberOrPercent).OnElements("img")
	p.AllowAttrs("open").Matching(regexp.MustCompile(`^(?:open)?$`)).OnElements("details")
	return p
}

func RenderReadme(source []byte, repositoryURL, directory string) Readme {
	return render(source, sourceBase(repositoryURL, directory))
}

func RenderBundledReadme(source []byte, files FileLinks) Readme {
	if files == nil {
		return render(source, nil)
	}
	return render(source, &base{files: files})
}

func render(source []byte, b *base) Readme {
	source, truncated := truncate(source, MaxReadme)
	source = bytes.TrimPrefix(source, []byte("\xef\xbb\xbf"))
	source = bytes.ToValidUTF8(source, []byte("\uFFFD"))
	if len(bytes.TrimSpace(source)) == 0 {
		return Readme{Truncated: truncated}
	}
	pc := parser.NewContext()
	pc.Set(baseKey, b)
	var out bytes.Buffer
	if err := markdown.Convert(source, &out, parser.WithContext(pc)); err != nil {
		return Readme{Truncated: truncated}
	}
	return Readme{HTML: strings.TrimSpace(sanitizer.Sanitize(out.String())), Truncated: truncated}
}

func truncate(b []byte, limit int) ([]byte, bool) {
	if len(b) <= limit {
		return b, false
	}
	cut := b[:limit]
	if i := bytes.LastIndexByte(cut, '\n'); i >= limit-truncateWindow && i > 0 {
		cut = cut[:i+1]
	}
	i := len(cut) - 1
	for i > 0 && i > len(cut)-utf8.UTFMax && !utf8.RuneStart(cut[i]) {
		i--
	}
	if i >= 0 && !utf8.FullRune(cut[i:]) {
		cut = cut[:i]
	}
	return cut, true
}

type FileLinks func(name string, image bool) (string, bool)

type base struct {
	repo  *url.URL
	dir   string
	files FileLinks
}

func sourceBase(repositoryURL, directory string) *base {
	u, err := url.Parse(repositoryURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return nil
	}
	u.RawQuery, u.Fragment = "", ""
	u.Path = strings.TrimSuffix(u.Path, "/")
	dir := path.Clean("/" + strings.Trim(directory, "/"))
	if dir == "/" || strings.Contains(directory, "..") {
		dir = ""
	}
	return &base{repo: u, dir: dir}
}

type linkRewriter struct{}

func (linkRewriter) Transform(doc *ast.Document, _ text.Reader, pc parser.Context) {
	b, _ := pc.Get(baseKey).(*base)
	var links, images, boxes []ast.Node
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch node := n.(type) {
		case *ast.Heading:
			if id, ok := node.AttributeString("id"); ok {
				if b, ok := id.([]byte); ok {
					node.SetAttributeString("id", append([]byte(headingPrefix), b...))
				}
			}
		case *ast.Link:
			links = append(links, node)
		case *ast.Image:
			images = append(images, node)
		case *extast.TaskCheckBox:
			boxes = append(boxes, node)
		}
		return ast.WalkContinue, nil
	})
	for _, n := range links {
		link := n.(*ast.Link)
		dest, ok := resolve(string(link.Destination), b, "blob", true)
		if !ok {
			unwrap(link)
			continue
		}
		link.Destination = []byte(dest)
	}
	for _, n := range images {
		img := n.(*ast.Image)
		dest, ok := resolve(string(img.Destination), b, "raw", false)
		if !ok || !imageSource(dest) {
			unwrap(img)
			continue
		}
		img.Destination = []byte(dest)
	}
	for _, n := range boxes {
		mark := "\u2610 "
		if n.(*extast.TaskCheckBox).IsChecked {
			mark = "\u2611 "
		}
		n.Parent().InsertBefore(n.Parent(), n, ast.NewString([]byte(mark)))
		n.Parent().RemoveChild(n.Parent(), n)
	}
}

func imageSource(dest string) bool {
	return strings.HasPrefix(dest, "https://") || bundledURL.MatchString(dest)
}

func resolve(dest string, b *base, kind string, anchors bool) (string, bool) {
	dest = strings.TrimSpace(stdhtml.UnescapeString(dest))
	if dest == "" {
		return "", false
	}
	if strings.HasPrefix(dest, "#") {
		if !anchors || len(dest) == 1 {
			return "", false
		}
		return "#" + headingPrefix + strings.TrimPrefix(dest, "#"), true
	}
	u, err := url.Parse(dest)
	if err != nil {
		return "", false
	}
	if u.Scheme != "" {
		switch strings.ToLower(u.Scheme) {
		case "https", "http", "mailto":
			return dest, true
		}
		return "", false
	}
	if u.Host != "" || strings.HasPrefix(dest, "//") || b == nil || u.Path == "" {
		return "", false
	}
	rel := u.Path
	if !strings.HasPrefix(rel, "/") {
		rel = b.dir + "/" + rel
	}
	clean := path.Clean(rel)
	if !strings.HasPrefix(clean, "/") || clean == "/" || escapes(rel) {
		return "", false
	}
	if b.files != nil {
		return b.files(strings.TrimPrefix(clean, "/"), kind == "raw")
	}
	out := *b.repo
	out.Path = b.repo.Path + "/" + kind + "/HEAD" + clean
	out.RawPath = ""
	out.RawQuery = u.RawQuery
	out.Fragment = u.Fragment
	return out.String(), true
}

func escapes(p string) bool {
	depth := 0
	for _, seg := range strings.Split(p, "/") {
		switch seg {
		case "", ".":
		case "..":
			depth--
			if depth < 0 {
				return true
			}
		default:
			depth++
		}
	}
	return false
}

func unwrap(n ast.Node) {
	parent := n.Parent()
	if parent == nil {
		return
	}
	for c := n.FirstChild(); c != nil; {
		next := c.NextSibling()
		parent.InsertBefore(parent, n, c)
		c = next
	}
	parent.RemoveChild(parent, n)
}
