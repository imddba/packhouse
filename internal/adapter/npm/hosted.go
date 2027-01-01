package npm

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"strings"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/model"
)

type nexusMeta struct {
	Time       map[string]string `json:"time,omitempty"`
	Deprecated map[string]string `json:"deprecated,omitempty"`
}

type packageMeta struct {
	DistTags map[string]string `json:"dist-tags,omitempty"`
	Nexus    *nexusMeta        `json:"nexus,omitempty"`
}

func parseMeta(raw json.RawMessage) packageMeta {
	var m packageMeta
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &m)
	}
	if m.DistTags == nil {
		m.DistTags = map[string]string{}
	}
	return m
}

func (m packageMeta) raw() []byte {
	if len(m.DistTags) == 0 {
		m.DistTags = nil
	}
	if m.Nexus != nil && len(m.Nexus.Time) == 0 && len(m.Nexus.Deprecated) == 0 {
		m.Nexus = nil
	}
	b, _ := json.Marshal(m)
	return b
}

func (a *Adapter) hostedDocument(ctx context.Context, repo engine.Repository, n Name) (*document, error) {
	switch repo.MigrationState() {
	case engine.MigrationPassthrough:
		return a.nexusDocument(ctx, repo, n)
	case engine.MigrationDualRead:
		d, err := a.localDocument(ctx, repo, n)
		if apperr.Is(err, apperr.NotFound) {
			return a.nexusDocument(ctx, repo, n)
		}
		return d, err
	}
	return a.localDocument(ctx, repo, n)
}

func (a *Adapter) nexusDocument(ctx context.Context, repo engine.Repository, n Name) (*document, error) {
	body, err := a.eng.ReadNexus(ctx, repo, n.Full, maxPackument)
	if err != nil {
		return nil, err
	}
	d, err := parseDocument(body)
	if err != nil {
		return nil, err
	}
	d.normalizeTags()
	return d, nil
}

func (a *Adapter) localDocument(ctx context.Context, repo engine.Repository, n Name) (*document, error) {
	store := a.eng.Store()
	pkg, err := store.FindPackage(ctx, repo.ID, n.Full)
	if err != nil {
		return nil, notFoundAs(err, "package "+n.Full+" not found")
	}
	versions, err := store.ListVersions(ctx, pkg.ID)
	if err != nil {
		return nil, err
	}
	if len(versions) == 0 {
		return nil, apperr.New(apperr.NotFound, "package "+n.Full+" has no published versions")
	}
	d := newDocument(pkg.Name)
	d.Rev = revision(pkg.Name, pkg.Revision)
	d.Times["created"] = formatTime(pkg.CreatedAt)
	d.Times["modified"] = formatTime(pkg.UpdatedAt)
	for _, v := range versions {
		manifest := v.Metadata
		if v.Status == model.VersionDeprecated {
			manifest = withDeprecation(manifest)
		}
		d.Versions[v.Version] = manifest
		d.Times[v.Version] = formatTime(v.PublishedAt)
	}
	for tag, v := range parseMeta(pkg.Metadata).DistTags {
		d.Tags[tag] = v
	}
	d.normalizeTags()
	d.summarize()
	return d, nil
}

func withDeprecation(manifest json.RawMessage) json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(manifest, &m) != nil {
		return manifest
	}
	if _, ok := m["deprecated"]; ok {
		return manifest
	}
	m["deprecated"], _ = json.Marshal(deprecatedDefault)
	out, _ := json.Marshal(m)
	return out
}

func notFoundAs(err error, msg string) error {
	if apperr.Is(err, apperr.NotFound) {
		return apperr.New(apperr.NotFound, msg)
	}
	return err
}

func (a *Adapter) proxyDocument(ctx context.Context, repo engine.Repository, n Name) (resolved, error) {
	c, err := a.eng.OpenProxy(ctx, repo, n.Full, engine.ProxyOptions{Mutable: true})
	if err != nil {
		return resolved{}, err
	}
	defer func() { _ = c.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(c.Body, maxPackument+1))
	if err != nil {
		return resolved{}, apperr.Wrap(apperr.Unavailable, "read cached package document", err)
	}
	if len(body) > maxPackument {
		return resolved{}, apperr.New(apperr.TooLarge, "package document of "+n.Full+" is too large")
	}
	d, err := parseDocument(body)
	if err != nil {
		return resolved{}, err
	}
	if d.Name == "" {
		d.Name = n.Full
	}
	d.normalizeTags()
	return resolved{doc: d, stale: c.Stale}, nil
}

func (a *Adapter) expected(ctx context.Context, member engine.Repository, n Name, file string) (engine.Checksums, error) {
	if member.Type != engine.TypeProxy {
		return engine.Checksums{}, nil
	}
	res, err := a.proxyDocument(ctx, member, n)
	if err != nil {
		if apperr.Is(err, apperr.NotFound) {
			return engine.Checksums{}, err
		}
		return engine.Checksums{}, nil
	}
	in, ok := res.doc.integrityOf(n, file)
	if !ok {
		return engine.Checksums{}, nil
	}
	return in.checksums(), nil
}

func (in integrity) checksums() engine.Checksums {
	var sums engine.Checksums
	for _, part := range strings.Fields(in.Integrity) {
		algo, digest, ok := strings.Cut(part, "-")
		if !ok {
			continue
		}
		if i := strings.IndexByte(digest, '?'); i >= 0 {
			digest = digest[:i]
		}
		raw, err := base64.StdEncoding.DecodeString(digest)
		if err != nil {
			continue
		}
		switch {
		case algo == "sha512" && len(raw) == 64:
			sums.SHA512 = hex.EncodeToString(raw)
		case algo == "sha1" && len(raw) == 20:
			sums.SHA1 = hex.EncodeToString(raw)
		case algo == "sha256" && len(raw) == 32:
			sums.SHA256 = hex.EncodeToString(raw)
		}
	}
	if sums.SHA1 == "" && len(in.Shasum) == 40 {
		if _, err := hex.DecodeString(in.Shasum); err == nil {
			sums.SHA1 = strings.ToLower(in.Shasum)
		}
	}
	return sums
}

func integrityString(sums engine.Checksums) string {
	raw, err := hex.DecodeString(sums.SHA512)
	if err != nil || len(raw) != 64 {
		return ""
	}
	return "sha512-" + base64.StdEncoding.EncodeToString(raw)
}
