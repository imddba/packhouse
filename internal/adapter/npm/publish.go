package npm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
)

const (
	maxMetadata   = 32 << 20
	maxTagBody    = 1024
	tagRetries    = 5
	spoolPrefix   = "packhouse-npm-*.tgz"
	attachmentKey = "_attachments"
)

type incoming struct {
	name        string
	versions    map[string]json.RawMessage
	tags        map[string]string
	hasVersions bool
	hasTags     bool
	users       bool
	maintainers bool
	tarballs    int
	spooled     *os.File
	attachment  string
	published   *engine.Asset
	publish     bool
}

type release struct {
	Name     Name
	Version  string
	Manifest map[string]json.RawMessage
	Tags     []string
	Tarball  io.Reader
	Expected engine.Checksums
	Actor    string
	Import   bool
}

func tarballLimit(repo engine.Repository) int64 {
	if repo.Config.MaxFileSize > 0 {
		return repo.Config.MaxFileSize
	}
	return engine.DefaultMaxFileSize
}

func (a *Adapter) writeTarget(ctx context.Context, repo engine.Repository) (engine.Repository, error) {
	if repo.Type == engine.TypeHosted {
		return repo, nil
	}
	if repo.Type == engine.TypeGroup && repo.Config.Group != nil && repo.Config.Group.WriteMember != "" {
		target, err := a.repos.Get(ctx, repo.Config.Group.WriteMember)
		if err != nil {
			return engine.Repository{}, err
		}
		if target.Type == engine.TypeHosted {
			return target, nil
		}
	}
	return engine.Repository{}, apperr.New(apperr.MethodNotAllowed, "this repository does not accept writes; publish to a hosted repository or a group with a write member")
}

func (a *Adapter) writable(ctx context.Context, repo engine.Repository, who engine.Principal, n Name, action engine.Action) (engine.Repository, error) {
	target, err := a.writeTarget(ctx, repo)
	if err != nil {
		return engine.Repository{}, err
	}
	if !a.authz.Can(ctx, who, target, n.Full+"/-/", action) {
		return engine.Repository{}, denied(who)
	}
	return target, nil
}

func (a *Adapter) putPackument(w http.ResponseWriter, r *http.Request, repo engine.Repository, route Route, who engine.Principal) {
	ctx := r.Context()
	target, err := a.writable(ctx, repo, who, route.Name, engine.ActionWrite)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	body := http.MaxBytesReader(w, r.Body, tarballLimit(target)/3*4+maxMetadata+1024)
	in, err := a.receive(ctx, target, route.Name, body, who, true)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if in.published != nil {
		writeJSON(w, r, http.StatusCreated, map[string]any{"ok": true, "id": route.Name.Full, "rev": "1"})
		return
	}
	if in.users {
		a.fail(w, r, apperr.New(apperr.MethodNotAllowed, "npm star is not supported"))
		return
	}
	changed, err := a.applyDeprecations(ctx, target, route.Name, in, who)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"ok": true, "id": route.Name.Full, "changed": changed})
}

func (a *Adapter) receive(ctx context.Context, target engine.Repository, n Name, body io.Reader, who engine.Principal, publish bool) (*incoming, error) {
	in := &incoming{publish: publish}
	defer func() {
		if in.spooled != nil {
			discard(in.spooled)
		}
	}()
	s := newScanner(body, maxMetadata)
	first, err := s.next()
	if err != nil {
		return nil, err
	}
	err = s.object(first, func(key string) error {
		if key == attachmentKey {
			return a.attachments(ctx, s, target, n, in, who)
		}
		raw, err := s.value()
		if err != nil {
			return err
		}
		return in.field(key, raw)
	})
	if err != nil {
		return nil, err
	}
	if in.name != "" && in.name != n.Full {
		return nil, apperr.New(apperr.Invalid, "package name "+in.name+" does not match the request path "+n.Full)
	}
	if in.spooled != nil {
		if _, err := in.spooled.Seek(0, io.SeekStart); err != nil {
			return nil, apperr.Wrap(apperr.Internal, "rewind temporary file", err)
		}
		asset, err := a.publishIncoming(ctx, target, n, in, in.spooled, who)
		if err != nil {
			return nil, err
		}
		in.published = &asset
	}
	return in, nil
}

func (in *incoming) field(key string, raw json.RawMessage) error {
	switch key {
	case "name", "_id":
		var v string
		if json.Unmarshal(raw, &v) != nil {
			return apperr.New(apperr.Invalid, key+" must be a string")
		}
		if in.name != "" && in.name != v {
			return apperr.New(apperr.Invalid, "_id and name differ")
		}
		in.name = v
	case "versions":
		in.hasVersions = true
		if json.Unmarshal(raw, &in.versions) != nil {
			return apperr.New(apperr.Invalid, "versions must be an object")
		}
	case "dist-tags":
		in.hasTags = true
		in.tags = stringMap(raw)
	case "users":
		in.users = true
	case "maintainers":
		in.maintainers = true
	}
	return nil
}

func (a *Adapter) attachments(ctx context.Context, s *scanner, target engine.Repository, n Name, in *incoming, who engine.Principal) error {
	c, err := s.next()
	if err != nil {
		return err
	}
	return s.object(c, func(name string) error {
		c, err := s.next()
		if err != nil {
			return err
		}
		return s.object(c, func(key string) error {
			if key != "data" {
				_, err := s.value()
				return err
			}
			c, err := s.next()
			if err != nil {
				return err
			}
			if c != '"' {
				return apperr.New(apperr.Invalid, "attachment data must be a base64 string")
			}
			sr := &stringReader{s: s}
			if err := a.attachment(ctx, target, n, in, name, sr, who); err != nil {
				return err
			}
			return sr.drain()
		})
	})
}

func (a *Adapter) attachment(ctx context.Context, target engine.Repository, n Name, in *incoming, name string, sr *stringReader, who engine.Principal) error {
	if !strings.HasSuffix(name, ".tgz") {
		a.log.InfoContext(ctx, "ignoring npm publish attachment", obs.FieldRepo, target.Name, obs.FieldPackage, n.Full, "attachment", name)
		return nil
	}
	if !in.publish {
		return apperr.New(apperr.Invalid, "publish new versions with PUT /<package>")
	}
	in.tarballs++
	if in.tarballs > 1 {
		return apperr.New(apperr.Invalid, "a publish request carries exactly one tarball")
	}
	in.attachment = name
	data := base64Decoder(sr)
	if in.hasVersions {
		asset, err := a.publishIncoming(ctx, target, n, in, data, who)
		if err != nil {
			return err
		}
		in.published = &asset
		return nil
	}
	f, err := spool(data, tarballLimit(target))
	if err != nil {
		return err
	}
	in.spooled = f
	return nil
}

func (a *Adapter) publishIncoming(ctx context.Context, target engine.Repository, n Name, in *incoming, data io.Reader, who engine.Principal) (engine.Asset, error) {
	version, err := a.publishedVersion(ctx, target, n, in)
	if err != nil {
		return engine.Asset{}, err
	}
	raw := in.versions[version]
	var manifest map[string]json.RawMessage
	if json.Unmarshal(raw, &manifest) != nil {
		return engine.Asset{}, apperr.New(apperr.Invalid, "the version manifest must be an object")
	}
	var mv struct {
		Name    string    `json:"name"`
		Version string    `json:"version"`
		Dist    integrity `json:"dist"`
	}
	_ = json.Unmarshal(raw, &mv)
	if mv.Name != n.Full || mv.Version != version {
		return engine.Asset{}, apperr.New(apperr.Invalid, "the version manifest must name "+n.Full+"@"+version)
	}
	if want := n.Full + "-" + version + ".tgz"; in.attachment != want && in.attachment != n.TarballName(version) {
		return engine.Asset{}, apperr.New(apperr.Invalid, "the tarball attachment must be named "+want)
	}
	var tags []string
	for tag, v := range in.tags {
		if v == version {
			tags = append(tags, tag)
		}
	}
	slices.Sort(tags)
	return a.Release(ctx, target, release{
		Name: n, Version: version, Manifest: manifest, Tags: tags, Tarball: data,
		Expected: mv.Dist.checksums(), Actor: who.Name(),
	})
}

func (a *Adapter) publishedVersion(ctx context.Context, target engine.Repository, n Name, in *incoming) (string, error) {
	single := apperr.New(apperr.Invalid, "a publish request carries exactly one version")
	if len(in.versions) == 1 {
		for v := range in.versions {
			return v, nil
		}
	}
	if len(in.versions) == 0 {
		return "", single
	}
	var version string
	for v := range in.versions {
		if in.attachment == n.Full+"-"+v+".tgz" || in.attachment == n.TarballName(v) {
			version = v
		}
	}
	if version == "" {
		return "", single
	}
	pkg, err := a.eng.Store().FindPackage(ctx, target.ID, n.Full)
	if apperr.Is(err, apperr.NotFound) {
		return "", single
	}
	if err != nil {
		return "", err
	}
	known, err := a.eng.Store().ListVersionKeys(ctx, pkg.ID)
	if err != nil {
		return "", err
	}
	existing := make(map[string]bool, len(known))
	for _, v := range known {
		existing[v.Version] = true
	}
	for v := range in.versions {
		if v != version && !existing[v] {
			return "", single
		}
	}
	a.log.InfoContext(ctx, "npm publish retried with the merged package document", obs.FieldRepo, target.Name, obs.FieldPackage, n.Full, obs.FieldVersion, version)
	return version, nil
}

func (a *Adapter) publishConflict(ctx context.Context, target engine.Repository, n Name) error {
	if target.Type != engine.TypeHosted {
		return nil
	}
	if _, err := a.eng.Store().FindPackage(ctx, target.ID, n.Full); !apperr.Is(err, apperr.NotFound) {
		return nil
	}
	err := RepoSettings(target).Allows(n)
	if err == nil {
		err = CheckNewName(n)
	}
	if err == nil {
		err = a.checkPackageName(ctx, target, n, n.Full+"/")
	}
	if apperr.Is(err, apperr.Conflict) {
		return err
	}
	return nil
}

func (a *Adapter) Release(ctx context.Context, target engine.Repository, rel release) (engine.Asset, error) {
	asset, err := a.release(ctx, target, rel)
	a.count(target, "tarball", err)
	if err == nil && !rel.Import {
		a.log.InfoContext(ctx, "published npm package", obs.FieldRepo, target.Name, obs.FieldPackage, rel.Name.Full,
			obs.FieldVersion, rel.Version, obs.FieldUser, rel.Actor)
	}
	return asset, err
}

func (a *Adapter) release(ctx context.Context, target engine.Repository, rel release) (engine.Asset, error) {
	n := rel.Name
	if target.Type != engine.TypeHosted || target.Format != model.FormatNpm {
		return engine.Asset{}, apperr.New(apperr.Invalid, "npm packages are published to hosted npm repositories")
	}
	if !ValidVersion(rel.Version) {
		return engine.Asset{}, apperr.New(apperr.Invalid, "version "+strconvQuote(rel.Version)+" is not a valid semantic version").
			WithReason(apperr.InvalidVersion, map[string]any{"package": n.Full, "version": rel.Version})
	}
	if err := RepoSettings(target).Allows(n); err != nil {
		return engine.Asset{}, err
	}
	p := n.TarballPath(rel.Version)
	if !rel.Import {
		if _, err := a.eng.Store().FindPackage(ctx, target.ID, n.Full); apperr.Is(err, apperr.NotFound) {
			if err := CheckNewName(n); err != nil {
				return engine.Asset{}, err
			}
		}
		if err := a.checkPackageName(ctx, target, n, p); err != nil {
			return engine.Asset{}, err
		}
		if err := a.checkVersionReuse(ctx, target, n, rel.Version); err != nil {
			return engine.Asset{}, err
		}
	}
	manifest := maps.Clone(rel.Manifest)
	if manifest == nil {
		manifest = map[string]json.RawMessage{}
	}
	manifest["name"], _ = json.Marshal(n.Full)
	manifest["version"], _ = json.Marshal(rel.Version)
	manifest["_id"], _ = json.Marshal(n.Full + "@" + rel.Version)
	delete(manifest, "_attachments")
	if !rel.Import && rel.Actor != "" {
		manifest["_npmUser"], _ = json.Marshal(map[string]string{"name": rel.Actor})
	}
	meta := manifestJSON(manifest, p, rel.Expected)
	asset, err := a.eng.Put(ctx, engine.PutRequest{
		Repo: target, Path: p, Body: rel.Tarball, ContentType: contentTarball,
		Coordinates: &engine.Coordinates{Package: n.Full, Namespace: n.Scope, Version: rel.Version, Metadata: meta},
		Actor:       rel.Actor, Expected: rel.Expected, Import: rel.Import,
	})
	if err != nil {
		return engine.Asset{}, err
	}
	if err := a.syncVersion(ctx, asset, manifestJSON(manifest, p, asset.Checksums)); err != nil {
		return asset, err
	}
	a.recordDetails(ctx, target, asset, manifest)
	err = a.updateMeta(ctx, target, n.Full, func(m *packageMeta) bool {
		changed := false
		for _, tag := range rel.Tags {
			if m.DistTags[tag] != rel.Version {
				m.DistTags[tag], changed = rel.Version, true
			}
		}
		if _, ok := m.DistTags["latest"]; !ok && !rel.Import {
			m.DistTags["latest"], changed = rel.Version, true
		}
		return changed
	})
	if err != nil {
		return asset, err
	}
	if rel.Import {
		return asset, a.applyNexusStash(ctx, target, n, rel.Version, asset)
	}
	return asset, nil
}

func (a *Adapter) checkVersionReuse(ctx context.Context, target engine.Repository, n Name, version string) error {
	st := a.eng.Store()
	pkg, err := st.FindPackage(ctx, target.ID, n.Full)
	if apperr.Is(err, apperr.NotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	v, err := st.FindVersion(ctx, pkg.ID, version)
	if apperr.Is(err, apperr.NotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	visible, err := st.ListVersionAssets(ctx, v.ID)
	if err != nil || len(visible) > 0 {
		return err
	}
	return apperr.New(apperr.Conflict, n.Full+"@"+version+" was published before and then unpublished or purged; npm never reuses a version number, publish a new version").
		WithReason(apperr.VersionPurged, map[string]any{"repository": target.Name, "package": n.Full, "version": version})
}

func manifestJSON(manifest map[string]json.RawMessage, p string, sums engine.Checksums) json.RawMessage {
	m := maps.Clone(manifest)
	dist := map[string]json.RawMessage{}
	if raw, ok := m["dist"]; ok {
		_ = json.Unmarshal(raw, &dist)
	}
	delete(dist, "integrity")
	delete(dist, "shasum")
	if in := integrityString(sums); in != "" {
		dist["integrity"], _ = json.Marshal(in)
	}
	if sums.SHA1 != "" {
		dist["shasum"], _ = json.Marshal(sums.SHA1)
	}
	dist["tarball"], _ = json.Marshal(p)
	m["dist"], _ = json.Marshal(dist)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(m)
	return bytes.TrimSpace(buf.Bytes())
}

func (a *Adapter) syncVersion(ctx context.Context, asset engine.Asset, meta json.RawMessage) error {
	if asset.VersionID == nil {
		return nil
	}
	store := a.eng.Store()
	v, err := store.GetVersion(ctx, *asset.VersionID)
	if err != nil {
		return err
	}
	if jsonEqual(v.Metadata, meta) {
		return nil
	}
	_, err = store.UpdateVersion(ctx, engine.VersionUpdate{ID: v.ID, Metadata: meta, Now: a.eng.Clock().Now()})
	return err
}

func jsonEqual(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	xa, _ := json.Marshal(x)
	ya, _ := json.Marshal(y)
	return bytes.Equal(xa, ya)
}

func (a *Adapter) updateMeta(ctx context.Context, repo engine.Repository, name string, fn func(*packageMeta) bool) error {
	store := a.eng.Store()
	for range tagRetries {
		pkg, err := store.FindPackage(ctx, repo.ID, name)
		if err != nil {
			return notFoundAs(err, "package "+name+" not found")
		}
		meta := parseMeta(pkg.Metadata)
		if !fn(&meta) {
			return nil
		}
		_, err = store.UpdatePackageMetadata(ctx, pkg.ID, pkg.Revision, meta.raw(), a.eng.Clock().Now())
		if !apperr.Is(err, apperr.Conflict) {
			return err
		}
	}
	return apperr.New(apperr.Conflict, "package "+name+" is being changed concurrently; try again")
}

func (a *Adapter) checkPackageName(ctx context.Context, repo engine.Repository, n Name, p string) error {
	if !repo.Config.UpstreamNameCheck() {
		return nil
	}
	upstreams, err := a.repos.UpstreamProxies(ctx, repo)
	if err != nil {
		return err
	}
	return a.eng.CheckPackageName(ctx, engine.NameCheck{Repo: repo, Package: n.Full, Path: p, Probe: n.Full, Upstreams: upstreams})
}

func (a *Adapter) count(repo engine.Repository, kind string, err error) {
	if a.metrics == nil {
		return
	}
	result := "success"
	if err != nil {
		result = string(apperr.CodeOf(err))
	}
	a.metrics.Publishes.WithLabelValues(repo.Name, string(model.FormatNpm), kind, result).Inc()
}

func spool(body io.Reader, limit int64) (*os.File, error) {
	f, err := os.CreateTemp("", spoolPrefix)
	if err != nil {
		return nil, apperr.Wrap(apperr.Internal, "create temporary file", err)
	}
	n, err := io.Copy(f, io.LimitReader(body, limit+1))
	if err == nil && n > limit {
		err = apperr.New(apperr.TooLarge, "tarball exceeds the repository size limit")
	}
	if err != nil {
		discard(f)
		var ae *apperr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return nil, apperr.New(apperr.TooLarge, "tarball exceeds the repository size limit")
		}
		return nil, apperr.Wrap(apperr.Invalid, "read tarball", err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		discard(f)
		return nil, apperr.Wrap(apperr.Internal, "rewind temporary file", err)
	}
	return f, nil
}

func discard(f *os.File) {
	_ = f.Close()
	_ = os.Remove(f.Name())
}
