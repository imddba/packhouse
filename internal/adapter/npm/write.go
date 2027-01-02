package npm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
)

type decodeErrors struct{ r io.Reader }

func (d decodeErrors) Read(p []byte) (int, error) {
	n, err := d.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		var ae *apperr.Error
		if !errors.As(err, &ae) {
			err = apperr.Wrap(apperr.Invalid, "attachment data is not valid base64", err)
		}
	}
	return n, err
}

func base64Decoder(r io.Reader) io.Reader {
	return decodeErrors{r: base64.NewDecoder(base64.StdEncoding, r)}
}

func deprecation(raw json.RawMessage) (string, bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return "", false
	}
	v, ok := m["deprecated"]
	if !ok {
		return "", false
	}
	var msg string
	if json.Unmarshal(v, &msg) != nil {
		var flag bool
		if json.Unmarshal(v, &flag) == nil && !flag {
			return "", true
		}
		return deprecatedDefault, true
	}
	return msg, true
}

func (a *Adapter) applyDeprecations(ctx context.Context, target engine.Repository, n Name, in *incoming, who engine.Principal) (int, error) {
	store := a.eng.Store()
	pkg, err := store.FindPackage(ctx, target.ID, n.Full)
	if err != nil {
		return 0, notFoundAs(err, "package "+n.Full+" not found; publish it with a tarball first")
	}
	versions, err := store.ListVersions(ctx, pkg.ID)
	if err != nil {
		return 0, err
	}
	changed := 0
	for _, v := range versions {
		raw, ok := in.versions[v.Version]
		if !ok {
			continue
		}
		msg, present := deprecation(raw)
		if !present {
			continue
		}
		current, _ := deprecation(v.Metadata)
		if current == msg && (msg == "") == (v.Status != model.VersionDeprecated) {
			continue
		}
		if err := a.deprecate(ctx, v, msg); err != nil {
			return changed, err
		}
		changed++
		a.deprecated(ctx, target, pkg, v, msg, who.Name())
	}
	if changed > 0 {
		a.count(target, "deprecate", nil)
	}
	return changed, nil
}

func (a *Adapter) SetDeprecation(ctx context.Context, repo model.Repository, pkg model.Package, v model.Version, message, actor string) error {
	current, _ := deprecation(v.Metadata)
	if current == message && (message == "") == (v.Status != model.VersionDeprecated) {
		return nil
	}
	err := a.deprecate(ctx, v, message)
	a.count(repo, "deprecate", err)
	if err != nil {
		return err
	}
	a.deprecated(ctx, repo, pkg, v, message, actor)
	return nil
}

func (a *Adapter) deprecated(ctx context.Context, repo engine.Repository, pkg engine.Package, v engine.Version, message, actor string) {
	ev := engine.Event{Type: model.EventVersionDeprecated, Actor: actor, Reason: message, Package: pkg.Name, Version: v.Version}
	if message == "" {
		ev.Type = model.EventVersionUndeprecated
	}
	a.eng.NotifyVersion(ctx, repo, ev)
	a.log.InfoContext(ctx, "npm version deprecation changed", obs.FieldRepo, repo.Name, obs.FieldPackage, pkg.Name,
		obs.FieldVersion, v.Version, obs.FieldUser, actor, obs.FieldReason, message)
}

func (a *Adapter) deprecate(ctx context.Context, v engine.Version, msg string) error {
	var m map[string]json.RawMessage
	if json.Unmarshal(v.Metadata, &m) != nil || m == nil {
		m = map[string]json.RawMessage{}
	}
	status := model.VersionNormal
	if msg == "" {
		delete(m, "deprecated")
	} else {
		m["deprecated"], _ = json.Marshal(msg)
		status = model.VersionDeprecated
	}
	meta, _ := json.Marshal(m)
	_, err := a.eng.Store().UpdateVersion(ctx, engine.VersionUpdate{ID: v.ID, Status: status, Metadata: meta, Now: a.eng.Clock().Now()})
	return err
}

func (a *Adapter) revision(w http.ResponseWriter, r *http.Request, repo engine.Repository, route Route, who engine.Principal) {
	switch r.Method {
	case http.MethodPut:
		a.unpublishVersions(w, r, repo, route, who)
	case http.MethodDelete:
		a.unpublishAll(w, r, repo, route, who)
	default:
		w.Header().Set("Allow", "PUT, DELETE")
		a.fail(w, r, apperr.New(apperr.MethodNotAllowed, "method not allowed"))
	}
}

func (a *Adapter) unpublishVersions(w http.ResponseWriter, r *http.Request, repo engine.Repository, route Route, who engine.Principal) {
	ctx := r.Context()
	target, err := a.writable(ctx, repo, who, route.Name, engine.ActionWrite)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	in, err := a.receive(ctx, target, route.Name, http.MaxBytesReader(w, r.Body, maxMetadata+1024), who, false)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if !in.hasVersions {
		if in.maintainers {
			a.fail(w, r, apperr.New(apperr.MethodNotAllowed, "npm owner is not supported; package ownership follows the namespace registration"))
			return
		}
		a.fail(w, r, apperr.New(apperr.Invalid, "the package document must list the remaining versions"))
		return
	}
	n := route.Name
	store := a.eng.Store()
	pkg, err := store.FindPackage(ctx, target.ID, n.Full)
	if err != nil {
		a.fail(w, r, notFoundAs(err, "package "+n.Full+" not found"))
		return
	}
	versions, err := store.ListVersions(ctx, pkg.ID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var removed, remaining []string
	for _, v := range versions {
		if _, keep := in.versions[v.Version]; keep {
			remaining = append(remaining, v.Version)
		} else {
			removed = append(removed, v.Version)
		}
	}
	if len(removed) > 0 && !a.authz.Can(ctx, who, target, n.Full+"/-/", engine.ActionDelete) {
		a.deny(w, r, who)
		return
	}
	for _, v := range removed {
		if err := a.unpublish(ctx, target, n, v, who); err != nil {
			a.fail(w, r, err)
			return
		}
	}
	if err := a.updateMeta(ctx, target, n.Full, func(m *packageMeta) bool {
		return retag(m, in, removed, remaining)
	}); err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"ok": true, "id": n.Full, "removed": removed})
}

func retag(m *packageMeta, in *incoming, removed, remaining []string) bool {
	changed := false
	for tag, v := range m.DistTags {
		if slices.Contains(removed, v) {
			delete(m.DistTags, tag)
			changed = true
		}
	}
	if in.hasTags {
		for tag, v := range in.tags {
			if slices.Contains(remaining, v) && m.DistTags[tag] != v {
				m.DistTags[tag] = v
				changed = true
			}
		}
	}
	if _, ok := m.DistTags["latest"]; !ok && len(remaining) > 0 {
		m.DistTags["latest"] = Highest(remaining, false)
		changed = true
	}
	return changed
}

func (a *Adapter) unpublish(ctx context.Context, target engine.Repository, n Name, version string, who engine.Principal) error {
	_, err := a.eng.DeleteAsset(ctx, target, n.TarballPath(version), who.Name())
	if apperr.Is(err, apperr.NotFound) {
		return nil
	}
	a.count(target, "unpublish", err)
	if err == nil {
		a.log.InfoContext(ctx, "npm version unpublished to the recycle bin", obs.FieldRepo, target.Name, obs.FieldPackage, n.Full,
			obs.FieldVersion, version, obs.FieldUser, who.Name())
	}
	return err
}

func (a *Adapter) unpublishAll(w http.ResponseWriter, r *http.Request, repo engine.Repository, route Route, who engine.Principal) {
	ctx := r.Context()
	target, err := a.writable(ctx, repo, who, route.Name, engine.ActionDelete)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	store := a.eng.Store()
	pkg, err := store.FindPackage(ctx, target.ID, route.Name.Full)
	if err != nil {
		a.fail(w, r, notFoundAs(err, "package "+route.Name.Full+" not found"))
		return
	}
	versions, err := store.ListVersions(ctx, pkg.ID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	removed := make([]string, 0, len(versions))
	for _, v := range versions {
		if err := a.unpublish(ctx, target, route.Name, v.Version, who); err != nil {
			a.fail(w, r, err)
			return
		}
		removed = append(removed, v.Version)
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"ok": true, "id": route.Name.Full, "removed": removed})
}

func (a *Adapter) deleteTarball(w http.ResponseWriter, r *http.Request, repo engine.Repository, route Route, who engine.Principal) {
	ctx := r.Context()
	target, err := a.writable(ctx, repo, who, route.Name, engine.ActionDelete)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if _, err := a.eng.DeleteAsset(ctx, target, route.TarballPath(), who.Name()); err != nil {
		a.fail(w, r, err)
		return
	}
	a.count(target, "unpublish", nil)
	writeJSON(w, r, http.StatusOK, map[string]any{"ok": true})
}

func (a *Adapter) putTarball(w http.ResponseWriter, r *http.Request, repo engine.Repository, route Route, who engine.Principal) {
	ctx := r.Context()
	target, err := a.writable(ctx, repo, who, route.Name, engine.ActionWrite)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	asset, err := a.publishTarball(ctx, target, tarballUpload{Want: route.Name, File: route.File, Body: http.MaxBytesReader(w, r.Body, tarballLimit(target)+1), Actor: who.Name()})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusCreated, map[string]any{"ok": true, "path": asset.Path})
}

func (a *Adapter) distTag(w http.ResponseWriter, r *http.Request, repo engine.Repository, route Route, who engine.Principal) {
	ctx := r.Context()
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		a.read(w, r, repo, route, who, func(ctx context.Context, r *http.Request, repo engine.Repository, route Route, who engine.Principal) (any, error) {
			tags, err := a.listTags(ctx, r, repo, route, who)
			if err != nil {
				return nil, err
			}
			v, ok := tags.(map[string]string)[route.Tag]
			if !ok {
				return nil, apperr.New(apperr.NotFound, "dist-tag "+route.Tag+" not found")
			}
			return v, nil
		})
		return
	case http.MethodPut, http.MethodPost:
		a.setTag(w, r, repo, route, who)
	case http.MethodDelete:
		if route.Tag == "latest" {
			a.fail(w, r, apperr.New(apperr.Invalid, "the latest dist-tag cannot be removed; point it at another version instead"))
			return
		}
		target, err := a.writable(ctx, repo, who, route.Name, engine.ActionWrite)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		found := false
		err = a.updateMeta(ctx, target, route.Name.Full, func(m *packageMeta) bool {
			_, found = m.DistTags[route.Tag]
			delete(m.DistTags, route.Tag)
			return found
		})
		if err == nil && !found {
			err = apperr.New(apperr.NotFound, "dist-tag "+route.Tag+" not found")
		}
		a.count(target, "dist_tag", err)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		a.log.InfoContext(ctx, "npm dist-tag removed", obs.FieldRepo, target.Name, obs.FieldPackage, route.Name.Full, "tag", route.Tag, obs.FieldUser, who.Name())
		writeJSON(w, r, http.StatusOK, map[string]any{"ok": true})
	default:
		w.Header().Set("Allow", "GET, HEAD, PUT, DELETE")
		a.fail(w, r, apperr.New(apperr.MethodNotAllowed, "method not allowed"))
	}
}

func (a *Adapter) setTag(w http.ResponseWriter, r *http.Request, repo engine.Repository, route Route, who engine.Principal) {
	ctx := r.Context()
	if !ValidTag(route.Tag) {
		a.fail(w, r, apperr.New(apperr.Invalid, "dist-tag "+strconvQuote(route.Tag)+" is not valid; tags must not look like versions or ranges"))
		return
	}
	target, err := a.writable(ctx, repo, who, route.Name, engine.ActionWrite)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxTagBody+1))
	if err != nil || len(raw) > maxTagBody {
		a.fail(w, r, apperr.New(apperr.Invalid, "the request body must be a JSON string naming a version"))
		return
	}
	var version string
	if json.Unmarshal(raw, &version) != nil {
		a.fail(w, r, apperr.New(apperr.Invalid, "the request body must be a JSON string naming a version"))
		return
	}
	doc, err := a.localDocument(ctx, target, route.Name)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if _, ok := doc.Versions[version]; !ok {
		a.fail(w, r, apperr.New(apperr.NotFound, "version "+version+" of "+route.Name.Full+" not found in "+target.Name))
		return
	}
	err = a.updateMeta(ctx, target, route.Name.Full, func(m *packageMeta) bool {
		if m.DistTags[route.Tag] == version {
			return false
		}
		m.DistTags[route.Tag] = version
		return true
	})
	a.count(target, "dist_tag", err)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.log.InfoContext(ctx, "npm dist-tag set", obs.FieldRepo, target.Name, obs.FieldPackage, route.Name.Full, "tag", route.Tag,
		obs.FieldVersion, version, obs.FieldUser, who.Name())
	writeJSON(w, r, http.StatusCreated, map[string]any{"ok": true})
}
