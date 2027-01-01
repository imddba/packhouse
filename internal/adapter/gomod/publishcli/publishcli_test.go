package publishcli

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

type upload struct {
	path, auth, contentType string
	body                    []byte
}

type registry struct {
	mu      sync.Mutex
	uploads []upload
	status  int
}

func newRegistry(t *testing.T) (*registry, *httptest.Server) {
	t.Helper()
	reg := &registry{status: http.StatusCreated}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		reg.mu.Lock()
		reg.uploads = append(reg.uploads, upload{path: r.URL.Path, auth: r.Header.Get("Authorization"), contentType: r.Header.Get("Content-Type"), body: body})
		status := reg.status
		reg.mu.Unlock()
		w.WriteHeader(status)
		if status != http.StatusCreated {
			_, _ = io.WriteString(w, "this version is already published\n")
		}
	}))
	t.Cleanup(srv.Close)
	return reg, srv
}

func moduleDir(t *testing.T, module string) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{"go.mod": "module " + module + "\n\ngo 1.21\n", "lib.go": "package lib\n", "sub/go.mod": "module other\n", "sub/x.go": "package x\n"}
	for name, content := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestRunUploadsModThenZip(t *testing.T) {
	t.Parallel()
	reg, srv := newRegistry(t)
	dir := moduleDir(t, "git.example.com/team/Lib")
	res, err := Run(context.Background(), Options{Repository: srv.URL + "/repository/go-hosted/", Dir: dir, Version: "v1.2.3", Token: "pkg_x"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Module != "git.example.com/team/Lib" || res.Version != "v1.2.3" || !strings.HasSuffix(res.ZipURL, "/repository/go-hosted/git.example.com/team/!lib/@v/v1.2.3.zip") || res.ZipSize == 0 {
		t.Fatalf("result = %+v", res)
	}
	if len(reg.uploads) != 2 {
		t.Fatalf("uploads = %d", len(reg.uploads))
	}
	mod, zipUp := reg.uploads[0], reg.uploads[1]
	if mod.path != "/repository/go-hosted/git.example.com/team/!lib/@v/v1.2.3.mod" || mod.auth != "Bearer pkg_x" || !strings.HasPrefix(string(mod.body), "module git.example.com/team/Lib") {
		t.Fatalf("mod upload = %+v", mod)
	}
	if zipUp.contentType != "application/zip" || zipUp.auth != "Bearer pkg_x" {
		t.Fatalf("zip upload = %s %s", zipUp.contentType, zipUp.auth)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipUp.body), int64(len(zipUp.body)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	if strings.Join(names, ",") != "git.example.com/team/Lib@v1.2.3/go.mod,git.example.com/team/Lib@v1.2.3/lib.go" {
		t.Fatalf("zip entries = %v", names)
	}
}

func TestRunReportsServerRejections(t *testing.T) {
	t.Parallel()
	reg, srv := newRegistry(t)
	reg.status = http.StatusConflict
	_, err := Run(context.Background(), Options{Repository: srv.URL, Dir: moduleDir(t, "git.example.com/a"), Version: "v1.0.0", Token: "t"})
	var se *StatusError
	if !errors.As(err, &se) || se.Status != http.StatusConflict || !strings.Contains(err.Error(), "409 Conflict: this version is already published") {
		t.Fatalf("error = %v", err)
	}
}

func TestRunValidatesInputs(t *testing.T) {
	t.Parallel()
	dir := moduleDir(t, "git.example.com/a")
	cases := map[string]Options{
		"no repository":   {Token: "t", Dir: dir, Version: "v1.0.0"},
		"no token":        {Repository: "http://x", Dir: dir, Version: "v1.0.0"},
		"no go.mod":       {Repository: "http://x", Token: "t", Dir: t.TempDir(), Version: "v1.0.0"},
		"non-canonical":   {Repository: "http://x", Token: "t", Dir: dir, Version: "v1.0"},
		"major mismatch":  {Repository: "http://x", Token: "t", Dir: dir, Version: "v2.0.0"},
		"unreachable":     {Repository: "http://127.0.0.1:1", Token: "t", Dir: dir, Version: "v1.0.0"},
		"no tag detected": {Repository: "http://x", Token: "t", Dir: dir, Git: fakeGit(dir, "")},
	}
	for name, o := range cases {
		if _, err := Run(context.Background(), o); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	bad := t.TempDir()
	for name, content := range map[string]string{"syntax": "module (\n", "no module": "go 1.21\n"} {
		if err := os.WriteFile(filepath.Join(bad, "go.mod"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := ReadModule(bad); err == nil {
			t.Errorf("%s go.mod accepted", name)
		}
	}
}

func fakeGit(top, tags string) GitRunner {
	return func(_ context.Context, _ string, args ...string) (string, error) {
		switch strings.Join(args, " ") {
		case "rev-parse --show-toplevel":
			return top, nil
		case "tag --points-at HEAD":
			return tags, nil
		}
		return "", errors.New("unexpected git call")
	}
}

func TestDetectVersionFromTags(t *testing.T) {
	t.Parallel()
	top := t.TempDir()
	sub := filepath.Join(top, "lib", "v2")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if v, err := DetectVersion(ctx, fakeGit(top, "v1.0.0\nv1.2.0\nrelease\nv1.1\n"), top); err != nil || v != "v1.2.0" {
		t.Errorf("root module = %q %v", v, err)
	}
	if v, err := DetectVersion(ctx, fakeGit(top, "v9.0.0\nlib/v2/v2.1.0\nlib/v2/v2.0.0"), sub); err != nil || v != "v2.1.0" {
		t.Errorf("nested module = %q %v", v, err)
	}
	if _, err := DetectVersion(ctx, fakeGit(top, "v9.0.0"), sub); err == nil || !strings.Contains(err.Error(), "lib/v2/v1.2.3") {
		t.Errorf("nested module without tag = %v", err)
	}
	failing := func(context.Context, string, ...string) (string, error) {
		return "", errors.New("not a git repository")
	}
	if _, err := DetectVersion(ctx, failing, top); err == nil {
		t.Error("git failure must be reported")
	}
	tagFailure := func(_ context.Context, _ string, args ...string) (string, error) {
		if args[0] == "rev-parse" {
			return top, nil
		}
		return "", errors.New("tag failed")
	}
	if _, err := DetectVersion(ctx, tagFailure, top); err == nil {
		t.Error("tag listing failure must be reported")
	}
}

func TestGitEnvIgnoresTheCallersRepository(t *testing.T) {
	t.Parallel()
	got := gitEnv([]string{"PATH=/bin", "GIT_DIR=/repo/.git", "GIT_INDEX_FILE=/repo/.git/index", "GIT_WORK_TREE=/repo", "GIT_AUTHOR_NAME=ci", "GIT_COMMON_DIR=/repo/.git"})
	if !slices.Equal(got, []string{"PATH=/bin", "GIT_AUTHOR_NAME=ci"}) {
		t.Fatalf("env = %v", got)
	}
}

func TestRunGitAndVersionFromRealRepository(t *testing.T) {
	t.Parallel()
	if _, err := RunGit(context.Background(), t.TempDir(), "version"); err != nil {
		t.Skipf("git not available: %v", err)
	}
	if _, err := RunGit(context.Background(), t.TempDir(), "definitely-not-a-command"); err == nil {
		t.Fatal("failing git command must return an error")
	}
	reg, srv := newRegistry(t)
	dir := moduleDir(t, "git.example.com/tagged")
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", "."},
		{"-c", "user.name=ci", "-c", "user.email=ci@example.com", "commit", "-q", "-m", "init"},
		{"tag", "v0.3.0"},
	} {
		if _, err := RunGit(context.Background(), dir, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	res, err := Run(context.Background(), Options{Repository: srv.URL, Dir: dir, Token: "t"})
	if err != nil || res.Version != "v0.3.0" || len(reg.uploads) != 2 {
		t.Fatalf("Run from tag = %+v %v", res, err)
	}
}
