//go:build integration

package api_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"testing"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/testkit"
	"example.com/packhouse/internal/testkit/apptest"
)

const userPass = "user-password-1"

type repoView struct {
	Name         string    `json:"name"`
	Format       string    `json:"format"`
	Type         string    `json:"type"`
	URL          string    `json:"url"`
	Visibility   string    `json:"visibility"`
	WritePolicy  *string   `json:"write_policy"`
	Settings     *settings `json:"settings"`
	AllowedNames []string  `json:"allowed_names"`
	MaxFileSize  *int64    `json:"max_file_size"`
	Members      []string  `json:"members"`
	WriteMember  *string   `json:"write_member"`
	Shield       *bool     `json:"same_name_shield"`
	Exceptions   []string  `json:"same_name_shield_exceptions"`
	Bucket       *string   `json:"bucket"`
	CanWrite     *bool     `json:"can_write"`
	CanDelete    *bool     `json:"can_delete"`
	CanAdmin     *bool     `json:"can_admin"`
	Proxy        *proxyOut `json:"proxy"`
	MemberOf     *[]string `json:"member_of"`
	Description  *string   `json:"description"`
}

type settings struct {
	Maven *struct {
		VersionPolicy string `json:"version_policy"`
	} `json:"maven"`
	Go *struct {
		SumDBName string `json:"sumdb_name"`
		SumDBURL  string `json:"sumdb_url"`
	} `json:"go"`
}

func (r repoView) versionPolicy() string {
	if r.Settings == nil || r.Settings.Maven == nil {
		return ""
	}
	return r.Settings.Maven.VersionPolicy
}

type proxyOut struct {
	UpstreamURL  string  `json:"upstream_url"`
	Mode         string  `json:"mode"`
	AuthType     string  `json:"auth_type"`
	AuthUsername *string `json:"auth_username"`
	HTTPProxy    *string `json:"http_proxy"`
	MetadataTTL  *int    `json:"metadata_ttl_seconds"`
}

type repoList struct {
	Items []repoView `json:"items"`
}

type assetView struct {
	ID          int64  `json:"id"`
	Repository  string `json:"repository"`
	Path        string `json:"path"`
	DownloadURL string `json:"download_url"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	SHA1        string `json:"sha1"`
	UploadedBy  string `json:"uploaded_by"`
}

type uploadResult struct {
	Repository string      `json:"repository"`
	Assets     []assetView `json:"assets"`
}

type browseEntry struct {
	Name  string     `json:"name"`
	Path  string     `json:"path"`
	IsDir bool       `json:"is_dir"`
	Asset *assetView `json:"asset"`
}

type browsePage struct {
	Items      []browseEntry `json:"items"`
	NextCursor string        `json:"next_cursor"`
}

type part struct {
	name     string
	filename string
	content  string
}

func field(name, value string) part {
	return part{name: name, content: value}
}

func file(filename, content string) part {
	return part{name: "files", filename: filename, content: content}
}

func newEnv(t *testing.T) (*apptest.Env, *clock.Fake) {
	t.Helper()
	clk := clock.NewFake(testkit.Epoch)
	return apptest.New(t, apptest.Options{Clock: clk}), clk
}

func newUpstreamEnv(t *testing.T) (*apptest.Env, *testkit.Upstream) {
	t.Helper()
	up := testkit.NewUpstream(t)
	return apptest.New(t, apptest.Options{Clock: clock.NewFake(testkit.Epoch), Upstream: up.URL}), up
}

func createUser(t *testing.T, admin *apptest.Client, name string, groups ...string) int64 {
	t.Helper()
	if groups == nil {
		groups = []string{}
	}
	var out struct {
		ID int64 `json:"id"`
	}
	body := map[string]any{"username": name, "password": userPass, "groups": groups}
	if status := admin.JSON(http.MethodPost, "/api/v1/users", body, &out); status != http.StatusCreated {
		t.Fatalf("create user %s: status %d", name, status)
	}
	return out.ID
}

func login(t *testing.T, env *apptest.Env, name, password string) *apptest.Client {
	t.Helper()
	c := env.Client(t)
	if status := c.JSON(http.MethodPost, "/api/v1/session", map[string]string{"username": name, "password": password}, nil); status != http.StatusOK {
		t.Fatalf("login %s: status %d", name, status)
	}
	return c
}

func newUser(t *testing.T, env *apptest.Env, admin *apptest.Client, name string, groups ...string) (*apptest.Client, int64) {
	t.Helper()
	id := createUser(t, admin, name, groups...)
	c := login(t, env, name, userPass)
	if status := c.JSON(http.MethodPut, "/api/v1/session/password", map[string]string{"current_password": userPass, "new_password": userPass + "x"}, nil); status != http.StatusNoContent {
		t.Fatalf("change password of %s: status %d", name, status)
	}
	return c, id
}

func multipartBody(t *testing.T, parts []part) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, p := range parts {
		var err error
		if p.filename == "" {
			err = w.WriteField(p.name, p.content)
		} else {
			fw, ferr := w.CreateFormFile(p.name, p.filename)
			if ferr == nil {
				_, ferr = fw.Write([]byte(p.content))
			}
			err = ferr
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), w.FormDataContentType()
}

func upload(t *testing.T, c *apptest.Client, repo string, parts ...part) (int, uploadResult, apptest.ErrorBody) {
	t.Helper()
	body, ct := multipartBody(t, parts)
	status, data, _ := c.Do(http.MethodPost, "/api/v1/repositories/"+repo+"/upload", body, http.Header{"Content-Type": {ct}})
	var res uploadResult
	var eb apptest.ErrorBody
	if status < 300 {
		if err := json.Unmarshal(data, &res); err != nil {
			t.Fatalf("decode upload: %v: %s", err, data)
		}
	} else {
		_ = json.Unmarshal(data, &eb)
	}
	return status, res, eb
}

func coords(group, artifact, version string) []part {
	return []part{field("group_id", group), field("artifact_id", artifact), field("version", version)}
}

func uploadJar(t *testing.T, c *apptest.Client, repo, group, artifact, version, content string) uploadResult {
	t.Helper()
	parts := append(coords(group, artifact, version), field("generate_pom", "true"), file(artifact+".jar", content))
	status, res, eb := upload(t, c, repo, parts...)
	if status != http.StatusCreated {
		t.Fatalf("upload %s:%s:%s: %d %+v", group, artifact, version, status, eb)
	}
	return res
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func expectError(t *testing.T, c *apptest.Client, method, path string, in any, status int, code apperr.Code) {
	t.Helper()
	var eb apptest.ErrorBody
	got := c.JSON(method, path, in, &eb)
	if got != status || eb.Code != string(code) {
		t.Fatalf("%s %s: status %d code %q (%s), want %d %q", method, path, got, eb.Code, eb.Message, status, code)
	}
}

func expectReason(t *testing.T, c *apptest.Client, method, path string, in any, status int, code apperr.Code, reason apperr.Reason) apptest.ErrorBody {
	t.Helper()
	var eb apptest.ErrorBody
	got := c.JSON(method, path, in, &eb)
	if got != status || eb.Code != string(code) || eb.Reason != string(reason) {
		t.Fatalf("%s %s: status %d code %q reason %q (%s), want %d %q %q", method, path, got, eb.Code, eb.Reason, eb.Message, status, code, reason)
	}
	return eb
}
