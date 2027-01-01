//go:build integration

package gomod_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"example.com/packhouse/internal/testkit"
	"example.com/packhouse/internal/testkit/apptest"
)

const (
	mod    = "git.example.com/team/Greeter"
	escMod = "git.example.com/team/!greeter"
)

func TestPublishThenResolveFromHostedAndGroup(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d := f.dev
	expectStatus(t, "anonymous publish", f.anon.put("go-hosted/"+escMod+"/@v/v1.0.0.mod", modFor(mod)), http.StatusUnauthorized)
	d.mustPut("go-hosted/"+escMod+"/@v/v1.0.0.mod", modFor(mod))
	expectStatus(t, "list before zip", f.anon.get("go-hosted/"+escMod+"/@v/list"), http.StatusNotFound)
	expectStatus(t, "info before zip", f.anon.get("go-hosted/"+escMod+"/@v/v1.0.0.info"), http.StatusNotFound)
	zip := zipFor(t, mod, "v1.0.0", true)
	d.mustPut("go-hosted/"+escMod+"/@v/v1.0.0.zip", zip)
	f.clock.Advance(time.Hour)
	d.publish("go-group", escMod, mod, "v1.1.0")

	for _, repo := range []string{"go-hosted", "go-group"} {
		list := f.anon.mustGet(repo + "/" + escMod + "/@v/list")
		if string(list.body) != "v1.0.0\nv1.1.0\n" || list.header.Get("Content-Type") != "text/plain; charset=utf-8" || list.header.Get("Cache-Control") != "no-cache" {
			t.Fatalf("%s list = %q %v", repo, list.body, list.header)
		}
		info := f.anon.mustGet(repo + "/" + escMod + "/@v/v1.0.0.info")
		if string(info.body) != `{"Version":"v1.0.0","Time":"2026-06-01T12:00:00Z"}`+"\n" || !strings.Contains(info.header.Get("Cache-Control"), "immutable") {
			t.Fatalf("%s info = %s %v", repo, info.body, info.header)
		}
		latest := f.anon.mustGet(repo + "/" + escMod + "/@latest")
		if string(latest.body) != `{"Version":"v1.1.0","Time":"2026-06-01T13:00:00Z"}`+"\n" {
			t.Fatalf("%s latest = %s", repo, latest.body)
		}
		if got := f.anon.mustGet(repo + "/" + escMod + "/@v/v1.0.0.mod"); !bytes.Equal(got.body, modFor(mod)) || got.header.Get("Content-Type") != "text/plain; charset=utf-8" {
			t.Fatalf("%s mod = %q %v", repo, got.body, got.header)
		}
		got := f.anon.mustGet(repo + "/" + escMod + "/@v/v1.0.0.zip")
		if !bytes.Equal(got.body, zip) || got.header.Get("Content-Type") != "application/zip" || got.header.Get("ETag") == "" {
			t.Fatalf("%s zip = %d bytes %v", repo, len(got.body), got.header)
		}
		if r := f.anon.do(http.MethodGet, repo+"/"+escMod+"/@v/v1.0.0.zip", nil, http.Header{"If-None-Match": {got.header.Get("ETag")}}); r.status != http.StatusNotModified {
			t.Fatalf("%s conditional zip = %d", repo, r.status)
		}
		if r := f.anon.do(http.MethodHead, repo+"/"+escMod+"/@v/v1.0.0.zip", nil, nil); r.status != http.StatusOK || len(r.body) != 0 {
			t.Fatalf("%s HEAD zip = %d", repo, r.status)
		}
	}
	r := f.anon.do(http.MethodGet, "go-hosted/"+escMod+"/@v/v1.0.0.zip", nil, http.Header{"Range": {"bytes=0-1"}})
	if r.status != http.StatusPartialContent || string(r.body) != "PK" {
		t.Fatalf("range = %d %q", r.status, r.body)
	}
	expectStatus(t, "unknown version", f.anon.get("go-group/"+escMod+"/@v/v9.9.9.info"), http.StatusNotFound)
	expectStatus(t, "unknown module", f.anon.get("go-hosted/git.example.com/team/none/@v/list"), http.StatusNotFound)
	expectStatus(t, "republish mod", d.put("go-hosted/"+escMod+"/@v/v1.0.0.mod", modFor(mod)), http.StatusConflict)
	expectStatus(t, "republish zip", d.put("go-group/"+escMod+"/@v/v1.0.0.zip", zip), http.StatusConflict)
	expectStatus(t, "publish to proxy", d.put("go-proxy/"+escMod+"/@v/v2.0.0.zip", zip), http.StatusMethodNotAllowed)

	var page struct {
		Items []struct {
			ID            int64  `json:"id"`
			Name          string `json:"name"`
			Format        string `json:"format"`
			LatestVersion string `json:"latest_version"`
		} `json:"items"`
	}
	if status := f.admin.JSON(http.MethodGet, "/api/v1/components?q=team/greeter", nil, &page); status != http.StatusOK || len(page.Items) != 1 {
		t.Fatalf("search = %d %+v", status, page)
	}
	if c := page.Items[0]; c.Name != mod || c.Format != "go" || c.LatestVersion != "v1.1.0" {
		t.Fatalf("component = %+v", c)
	}
	var versions struct {
		Items []struct {
			Version   string `json:"version"`
			FileCount int    `json:"file_count"`
		} `json:"items"`
	}
	base := "/api/v1/components/" + itoa(page.Items[0].ID)
	if status := f.admin.JSON(http.MethodGet, base+"/versions", nil, &versions); status != http.StatusOK {
		t.Fatalf("component versions = %d", status)
	}
	if len(versions.Items) != 2 || versions.Items[0].Version != "v1.1.0" || versions.Items[1].FileCount != 2 {
		t.Fatalf("component versions = %+v", versions)
	}
	var detail struct {
		Assets []struct {
			Path string `json:"path"`
		} `json:"assets"`
	}
	if status := f.admin.JSON(http.MethodGet, base+"/versions/v1.0.0", nil, &detail); status != http.StatusOK {
		t.Fatalf("component version = %d", status)
	}
	if len(detail.Assets) != 2 || detail.Assets[0].Path != escMod+"/@v/v1.0.0.mod" {
		t.Fatalf("component version = %+v", detail)
	}
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestZipOnlyPublishAndVersionSelection(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d := f.dev
	d.mustPut("go-hosted/"+escMod+"/@v/v1.2.0.zip", zipFor(t, mod, "v1.2.0", true))
	if got := f.anon.mustGet("go-hosted/" + escMod + "/@v/v1.2.0.mod"); !bytes.Equal(got.body, modFor(mod)) {
		t.Fatalf("derived mod = %q", got.body)
	}
	legacy, escLegacy := "git.example.com/team/legacy", "git.example.com/team/legacy"
	d.mustPut("go-hosted/"+escLegacy+"/@v/v2.0.0+incompatible.zip", zipFor(t, legacy, "v2.0.0+incompatible", false))
	if got := f.anon.mustGet("go-hosted/" + escLegacy + "/@v/v2.0.0+incompatible.mod"); string(got.body) != "module "+legacy+"\n" {
		t.Fatalf("synthesized mod = %q", got.body)
	}
	d.publish("go-hosted", escMod, mod, "v1.3.0-rc.1")
	pseudo := "v1.3.1-0.20250102030405-abcdefabcdef"
	d.publish("go-hosted", escMod, mod, pseudo)
	if list := f.anon.mustGet("go-group/" + escMod + "/@v/list"); string(list.body) != "v1.2.0\nv1.3.0-rc.1\n" {
		t.Fatalf("list must exclude pseudo-versions: %q", list.body)
	}
	if latest := f.anon.mustGet("go-group/" + escMod + "/@latest"); !strings.Contains(string(latest.body), `"Version":"v1.2.0"`) {
		t.Fatalf("latest must prefer the release: %s", latest.body)
	}
	if info := f.anon.mustGet("go-hosted/" + escMod + "/@v/" + pseudo + ".info"); string(info.body) != `{"Version":"`+pseudo+`","Time":"2025-01-02T03:04:05Z"}`+"\n" {
		t.Fatalf("pseudo-version info = %s", info.body)
	}
	only, escOnly := "git.example.com/team/snapshot", "git.example.com/team/snapshot"
	d.publish("go-hosted", escOnly, only, "v0.0.0-20250102030405-abcdefabcdef")
	if list := f.anon.mustGet("go-hosted/" + escOnly + "/@v/list"); len(list.body) != 0 {
		t.Fatalf("pseudo-only list = %q", list.body)
	}
	if latest := f.anon.mustGet("go-hosted/" + escOnly + "/@latest"); !strings.Contains(string(latest.body), "v0.0.0-20250102030405-abcdefabcdef") {
		t.Fatalf("pseudo-only latest = %s", latest.body)
	}
	if status := d.do(http.MethodDelete, "go-hosted/"+escMod+"/@v/v1.2.0.zip", nil, nil).status; status != http.StatusNoContent {
		t.Fatalf("delete zip = %d", status)
	}
	if list := f.anon.mustGet("go-hosted/" + escMod + "/@v/list"); string(list.body) != "v1.3.0-rc.1\n" {
		t.Fatalf("list after delete = %q", list.body)
	}
	expectStatus(t, "info of deleted version", f.anon.get("go-hosted/"+escMod+"/@v/v1.2.0.info"), http.StatusNotFound)
	d.mustPut("go-hosted/"+escMod+"/@v/v1.2.0.zip", zipFor(t, mod, "v1.2.0", true))
	expectStatus(t, "delete through group", d.do(http.MethodDelete, "go-group/"+escMod+"/@v/v1.2.0.zip", nil, nil), http.StatusMethodNotAllowed)
}

func TestPublishValidation(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d := f.dev
	base := "go-hosted/" + escMod + "/@v/"
	expectStatus(t, "mod for other module", d.put(base+"v1.0.0.mod", modFor("git.example.com/other")), http.StatusBadRequest)
	expectStatus(t, "unparsable mod", d.put(base+"v1.0.0.mod", []byte("module (\n")), http.StatusBadRequest)
	expectStatus(t, "major version mismatch", d.put(base+"v2.0.0.mod", modFor(mod)), http.StatusBadRequest)
	expectStatus(t, "non-canonical version", d.put(base+"v1.0.mod", modFor(mod)), http.StatusBadRequest)
	expectStatus(t, "build metadata", d.put(base+"v1.0.0+meta.zip", zipFor(t, mod, "v1.0.0", true)), http.StatusBadRequest)
	expectStatus(t, "zip with wrong prefix", d.put(base+"v1.0.0.zip", zipFor(t, mod, "v1.0.1", true)), http.StatusBadRequest)
	expectStatus(t, "not a zip", d.put(base+"v1.0.0.zip", []byte("plain text")), http.StatusBadRequest)
	expectStatus(t, "zip go.mod for other module", d.put(base+"v1.0.0.zip", testkit.GoModuleZip(t, mod+"@v1.0.0/", map[string]string{"go.mod": "module git.example.com/other\n"})), http.StatusBadRequest)

	d.mustPut(base+"v1.0.0.mod", []byte("module "+mod+"\n\ngo 1.20\n"))
	expectStatus(t, "zip go.mod differs from uploaded mod", d.put(base+"v1.0.0.zip", zipFor(t, mod, "v1.0.0", true)), http.StatusBadRequest)
	expectStatus(t, "version stays unpublished", f.anon.get(base+"v1.0.0.info"), http.StatusNotFound)
	d.mustPut(base+"v1.0.0.mod", modFor(mod))
	d.mustPut(base+"v1.0.0.zip", zipFor(t, mod, "v1.0.0", true))
	expectStatus(t, "zip without go.mod against stored mod", d.put(base+"v1.1.0.mod", modFor(mod)), http.StatusCreated)
	d.mustPut(base+"v1.1.0.zip", zipFor(t, mod, "v1.1.0", false))

	if status := f.admin.JSON(http.MethodPut, "/api/v1/repositories/go-hosted", map[string]any{"max_file_size": 64}, nil); status != http.StatusOK {
		t.Fatalf("limit size: %d", status)
	}
	f.env.App.Repos.Invalidate()
	expectStatus(t, "zip over the repository limit", d.put(base+"v1.2.0.zip", zipFor(t, mod, "v1.2.0", true)), http.StatusRequestEntityTooLarge)
	if status := f.admin.JSON(http.MethodPut, "/api/v1/repositories/go-hosted", map[string]any{"max_file_size": 0, "write_policy": "allow_redeploy"}, nil); status != http.StatusOK {
		t.Fatalf("allow redeploy: %d", status)
	}
	f.env.App.Repos.Invalidate()
	d.mustPut(base+"v1.0.0.mod", modFor(mod))
	d.mustPut(base+"v1.0.0.zip", zipFor(t, mod, "v1.0.0", true))
	if status := f.admin.JSON(http.MethodPut, "/api/v1/repositories/go-hosted", map[string]any{"write_policy": "read_only"}, nil); status != http.StatusOK {
		t.Fatalf("read only: %d", status)
	}
	f.env.App.Repos.Invalidate()
	expectStatus(t, "read-only repository", d.put(base+"v1.5.0.zip", zipFor(t, mod, "v1.5.0", true)), http.StatusForbidden)
}

func TestPortalUploadPublishesModule(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	upload := func(c *apptest.Client, repo string, fields map[string]string, files map[string][]byte) (int, []byte) {
		t.Helper()
		body, contentType := multipartBody(t, fields, files)
		status, data, _ := c.Do(http.MethodPost, "/api/v1/repositories/"+repo+"/upload", body, http.Header{"Content-Type": {contentType}})
		return status, data
	}
	fields := map[string]string{"module": mod, "version": "v1.4.0"}
	status, data := upload(f.admin, "go-group", fields, map[string][]byte{"mod": modFor(mod), "zip": zipFor(t, mod, "v1.4.0", true)})
	if status != http.StatusCreated {
		t.Fatalf("portal upload = %d %s", status, data)
	}
	var res struct {
		Repository string `json:"repository"`
		Assets     []struct {
			Path string `json:"path"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(data, &res); err != nil || res.Repository != "go-hosted" || len(res.Assets) != 2 || res.Assets[1].Path != escMod+"/@v/v1.4.0.zip" {
		t.Fatalf("upload result = %s %v", data, err)
	}
	f.anon.mustGet("go-group/" + escMod + "/@v/v1.4.0.info")
	if status, data := upload(f.admin, "go-hosted", map[string]string{"module": mod, "version": "v1.5.0"}, map[string][]byte{"zip": zipFor(t, mod, "v1.5.0", true)}); status != http.StatusCreated {
		t.Fatalf("zip-only portal upload = %d %s", status, data)
	}
	cases := []struct {
		name   string
		repo   string
		fields map[string]string
		files  map[string][]byte
		status int
	}{
		{"republish", "go-hosted", fields, map[string][]byte{"zip": zipFor(t, mod, "v1.4.0", true)}, http.StatusConflict},
		{"mod mismatch", "go-hosted", map[string]string{"module": mod, "version": "v1.6.0"}, map[string][]byte{"mod": modFor("git.example.com/x"), "zip": zipFor(t, mod, "v1.6.0", true)}, http.StatusBadRequest},
		{"mod differs from zip", "go-hosted", map[string]string{"module": mod, "version": "v1.6.0"}, map[string][]byte{"mod": []byte("module " + mod + "\n"), "zip": zipFor(t, mod, "v1.6.0", true)}, http.StatusBadRequest},
		{"no zip", "go-hosted", fields, nil, http.StatusBadRequest},
		{"unknown field", "go-hosted", map[string]string{"color": "red"}, nil, http.StatusBadRequest},
		{"maven repository", "maven-releases", fields, map[string][]byte{"zip": {1}}, http.StatusBadRequest},
		{"proxy repository", "go-proxy", fields, map[string][]byte{"zip": {1}}, http.StatusMethodNotAllowed},
		{"missing repository", "nope", fields, nil, http.StatusNotFound},
	}
	for _, c := range cases {
		if status, data := upload(f.admin, c.repo, c.fields, c.files); status != c.status {
			t.Errorf("%s: status %d, want %d: %s", c.name, status, c.status, data)
		}
	}
	status, _, _ = f.admin.Do(http.MethodPost, "/api/v1/repositories/go-hosted/upload", []byte("x"), http.Header{"Content-Type": {"text/plain"}})
	if status != http.StatusBadRequest {
		t.Errorf("non-multipart upload = %d", status)
	}
	anon := f.env.Client(t)
	if status, _ := upload(anon, "go-hosted", map[string]string{"module": mod, "version": "v1.7.0"}, map[string][]byte{"zip": zipFor(t, mod, "v1.7.0", true)}); status != http.StatusUnauthorized {
		t.Errorf("anonymous portal upload = %d", status)
	}
}
