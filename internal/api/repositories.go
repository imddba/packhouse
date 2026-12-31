package api

import (
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"example.com/packhouse/internal/adapter/maven"
	"example.com/packhouse/internal/api/gen"
	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/auth"
	"example.com/packhouse/internal/engine"
)

var repoNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

func (s *Server) repoURL(name string) string {
	return strings.TrimSuffix(s.cfg.BaseURL, "/") + "/repository/" + name + "/"
}

func (s *Server) toRepository(ctx context.Context, r engine.Repository, p engine.Principal) gen.Repository {
	c := r.Config
	out := gen.Repository{
		Name: r.Name, Format: string(r.Format), Type: gen.RepositoryType(r.Type), Url: s.repoURL(r.Name),
		Visibility: gen.Visibility(c.Visibility), MigrationState: gen.MigrationState(r.MigrationState()), CreatedAt: r.CreatedAt.UTC(),
	}
	if r.Type == engine.TypeHosted {
		wp, vp := gen.WritePolicy(c.WritePolicy), gen.VersionPolicy(c.VersionPolicy)
		out.WritePolicy, out.VersionPolicy = &wp, &vp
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
			UpstreamUrl: c.Proxy.UpstreamURL, Mode: &mode,
			MetadataTtlSeconds: intPtr(c.Proxy.MetadataTTLSeconds), NegativeTtlSeconds: intPtr(c.Proxy.NegativeTTLSeconds),
			StaleGraceSeconds: intPtr(c.Proxy.StaleGraceSeconds), AuthType: &authType,
			AuthUsername: strPtr(c.Proxy.Auth.Username), AuthHeader: strPtr(c.Proxy.Auth.Header), HttpProxy: strPtr(c.Proxy.HTTPProxy),
			SumdbName: strPtr(c.Proxy.SumDBName), SumdbUrl: strPtr(c.Proxy.SumDBURL),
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
	}
	if p.Admin {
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
	out.CanWrite, out.CanAdmin = &canWrite, &canAdmin
	return out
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
	items := make([]gen.Repository, 0, len(repos))
	for _, repo := range repos {
		if s.visibleTo(r.Context(), p, repo) {
			items = append(items, s.toRepository(r.Context(), repo, p))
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
	writeJSON(w, http.StatusOK, s.toRepository(r.Context(), repo, p))
}

func bucketFor(prefix string, format engine.Format, typ engine.RepoType) string {
	switch typ {
	case engine.TypeHosted:
		return prefix + string(format) + "-hosted"
	case engine.TypeProxy:
		return prefix + "cache"
	}
	return ""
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
	case engine.TypeHosted:
		return applyHosted(c, in)
	case engine.TypeProxy:
		return applyProxy(c, in.Proxy)
	case engine.TypeGroup:
		return s.applyGroup(ctx, repo, in)
	}
	return apperr.New(apperr.Invalid, "type must be hosted, proxy or group")
}

func applyHosted(c *engine.RepoConfig, in gen.RepositorySettings) error {
	if in.WritePolicy != nil {
		c.WritePolicy = engine.WritePolicy(*in.WritePolicy)
	}
	if in.VersionPolicy != nil {
		c.VersionPolicy = engine.VersionPolicy(*in.VersionPolicy)
	}
	if c.VersionPolicy == "" {
		c.VersionPolicy = engine.VersionMixed
	}
	if c.WritePolicy == "" {
		c.WritePolicy = engine.WriteDenyRedeploy
		if c.VersionPolicy == engine.VersionSnapshot {
			c.WritePolicy = engine.WriteAllowRedeploy
		}
	}
	switch c.WritePolicy {
	case engine.WriteDenyRedeploy, engine.WriteAllowRedeploy, engine.WriteReadOnly:
	default:
		return apperr.New(apperr.Invalid, "write_policy is invalid")
	}
	switch c.VersionPolicy {
	case engine.VersionRelease, engine.VersionSnapshot, engine.VersionMixed:
	default:
		return apperr.New(apperr.Invalid, "version_policy is invalid")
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
	pc.SumDBName = strings.TrimSpace(deref(in.SumdbName))
	pc.SumDBURL = strings.TrimSpace(deref(in.SumdbUrl))
	if pc.SumDBURL != "" && !strings.HasPrefix(pc.SumDBURL, "http://") && !strings.HasPrefix(pc.SumDBURL, "https://") {
		return apperr.New(apperr.Invalid, "sumdb_url must be an http or https URL")
	}
	if strings.ContainsAny(pc.SumDBName, "/ ") {
		return apperr.New(apperr.Invalid, "sumdb_name must be a host name such as sum.golang.org")
	}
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
	c.WritePolicy, c.VersionPolicy, c.NameCheck = "", "", nil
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
		c.Group = &engine.GroupConfig{WriteMember: wm}
	}
	c.Proxy = nil
	c.WritePolicy, c.VersionPolicy, c.NameCheck = "", "", nil
	return nil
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
	if in.Format != string(engine.FormatMaven) && in.Format != string(engine.FormatGo) {
		s.fail(w, r, apperr.New(apperr.Invalid, "unsupported format: "+in.Format))
		return
	}
	repo := engine.Repository{Name: in.Name, Format: engine.Format(in.Format), Type: engine.RepoType(in.Type)}
	repo.Bucket = bucketFor(s.cfg.BucketPrefix, repo.Format, repo.Type)
	settings := gen.RepositorySettings{
		AllowedNames: in.AllowedNames, MaxFileSize: in.MaxFileSize, Members: in.Members, Proxy: in.Proxy, UpstreamNameCheck: in.UpstreamNameCheck,
		VersionPolicy: in.VersionPolicy, Visibility: in.Visibility, WriteMember: in.WriteMember, WritePolicy: in.WritePolicy,
	}
	if err := s.applySettings(r.Context(), &repo, settings); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := ensureBucket(r.Context(), s.blobs, s.cfg.AutoCreateBuckets, repo.Bucket); err != nil {
		s.fail(w, r, err)
		return
	}
	created, err := s.eng.Store().CreateRepository(r.Context(), repo)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.repos.Invalidate()
	s.auth.Audit(r.Context(), auth.AuditEntry{Actor: p.Username, RemoteAddr: remoteAddr(r), Action: "repository_create", Repository: created.Name, Result: "success"})
	writeJSON(w, http.StatusCreated, s.toRepository(r.Context(), created, p))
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
	writeJSON(w, http.StatusOK, s.toRepository(r.Context(), updated, p))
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
	repo, _, err := s.readableRepo(r, name)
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
				if !seen[n] {
					seen[n] = true
					out.Items = append(out.Items, gen.BrowseEntry{Name: n, Path: prefix + n, IsDir: true})
				}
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

func (s *Server) UploadMavenComponent(w http.ResponseWriter, r *http.Request, name gen.RepositoryName) {
	ctx := r.Context()
	p := s.identity(r).Principal
	repo, err := s.repos.Get(ctx, name)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if repo.Format != engine.FormatMaven {
		s.fail(w, r, apperr.New(apperr.Invalid, "repository is not a Maven repository"))
		return
	}
	mt, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/form-data" || params["boundary"] == "" {
		s.fail(w, r, apperr.New(apperr.Invalid, "expected multipart/form-data"))
		return
	}
	mr := multipart.NewReader(r.Body, params["boundary"])
	assets, target, err := s.streamMavenUpload(ctx, mr, repo, p)
	if err != nil {
		s.auth.Audit(ctx, auth.AuditEntry{Actor: p.Name(), RemoteAddr: remoteAddr(r), Action: "upload", Repository: repo.Name, Result: "failure", Details: map[string]any{"error": apperr.MessageOf(err)}})
		s.fail(w, r, err)
		return
	}
	out := gen.UploadResult{Repository: target.Name, Assets: make([]gen.Asset, 0, len(assets))}
	for _, a := range assets {
		out.Assets = append(out.Assets, s.toAsset(target.Name, a))
		s.auth.Audit(ctx, auth.AuditEntry{Actor: p.Name(), RemoteAddr: remoteAddr(r), Action: "upload", Repository: target.Name, Path: a.Path, Result: "success"})
	}
	writeJSON(w, http.StatusCreated, out)
}

const maxFormField = 4096

func (s *Server) streamMavenUpload(ctx context.Context, mr *multipart.Reader, repo engine.Repository, p engine.Principal) ([]engine.Asset, engine.Repository, error) {
	fields := map[string]string{}
	var classifiers, extensions []string
	var session *maven.UploadSession
	fileIndex := 0
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, engine.Repository{}, apperr.Wrap(apperr.Invalid, "malformed multipart body", err)
		}
		name := part.FormName()
		if part.FileName() == "" {
			b, err := io.ReadAll(io.LimitReader(part, maxFormField+1))
			_ = part.Close()
			if err != nil || len(b) > maxFormField {
				return nil, engine.Repository{}, apperr.New(apperr.Invalid, "form field "+name+" is too large")
			}
			switch name {
			case "classifiers":
				classifiers = append(classifiers, string(b))
			case "extensions":
				extensions = append(extensions, string(b))
			default:
				fields[name] = string(b)
			}
			continue
		}
		if name != "files" {
			_ = part.Close()
			return nil, engine.Repository{}, apperr.New(apperr.Invalid, "unexpected file field "+name)
		}
		if session == nil {
			gen, _ := strconv.ParseBool(fields["generate_pom"])
			session, err = s.maven.BeginUpload(ctx, repo, p, maven.UploadCoordinates{
				GroupID: strings.TrimSpace(fields["group_id"]), ArtifactID: strings.TrimSpace(fields["artifact_id"]),
				Version: strings.TrimSpace(fields["version"]), Packaging: strings.TrimSpace(fields["packaging"]), GeneratePOM: gen,
			})
			if err != nil {
				_ = part.Close()
				return nil, engine.Repository{}, err
			}
		}
		classifier, ext := "", ""
		if fileIndex < len(classifiers) {
			classifier = classifiers[fileIndex]
		}
		if fileIndex < len(extensions) {
			ext = extensions[fileIndex]
		}
		if ext == "" {
			ext = guessExtension(part.FileName())
		}
		_, err = session.Add(ctx, classifier, ext, part)
		_ = part.Close()
		if err != nil {
			return nil, engine.Repository{}, err
		}
		fileIndex++
	}
	if session == nil {
		return nil, engine.Repository{}, apperr.New(apperr.Invalid, "at least one file is required")
	}
	assets, err := session.Finish(ctx)
	return assets, session.Target(), err
}

func guessExtension(filename string) string {
	for _, compound := range []string{".tar.gz", ".tar.bz2", ".tar.xz"} {
		if strings.HasSuffix(filename, compound) {
			return compound[1:]
		}
	}
	if i := strings.LastIndex(filename, "."); i >= 0 && i < len(filename)-1 {
		return filename[i+1:]
	}
	return ""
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
