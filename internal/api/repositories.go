package api

import (
	"context"
	"encoding/json"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"example.com/packhouse/internal/api/gen"
	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/auth"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/obs"
)

var repoNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

const maxRepositoryDescription = 500

func (s *Server) repoURL(name string) string {
	return strings.TrimSuffix(s.cfg.BaseURL, "/") + "/repository/" + name + "/"
}

func (s *Server) toRepository(ctx context.Context, r engine.Repository, p engine.Principal) gen.Repository {
	c := r.Config
	out := gen.Repository{
		Name: r.Name, Format: string(r.Format), Type: gen.RepositoryType(r.Type), Url: s.repoURL(r.Name),
		Visibility: gen.Visibility(c.Visibility), MigrationState: gen.MigrationState(r.MigrationState()), CreatedAt: r.CreatedAt.UTC(),
	}
	out.Settings = settingsOut(r.Format, c.Settings)
	out.Description = strPtr(c.Description)
	if r.Type == engine.TypeHosted {
		wp := gen.WritePolicy(c.WritePolicy)
		out.WritePolicy = &wp
		if len(c.AllowedNames) > 0 {
			names := c.AllowedNames
			out.AllowedNames = &names
		}
		if c.MaxFileSize > 0 {
			size := c.MaxFileSize
			out.MaxFileSize = &size
		}
		check := c.UpstreamNameCheck()
		out.UpstreamNameCheck = &check
	}
	if c.Proxy != nil {
		mode := gen.ProxySettingsMode(c.Proxy.Mode)
		authType := gen.ProxySettingsAuthType(c.Proxy.Auth.Type)
		out.Proxy = &gen.ProxySettings{
			UpstreamUrl: withoutUserinfo(c.Proxy.UpstreamURL), Mode: &mode,
			MetadataTtlSeconds: intPtr(c.Proxy.MetadataTTLSeconds), NegativeTtlSeconds: intPtr(c.Proxy.NegativeTTLSeconds),
			StaleGraceSeconds: intPtr(c.Proxy.StaleGraceSeconds), AuthType: &authType,
		}
		if auth.ActsAsAdmin(p) {
			out.Proxy.UpstreamUrl = c.Proxy.UpstreamURL
			out.Proxy.AuthUsername, out.Proxy.AuthHeader, out.Proxy.HttpProxy = strPtr(c.Proxy.Auth.Username), strPtr(c.Proxy.Auth.Header), strPtr(c.Proxy.HTTPProxy)
		}
		if len(c.Proxy.DenyPaths) > 0 {
			deny := slices.Clone(c.Proxy.DenyPaths)
			out.Proxy.DenyPaths = &deny
		}
	}
	if r.Type == engine.TypeGroup {
		members := make([]string, 0, len(r.Members))
		for _, m := range engine.SortMembers(r.Members) {
			members = append(members, m.Name)
		}
		out.Members = &members
		if c.Group != nil && c.Group.WriteMember != "" {
			wm := c.Group.WriteMember
			out.WriteMember = &wm
		}
		shield := c.Group.ShieldEnabled(s.formats.SameNameShieldDefault(r.Format))
		out.SameNameShield = &shield
		if c.Group != nil && len(c.Group.ShieldExceptions) > 0 {
			exceptions := slices.Clone(c.Group.ShieldExceptions)
			out.SameNameShieldExceptions = &exceptions
		}
	}
	if auth.ActsAsAdmin(p) {
		out.Bucket = strPtr(r.Bucket)
		out.Nexus = toNexusSource(c.Nexus)
	}
	canWrite := false
	switch r.Type {
	case engine.TypeHosted:
		canWrite = s.authz.Can(ctx, p, r, "", engine.ActionWrite)
	case engine.TypeGroup:
		if c.Group != nil && c.Group.WriteMember != "" {
			if target, err := s.repos.Get(ctx, c.Group.WriteMember); err == nil {
				canWrite = s.authz.Can(ctx, p, target, "", engine.ActionWrite)
			}
		}
	}
	canAdmin := s.authz.IsRepoAdmin(ctx, p, r)
	canDelete := r.Type == engine.TypeHosted && !p.Anonymous && s.authz.Can(ctx, p, r, "", engine.ActionDelete)
	out.CanWrite, out.CanDelete, out.CanAdmin = &canWrite, &canDelete, &canAdmin
	return out
}

func withoutUserinfo(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if u.User == nil {
		return raw
	}
	u.User = nil
	return u.String()
}

func intPtr(v int) *int {
	if v == 0 {
		return nil
	}
	return &v
}

func (s *Server) visibleTo(ctx context.Context, p engine.Principal, r engine.Repository) bool {
	if r.Config.Visibility == engine.VisibilityHidden && !p.Admin {
		return false
	}
	return s.authz.Can(ctx, p, r, "", engine.ActionRead)
}

func (s *Server) ListRepositories(w http.ResponseWriter, r *http.Request) {
	p := s.identity(r).Principal
	repos, err := s.repos.List(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	slices.SortFunc(repos, func(a, b engine.Repository) int { return strings.Compare(a.Name, b.Name) })
	stats := s.repositoryStats(r.Context())
	var groups map[int64][]string
	if auth.ActsAsAdmin(p) {
		groups = s.memberOf(r.Context())
	}
	items := make([]gen.Repository, 0, len(repos))
	for _, repo := range repos {
		if s.visibleTo(r.Context(), p, repo) {
			out := s.toRepository(r.Context(), repo, p)
			out.Stats = statsOut(stats[repo.ID])
			if groups != nil && repo.Type != engine.TypeGroup {
				in := groups[repo.ID]
				if in == nil {
					in = []string{}
				}
				out.MemberOf = &in
			}
			items = append(items, out)
		}
	}
	writeJSON(w, http.StatusOK, gen.RepositoryList{Items: items})
}

func (s *Server) readableRepo(r *http.Request, name string) (engine.Repository, engine.Principal, error) {
	p := s.identity(r).Principal
	repo, err := s.repos.Get(r.Context(), name)
	if err != nil {
		return engine.Repository{}, p, err
	}
	if !s.authz.Can(r.Context(), p, repo, "", engine.ActionRead) {
		return engine.Repository{}, p, apperr.New(apperr.NotFound, "repository not found")
	}
	return repo, p, nil
}

func (s *Server) GetRepository(w http.ResponseWriter, r *http.Request, name gen.RepositoryName) {
	repo, p, err := s.readableRepo(r, name)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := s.withMemberOf(r.Context(), s.toRepository(r.Context(), repo, p), repo, p)
	out.Stats = statsOut(s.repositoryStats(r.Context())[repo.ID])
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) repositoryStats(ctx context.Context) map[int64]engine.RepositoryStats {
	stats, err := s.eng.Store().ListRepositoryStats(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "read repository statistics failed", obs.FieldError, err)
		return nil
	}
	return stats
}

func statsOut(st engine.RepositoryStats) *gen.RepositoryStats {
	if st.ComputedAt.IsZero() {
		return nil
	}
	return &gen.RepositoryStats{Packages: st.Packages, Files: st.Files, Bytes: st.Bytes, ComputedAt: st.ComputedAt.UTC()}
}

func settingsOut(f engine.Format, raw json.RawMessage) *gen.FormatSettings {
	if len(raw) == 0 {
		return nil
	}
	b, err := json.Marshal(map[string]json.RawMessage{string(f): raw})
	if err != nil {
		return nil
	}
	var out gen.FormatSettings
	if err := json.Unmarshal(b, &out); err != nil || out == (gen.FormatSettings{}) {
		return nil
	}
	return &out
}

func settingsIn(f engine.Format, in *gen.FormatSettings) (json.RawMessage, error) {
	if in == nil {
		return nil, nil
	}
	b, err := json.Marshal(in)
	if err != nil {
		return nil, apperr.Wrap(apperr.Invalid, "invalid settings", err)
	}
	var byFormat map[string]json.RawMessage
	if err := json.Unmarshal(b, &byFormat); err != nil {
		return nil, apperr.Wrap(apperr.Invalid, "invalid settings", err)
	}
	for name := range byFormat {
		if name != string(f) {
			return nil, apperr.New(apperr.Invalid, "settings."+name+" does not apply to "+string(f)+" repositories")
		}
	}
	return byFormat[string(f)], nil
}

func (s *Server) applyFormatSettings(repo *engine.Repository, in *gen.FormatSettings) (engine.WritePolicy, error) {
	raw, err := settingsIn(repo.Format, in)
	if err != nil {
		return "", err
	}
	mod, ok := format.Capability[format.Settings](s.formats, repo.Format)
	if !ok {
		if raw != nil {
			return "", apperr.New(apperr.Invalid, "the "+string(repo.Format)+" format has no settings")
		}
		return "", nil
	}
	settings, err := mod.NormalizeSettings(repo.Type, repo.Config.Settings, raw)
	if err != nil {
		return "", err
	}
	repo.Config.Settings = settings
	return mod.DefaultWritePolicy(settings), nil
}

func (s *Server) applySettings(ctx context.Context, repo *engine.Repository, in gen.RepositorySettings) error {
	c := &repo.Config
	if in.Visibility != nil {
		c.Visibility = engine.Visibility(*in.Visibility)
	}
	if c.Visibility == "" {
		c.Visibility = engine.VisibilityPublic
	}
	switch c.Visibility {
	case engine.VisibilityPublic, engine.VisibilityHidden, engine.VisibilityPrivate:
	default:
		return apperr.New(apperr.Invalid, "visibility must be public, hidden or private")
	}
	switch repo.Type {
	case engine.TypeHosted, engine.TypeProxy, engine.TypeGroup:
	default:
		return apperr.New(apperr.Invalid, "type must be hosted, proxy or group")
	}
	if in.Description != nil {
		d := strings.TrimSpace(*in.Description)
		if utf8.RuneCountInString(d) > maxRepositoryDescription {
			return apperr.New(apperr.Invalid, "description must be at most 500 characters")
		}
		c.Description = d
	}
	defaultWrite, err := s.applyFormatSettings(repo, in.Settings)
	if err != nil {
		return err
	}
	switch repo.Type {
	case engine.TypeHosted:
		return applyHosted(c, in, defaultWrite)
	case engine.TypeProxy:
		return applyProxy(c, in.Proxy)
	case engine.TypeGroup:
		return s.applyGroup(ctx, repo, in)
	}
	return apperr.New(apperr.Invalid, "type must be hosted, proxy or group")
}

func applyHosted(c *engine.RepoConfig, in gen.RepositorySettings, defaultWrite engine.WritePolicy) error {
	if in.WritePolicy != nil {
		c.WritePolicy = engine.WritePolicy(*in.WritePolicy)
	}
	if c.WritePolicy == "" {
		c.WritePolicy = engine.WriteDenyRedeploy
		if defaultWrite != "" {
			c.WritePolicy = defaultWrite
		}
	}
	switch c.WritePolicy {
	case engine.WriteDenyRedeploy, engine.WriteAllowRedeploy, engine.WriteReadOnly:
	default:
		return apperr.New(apperr.Invalid, "write_policy is invalid")
	}
	if in.AllowedNames != nil {
		c.AllowedNames = *in.AllowedNames
	}
	if in.MaxFileSize != nil {
		if *in.MaxFileSize < 0 {
			return apperr.New(apperr.Invalid, "max_file_size must not be negative")
		}
		c.MaxFileSize = *in.MaxFileSize
	}
	if in.UpstreamNameCheck != nil {
		check := *in.UpstreamNameCheck
		c.NameCheck = &check
	}
	c.Proxy, c.Group = nil, nil
	return nil
}

func applyProxy(c *engine.RepoConfig, in *gen.ProxySettings) error {
	if in == nil {
		if c.Proxy == nil {
			return apperr.New(apperr.Invalid, "proxy settings are required for proxy repositories")
		}
		return nil
	}
	prev := c.Proxy
	pc := &engine.ProxyConfig{UpstreamURL: strings.TrimSpace(in.UpstreamUrl), Mode: engine.ProxyOnline}
	if !strings.HasPrefix(pc.UpstreamURL, "http://") && !strings.HasPrefix(pc.UpstreamURL, "https://") {
		return apperr.New(apperr.Invalid, "upstream_url must be an http or https URL")
	}
	if in.Mode != nil {
		pc.Mode = engine.ProxyMode(*in.Mode)
	}
	if pc.Mode != engine.ProxyOnline && pc.Mode != engine.ProxyCacheOnly {
		return apperr.New(apperr.Invalid, "mode must be online or cache_only")
	}
	pc.MetadataTTLSeconds = deref(in.MetadataTtlSeconds)
	pc.NegativeTTLSeconds = deref(in.NegativeTtlSeconds)
	pc.StaleGraceSeconds = deref(in.StaleGraceSeconds)
	pc.HTTPProxy = deref(in.HttpProxy)
	pc.Auth.Type = string(deref(in.AuthType))
	pc.Auth.Username = deref(in.AuthUsername)
	pc.Auth.Header = deref(in.AuthHeader)
	secret := deref(in.AuthSecret)
	if secret == "" && prev != nil && prev.Auth.Type == pc.Auth.Type {
		pc.Auth.Password, pc.Auth.Token, pc.Auth.Value = prev.Auth.Password, prev.Auth.Token, prev.Auth.Value
	} else {
		switch pc.Auth.Type {
		case "basic":
			pc.Auth.Password = secret
		case "bearer":
			pc.Auth.Token = secret
		case "header":
			pc.Auth.Value = secret
		}
	}
	if in.DenyPaths != nil {
		deny, err := cleanDenyPaths(*in.DenyPaths)
		if err != nil {
			return err
		}
		pc.DenyPaths = deny
	} else if prev != nil {
		pc.DenyPaths = prev.DenyPaths
	}
	c.Proxy = pc
	c.Group = nil
	c.WritePolicy, c.NameCheck = "", nil
	return nil
}

func cleanDenyPaths(in []string) ([]string, error) {
	var out []string
	for _, raw := range in {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		p, err := engine.CleanPath(raw)
		if err != nil || p == "" {
			return nil, apperr.New(apperr.Invalid, "deny path is invalid: "+raw)
		}
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out, nil
}

func (s *Server) applyGroup(ctx context.Context, repo *engine.Repository, in gen.RepositorySettings) error {
	c := &repo.Config
	if in.Members != nil {
		members := make([]engine.Member, 0, len(*in.Members))
		for i, name := range *in.Members {
			m, err := s.repos.Get(ctx, name)
			if err != nil {
				return apperr.New(apperr.Invalid, "member repository not found: "+name)
			}
			if m.Format != repo.Format {
				return apperr.New(apperr.Invalid, "member "+name+" has a different format")
			}
			if m.Type == engine.TypeGroup {
				return apperr.New(apperr.Invalid, "groups cannot contain other groups")
			}
			if m.ID == repo.ID {
				return apperr.New(apperr.Invalid, "a group cannot contain itself")
			}
			members = append(members, engine.Member{RepositoryID: m.ID, Name: m.Name, Type: m.Type, Priority: (i + 1) * 10})
		}
		repo.Members = members
	}
	group := engine.GroupConfig{}
	if c.Group != nil {
		group = *c.Group
	}
	if in.WriteMember != nil {
		wm := *in.WriteMember
		if wm != "" {
			ok := false
			for _, m := range repo.Members {
				if m.Name == wm && m.Type == engine.TypeHosted {
					ok = true
				}
			}
			if !ok {
				return apperr.New(apperr.Invalid, "write_member must be a hosted member of the group")
			}
		}
		group.WriteMember = wm
	}
	if in.SameNameShield != nil {
		on := *in.SameNameShield
		group.SameNameShield = &on
	}
	if in.SameNameShieldExceptions != nil {
		exceptions, err := shieldExceptions(*in.SameNameShieldExceptions)
		if err != nil {
			return err
		}
		group.ShieldExceptions = exceptions
	}
	c.Group = nil
	if group.WriteMember != "" || group.SameNameShield != nil || len(group.ShieldExceptions) > 0 {
		c.Group = &group
	}
	c.Proxy = nil
	c.WritePolicy, c.NameCheck = "", nil
	return nil
}

func shieldExceptions(in []string) ([]string, error) {
	out := make([]string, 0, len(in))
	for _, p := range in {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, err := path.Match(p, ""); err != nil {
			return nil, apperr.New(apperr.Invalid, "same_name_shield_exceptions contains an invalid pattern: "+p)
		}
		out = append(out, p)
	}
	return out, nil
}

func ensureBucket(ctx context.Context, blobs engine.Blobs, autoCreate bool, bucket string) error {
	if bucket == "" {
		return nil
	}
	err := blobs.CheckBucket(ctx, bucket)
	if err == nil {
		return nil
	}
	if apperr.Is(err, apperr.NotFound) && autoCreate {
		return blobs.CreateBucket(ctx, bucket)
	}
	return apperr.Wrap(apperr.Invalid, "bucket "+bucket+" is not available", err)
}

func (s *Server) CreateRepository(w http.ResponseWriter, r *http.Request) {
	p, err := s.requireAdmin(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in gen.RepositoryInput
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	if !repoNamePattern.MatchString(in.Name) {
		s.fail(w, r, apperr.New(apperr.Invalid, "repository name may contain letters, digits, dot, underscore and hyphen"))
		return
	}
	if _, ok := s.formats.Module(engine.Format(in.Format)); !ok {
		s.fail(w, r, apperr.New(apperr.Invalid, "unsupported format: "+in.Format))
		return
	}
	repo := engine.Repository{Name: in.Name, Format: engine.Format(in.Format), Type: engine.RepoType(in.Type)}
	repo.Bucket = engine.BucketName(s.cfg.BucketPrefix, repo.Format, repo.Type)
	settings := gen.RepositorySettings{
		AllowedNames: in.AllowedNames, MaxFileSize: in.MaxFileSize, Members: in.Members, Proxy: in.Proxy, UpstreamNameCheck: in.UpstreamNameCheck,
		Settings: in.Settings, Visibility: in.Visibility, WriteMember: in.WriteMember, WritePolicy: in.WritePolicy,
		SameNameShield: in.SameNameShield, SameNameShieldExceptions: in.SameNameShieldExceptions, Description: in.Description,
	}
	if err := s.applySettings(r.Context(), &repo, settings); err != nil {
		s.fail(w, r, err)
		return
	}
	groups, err := s.groupsToJoin(r.Context(), repo, in.Groups)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := ensureBucket(r.Context(), s.blobs, s.cfg.AutoCreateBuckets, repo.Bucket); err != nil {
		s.fail(w, r, err)
		return
	}
	ids := make([]int64, 0, len(groups))
	names := make([]string, 0, len(groups))
	for _, g := range groups {
		ids, names = append(ids, g.ID), append(names, g.Name)
	}
	created, err := s.eng.Store().CreateRepositoryInGroups(r.Context(), repo, ids)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.repos.Invalidate()
	entry := auth.AuditEntry{Actor: p.Username, RemoteAddr: remoteAddr(r), Action: "repository_create", Repository: created.Name, Result: "success"}
	if len(names) > 0 {
		entry.Details = map[string]any{"groups": names}
	}
	s.auth.Audit(r.Context(), entry)
	writeJSON(w, http.StatusCreated, s.withMemberOf(r.Context(), s.toRepository(r.Context(), created, p), created, p))
}

func (s *Server) groupsToJoin(ctx context.Context, repo engine.Repository, names *[]string) ([]engine.Repository, error) {
	if names == nil || len(*names) == 0 {
		return nil, nil
	}
	if repo.Type == engine.TypeGroup {
		return nil, apperr.New(apperr.Invalid, "groups cannot contain other groups")
	}
	var out []engine.Repository
	for _, name := range *names {
		if slices.ContainsFunc(out, func(g engine.Repository) bool { return g.Name == name }) {
			continue
		}
		g, err := s.eng.Store().GetRepository(ctx, name)
		if err != nil {
			return nil, apperr.New(apperr.Invalid, "group repository not found: "+name)
		}
		if g.Type != engine.TypeGroup || g.Format != repo.Format {
			return nil, apperr.New(apperr.Invalid, name+" is not a "+string(repo.Format)+" group repository")
		}
		out = append(out, g)
	}
	return out, nil
}

func (s *Server) memberOf(ctx context.Context) map[int64][]string {
	repos, err := s.repos.List(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "list groups failed", obs.FieldError, err)
		return nil
	}
	out := map[int64][]string{}
	for _, g := range repos {
		if g.Type != engine.TypeGroup {
			continue
		}
		for _, m := range g.Members {
			out[m.RepositoryID] = append(out[m.RepositoryID], g.Name)
		}
	}
	for id := range out {
		slices.Sort(out[id])
	}
	return out
}

func (s *Server) withMemberOf(ctx context.Context, out gen.Repository, repo engine.Repository, p engine.Principal) gen.Repository {
	if repo.Type == engine.TypeGroup || !auth.ActsAsAdmin(p) {
		return out
	}
	groups := s.memberOf(ctx)[repo.ID]
	if groups == nil {
		groups = []string{}
	}
	out.MemberOf = &groups
	return out
}

func (s *Server) UpdateRepository(w http.ResponseWriter, r *http.Request, name gen.RepositoryName) {
	p, err := s.requireAdmin(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in gen.RepositoryUpdate
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	repo, err := s.eng.Store().GetRepository(r.Context(), name)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.applySettings(r.Context(), &repo, in); err != nil {
		s.fail(w, r, err)
		return
	}
	updated, err := s.eng.Store().UpdateRepository(r.Context(), repo)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.repos.Invalidate()
	s.auth.Audit(r.Context(), auth.AuditEntry{Actor: p.Username, RemoteAddr: remoteAddr(r), Action: "repository_update", Repository: name, Result: "success"})
	writeJSON(w, http.StatusOK, s.withMemberOf(r.Context(), s.toRepository(r.Context(), updated, p), updated, p))
}

func (s *Server) DeleteRepository(w http.ResponseWriter, r *http.Request, name gen.RepositoryName) {
	p, err := s.requireAdmin(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	repo, err := s.eng.Store().GetRepository(r.Context(), name)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.eng.Store().DeleteRepository(r.Context(), repo.ID); err != nil {
		if apperr.Is(err, apperr.Conflict) {
			err = apperr.New(apperr.Conflict, "repository is a member of a group; remove it from the group first")
		}
		s.fail(w, r, err)
		return
	}
	s.repos.Invalidate()
	s.auth.Audit(r.Context(), auth.AuditEntry{Actor: p.Username, RemoteAddr: remoteAddr(r), Action: "repository_delete", Repository: name, Result: "success"})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) toAsset(repo string, a engine.Asset) gen.Asset {
	url := s.repoURL(repo) + a.Path
	return gen.Asset{
		Id: a.ID, Repository: repo, Path: a.Path, DownloadUrl: &url, Size: a.Size, ContentType: strPtr(a.ContentType),
		Sha256: a.Checksums.SHA256, Sha1: a.Checksums.SHA1, Md5: a.Checksums.MD5, UploadedBy: a.UploadedBy,
		DownloadCount: a.DownloadCount, LastDownloadedAt: timePtr(a.LastDownloadedAt), CreatedAt: a.CreatedAt.UTC(),
	}
}

func (s *Server) BrowseRepository(w http.ResponseWriter, r *http.Request, name gen.RepositoryName, params gen.BrowseRepositoryParams) {
	repo, p, err := s.readableRepo(r, name)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	dir, err := engine.CleanPath(deref(params.Path))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	dir = strings.TrimSuffix(dir, "/")
	limit := deref(params.Limit)
	cursor := deref(params.Cursor)
	store := s.eng.Store()
	out := gen.BrowsePage{Items: []gen.BrowseEntry{}}
	switch repo.Type {
	case engine.TypeHosted:
		page, err := store.ListDirectory(r.Context(), repo.ID, dir, cursor, limit)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		for _, e := range page.Items {
			if !s.browsable(r.Context(), p, repo, e.Path, e.IsDir) {
				continue
			}
			entry := gen.BrowseEntry{Name: e.Name, Path: e.Path, IsDir: e.IsDir}
			if e.Asset != nil {
				a := s.toAsset(repo.Name, *e.Asset)
				entry.Asset = &a
			}
			out.Items = append(out.Items, entry)
		}
		out.NextCursor = strPtr(page.NextCursor)
	case engine.TypeProxy:
		page, err := store.ListProxyEntries(r.Context(), repo.ID, dir, cursor, limit)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		prefix := ""
		if dir != "" {
			prefix = dir + "/"
		}
		seen := map[string]bool{}
		for _, e := range page.Items {
			if e.Negative {
				continue
			}
			rest := strings.TrimPrefix(e.Path, prefix)
			if i := strings.Index(rest, "/"); i >= 0 {
				n := rest[:i]
				if !seen[n] && s.browsable(r.Context(), p, repo, prefix+n, true) {
					seen[n] = true
					out.Items = append(out.Items, gen.BrowseEntry{Name: n, Path: prefix + n, IsDir: true})
				}
				continue
			}
			if !s.browsable(r.Context(), p, repo, e.Path, false) {
				continue
			}
			a := s.toAsset(repo.Name, engine.Asset{
				ID: e.ID, Path: e.Path, Size: e.Size, ContentType: e.ContentType,
				Checksums: engine.Checksums{SHA256: e.SHA256, SHA1: e.SHA1}, CreatedAt: e.FetchedAt,
			})
			out.Items = append(out.Items, gen.BrowseEntry{Name: rest, Path: e.Path, Asset: &a})
		}
		out.NextCursor = strPtr(page.NextCursor)
	default:
		s.fail(w, r, apperr.New(apperr.Invalid, "browse a member repository of the group instead"))
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) browsable(ctx context.Context, p engine.Principal, repo engine.Repository, path string, dir bool) bool {
	if dir {
		return s.authz.CanBrowse(ctx, p, repo, path+"/")
	}
	return s.authz.Can(ctx, p, repo, path, engine.ActionRead)
}

func (s *Server) UploadToRepository(w http.ResponseWriter, r *http.Request, name gen.RepositoryName) {
	ctx := r.Context()
	p := s.identity(r).Principal
	repo, err := s.repos.Get(ctx, name)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	up, ok := format.Capability[format.PortalUpload](s.formats, repo.Format)
	if !ok {
		s.fail(w, r, apperr.New(apperr.Invalid, "portal upload is not supported for "+string(repo.Format)+" repositories"))
		return
	}
	mt, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/form-data" || params["boundary"] == "" {
		s.fail(w, r, apperr.New(apperr.Invalid, "expected multipart/form-data"))
		return
	}
	res, err := up.PortalUpload(ctx, repo, p, multipart.NewReader(r.Body, params["boundary"]))
	if err != nil {
		s.auth.Audit(ctx, auth.AuditEntry{Actor: p.Name(), RemoteAddr: remoteAddr(r), Action: "upload", Repository: repo.Name, Result: "failure", Details: failureDetails(err)})
		s.fail(w, r, err)
		return
	}
	out := gen.UploadResult{Repository: res.Target.Name, Assets: make([]gen.Asset, 0, len(res.Assets))}
	for _, a := range res.Assets {
		out.Assets = append(out.Assets, s.toAsset(res.Target.Name, a))
		s.auth.Audit(ctx, auth.AuditEntry{Actor: p.Name(), RemoteAddr: remoteAddr(r), Action: "upload", Repository: res.Target.Name, Path: a.Path, Result: "success"})
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) assetAction(w http.ResponseWriter, r *http.Request, name string, id int64, restore bool) {
	ctx := r.Context()
	p, err := s.requireUser(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	repo, err := s.repos.Get(ctx, name)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	a, err := s.eng.Store().GetAsset(ctx, repo.ID, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !s.authz.Can(ctx, p, repo, a.Path, engine.ActionDelete) {
		s.fail(w, r, apperr.New(apperr.Forbidden, "permission denied"))
		return
	}
	action := "delete"
	if restore {
		action = "restore"
		err = s.eng.RestoreAsset(ctx, repo, id, p.Username)
	} else {
		_, err = s.eng.DeleteAsset(ctx, repo, a.Path, p.Username)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.auth.Audit(ctx, auth.AuditEntry{Actor: p.Username, RemoteAddr: remoteAddr(r), Action: action, Repository: repo.Name, Path: a.Path, Result: "success"})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) DeleteAsset(w http.ResponseWriter, r *http.Request, name gen.RepositoryName, id gen.ID) {
	s.assetAction(w, r, name, id, false)
}

func (s *Server) RestoreAsset(w http.ResponseWriter, r *http.Request, name gen.RepositoryName, id gen.ID) {
	s.assetAction(w, r, name, id, true)
}
