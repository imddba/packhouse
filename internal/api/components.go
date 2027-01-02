package api

import (
	"context"
	"encoding/base64"
	"io"
	"mime"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"

	"example.com/packhouse/internal/api/gen"
	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/obs"
	"example.com/packhouse/internal/pkgmeta"
)

const (
	defaultVersionPage = 20
	maxVersionPage     = 100
	maxVersionFiles    = 500
	bundledFileCSP     = "sandbox; default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'"
)

var base64URL = base64.RawURLEncoding

type structuredQuery struct {
	text      string
	namespace string
	name      string
}

func parseQuery(q string) structuredQuery {
	var out structuredQuery
	var text []string
	for _, tok := range strings.Fields(q) {
		switch {
		case strings.HasPrefix(tok, "g:") && len(tok) > 2:
			out.namespace = tok[2:]
		case strings.HasPrefix(tok, "a:") && len(tok) > 2:
			out.name = tok[2:]
		case strings.HasPrefix(tok, "@") && strings.Contains(tok, "/"):
			scope, rest, _ := strings.Cut(tok, "/")
			out.namespace = scope
			if rest != "" {
				text = append(text, rest)
			}
		default:
			text = append(text, tok)
		}
	}
	out.text = strings.Join(text, " ")
	return out
}

type searchScope struct {
	ids     []int64
	proxies []int64
	group   *engine.Repository
	hosted  []engine.Repository
}

func (s *Server) searchRepositories(ctx context.Context, p engine.Principal, want, fmtName string) (searchScope, error) {
	scope := searchScope{ids: []int64{}}
	repos, err := s.repos.List(ctx)
	if err != nil {
		return scope, err
	}
	var candidates []engine.Repository
	if want == "" {
		candidates = repos
	} else {
		root, err := s.repos.Get(ctx, want)
		if apperr.Is(err, apperr.NotFound) {
			return scope, nil
		}
		if err != nil {
			return scope, err
		}
		if !s.visibleTo(ctx, p, root) {
			return scope, nil
		}
		if root.Type == engine.TypeGroup {
			scope.group = &root
		}
		candidates, err = s.expandGroup(ctx, root, map[int64]bool{})
		if err != nil {
			return scope, err
		}
	}
	for _, repo := range candidates {
		if repo.Type == engine.TypeGroup || (fmtName != "" && string(repo.Format) != fmtName) || slices.Contains(scope.ids, repo.ID) {
			continue
		}
		if !s.visibleTo(ctx, p, repo) {
			continue
		}
		scope.ids = append(scope.ids, repo.ID)
		if repo.Type == engine.TypeProxy {
			scope.proxies = append(scope.proxies, repo.ID)
		} else {
			scope.hosted = append(scope.hosted, repo)
		}
	}
	return scope, nil
}

func (s *Server) shadowed(ctx context.Context, scope searchScope, repo engine.Repository, name string) (bool, error) {
	group := scope.group
	if group == nil || repo.Type != engine.TypeProxy || !group.Config.Group.ShieldEnabled(s.formats.SameNameShieldDefault(group.Format)) {
		return false, nil
	}
	if group.Config.Group != nil && len(group.Config.Group.ShieldExceptions) > 0 && engine.NameAllowed(group.Config.Group.ShieldExceptions, name) {
		return false, nil
	}
	store := s.eng.Store()
	for _, m := range scope.hosted {
		pkg, err := store.FindPackage(ctx, m.ID, name)
		if apperr.Is(err, apperr.NotFound) {
			continue
		}
		if err != nil {
			return false, err
		}
		versions, err := store.ListVersions(ctx, pkg.ID)
		if err != nil {
			return false, err
		}
		if len(versions) > 0 {
			return true, nil
		}
	}
	return false, nil
}

func (s *Server) expandGroup(ctx context.Context, repo engine.Repository, seen map[int64]bool) ([]engine.Repository, error) {
	if seen[repo.ID] {
		return nil, nil
	}
	seen[repo.ID] = true
	if repo.Type != engine.TypeGroup {
		return []engine.Repository{repo}, nil
	}
	members, err := s.repos.Members(ctx, repo)
	if err != nil {
		return nil, err
	}
	var out []engine.Repository
	for _, m := range members {
		sub, err := s.expandGroup(ctx, m, seen)
		if err != nil {
			return nil, err
		}
		out = append(out, sub...)
	}
	return out, nil
}

func (s *Server) SearchComponents(w http.ResponseWriter, r *http.Request, params gen.SearchComponentsParams) {
	ctx := r.Context()
	p := s.identity(r).Principal
	scope, err := s.searchRepositories(ctx, p, deref(params.Repository), deref(params.Format))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sort := engine.SortRelevance
	switch deref(params.Sort) {
	case gen.Downloads:
		sort = engine.SortDownloads
	case gen.Relevance, "":
	default:
		s.fail(w, r, apperr.New(apperr.Invalid, "sort must be relevance or downloads"))
		return
	}
	q := parseQuery(deref(params.Q))
	page, err := s.eng.Store().SearchPackages(ctx, engine.SearchQuery{
		Text: q.text, Namespace: q.namespace, Name: q.name, Checksum: deref(params.Checksum), Repositories: scope.ids, Proxies: scope.proxies,
		Sort: sort, Cursor: deref(params.Cursor), Limit: deref(params.Limit),
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	repos, err := s.repos.List(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	byID := make(map[int64]engine.Repository, len(repos))
	for _, repo := range repos {
		byID[repo.ID] = repo
	}
	out := gen.ComponentPage{Items: make([]gen.ComponentSummary, 0, len(page.Items)), NextCursor: strPtr(page.NextCursor)}
	for _, it := range page.Items {
		repo, ok := byID[it.RepositoryID]
		if !ok || !s.packageAllows(ctx, p, repo, it.Package, engine.ActionRead) {
			continue
		}
		hidden, err := s.shadowed(ctx, scope, repo, it.Name)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if !hidden {
			out.Items = append(out.Items, toComponentSummary(s.currentSummary(ctx, it), repo))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) currentSummary(ctx context.Context, it engine.PackageSummary) engine.PackageSummary {
	if it.LatestCurrent {
		return it
	}
	store := s.eng.Store()
	full, err := store.GetPackageSummary(ctx, it.ID)
	if err == nil {
		_, err = format.RefreshLatest(ctx, s.formats, store, full.Format, full.Package)
	}
	if err == nil {
		full, err = store.GetPackageSummary(ctx, it.ID)
	}
	if err != nil {
		s.log.WarnContext(ctx, "refresh latest version failed", obs.FieldPackage, it.Name, obs.FieldError, err)
		return it
	}
	return full
}

func toComponentSummary(it engine.PackageSummary, repo engine.Repository) gen.ComponentSummary {
	out := gen.ComponentSummary{
		Id: it.ID, Repository: it.RepositoryName, Format: string(it.Format), Name: it.Name, Namespace: it.Namespace,
		LatestVersion: strPtr(it.LatestVersion), Description: strPtr(it.Description), VersionCount: it.VersionCount,
		DownloadCount: it.DownloadCount, LastDownloadedAt: timePtr(it.LastDownloadedAt), UpdatedAt: it.UpdatedAt.UTC(),
	}
	if repo.Type == engine.TypeProxy {
		cached := true
		out.Cached = &cached
	}
	return out
}

type componentView struct {
	summary  engine.PackageSummary
	repo     engine.Repository
	versions []engine.Version
	details  format.Details
	resolved format.PackageVersions
	view     format.PackageView
	latest   *engine.Version
}

func (s *Server) loadComponent(r *http.Request, id int64) (*componentView, error) {
	ctx := r.Context()
	store := s.eng.Store()
	sum, err := store.GetPackageSummary(ctx, id)
	if err != nil {
		return nil, err
	}
	repo, err := store.GetRepositoryByID(ctx, sum.RepositoryID)
	if err != nil {
		return nil, err
	}
	if !s.packageAllows(ctx, s.identity(r).Principal, repo, sum.Package, engine.ActionRead) {
		return nil, apperr.New(apperr.NotFound, "package not found")
	}
	versions, err := store.ListVersionKeys(ctx, sum.ID)
	if err != nil {
		return nil, err
	}
	c := &componentView{summary: sum, repo: repo}
	c.details, _ = format.Capability[format.Details](s.formats, repo.Format)
	c.resolved = format.ResolveVersions(s.formats, repo.Format, sum.Package, versions)
	c.versions, c.view, c.latest = c.resolved.Versions, c.resolved.View, c.resolved.LatestVersion()
	if !sum.LatestCurrent {
		s.saveLatest(ctx, sum.Package, c.latest)
	}
	return c, nil
}

func (s *Server) saveLatest(ctx context.Context, pkg engine.Package, latest *engine.Version) {
	version := ""
	if latest != nil {
		version = latest.Version
	}
	if err := s.eng.Store().SetLatestVersion(ctx, pkg.ID, pkg.Revision, version); err != nil {
		s.log.WarnContext(ctx, "record latest version failed", obs.FieldPackage, pkg.Name, obs.FieldError, err)
	}
}

func (s *Server) packageAllows(ctx context.Context, p engine.Principal, repo engine.Repository, pkg engine.Package, action engine.Action) bool {
	path := ""
	if d, ok := format.Capability[format.Details](s.formats, repo.Format); ok {
		path = d.PackagePath(pkg)
	}
	return s.authz.Can(ctx, p, repo, path, action)
}

func (c *componentView) prerelease(version string) bool {
	return c.resolved.Prerelease(version)
}

func (c *componentView) latestDetails(ctx context.Context, store engine.Store) (engine.VersionDetails, error) {
	if c.latest == nil {
		return engine.VersionDetails{}, nil
	}
	return store.GetVersionDetails(ctx, c.latest.ID)
}

func (c *componentView) tagsOf(version string) []string {
	out := []string{}
	for tag, v := range c.view.Tags {
		if v == version {
			out = append(out, tag)
		}
	}
	slices.Sort(out)
	return out
}

func (c *componentView) versionSummary(v engine.VersionSummary, latest engine.VersionDetails) gen.ComponentVersionSummary {
	out := gen.ComponentVersionSummary{
		Version: v.Version.Version, Status: string(v.Status), PublishedBy: v.PublishedBy, PublishedAt: v.PublishedAt.UTC(),
		Tags: c.tagsOf(v.Version.Version), FileCount: v.FileCount, Size: v.TotalSize, DownloadCount: v.DownloadCount,
	}
	out.Prerelease = c.prerelease(v.Version.Version)
	if c.details != nil {
		if n := c.details.VersionNotice(v.Version, latest); n != nil {
			out.Notice = &gen.VersionNotice{Kind: string(n.Kind), Message: n.Message}
		}
	}
	return out
}

func toVersionDetails(d engine.VersionDetails) gen.VersionDetails {
	deps := make([]gen.Dependency, 0, len(d.Dependencies))
	for _, dep := range d.Dependencies {
		deps = append(deps, gen.Dependency{Name: dep.Name, Version: strPtr(dep.Version), Scope: strPtr(dep.Scope)})
	}
	return gen.VersionDetails{
		Description: d.Description, License: d.License, Homepage: d.Homepage, RepositoryUrl: d.RepositoryURL,
		ReadmeHtml: d.ReadmeHTML, ReadmeTruncated: d.ReadmeTruncated, Deprecated: d.Deprecated, Dependencies: deps,
		Keywords: listPtr(d.Keywords), Authors: listPtr(d.Authors),
	}
}

func listPtr(items []string) *[]string {
	if len(items) == 0 {
		return nil
	}
	return &items
}

func (s *Server) GetComponent(w http.ResponseWriter, r *http.Request, id gen.ID) {
	ctx := r.Context()
	c, err := s.loadComponent(r, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sum := toComponentSummary(c.summary, c.repo)
	tags := c.view.Tags
	out := gen.ComponentDetail{
		Id: sum.Id, Repository: sum.Repository, Format: sum.Format, Name: sum.Name, Namespace: sum.Namespace,
		Description: sum.Description, VersionCount: len(c.versions), DownloadCount: sum.DownloadCount,
		LastDownloadedAt: sum.LastDownloadedAt, UpdatedAt: sum.UpdatedAt, Tags: tags, Cached: sum.Cached,
		CanDelete:    s.canDelete(ctx, s.identity(r).Principal, c.repo, c.summary.Package),
		CanDeprecate: s.canDeprecate(ctx, s.identity(r).Principal, c.repo, c.summary.Package),
	}
	if c.repo.Type == engine.TypeProxy && c.repo.Config.Proxy != nil {
		out.UpstreamUrl = strPtr(withoutUserinfo(c.repo.Config.Proxy.UpstreamURL))
	}
	if c.latest != nil {
		out.LatestVersion = strPtr(c.latest.Version)
		d, err := c.latestDetails(ctx, s.eng.Store())
		if err != nil {
			s.fail(w, r, err)
			return
		}
		details := toVersionDetails(d)
		out.Details = &details
		out.Description = strPtr(d.Description)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) ListComponentVersions(w http.ResponseWriter, r *http.Request, id gen.ID, params gen.ListComponentVersionsParams) {
	ctx := r.Context()
	c, err := s.loadComponent(r, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	limit := deref(params.Limit)
	if limit <= 0 {
		limit = defaultVersionPage
	}
	limit = min(limit, maxVersionPage)
	start := 0
	if params.Cursor != nil && *params.Cursor != "" {
		after, err := decodeVersionCursor(*params.Cursor)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		start = c.indexAfter(after)
	}
	end := min(start+limit, len(c.versions))
	page := c.versions[start:end]
	ids := make([]int64, 0, len(page))
	for _, v := range page {
		ids = append(ids, v.ID)
	}
	store := s.eng.Store()
	summaries, err := store.VersionSummaries(ctx, ids)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	latest, err := c.latestDetails(ctx, store)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	byID := make(map[int64]engine.VersionSummary, len(summaries))
	for _, sum := range summaries {
		byID[sum.ID] = sum
	}
	out := gen.ComponentVersionPage{Items: make([]gen.ComponentVersionSummary, 0, len(page))}
	for _, v := range page {
		if sum, ok := byID[v.ID]; ok {
			out.Items = append(out.Items, c.versionSummary(sum, latest))
		}
	}
	if end < len(c.versions) && len(page) > 0 {
		out.NextCursor = strPtr(encodeVersionCursor(page[len(page)-1].Version))
	}
	writeJSON(w, http.StatusOK, out)
}

func (c *componentView) indexAfter(after string) int {
	for i, v := range c.versions {
		if v.Version == after {
			return i + 1
		}
	}
	for i, v := range c.versions {
		cmp, ok := c.resolved.Compare(v.Version, after)
		if !ok {
			return len(c.versions)
		}
		if cmp < 0 {
			return i
		}
	}
	return len(c.versions)
}

func (s *Server) GetComponentVersion(w http.ResponseWriter, r *http.Request, id gen.ID, version string) {
	ctx := r.Context()
	c, err := s.loadComponent(r, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	idx := slices.IndexFunc(c.versions, func(v engine.Version) bool { return v.Version == version })
	if idx < 0 {
		s.fail(w, r, apperr.New(apperr.NotFound, "version "+version+" not found"))
		return
	}
	store := s.eng.Store()
	summaries, err := store.VersionSummaries(ctx, []int64{c.versions[idx].ID})
	if err != nil || len(summaries) == 0 {
		s.fail(w, r, notFoundOr(err, "version "+version+" not found"))
		return
	}
	files, err := store.ListVersionFiles(ctx, c.versions[idx].ID, maxVersionFiles+1)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	details, err := store.GetVersionDetails(ctx, c.versions[idx].ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	latest := details
	if c.latest != nil && c.latest.ID != c.versions[idx].ID {
		if latest, err = c.latestDetails(ctx, store); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	sum := c.versionSummary(summaries[0], latest)
	out := gen.ComponentVersionDetail{
		Version: sum.Version, Status: sum.Status, PublishedBy: sum.PublishedBy, PublishedAt: sum.PublishedAt,
		Prerelease: sum.Prerelease, Tags: sum.Tags, Notice: sum.Notice, FileCount: sum.FileCount, Size: sum.Size,
		DownloadCount: sum.DownloadCount, Details: toVersionDetails(details), MoreAssets: len(files) > maxVersionFiles,
		CanDelete:    s.canDelete(ctx, s.identity(r).Principal, c.repo, c.summary.Package),
		CanDeprecate: s.canDeprecate(ctx, s.identity(r).Principal, c.repo, c.summary.Package),
	}
	files = files[:min(len(files), maxVersionFiles)]
	out.Assets = make([]gen.Asset, 0, len(files))
	for _, a := range files {
		out.Assets = append(out.Assets, s.toAsset(c.repo.Name, a))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) GetComponentFile(w http.ResponseWriter, r *http.Request, id gen.ID, version string, params gen.GetComponentFileParams) {
	c, err := s.loadComponent(r, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	idx := slices.IndexFunc(c.versions, func(v engine.Version) bool { return v.Version == version })
	if idx < 0 {
		s.fail(w, r, apperr.New(apperr.NotFound, "version "+version+" not found"))
		return
	}
	files, ok := format.Capability[format.BundledFiles](s.formats, c.repo.Format)
	if !ok {
		s.fail(w, r, apperr.New(apperr.NotFound, "packages of this format do not contain browsable files"))
		return
	}
	f, err := files.OpenBundledFile(r.Context(), c.repo, c.summary.Package, c.versions[idx], params.Path)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer func() { _ = f.Body.Close() }()
	contentType, inline := pkgmeta.BundledFileType(params.Path)
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Content-Length", strconv.FormatInt(f.Size, 10))
	h.Set("Cache-Control", "private, max-age=300")
	h.Set("Content-Security-Policy", bundledFileCSP)
	if !inline {
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(params.Path)}))
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, f.Body)
}

func notFoundOr(err error, msg string) error {
	if err != nil {
		return err
	}
	return apperr.New(apperr.NotFound, msg)
}

func encodeVersionCursor(v string) string {
	return base64URL.EncodeToString([]byte(v))
}

func decodeVersionCursor(c string) (string, error) {
	b, err := base64URL.DecodeString(c)
	if err != nil || len(b) == 0 {
		return "", apperr.New(apperr.Invalid, "invalid cursor")
	}
	return string(b), nil
}
