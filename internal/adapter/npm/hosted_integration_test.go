//go:build integration

package npm_test

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
	"time"
)

const lib = "@team/greeter"

func TestPublishAndResolveFromHosted(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d := f.dev
	expectStatus(t, "anonymous publish", f.anon.put("npm-hosted/"+escape(lib), publishBody(t, lib, "1.0.0", tarball(t, lib, "1.0.0", nil), nil)), http.StatusUnauthorized)
	first := d.publish("npm-hosted", lib, "1.0.0", map[string]any{"scripts": map[string]string{"install": "node-gyp rebuild"}, "readme": "hello"})
	f.clock.Advance(time.Hour)
	d.publish("npm-group", lib, "1.1.0-beta.1", nil, "beta")

	for _, repo := range []string{"npm-hosted", "npm-group"} {
		doc := f.anon.document(repo, lib)
		v := doc.Versions["1.0.0"]
		if doc.Name != lib || doc.Tags["latest"] != "1.0.0" || doc.Tags["beta"] != "1.1.0-beta.1" || len(doc.Versions) != 2 {
			t.Fatalf("%s document = %+v", repo, doc)
		}
		if v.Dist.Tarball != f.env.URL+"/repository/"+repo+"/"+tarballPath(lib, "1.0.0") || v.Dist.Integrity != integrity(first) || v.Dist.Shasum != shasum(first) {
			t.Fatalf("%s dist = %+v", repo, v.Dist)
		}
		if v.NpmUser == nil || v.NpmUser.Name == "" || doc.Time["1.0.0"] != "2026-06-01T12:00:00.000Z" || doc.Time["created"] == "" || doc.Rev == "" {
			t.Fatalf("%s document metadata = %+v %v", repo, doc.Time, v.NpmUser)
		}
		got := f.anon.mustGet(repo + "/" + tarballPath(lib, "1.0.0"))
		if !bytes.Equal(got.body, first) || got.header.Get("Content-Type") != "application/octet-stream" || got.header.Get("ETag") == "" {
			t.Fatalf("%s tarball = %d bytes %v", repo, len(got.body), got.header)
		}
		if r := f.anon.do(http.MethodGet, repo+"/"+tarballPath(lib, "1.0.0"), nil, http.Header{"If-None-Match": {got.header.Get("ETag")}}); r.status != http.StatusNotModified {
			t.Fatalf("%s conditional tarball = %d", repo, r.status)
		}
	}
	full := f.anon.mustGet("npm-hosted/" + lib)
	if full.header.Get("Content-Type") != "application/json" || full.header.Get("Vary") != "Accept" || !strings.Contains(string(full.body), `"readme":"hello"`) {
		t.Fatalf("full document = %v %s", full.header, full.body)
	}
	if r := f.anon.do(http.MethodGet, "npm-hosted/"+lib, nil, http.Header{"If-None-Match": {full.header.Get("ETag")}}); r.status != http.StatusNotModified {
		t.Fatalf("conditional document = %d", r.status)
	}
	if r := f.anon.do(http.MethodHead, "npm-hosted/"+lib, nil, nil); r.status != http.StatusOK || len(r.body) != 0 {
		t.Fatalf("HEAD document = %d", r.status)
	}
	abbrev := f.anon.do(http.MethodGet, "npm-hosted/"+escape(lib), nil, http.Header{"Accept": {"application/vnd.npm.install-v1+json; q=1.0, application/json; q=0.8"}})
	if abbrev.status != http.StatusOK || abbrev.header.Get("Content-Type") != "application/vnd.npm.install-v1+json" ||
		strings.Contains(string(abbrev.body), "readme") || !strings.Contains(string(abbrev.body), `"hasInstallScript":true`) || !strings.Contains(string(abbrev.body), `"modified"`) {
		t.Fatalf("abbreviated = %d %v %s", abbrev.status, abbrev.header, abbrev.body)
	}
	var version versionManifest
	f.anon.mustGet("npm-group/"+escape(lib)+"/latest").json(t, &version)
	if version.Version != "1.0.0" || !strings.HasPrefix(version.Dist.Tarball, f.env.URL+"/repository/npm-group/") {
		t.Fatalf("latest version = %+v", version)
	}
	f.anon.mustGet("npm-hosted/"+escape(lib)+"/1.1.0-beta.1").json(t, &version)
	if version.Version != "1.1.0-beta.1" {
		t.Fatalf("version = %+v", version)
	}
	r := f.anon.do(http.MethodGet, "npm-hosted/"+tarballPath(lib, "1.0.0"), nil, http.Header{"Range": {"bytes=0-1"}})
	if r.status != http.StatusPartialContent || !bytes.Equal(r.body, first[:2]) || r.header.Get("Content-Range") == "" {
		t.Fatalf("range = %d %q", r.status, r.body)
	}
	if r := f.anon.do(http.MethodHead, "npm-hosted/"+tarballPath(lib, "1.0.0"), nil, nil); r.status != http.StatusOK || len(r.body) != 0 {
		t.Fatalf("HEAD tarball = %d", r.status)
	}
	expectStatus(t, "unknown version", f.anon.get("npm-hosted/"+escape(lib)+"/9.9.9"), http.StatusNotFound)
	expectStatus(t, "unknown package", f.anon.get("npm-hosted/@team%2fnone"), http.StatusNotFound)
	expectStatus(t, "unknown tarball", f.anon.get("npm-hosted/"+tarballPath(lib, "9.9.9")), http.StatusNotFound)
	expectStatus(t, "PATCH document", d.do(http.MethodPatch, "npm-hosted/"+escape(lib), nil, nil), http.StatusMethodNotAllowed)
	expectStatus(t, "POST tarball", d.do(http.MethodPost, "npm-hosted/"+tarballPath(lib, "1.0.0"), nil, nil), http.StatusMethodNotAllowed)
	expectStatus(t, "POST version", d.do(http.MethodPost, "npm-hosted/"+escape(lib)+"/1.0.0", nil, nil), http.StatusMethodNotAllowed)
}

func TestPublishValidation(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d := f.dev
	tgz := tarball(t, lib, "1.0.0", nil)
	d.publish("npm-hosted", lib, "1.0.0", nil)
	expectStatus(t, "republish", d.put("npm-hosted/"+escape(lib), publishBody(t, lib, "1.0.0", tgz, nil)), http.StatusConflict)
	expectStatus(t, "republish raw tarball", d.put("npm-hosted/"+tarballPath(lib, "1.0.0"), tgz), http.StatusConflict)
	expectStatus(t, "publish to proxy", d.put("npm-proxy/"+escape(lib), publishBody(t, lib, "2.0.0", tarball(t, lib, "2.0.0", nil), nil)), http.StatusMethodNotAllowed)
	expectStatus(t, "read-only token", f.as("read").put("npm-hosted/"+escape(lib), publishBody(t, lib, "2.0.0", tarball(t, lib, "2.0.0", nil), nil)), http.StatusForbidden)

	other := publishBody(t, "@team/other", "1.0.0", tarball(t, "@team/other", "1.0.0", nil), nil)
	expectStatus(t, "name differs from path", d.put("npm-hosted/"+escape(lib), other), http.StatusBadRequest)
	expectStatus(t, "uppercase new name", d.put("npm-hosted/@team%2fGreeter", publishBody(t, "@team/Greeter", "1.0.0", tarball(t, "@team/Greeter", "1.0.0", nil), nil)), http.StatusBadRequest)
	expectStatus(t, "invalid version", d.put("npm-hosted/"+escape(lib), publishBody(t, lib, "1.0", tarball(t, lib, "1.0", nil), nil)), http.StatusBadRequest)
	expectStatus(t, "malformed body", d.put("npm-hosted/"+escape(lib), []byte(`{"name":`)), http.StatusBadRequest)
	expectStatus(t, "not an object", d.put("npm-hosted/"+escape(lib), []byte(`[]`)), http.StatusBadRequest)

	v2 := tarball(t, lib, "2.0.0", nil)
	manifest := `{"name":"` + lib + `","version":"2.0.0","dist":{"integrity":"` + integrity(v2) + `"}}`
	attachment := func(file, data string) string {
		return `"_attachments":{"` + file + `":{"data":"` + data + `"}}`
	}
	data := base64.StdEncoding.EncodeToString(v2)
	for what, body := range map[string]string{
		"two versions":         `{"name":"` + lib + `","versions":{"2.0.0":` + manifest + `,"3.0.0":` + manifest + `},` + attachment("greeter-2.0.0.tgz", data) + `}`,
		"wrong manifest":       `{"name":"` + lib + `","versions":{"2.0.1":` + manifest + `},` + attachment("greeter-2.0.1.tgz", data) + `}`,
		"wrong attachment":     `{"name":"` + lib + `","versions":{"2.0.0":` + manifest + `},` + attachment("other-2.0.0.tgz", data) + `}`,
		"manifest not object":  `{"name":"` + lib + `","versions":{"2.0.0":[]},` + attachment("greeter-2.0.0.tgz", data) + `}`,
		"data not string":      `{"name":"` + lib + `","versions":{"2.0.0":` + manifest + `},"_attachments":{"greeter-2.0.0.tgz":{"data":1}}}`,
		"invalid base64":       `{"name":"` + lib + `","versions":{"2.0.0":` + manifest + `},` + attachment("greeter-2.0.0.tgz", "!!!!") + `}`,
		"two tarballs":         `{"name":"` + lib + `","versions":{"2.0.0":` + manifest + `},"_attachments":{"a.tgz":{"data":"` + data + `"},"b.tgz":{"data":"` + data + `"}}}`,
		"integrity mismatch":   `{"name":"` + lib + `","versions":{"2.0.0":{"name":"` + lib + `","version":"2.0.0","dist":{"integrity":"` + integrity([]byte("x")) + `"}}},` + attachment("greeter-2.0.0.tgz", data) + `}`,
		"spooled wrong name":   `{"name":"` + lib + `",` + attachment("other-2.0.0.tgz", data) + `,"versions":{"2.0.0":` + manifest + `}}`,
		"spooled bad versions": `{` + attachment("greeter-2.0.0.tgz", data) + `,"versions":{}}`,
	} {
		r := d.put("npm-hosted/"+escape(lib), []byte(body))
		if r.status < 400 || r.status >= 500 {
			t.Errorf("%s: status %d %s", what, r.status, r.body)
		}
	}
	if doc := f.anon.document("npm-hosted", lib); len(doc.Versions) != 1 {
		t.Fatalf("rejected publishes left versions behind: %+v", doc.Versions)
	}
	spooled := `{"_id":"` + lib + `","readme":"x",` + attachment("greeter-2.0.0.tgz", data) + `,"name":"` + lib + `","dist-tags":{"next":"2.0.0"},"versions":{"2.0.0":` + manifest + `},"_attachments2":{}}`
	expectStatus(t, "attachments before versions", d.put("npm-hosted/"+escape(lib), []byte(spooled)), http.StatusCreated)
	withReadme := `{"name":"` + lib + `","versions":{"2.0.2":{"name":"` + lib + `","version":"2.0.2"}},"_attachments":{"README.md":{"data":"eA=="},"greeter-2.0.2.tgz":{"data":"` + base64.StdEncoding.EncodeToString(tarball(t, lib, "2.0.2", nil)) + `"}}}`
	expectStatus(t, "non-tarball attachments are ignored", d.put("npm-hosted/"+escape(lib), []byte(withReadme)), http.StatusCreated)
	doc := f.anon.document("npm-hosted", lib)
	if doc.Tags["next"] != "2.0.0" || doc.Tags["latest"] != "1.0.0" || doc.Versions["2.0.0"].Dist.Integrity != integrity(v2) {
		t.Fatalf("document after spooled publish = %+v", doc)
	}

	raw := tarball(t, "plain-lib", "0.1.0", nil)
	expectStatus(t, "raw tarball wrong name", d.put("npm-hosted/other-lib/-/plain-lib-0.1.0.tgz", raw), http.StatusBadRequest)
	expectStatus(t, "raw tarball wrong file", d.put("npm-hosted/plain-lib/-/plain-lib-0.2.0.tgz", raw), http.StatusBadRequest)
	expectStatus(t, "raw tarball not gzip", d.put("npm-hosted/plain-lib/-/plain-lib-0.1.0.tgz", []byte("nope")), http.StatusBadRequest)
	expectStatus(t, "raw tarball", d.put("npm-hosted/plain-lib/-/plain-lib-0.1.0.tgz", raw), http.StatusCreated)
	if doc := f.anon.document("npm-group", "plain-lib"); doc.Tags["latest"] != "0.1.0" {
		t.Fatalf("raw tarball document = %+v", doc)
	}

	f.configure("npm-hosted", map[string]any{"max_file_size": 64})
	expectStatus(t, "too large", d.put("npm-hosted/"+escape(lib), publishBody(t, lib, "3.0.0", tarball(t, lib, "3.0.0", nil), nil)), http.StatusRequestEntityTooLarge)
	expectStatus(t, "too large raw", d.put("npm-hosted/"+tarballPath(lib, "3.0.0"), tarball(t, lib, "3.0.0", nil)), http.StatusRequestEntityTooLarge)
}

func TestScopeSettings(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.configure("npm-hosted", map[string]any{"settings": map[string]any{"npm": map[string]any{"allowed_scopes": []string{"@Team"}, "allow_unscoped": false}}})
	var repo struct {
		Settings map[string]map[string]any `json:"settings"`
	}
	if status := f.admin.JSON(http.MethodGet, "/api/v1/repositories/npm-hosted", nil, &repo); status != http.StatusOK || repo.Settings["npm"]["allow_unscoped"] != false {
		t.Fatalf("settings = %d %+v", status, repo.Settings)
	}
	d := f.dev
	expectStatus(t, "unscoped", d.put("npm-hosted/left-lib", publishBody(t, "left-lib", "1.0.0", tarball(t, "left-lib", "1.0.0", nil), nil)), http.StatusForbidden)
	expectStatus(t, "other scope", d.put("npm-hosted/@other%2fx", publishBody(t, "@other/x", "1.0.0", tarball(t, "@other/x", "1.0.0", nil), nil)), http.StatusForbidden)
	d.publish("npm-hosted", lib, "1.0.0", nil)
	status, data, _ := f.admin.Do(http.MethodPut, "/api/v1/repositories/npm-hosted", mustJSON(t, map[string]any{"settings": map[string]any{"npm": map[string]any{"allowed_scopes": []string{"team"}}}}), http.Header{"Content-Type": {"application/json"}})
	if status != http.StatusBadRequest {
		t.Fatalf("invalid scope setting: %d %s", status, data)
	}
}

func TestDistTags(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d := f.dev
	d.publish("npm-hosted", lib, "1.0.0", nil)
	d.publish("npm-hosted", lib, "2.0.0-rc.1", nil, "next")
	tags := "npm-group/-/package/" + escape(lib) + "/dist-tags"
	expectStatus(t, "add beta", d.put(tags+"/beta", []byte(`"1.0.0"`)), http.StatusCreated)
	expectStatus(t, "add beta again", d.put(tags+"/beta", []byte(`"1.0.0"`)), http.StatusCreated)
	var list map[string]string
	f.anon.mustGet(tags).json(t, &list)
	if len(list) != 3 || list["beta"] != "1.0.0" || list["next"] != "2.0.0-rc.1" || list["latest"] != "1.0.0" {
		t.Fatalf("dist-tags = %v", list)
	}
	var one string
	f.anon.mustGet(tags+"/next").json(t, &one)
	if one != "2.0.0-rc.1" {
		t.Fatalf("next = %s", one)
	}
	expectStatus(t, "unknown tag", f.anon.get(tags+"/nope"), http.StatusNotFound)
	expectStatus(t, "version-like tag", d.put(tags+"/1.2.3", []byte(`"1.0.0"`)), http.StatusBadRequest)
	expectStatus(t, "unknown version", d.put(tags+"/beta", []byte(`"9.9.9"`)), http.StatusNotFound)
	expectStatus(t, "body not a string", d.put(tags+"/beta", []byte(`{}`)), http.StatusBadRequest)
	expectStatus(t, "body too large", d.put(tags+"/beta", bytes.Repeat([]byte("x"), 2048)), http.StatusBadRequest)
	expectStatus(t, "anonymous tag", f.anon.put(tags+"/beta", []byte(`"1.0.0"`)), http.StatusUnauthorized)
	expectStatus(t, "tag on proxy", d.put("npm-proxy/-/package/"+escape(lib)+"/dist-tags/beta", []byte(`"1.0.0"`)), http.StatusMethodNotAllowed)
	expectStatus(t, "move latest", d.do(http.MethodPost, tags+"/latest", []byte(`"2.0.0-rc.1"`), nil), http.StatusCreated)
	if doc := f.anon.document("npm-hosted", lib); doc.Tags["latest"] != "2.0.0-rc.1" {
		t.Fatalf("latest after move = %v", doc.Tags)
	}
	expectStatus(t, "remove latest", d.do(http.MethodDelete, tags+"/latest", nil, nil), http.StatusBadRequest)
	expectStatus(t, "remove beta", d.do(http.MethodDelete, tags+"/beta", nil, nil), http.StatusOK)
	expectStatus(t, "remove beta again", d.do(http.MethodDelete, tags+"/beta", nil, nil), http.StatusNotFound)
	expectStatus(t, "remove from proxy", d.do(http.MethodDelete, "npm-proxy/-/package/"+escape(lib)+"/dist-tags/beta", nil, nil), http.StatusMethodNotAllowed)
	expectStatus(t, "PATCH tag", d.do(http.MethodPatch, tags+"/beta", nil, nil), http.StatusMethodNotAllowed)
	expectStatus(t, "tags of unknown package", f.anon.get("npm-hosted/-/package/@team%2fnone/dist-tags"), http.StatusNotFound)
	expectStatus(t, "npm access", d.get("npm-hosted/-/package/"+escape(lib)+"/access"), http.StatusMethodNotAllowed)
}

func TestDeprecate(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d := f.dev
	d.publish("npm-hosted", lib, "1.0.0", nil)
	d.publish("npm-hosted", lib, "1.1.0", nil)
	if doc := d.document("npm-group", lib+"?write=true"); len(doc.Versions) != 2 {
		t.Fatalf("write document = %+v", doc)
	}
	deprecate := func(msgs map[string]any) reply {
		versions := map[string]any{}
		for _, v := range []string{"1.0.0", "1.1.0"} {
			m := manifest(lib, v, nil)
			if msg, ok := msgs[v]; ok {
				m["deprecated"] = msg
			}
			versions[v] = m
		}
		return d.put("npm-group/"+escape(lib), mustJSON(t, map[string]any{"_id": lib, "name": lib, "_rev": "1-x", "versions": versions, "dist-tags": map[string]string{"latest": "1.1.0"}}))
	}
	var res struct {
		Changed int `json:"changed"`
	}
	r := deprecate(map[string]any{"1.0.0": "use 1.1.0"})
	expectStatus(t, "deprecate", r, http.StatusOK)
	r.json(t, &res)
	if res.Changed != 1 {
		t.Fatalf("changed = %d", res.Changed)
	}
	r = deprecate(map[string]any{"1.0.0": "use 1.1.0"})
	r.json(t, &res)
	if res.Changed != 0 {
		t.Fatalf("repeated deprecation changed %d versions", res.Changed)
	}
	got := f.anon.document("npm-hosted", lib)
	if got.Versions["1.0.0"].Deprecated != "use 1.1.0" || got.Versions["1.1.0"].Deprecated != "" {
		t.Fatalf("versions = %+v", got.Versions)
	}
	abbrev := f.anon.do(http.MethodGet, "npm-hosted/"+escape(lib), nil, http.Header{"Accept": {"application/vnd.npm.install-v1+json"}})
	if !strings.Contains(string(abbrev.body), `"deprecated":"use 1.1.0"`) {
		t.Fatalf("abbreviated document misses deprecation: %s", abbrev.body)
	}
	expectStatus(t, "undeprecate", deprecate(map[string]any{"1.0.0": ""}), http.StatusOK)
	if got := f.anon.document("npm-hosted", lib); got.Versions["1.0.0"].Deprecated != "" {
		t.Fatalf("undeprecated version = %+v", got.Versions["1.0.0"])
	}
	expectStatus(t, "deprecate with true", deprecate(map[string]any{"1.1.0": true}), http.StatusOK)
	if got := f.anon.document("npm-hosted", lib); got.Versions["1.1.0"].Deprecated == "" {
		t.Fatalf("deprecated version = %+v", got.Versions["1.1.0"])
	}
	expectStatus(t, "npm star", d.put("npm-hosted/"+escape(lib), []byte(`{"_id":"`+lib+`","users":{"someone":true}}`)), http.StatusMethodNotAllowed)
	expectStatus(t, "deprecate unknown package", d.put("npm-hosted/@team%2fnone", []byte(`{"name":"@team/none","versions":{}}`)), http.StatusNotFound)
}

func TestUnpublish(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d := f.dev
	d.publish("npm-hosted", lib, "1.0.0", nil)
	d.publish("npm-hosted", lib, "1.1.0", nil)
	d.publish("npm-hosted", lib, "2.0.0-beta.1", nil, "beta")
	expectStatus(t, "move latest", d.put("npm-hosted/-/package/"+escape(lib)+"/dist-tags/latest", []byte(`"1.1.0"`)), http.StatusCreated)
	remaining := func(versions ...string) []byte {
		vs := map[string]any{}
		for _, v := range versions {
			vs[v] = manifest(lib, v, nil)
		}
		return mustJSON(t, map[string]any{"_id": lib, "name": lib, "_rev": "3-x", "versions": vs, "dist-tags": map[string]string{"latest": "1.1.0", "beta": "2.0.0-beta.1"}})
	}
	writer := f.as("read", "write")
	expectStatus(t, "unpublish without delete", writer.put("npm-hosted/"+escape(lib)+"/-rev/3-x", remaining("1.0.0", "2.0.0-beta.1")), http.StatusForbidden)
	expectStatus(t, "unpublish 1.1.0", d.put("npm-group/"+escape(lib)+"/-rev/3-x", remaining("1.0.0", "2.0.0-beta.1")), http.StatusOK)
	doc := f.anon.document("npm-hosted", lib)
	if _, ok := doc.Versions["1.1.0"]; ok || doc.Tags["latest"] != "2.0.0-beta.1" || doc.Tags["beta"] != "2.0.0-beta.1" {
		t.Fatalf("document after unpublish = %+v", doc)
	}
	expectStatus(t, "unpublished tarball", f.anon.get("npm-hosted/"+tarballPath(lib, "1.1.0")), http.StatusNotFound)
	expectStatus(t, "nothing removed", d.put("npm-hosted/"+escape(lib)+"/-rev/4-x", remaining("1.0.0", "2.0.0-beta.1")), http.StatusOK)
	expectStatus(t, "npm owner", d.put("npm-hosted/"+escape(lib)+"/-rev/4-x", []byte(`{"_id":"`+lib+`","maintainers":[{"name":"x"}]}`)), http.StatusMethodNotAllowed)
	expectStatus(t, "no versions listed", d.put("npm-hosted/"+escape(lib)+"/-rev/4-x", []byte(`{"_id":"`+lib+`"}`)), http.StatusBadRequest)
	expectStatus(t, "publish through revision", d.put("npm-hosted/"+escape(lib)+"/-rev/4-x", publishBody(t, lib, "3.0.0", tarball(t, lib, "3.0.0", nil), nil)), http.StatusBadRequest)
	expectStatus(t, "unpublish unknown package", d.put("npm-hosted/@team%2fnone/-rev/1-x", []byte(`{"versions":{}}`)), http.StatusNotFound)
	expectStatus(t, "PATCH revision", d.do(http.MethodPatch, "npm-hosted/"+escape(lib)+"/-rev/1-x", nil, nil), http.StatusMethodNotAllowed)

	expectStatus(t, "republish after unpublish", d.put("npm-hosted/"+escape(lib), publishBody(t, lib, "1.1.0", tarball(t, lib, "1.1.0", nil), nil)), http.StatusConflict)
	expectStatus(t, "republish raw tarball after unpublish", d.put("npm-hosted/"+tarballPath(lib, "1.1.0"), tarball(t, lib, "1.1.0", nil)), http.StatusConflict)
	if doc := f.anon.document("npm-hosted", lib); doc.Versions["1.1.0"].Version != "" {
		t.Fatalf("unpublished version reappeared = %+v", doc.Versions["1.1.0"])
	}
	d.publish("npm-hosted", lib, "1.2.0", nil)
	expectStatus(t, "delete tarball without delete", writer.do(http.MethodDelete, "npm-hosted/"+tarballPath(lib, "1.0.0")+"/-rev/5-x", nil, nil), http.StatusForbidden)
	expectStatus(t, "delete tarball", d.do(http.MethodDelete, "npm-hosted/"+tarballPath(lib, "1.0.0")+"/-rev/5-x", nil, nil), http.StatusOK)
	expectStatus(t, "delete tarball again", d.do(http.MethodDelete, "npm-hosted/"+tarballPath(lib, "1.0.0"), nil, nil), http.StatusNotFound)
	expectStatus(t, "GET tarball revision", d.get("npm-hosted/"+tarballPath(lib, "1.0.0")+"/-rev/5-x"), http.StatusMethodNotAllowed)
	expectStatus(t, "unpublish all without delete", writer.do(http.MethodDelete, "npm-hosted/"+escape(lib)+"/-rev/6-x", nil, nil), http.StatusForbidden)
	var res struct {
		Removed []string `json:"removed"`
	}
	r := d.do(http.MethodDelete, "npm-group/"+escape(lib)+"/-rev/6-x", nil, nil)
	expectStatus(t, "unpublish all", r, http.StatusOK)
	r.json(t, &res)
	if len(res.Removed) != 2 {
		t.Fatalf("removed = %v", res.Removed)
	}
	expectStatus(t, "document after unpublishing everything", f.anon.get("npm-hosted/"+escape(lib)), http.StatusNotFound)
	expectStatus(t, "unpublish unknown package", d.do(http.MethodDelete, "npm-hosted/@team%2fnone/-rev/1-x", nil, nil), http.StatusNotFound)
	expectStatus(t, "tags of removed package", d.put("npm-hosted/-/package/"+escape(lib)+"/dist-tags/beta", []byte(`"1.0.0"`)), http.StatusNotFound)
}

func TestRegistryEndpoints(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d := f.dev
	var who struct {
		Username string `json:"username"`
	}
	d.mustGet("npm-group/-/whoami").json(t, &who)
	if who.Username == "" {
		t.Fatal("whoami has no user name")
	}
	r := f.anon.get("npm-group/-/whoami")
	if r.status != http.StatusUnauthorized || r.header.Get("WWW-Authenticate") == "" {
		t.Fatalf("anonymous whoami = %d %v", r.status, r.header)
	}
	f.anon.mustGet("npm-group/-/ping")
	for _, p := range []string{"-/v1/login", "-/user/org.couchdb.user:x", "-/npm/v1/tokens", "-/all", "-/org/x/user"} {
		r := d.do(http.MethodPost, "npm-group/"+p, []byte(`{}`), nil)
		if r.status != http.StatusMethodNotAllowed || !strings.Contains(string(r.body), "not supported") {
			t.Errorf("%s = %d %s", p, r.status, r.body)
		}
	}
	expectStatus(t, "unknown endpoint", d.get("npm-group/-/unknown"), http.StatusNotFound)
	expectStatus(t, "invalid name", d.get("npm-group/.bad"), http.StatusNotFound)

	d.publish("npm-hosted", lib, "1.0.0", map[string]any{"keywords": []string{"greeting"}})
	d.publish("npm-hosted", "@team/farewell", "1.0.0", nil)
	d.publish("npm-hosted", "greeter-cli", "0.1.0", nil)
	var res struct {
		Objects []struct {
			Package struct {
				Name        string           `json:"name"`
				Version     string           `json:"version"`
				Scope       string           `json:"scope"`
				Maintainers []map[string]any `json:"maintainers"`
			} `json:"package"`
		} `json:"objects"`
		Total int `json:"total"`
	}
	f.anon.mustGet("npm-group/-/v1/search?text=greeter&size=10").json(t, &res)
	if res.Total != 2 || len(res.Objects) != 2 {
		t.Fatalf("search = %+v", res)
	}
	f.anon.mustGet("npm-group/-/v1/search?text=scope:team").json(t, &res)
	if res.Total != 2 || res.Objects[0].Package.Scope != "team" || len(res.Objects[0].Package.Maintainers) != 1 {
		t.Fatalf("scoped search = %+v", res)
	}
	f.anon.mustGet("npm-hosted/-/v1/search?text=greeter&from=1&size=1").json(t, &res)
	if res.Total != 2 || len(res.Objects) != 1 {
		t.Fatalf("paged search = %+v", res)
	}
	f.anon.mustGet("npm-proxy/-/v1/search?text=greeter").json(t, &res)
	if res.Total != 0 {
		t.Fatalf("proxy search = %+v", res)
	}
	expectStatus(t, "POST search", d.do(http.MethodPost, "npm-group/-/v1/search", nil, nil), http.StatusMethodNotAllowed)
}

func TestPrivateRepositoryNeedsAuthentication(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.dev.publish("npm-hosted", lib, "1.0.0", nil)
	f.configure("npm-hosted", map[string]any{"visibility": "private"})
	for _, p := range []string{escape(lib), tarballPath(lib, "1.0.0"), escape(lib) + "/1.0.0", "-/package/" + escape(lib) + "/dist-tags"} {
		expectStatus(t, "anonymous "+p, f.anon.get("npm-hosted/"+p), http.StatusUnauthorized)
	}
	f.dev.mustGet("npm-hosted/" + escape(lib))
	expectStatus(t, "anonymous group", f.anon.get("npm-group/"+escape(lib)), http.StatusNotFound)
	expectStatus(t, "anonymous write document", f.anon.get("npm-group/"+escape(lib)+"?write=true"), http.StatusUnauthorized)
}

func TestPathGrantOnPrivateMemberLimitsGroupReadsAndSearch(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.dev.publish("npm-hosted", lib, "1.0.0", nil)
	f.dev.publish("npm-hosted", "@other/greeter-secret", "1.0.0", nil)
	f.configure("npm-hosted", map[string]any{"visibility": "private"})
	user := map[string]any{"username": "pat", "password": "pat-initial-password", "groups": []string{}}
	if status := f.admin.JSON(http.MethodPost, "/api/v1/users", user, nil); status != http.StatusCreated {
		t.Fatalf("create user: %d", status)
	}
	grant := map[string]any{"subject_type": "user", "subject": "pat", "repository": "npm-hosted", "path_prefix": "@team/", "action": "read"}
	if status := f.admin.JSON(http.MethodPost, "/api/v1/grants", grant, nil); status != http.StatusCreated {
		t.Fatalf("grant: %d", status)
	}
	pat := f.env.Client(t)
	if status := pat.JSON(http.MethodPost, "/api/v1/session", map[string]string{"username": "pat", "password": "pat-initial-password"}, nil); status != http.StatusOK {
		t.Fatalf("login: %d", status)
	}
	if status := pat.JSON(http.MethodPut, "/api/v1/session/password", map[string]string{"current_password": "pat-initial-password", "new_password": "pat-changed-password"}, nil); status != http.StatusNoContent {
		t.Fatalf("change password: %d", status)
	}
	reader := &client{t: t, base: f.env.URL, secret: pat.CreateToken("read", []string{"read"}, nil)}
	reader.mustGet("npm-group/" + escape(lib))
	reader.mustGet("npm-group/" + tarballPath(lib, "1.0.0"))
	expectStatus(t, "group document outside the prefix", reader.get("npm-group/"+escape("@other/greeter-secret")), http.StatusNotFound)
	expectStatus(t, "group tarball outside the prefix", reader.get("npm-group/"+tarballPath("@other/greeter-secret", "1.0.0")), http.StatusNotFound)
	var res struct {
		Objects []struct {
			Package struct {
				Name string `json:"name"`
			} `json:"package"`
		} `json:"objects"`
		Total int `json:"total"`
	}
	for _, repo := range []string{"npm-group", "npm-hosted"} {
		reader.mustGet(repo+"/-/v1/search?text=greeter&size=10").json(t, &res)
		if res.Total != 1 || len(res.Objects) != 1 || res.Objects[0].Package.Name != lib {
			t.Fatalf("%s search = %+v", repo, res)
		}
	}
}
