package npm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/obs"
)

const (
	maxSearchSize = 250
	maxAuditBody  = 64 << 20
)

type searchResult struct {
	Objects []searchObject `json:"objects"`
	Total   int            `json:"total"`
	Time    string         `json:"time"`
}

type searchObject struct {
	Package     map[string]any `json:"package"`
	Score       map[string]any `json:"score"`
	SearchScore float64        `json:"searchScore"`
	Flags       map[string]any `json:"flags,omitempty"`
}

func searchText(raw string) (text, scope string) {
	var words []string
	for _, w := range strings.Fields(raw) {
		k, v, ok := strings.Cut(w, ":")
		switch {
		case ok && k == "scope":
			scope = "@" + strings.TrimPrefix(strings.ToLower(v), "@")
		case ok && (k == "keywords" || k == "author" || k == "maintainer" || k == "is" || k == "not" || k == "boost-exact"):
		default:
			words = append(words, w)
		}
	}
	return strings.Join(words, " "), scope
}

func (a *Adapter) search(ctx context.Context, r *http.Request, repo engine.Repository, _ Route, who engine.Principal) (any, error) {
	q := r.URL.Query()
	size, _ := strconv.Atoi(q.Get("size"))
	if size <= 0 {
		size = 20
	}
	size = min(size, maxSearchSize)
	from, _ := strconv.Atoi(q.Get("from"))
	from = max(from, 0)
	text, scope := searchText(q.Get("text"))
	if text == "" {
		text = scope
	}
	src, err := a.sources(ctx, who, repo, "")
	if err != nil {
		return nil, err
	}
	ids := []int64{}
	byID := map[int64]engine.Repository{}
	for _, m := range src.readable {
		if m.Type == engine.TypeHosted {
			ids = append(ids, m.ID)
			byID[m.ID] = m
		}
	}
	out := searchResult{Objects: []searchObject{}, Time: a.eng.Clock().Now().UTC().Format(timeLayout)}
	cursor := ""
	seen := map[string]bool{}
	skipped := 0
	for len(out.Objects) < size {
		page, err := a.eng.Store().SearchPackages(ctx, engine.SearchQuery{Text: text, Repositories: ids, Cursor: cursor, Limit: 200})
		if err != nil {
			return nil, err
		}
		for _, p := range page.Items {
			if seen[p.Name] || (scope != "" && !strings.HasPrefix(p.Name, scope+"/")) {
				continue
			}
			if !a.authz.Can(ctx, who, byID[p.RepositoryID], p.Name, engine.ActionRead) {
				continue
			}
			seen[p.Name] = true
			out.Total++
			if skipped < from {
				skipped++
				continue
			}
			if len(out.Objects) < size {
				obj, err := a.searchObject(ctx, byID[p.RepositoryID], p.Name)
				if err != nil {
					continue
				}
				out.Objects = append(out.Objects, obj)
			}
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	return out, nil
}

func (a *Adapter) searchObject(ctx context.Context, repo engine.Repository, name string) (searchObject, error) {
	n, err := ParseName(name)
	if err != nil {
		return searchObject{}, err
	}
	doc, err := a.localDocument(ctx, repo, n)
	if err != nil {
		return searchObject{}, err
	}
	latest := doc.Tags["latest"]
	var manifest map[string]json.RawMessage
	_ = json.Unmarshal(doc.Versions[latest], &manifest)
	pkg := map[string]any{"name": n.Full, "version": latest, "date": doc.Times[latest], "links": map[string]string{}}
	if n.Scope != "" {
		pkg["scope"] = strings.TrimPrefix(n.Scope, "@")
	} else {
		pkg["scope"] = "unscoped"
	}
	for _, k := range []string{"description", "keywords", "author"} {
		if v, ok := manifest[k]; ok {
			pkg[k] = v
		}
	}
	var user struct {
		Name string `json:"name"`
	}
	_ = json.Unmarshal(manifest["_npmUser"], &user)
	pkg["maintainers"] = []map[string]string{}
	if user.Name != "" {
		pkg["publisher"] = map[string]string{"username": user.Name}
		pkg["maintainers"] = []map[string]string{{"username": user.Name}}
	}
	return searchObject{
		Package:     pkg,
		Score:       map[string]any{"final": 1, "detail": map[string]float64{"quality": 1, "popularity": 1, "maintenance": 1}},
		SearchScore: 1,
	}, nil
}

func (a *Adapter) audit(w http.ResponseWriter, r *http.Request, repo engine.Repository, route Route, who engine.Principal) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		a.fail(w, r, apperr.New(apperr.MethodNotAllowed, "method not allowed"))
		return
	}
	ctx := r.Context()
	if !a.authz.Can(ctx, who, repo, "", engine.ActionRead) {
		a.deny(w, r, who)
		return
	}
	src, err := a.sources(ctx, who, repo, "")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var proxy *engine.Repository
	for i := range src.readable {
		if src.readable[i].Type == engine.TypeProxy {
			proxy = &src.readable[i]
			break
		}
	}
	if proxy == nil {
		a.fail(w, r, apperr.New(apperr.NotFound, "npm audit needs a proxy repository or a group with a proxy member"))
		return
	}
	fw, err := a.eng.ForwardUpstream(ctx, *proxy, engine.ForwardRequest{
		Method: http.MethodPost, Path: route.Raw, ContentType: r.Header.Get("Content-Type"),
		ContentEncoding: r.Header.Get("Content-Encoding"), Accept: contentFull,
		Body: http.MaxBytesReader(w, r.Body, maxAuditBody), ContentLength: r.ContentLength,
	})
	if err != nil {
		a.log.WarnContext(ctx, "npm audit forwarding failed", obs.FieldRepo, proxy.Name, obs.FieldError, err)
		a.fail(w, r, err)
		return
	}
	defer func() { _ = fw.Body.Close() }()
	ct := fw.ContentType
	if ct == "" {
		ct = contentFull
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, fw.Body); err != nil {
		a.log.DebugContext(ctx, "npm audit response interrupted", obs.FieldRepo, proxy.Name, obs.FieldError, err)
	}
}
