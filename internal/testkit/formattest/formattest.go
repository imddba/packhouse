//go:build integration

package formattest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/testkit"
	"example.com/packhouse/internal/testkit/apptest"
)

type Package struct {
	Namespace string
	Name      string
	Version   string
}

type File struct {
	Path string
	Body []byte
}

type Part struct {
	Name     string
	FileName string
	Body     []byte
}

type Fixture interface {
	Format() model.Format
	Package(namespace, name, version string) Package
	Publish(t *testing.T, p Package) []File
	Main(t *testing.T, p Package) File
	Metadata(p Package) string
	PortalForm(t *testing.T, p Package) []Part
	ImportFiles(t *testing.T, p Package) []File
	DerivedPath(p Package) string
	ComponentName(p Package) string
	Versions() []string
	NamespacePrefix(p Package) string
	InvalidNamespacePrefix() string
}

type UpstreamFiles interface {
	UpstreamFiles(t *testing.T, p Package) []File
}

type suite struct {
	t        *testing.T
	fx       Fixture
	env      *apptest.Env
	upstream *testkit.Upstream
	admin    *apptest.Client
	secret   string
	hosted   string
	group    string
	proxy    string
	module   format.Module
}

func Run(t *testing.T, fx Fixture) {
	t.Helper()
	up := testkit.NewUpstream(t)
	env := apptest.New(t, apptest.Options{Clock: clock.NewFake(testkit.Epoch), Upstream: up.URL})
	admin := env.Admin(t)
	s := &suite{t: t, fx: fx, env: env, upstream: up, admin: admin, secret: admin.CreateToken("contract", []string{"read", "write", "delete"}, nil)}
	m, ok := env.App.Formats.Module(fx.Format())
	if !ok {
		t.Fatalf("format %s is not registered", fx.Format())
	}
	s.module = m
	s.findDefaults()
	t.Run("publish and download through hosted", s.publishAndDownload)
	t.Run("redeploy is rejected under deny_redeploy", s.redeployRejected)
	t.Run("download through group", s.downloadThroughGroup)
	t.Run("portal upload", s.portalUpload)
	t.Run("import is idempotent", s.importIdempotent)
	t.Run("versions are ordered by the format", s.versionOrdering)
	t.Run("details are extracted at publish and on refresh alike", s.detailsRefresh)
	t.Run("namespaces", s.namespaces)
	t.Run("cached packages are searchable until purged", s.cachedPackages)
}

func (s *suite) findDefaults() {
	d, ok := s.module.(format.Defaults)
	if !ok {
		s.t.Fatalf("format %s has no default repositories", s.fx.Format())
	}
	defs := d.DefaultRepositories(map[string]string{})
	for _, m := range defs.Members {
		switch {
		case m.Type == model.TypeHosted && m.Config.WritePolicy == model.WriteDenyRedeploy && s.hosted == "":
			s.hosted = m.Name
		case m.Type == model.TypeProxy && s.proxy == "":
			s.proxy = m.Name
		}
	}
	s.group = defs.Group.Name
	if s.hosted == "" || s.proxy == "" || s.group == "" || defs.Group.Config.Group == nil || defs.Group.Config.Group.WriteMember != s.hosted {
		s.t.Fatalf("default repositories need a deny_redeploy hosted write member, a proxy and a group: %+v", defs)
	}
}

type reply struct {
	status int
	body   []byte
}

func (s *suite) repo(t *testing.T, method, repo, path string, body []byte) reply {
	t.Helper()
	req, err := http.NewRequest(method, s.env.URL+"/repository/"+repo+"/"+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body == nil {
		req.Body = http.NoBody
	}
	req.SetBasicAuth("contract", s.secret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s/%s: %v", method, repo, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(resp.Body); err != nil {
		t.Fatal(err)
	}
	return reply{status: resp.StatusCode, body: buf.Bytes()}
}

func (s *suite) publish(t *testing.T, p Package) {
	t.Helper()
	for _, f := range s.fx.Publish(t, p) {
		if r := s.repo(t, http.MethodPut, s.hosted, f.Path, f.Body); r.status != http.StatusCreated && r.status != http.StatusOK {
			t.Fatalf("publish %s: status %d %s", f.Path, r.status, r.body)
		}
	}
}

func (s *suite) expectFile(t *testing.T, repo string, f File) {
	t.Helper()
	r := s.repo(t, http.MethodGet, repo, f.Path, nil)
	if r.status != http.StatusOK || !bytes.Equal(r.body, f.Body) {
		t.Fatalf("GET %s/%s: status %d, %d bytes, want %d bytes", repo, f.Path, r.status, len(r.body), len(f.Body))
	}
}

func (s *suite) expectListed(t *testing.T, repo string, p Package) {
	t.Helper()
	r := s.repo(t, http.MethodGet, repo, s.fx.Metadata(p), nil)
	if r.status != http.StatusOK || !bytes.Contains(r.body, []byte(p.Version)) {
		t.Fatalf("metadata %s/%s: status %d, missing %s:\n%s", repo, s.fx.Metadata(p), r.status, p.Version, r.body)
	}
}

func (s *suite) publishAndDownload(t *testing.T) {
	p := s.fx.Package("contract", "hosted", s.fx.Versions()[0])
	s.publish(t, p)
	s.expectFile(t, s.hosted, s.fx.Main(t, p))
	s.expectListed(t, s.hosted, p)
}

func (s *suite) redeployRejected(t *testing.T) {
	p := s.fx.Package("contract", "redeploy", s.fx.Versions()[0])
	s.publish(t, p)
	main := s.fx.Main(t, p)
	if r := s.repo(t, http.MethodPut, s.hosted, main.Path, main.Body); r.status != http.StatusConflict {
		t.Fatalf("redeploy %s: status %d, want 409: %s", main.Path, r.status, r.body)
	}
	s.expectFile(t, s.hosted, main)
}

func (s *suite) downloadThroughGroup(t *testing.T) {
	p := s.fx.Package("contract", "grouped", s.fx.Versions()[0])
	s.publish(t, p)
	s.expectFile(t, s.group, s.fx.Main(t, p))
	s.expectListed(t, s.group, p)
}

func (s *suite) portalUpload(t *testing.T) {
	p := s.fx.Package("contract", "portal", s.fx.Versions()[0])
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, part := range s.fx.PortalForm(t, p) {
		var err error
		if part.FileName == "" {
			err = w.WriteField(part.Name, string(part.Body))
		} else {
			err = writeFile(w, part)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	status, data, _ := s.admin.Do(http.MethodPost, "/api/v1/repositories/"+s.group+"/upload", buf.Bytes(), http.Header{"Content-Type": {w.FormDataContentType()}})
	var res struct {
		Repository string          `json:"repository"`
		Assets     []uploadedAsset `json:"assets"`
	}
	if status != http.StatusCreated || json.Unmarshal(data, &res) != nil || res.Repository != s.hosted || len(res.Assets) == 0 {
		t.Fatalf("portal upload through %s: status %d %s", s.group, status, data)
	}
	main := s.fx.Main(t, p)
	if !slices.ContainsFunc(res.Assets, func(a uploadedAsset) bool { return a.Path == main.Path }) {
		t.Fatalf("portal upload did not write %s: %s", main.Path, data)
	}
	s.expectFile(t, s.group, main)
	s.expectListed(t, s.hosted, p)
}

func writeFile(w *multipart.Writer, part Part) error {
	fw, err := w.CreateFormFile(part.Name, part.FileName)
	if err != nil {
		return err
	}
	_, err = fw.Write(part.Body)
	return err
}

type uploadedAsset struct {
	Path string `json:"path"`
}

func (s *suite) importIdempotent(t *testing.T) {
	imp, ok := s.module.(format.Importer)
	if !ok {
		t.Fatalf("format %s has no importer", s.fx.Format())
	}
	ctx := context.Background()
	target, err := s.env.App.Repos.Get(ctx, s.hosted)
	if err != nil {
		t.Fatal(err)
	}
	p := s.fx.Package("contract", "imported", s.fx.Versions()[0])
	files := s.fx.ImportFiles(t, p)
	main := s.fx.Main(t, p)
	if kind := imp.ImportKind(main.Path); kind != engine.ImportFile {
		t.Fatalf("ImportKind(%s) = %s", main.Path, kind)
	}
	if derived := s.fx.DerivedPath(p); derived != "" {
		if kind := imp.ImportKind(derived); kind != engine.ImportDerived {
			t.Fatalf("ImportKind(%s) = %s", derived, kind)
		}
		res, err := imp.Import(ctx, engine.ImportRequest{Repo: target, Path: derived, Body: strings.NewReader(""), Actor: "contract-import"})
		if err != nil || !res.Derived {
			t.Fatalf("import derived %s = %+v %v", derived, res, err)
		}
	}
	for _, f := range files {
		if _, err := imp.Import(ctx, engine.ImportRequest{Repo: target, Path: f.Path, Body: bytes.NewReader(f.Body), Actor: "contract-import"}); err != nil {
			t.Fatalf("import %s: %v", f.Path, err)
		}
	}
	first, err := s.env.App.Engine.FindVisibleAsset(ctx, target, main.Path)
	if err != nil || first.UploadedBy != "contract-import" {
		t.Fatalf("imported asset %s = %+v %v", main.Path, first, err)
	}
	for _, f := range files {
		_, err := imp.Import(ctx, engine.ImportRequest{Repo: target, Path: f.Path, Body: bytes.NewReader(f.Body), Actor: "contract-import"})
		if err != nil && !apperr.Is(err, apperr.Conflict) {
			t.Fatalf("import %s again: %v", f.Path, err)
		}
	}
	again, err := s.env.App.Engine.FindVisibleAsset(ctx, target, main.Path)
	if err != nil || again.ID != first.ID || again.Checksums != first.Checksums {
		t.Fatalf("asset changed after importing again: %+v -> %+v %v", first, again, err)
	}
	if got := s.componentVersions(t, p); len(got) != 1 || got[0] != p.Version {
		t.Fatalf("versions after importing twice = %v", got)
	}
	s.expectFile(t, s.hosted, main)
}

func (s *suite) componentVersions(t *testing.T, p Package) []string {
	t.Helper()
	name := s.fx.ComponentName(p)
	var page struct {
		Items []struct {
			ID         int64  `json:"id"`
			Name       string `json:"name"`
			Repository string `json:"repository"`
		} `json:"items"`
	}
	q := url.Values{"q": {name}, "repository": {s.hosted}}
	if status := s.admin.JSON(http.MethodGet, "/api/v1/components?"+q.Encode(), nil, &page); status != http.StatusOK {
		t.Fatalf("search %s: status %d", name, status)
	}
	for _, it := range page.Items {
		if it.Name != name || it.Repository != s.hosted {
			continue
		}
		var out []string
		cursor := ""
		for {
			var page struct {
				Items []struct {
					Version   string `json:"version"`
					FileCount int    `json:"file_count"`
				} `json:"items"`
				NextCursor string `json:"next_cursor"`
			}
			q := url.Values{"limit": {"2"}, "cursor": {cursor}}
			if status := s.admin.JSON(http.MethodGet, fmt.Sprintf("/api/v1/components/%d/versions?%s", it.ID, q.Encode()), nil, &page); status != http.StatusOK {
				t.Fatalf("component %d versions: status %d", it.ID, status)
			}
			for _, v := range page.Items {
				if v.FileCount == 0 {
					t.Fatalf("version %s of component %d lists no files", v.Version, it.ID)
				}
				out = append(out, v.Version)
			}
			if page.NextCursor == "" {
				break
			}
			cursor = page.NextCursor
		}
		if len(out) > 0 {
			var detail struct {
				Version string            `json:"version"`
				Assets  []json.RawMessage `json:"assets"`
			}
			path := fmt.Sprintf("/api/v1/components/%d/versions/%s", it.ID, url.PathEscape(out[0]))
			if status := s.admin.JSON(http.MethodGet, path, nil, &detail); status != http.StatusOK || detail.Version != out[0] || len(detail.Assets) == 0 {
				t.Fatalf("version detail %s: status %d %+v", path, status, detail)
			}
		}
		return out
	}
	t.Fatalf("component %s not found in %s: %+v", name, s.hosted, page.Items)
	return nil
}

func (s *suite) versionOrdering(t *testing.T) {
	ascending := s.fx.Versions()
	if len(ascending) < 3 {
		t.Fatal("the fixture needs at least three versions")
	}
	v, ok := s.module.(format.Versions)
	if !ok {
		t.Fatalf("format %s has no version comparison", s.fx.Format())
	}
	for i := 1; i < len(ascending); i++ {
		if v.CompareVersions(ascending[i-1], ascending[i]) >= 0 || v.CompareVersions(ascending[i], ascending[i-1]) <= 0 {
			t.Fatalf("CompareVersions does not order %s before %s", ascending[i-1], ascending[i])
		}
	}
	order := append(slices.Clone(ascending[1:]), ascending[0])
	var p Package
	for _, version := range order {
		p = s.fx.Package("contract", "ordered", version)
		s.publish(t, p)
	}
	want := slices.Clone(ascending)
	slices.Reverse(want)
	if got := s.componentVersions(t, p); !slices.Equal(got, want) {
		t.Fatalf("component versions = %v, want %v", got, want)
	}
}

func (s *suite) detailsRefresh(t *testing.T) {
	ctx := t.Context()
	det, ok := s.module.(format.Details)
	if !ok {
		t.Fatalf("format %s does not extract package details", s.fx.Format())
	}
	p := s.fx.Package("contract", "details", s.fx.Versions()[0])
	s.publish(t, p)
	st := s.env.App.Engine.Store()
	repo, err := st.GetRepository(ctx, s.hosted)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := st.FindPackage(ctx, repo.ID, s.fx.ComponentName(p))
	if err != nil {
		t.Fatal(err)
	}
	v, err := st.FindVersion(ctx, pkg.ID, p.Version)
	if err != nil {
		t.Fatal(err)
	}
	published, err := st.GetVersionDetails(ctx, v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveVersionDetails(ctx, v.ID, model.VersionDetails{Description: "stale"}, s.env.Clock.Now()); err != nil {
		t.Fatal(err)
	}
	if err := det.RefreshDetails(ctx, repo, v); err != nil {
		t.Fatalf("refresh details: %v", err)
	}
	refreshed, err := st.GetVersionDetails(ctx, v.ID)
	if err != nil || !reflect.DeepEqual(published, refreshed) {
		t.Fatalf("details at publish %+v differ from refreshed %+v (%v)", published, refreshed, err)
	}
	if n := det.VersionNotice(v, refreshed); n != nil {
		t.Fatalf("a fresh version has notice %+v", n)
	}
	missing := v
	missing.ID, missing.Version = 0, "0.0.0-missing"
	if err := det.RefreshDetails(ctx, repo, missing); err == nil {
		t.Fatal("refreshing a version without files succeeded")
	}
}

func (s *suite) namespaces(t *testing.T) {
	inside := s.fx.Package("internal", "secret", s.fx.Versions()[0])
	outside := s.fx.Package("contract", "public", s.fx.Versions()[0])
	prefix := s.fx.NamespacePrefix(inside)
	register := func(prefix string) (int, []byte) {
		b, _ := json.Marshal(map[string]string{"format": string(s.fx.Format()), "prefix": prefix, "owner_group": "contract-owners"})
		status, data, _ := s.admin.Do(http.MethodPost, "/api/v1/namespaces", b, http.Header{"Content-Type": {"application/json"}})
		return status, data
	}
	if _, ok := s.module.(format.Namespaces); !ok {
		if status, data := register(prefix); status != http.StatusBadRequest {
			t.Fatalf("namespace for a format without namespaces: status %d %s", status, data)
		}
		return
	}
	if status, data := register(s.fx.InvalidNamespacePrefix()); status != http.StatusBadRequest {
		t.Fatalf("invalid namespace prefix %q: status %d %s", s.fx.InvalidNamespacePrefix(), status, data)
	}
	if status, data := register(prefix); status != http.StatusCreated {
		t.Fatalf("register namespace %q: status %d %s", prefix, status, data)
	}
	hidden, public := s.fx.Main(t, inside), s.fx.Main(t, outside)
	s.upstream.PutWithSHA1(hidden.Path, hidden.Body)
	s.upstream.PutWithSHA1(public.Path, public.Body)
	if extra, ok := s.fx.(UpstreamFiles); ok {
		for _, p := range []Package{inside, outside} {
			for _, f := range extra.UpstreamFiles(t, p) {
				s.upstream.Put(f.Path, f.Body)
			}
		}
	}
	if r := s.repo(t, http.MethodGet, s.proxy, hidden.Path, nil); r.status != http.StatusNotFound {
		t.Fatalf("proxy fetched %s inside namespace %s: status %d", hidden.Path, prefix, r.status)
	}
	if hits := s.upstream.Hits(hidden.Path); hits != 0 {
		t.Fatalf("upstream was asked for %s inside namespace %s: %d hits", hidden.Path, prefix, hits)
	}
	s.expectFile(t, s.proxy, public)
}
