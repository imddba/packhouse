package publishcli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
	modzip "golang.org/x/mod/zip"
)

type GitRunner func(ctx context.Context, dir string, args ...string) (string, error)

type Options struct {
	Repository string
	Dir        string
	Version    string
	Token      string
	Client     *http.Client
	Git        GitRunner
}

type Result struct {
	Module  string
	Version string
	ModURL  string
	ZipURL  string
	ZipSize int64
}

var repositoryLocationEnv = map[string]bool{
	"GIT_DIR": true, "GIT_WORK_TREE": true, "GIT_IMPLICIT_WORK_TREE": true, "GIT_INDEX_FILE": true, "GIT_COMMON_DIR": true,
	"GIT_OBJECT_DIRECTORY": true, "GIT_ALTERNATE_OBJECT_DIRECTORIES": true, "GIT_PREFIX": true, "GIT_SHALLOW_FILE": true, "GIT_GRAFT_FILE": true,
}

func gitEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if !repositoryLocationEnv[name] {
			out = append(out, kv)
		}
	}
	return out
}

func RunGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...) //nolint:gosec
	cmd.Dir = dir
	cmd.Env = gitEnv(os.Environ())
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

func ReadModule(dir string) (string, []byte, error) {
	data, err := os.ReadFile(filepath.Join(dir, "go.mod")) //nolint:gosec
	if err != nil {
		return "", nil, fmt.Errorf("read go.mod: %w", err)
	}
	f, err := modfile.ParseLax("go.mod", data, nil)
	if err != nil {
		return "", nil, fmt.Errorf("parse go.mod: %w", err)
	}
	if f.Module == nil || f.Module.Mod.Path == "" {
		return "", nil, errors.New("go.mod has no module directive")
	}
	return f.Module.Mod.Path, data, nil
}

func DetectVersion(ctx context.Context, git GitRunner, dir string) (string, error) {
	top, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	if resolved, err := filepath.EvalSymlinks(top); err == nil {
		top = resolved
	}
	rel, err := filepath.Rel(top, abs)
	if err != nil {
		return "", err
	}
	prefix := ""
	if rel != "." {
		prefix = filepath.ToSlash(rel) + "/"
	}
	tags, err := git(ctx, dir, "tag", "--points-at", "HEAD")
	if err != nil {
		return "", err
	}
	best := ""
	for _, tag := range strings.Fields(tags) {
		v, ok := strings.CutPrefix(tag, prefix)
		if !ok || module.CanonicalVersion(v) != v || v == "" {
			continue
		}
		if best == "" || semver.Compare(v, best) > 0 {
			best = v
		}
	}
	if best == "" {
		return "", fmt.Errorf("no tag of the form %sv1.2.3 points at HEAD; pass --version", prefix)
	}
	return best, nil
}

func Run(ctx context.Context, o Options) (Result, error) {
	if o.Repository == "" {
		return Result{}, errors.New("the repository URL is required")
	}
	if o.Token == "" {
		return Result{}, errors.New("a token is required; set PKG_TOKEN")
	}
	if o.Dir == "" {
		o.Dir = "."
	}
	if o.Client == nil {
		o.Client = http.DefaultClient
	}
	if o.Git == nil {
		o.Git = RunGit
	}
	mod, modData, err := ReadModule(o.Dir)
	if err != nil {
		return Result{}, err
	}
	version := o.Version
	if version == "" {
		if version, err = DetectVersion(ctx, o.Git, o.Dir); err != nil {
			return Result{}, err
		}
	}
	if module.CanonicalVersion(version) != version {
		return Result{}, fmt.Errorf("version %q is not a canonical semantic version such as v1.2.3", version)
	}
	if err := module.Check(mod, version); err != nil {
		return Result{}, err
	}
	escMod, _ := module.EscapePath(mod)
	escVer, _ := module.EscapeVersion(version)
	base := strings.TrimSuffix(o.Repository, "/") + "/" + escMod + "/@v/" + escVer
	res := Result{Module: mod, Version: version, ModURL: base + ".mod", ZipURL: base + ".zip"}
	zf, err := os.CreateTemp("", "packhouse-go-publish-*.zip")
	if err != nil {
		return Result{}, err
	}
	defer func() {
		_ = zf.Close()
		_ = os.Remove(zf.Name())
	}()
	if err := modzip.CreateFromDir(zf, module.Version{Path: mod, Version: version}, o.Dir); err != nil {
		return Result{}, fmt.Errorf("create module zip: %w", err)
	}
	size, err := zf.Seek(0, io.SeekCurrent)
	if err != nil {
		return Result{}, err
	}
	res.ZipSize = size
	if err := put(ctx, o, res.ModURL, bytes.NewReader(modData), int64(len(modData)), "text/plain; charset=utf-8"); err != nil {
		return Result{}, err
	}
	if _, err := zf.Seek(0, io.SeekStart); err != nil {
		return Result{}, err
	}
	if err := put(ctx, o, res.ZipURL, zf, size, "application/zip"); err != nil {
		return Result{}, err
	}
	return res, nil
}

type StatusError struct {
	URL     string
	Status  int
	Message string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("PUT %s: %d %s: %s", e.URL, e.Status, http.StatusText(e.Status), e.Message)
}

func put(ctx context.Context, o Options, url string, body io.Reader, size int64, contentType string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, url, body)
	if err != nil {
		return err
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer "+o.Token)
	req.Header.Set("User-Agent", "packhouse-go-publish")
	resp, err := o.Client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusCreated || resp.StatusCode == http.StatusOK {
		return nil
	}
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return &StatusError{URL: url, Status: resp.StatusCode, Message: strings.TrimSpace(string(msg))}
}
