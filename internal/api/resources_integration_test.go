//go:build integration

package api_test

import (
	"bytes"
	"encoding/csv"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/testkit"
	"example.com/packhouse/internal/testkit/apptest"
)

type componentSummary struct {
	ID            int64  `json:"id"`
	Repository    string `json:"repository"`
	Format        string `json:"format"`
	Name          string `json:"name"`
	Namespace     string `json:"namespace"`
	LatestVersion string `json:"latest_version"`
	Description   string `json:"description"`
	VersionCount  int    `json:"version_count"`
}

type componentPage struct {
	Items      []componentSummary `json:"items"`
	NextCursor string             `json:"next_cursor"`
}

type componentDetail struct {
	componentSummary
	Description string            `json:"description"`
	CanDelete   bool              `json:"can_delete"`
	Tags        map[string]string `json:"tags"`
	Details     *detailsView      `json:"details"`
}

type detailsView struct {
	Description   string `json:"description"`
	License       string `json:"license"`
	Homepage      string `json:"homepage"`
	RepositoryURL string `json:"repository_url"`
	ReadmeHTML    string `json:"readme_html"`
	Dependencies  []struct {
		Name    string `json:"name"`
		Version string `json:"version"`
		Scope   string `json:"scope"`
	} `json:"dependencies"`
}

type versionSummary struct {
	Version     string   `json:"version"`
	Status      string   `json:"status"`
	PublishedBy string   `json:"published_by"`
	Prerelease  bool     `json:"prerelease"`
	Tags        []string `json:"tags"`
	FileCount   int      `json:"file_count"`
	Size        int64    `json:"size"`
}

type versionPage struct {
	Items      []versionSummary `json:"items"`
	NextCursor string           `json:"next_cursor"`
}

type versionDetail struct {
	versionSummary
	Details    detailsView `json:"details"`
	Assets     []assetView `json:"assets"`
	MoreAssets bool        `json:"more_assets"`
	CanDelete  bool        `json:"can_delete"`
}

type tokenView struct {
	ID            int64    `json:"id"`
	Name          string   `json:"name"`
	DisplayPrefix string   `json:"display_prefix"`
	Scopes        []string `json:"scopes"`
	Repositories  []string `json:"repositories"`
	OwnerGroup    *string  `json:"owner_group"`
	ExpiresAt     string   `json:"expires_at"`
	LastUsedAt    *string  `json:"last_used_at"`
	CreatedBy     string   `json:"created_by"`
}

type userView struct {
	ID                 int64    `json:"id"`
	Username           string   `json:"username"`
	Source             string   `json:"source"`
	DisplayName        *string  `json:"display_name"`
	Email              *string  `json:"email"`
	Status             string   `json:"status"`
	Groups             []string `json:"groups"`
	MustChangePassword bool     `json:"must_change_password"`
}

type grantView struct {
	ID          int64   `json:"id"`
	SubjectType string  `json:"subject_type"`
	Subject     string  `json:"subject"`
	Repository  *string `json:"repository"`
	PathPrefix  *string `json:"path_prefix"`
	Action      string  `json:"action"`
}

func TestComponentSearchAndDetail(t *testing.T) {
	env, _ := newEnv(t)
	admin := env.Admin(t)
	uploadJar(t, admin, "maven-releases", "com.acme", "search-lib", "1.0", "v1")
	uploadJar(t, admin, "maven-releases", "com.acme", "search-lib", "1.10", "v110")
	uploadJar(t, admin, "maven-releases", "com.acme", "search-lib", "1.9", "v19")
	uploadJar(t, admin, "maven-releases", "org.other", "other-tool", "3.0", "tool")
	if status := admin.JSON(http.MethodPost, "/api/v1/repositories", map[string]any{"name": "secret-libs", "format": "maven", "type": "hosted", "visibility": "private"}, nil); status != http.StatusCreated {
		t.Fatalf("create private repo: %d", status)
	}
	uploadJar(t, admin, "secret-libs", "com.acme", "search-hidden", "1.0", "hidden")
	anon := env.Client(t)
	var all componentPage
	if status := anon.JSON(http.MethodGet, "/api/v1/components", nil, &all); status != http.StatusOK || len(all.Items) != 2 {
		t.Fatalf("anonymous search all: %d %+v", status, all)
	}
	var byName componentPage
	if status := anon.JSON(http.MethodGet, "/api/v1/components?q=SEARCH", nil, &byName); status != http.StatusOK || len(byName.Items) != 1 {
		t.Fatalf("search by name: %d %+v", status, byName)
	}
	lib := byName.Items[0]
	if lib.Name != "com.acme:search-lib" || lib.Namespace != "com.acme" || lib.VersionCount != 3 || lib.Repository != "maven-releases" || lib.Format != "maven" {
		t.Fatalf("summary = %+v", lib)
	}
	var adminSearch componentPage
	if status := admin.JSON(http.MethodGet, "/api/v1/components?q=search", nil, &adminSearch); status != http.StatusOK || len(adminSearch.Items) != 2 {
		t.Fatalf("admin search: %d %+v", status, adminSearch)
	}
	var byChecksum componentPage
	if status := anon.JSON(http.MethodGet, "/api/v1/components?checksum="+sha256Hex("tool"), nil, &byChecksum); status != http.StatusOK || len(byChecksum.Items) != 1 || byChecksum.Items[0].Name != "org.other:other-tool" {
		t.Fatalf("search by checksum: %d %+v", status, byChecksum)
	}
	var filtered componentPage
	if status := admin.JSON(http.MethodGet, "/api/v1/components?repository=secret-libs", nil, &filtered); status != http.StatusOK || len(filtered.Items) != 1 || filtered.Items[0].Name != "com.acme:search-hidden" {
		t.Fatalf("repository filter: %d %+v", status, filtered)
	}
	var none componentPage
	if status := anon.JSON(http.MethodGet, "/api/v1/components?repository=secret-libs", nil, &none); status != http.StatusOK || len(none.Items) != 0 {
		t.Fatalf("anonymous private filter: %d %+v", status, none)
	}
	var page1 componentPage
	if status := admin.JSON(http.MethodGet, "/api/v1/components?limit=1", nil, &page1); status != http.StatusOK || len(page1.Items) != 1 || page1.NextCursor == "" {
		t.Fatalf("page 1: %d %+v", status, page1)
	}
	var page2 componentPage
	if status := admin.JSON(http.MethodGet, "/api/v1/components?limit=1&cursor="+page1.NextCursor, nil, &page2); status != http.StatusOK || len(page2.Items) != 1 || page2.Items[0].ID == page1.Items[0].ID {
		t.Fatalf("page 2: %d %+v", status, page2)
	}
	expectError(t, admin, http.MethodGet, "/api/v1/components?cursor=%25%25", nil, http.StatusBadRequest, apperr.Invalid)
	base := "/api/v1/components/" + strconv.FormatInt(lib.ID, 10)
	var detail componentDetail
	if status := anon.JSON(http.MethodGet, base, nil, &detail); status != http.StatusOK {
		t.Fatalf("detail: %d", status)
	}
	if detail.CanDelete || detail.LatestVersion != "1.10" || detail.VersionCount != 3 || detail.Details == nil || detail.Tags == nil {
		t.Fatalf("detail = %+v", detail)
	}
	versions := []string{}
	cursor := ""
	for range 5 {
		var page versionPage
		if status := anon.JSON(http.MethodGet, base+"/versions?limit=2&cursor="+cursor, nil, &page); status != http.StatusOK {
			t.Fatalf("versions: %d", status)
		}
		for _, v := range page.Items {
			if v.FileCount != 2 || v.PublishedBy != "admin" || v.Size == 0 || v.Status != "normal" {
				t.Fatalf("version summary = %+v", v)
			}
			versions = append(versions, v.Version)
		}
		if cursor = page.NextCursor; cursor == "" {
			break
		}
	}
	if strings.Join(versions, ",") != "1.10,1.9,1.0" {
		t.Fatalf("versions = %v", versions)
	}
	var ver versionDetail
	if status := anon.JSON(http.MethodGet, base+"/versions/1.9", nil, &ver); status != http.StatusOK || ver.Version != "1.9" || len(ver.Assets) != 2 || ver.MoreAssets || ver.CanDelete {
		t.Fatalf("version detail: %d %+v", status, ver)
	}
	expectError(t, anon, http.MethodGet, base+"/versions/9.9", nil, http.StatusNotFound, apperr.NotFound)
	expectError(t, anon, http.MethodGet, base+"/versions?cursor=%25%25", nil, http.StatusBadRequest, apperr.Invalid)
	var adminDetail componentDetail
	if status := admin.JSON(http.MethodGet, "/api/v1/components/"+strconv.FormatInt(lib.ID, 10), nil, &adminDetail); status != http.StatusOK || !adminDetail.CanDelete {
		t.Fatalf("admin detail: %d %+v", status, adminDetail.CanDelete)
	}
	hiddenID := filtered.Items[0].ID
	expectError(t, anon, http.MethodGet, "/api/v1/components/"+strconv.FormatInt(hiddenID, 10), nil, http.StatusNotFound, apperr.NotFound)
	expectError(t, anon, http.MethodGet, "/api/v1/components/999999", nil, http.StatusNotFound, apperr.NotFound)
}

func TestAssetDeleteAndRestore(t *testing.T) {
	env, _ := newEnv(t)
	admin := env.Admin(t)
	res := uploadJar(t, admin, "maven-releases", "com.acme", "trash", "1.0", "trash-me")
	jar := res.Assets[0]
	base := "/api/v1/repositories/maven-releases/assets/" + strconv.FormatInt(jar.ID, 10)
	expectError(t, env.Client(t), http.MethodDelete, base, nil, http.StatusUnauthorized, apperr.Unauthenticated)
	user, _ := newUser(t, env, admin, "deleter", "cleaners")
	expectError(t, user, http.MethodDelete, base, nil, http.StatusForbidden, apperr.Forbidden)
	expectError(t, admin, http.MethodDelete, "/api/v1/repositories/nothing/assets/1", nil, http.StatusNotFound, apperr.NotFound)
	expectError(t, admin, http.MethodDelete, "/api/v1/repositories/maven-releases/assets/999999", nil, http.StatusNotFound, apperr.NotFound)
	grant := map[string]any{"subject_type": "group", "subject": "cleaners", "repository": "maven-releases", "path_prefix": "com/acme/trash/", "action": "delete"}
	if status := admin.JSON(http.MethodPost, "/api/v1/grants", grant, nil); status != http.StatusCreated {
		t.Fatalf("grant: %d", status)
	}
	if status := user.JSON(http.MethodDelete, base, nil, nil); status != http.StatusNoContent {
		t.Fatalf("delete: %d", status)
	}
	if status, _ := env.Client(t).Get("/repository/maven-releases/" + jar.Path); status != http.StatusNotFound {
		t.Fatalf("deleted file still served: %d", status)
	}
	expectError(t, user, http.MethodDelete, base, nil, http.StatusNotFound, apperr.NotFound)
	if status := user.JSON(http.MethodPost, base+"/restore", nil, nil); status != http.StatusNoContent {
		t.Fatalf("restore: %d", status)
	}
	if status, body := env.Client(t).Get("/repository/maven-releases/" + jar.Path); status != http.StatusOK || string(body) != "trash-me" {
		t.Fatalf("restored file: %d %s", status, body)
	}
	if status := user.JSON(http.MethodPost, base+"/restore", nil, nil); status < 400 {
		t.Fatalf("restoring a visible file: %d", status)
	}
	var audit struct {
		Items []struct {
			Action string `json:"action"`
			Path   string `json:"path"`
			Actor  string `json:"actor"`
		} `json:"items"`
	}
	admin.JSON(http.MethodGet, "/api/v1/audit", nil, &audit)
	seen := map[string]bool{}
	for _, e := range audit.Items {
		if e.Path == jar.Path && e.Actor == "deleter" {
			seen[e.Action] = true
		}
	}
	if !seen["delete"] || !seen["restore"] {
		t.Fatalf("asset audit = %v", seen)
	}
}

func TestTokenEndpoints(t *testing.T) {
	env, clk := newEnv(t)
	admin := env.Admin(t)
	user, _ := newUser(t, env, admin, "tokener", "builders")
	expectError(t, env.Client(t), http.MethodGet, "/api/v1/tokens", nil, http.StatusUnauthorized, apperr.Unauthenticated)
	expectError(t, env.Client(t), http.MethodPost, "/api/v1/tokens", map[string]any{"name": "x", "scopes": []string{"read"}}, http.StatusUnauthorized, apperr.Unauthenticated)
	expectError(t, env.Client(t), http.MethodDelete, "/api/v1/tokens/1", nil, http.StatusUnauthorized, apperr.Unauthenticated)
	expectError(t, user, http.MethodPost, "/api/v1/tokens", map[string]any{"name": "x", "scopes": []string{"read"}, "expires_in_days": 400}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, user, http.MethodPost, "/api/v1/tokens", map[string]any{"name": "x", "scopes": []string{"read"}, "expires_in_days": 0}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, user, http.MethodPost, "/api/v1/tokens", map[string]any{"name": "x", "scopes": []string{"read"}, "expires_in_days": -1}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, user, http.MethodPost, "/api/v1/tokens", map[string]any{"name": "x", "scopes": []string{}}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, user, http.MethodPost, "/api/v1/tokens", map[string]any{"name": "x", "scopes": []string{"read"}, "owner_group": "admins-only"}, http.StatusForbidden, apperr.Forbidden)
	expectError(t, user, http.MethodPost, "/api/v1/tokens", "not an object", http.StatusBadRequest, apperr.Invalid)
	var created struct {
		Token  tokenView `json:"token"`
		Secret string    `json:"secret"`
	}
	in := map[string]any{"name": "ci", "scopes": []string{"write", "read"}, "repositories": []string{"maven-releases"}, "expires_in_days": 30}
	if status := user.JSON(http.MethodPost, "/api/v1/tokens", in, &created); status != http.StatusCreated {
		t.Fatalf("create token: %d", status)
	}
	if !strings.HasPrefix(created.Secret, created.Token.DisplayPrefix) || created.Token.CreatedBy != "tokener" ||
		strings.Join(created.Token.Scopes, ",") != "read,write" || strings.Join(created.Token.Repositories, ",") != "maven-releases" ||
		created.Token.ExpiresAt != testEpochPlusDays(30) || created.Token.OwnerGroup != nil || created.Token.LastUsedAt != nil {
		t.Fatalf("created token = %+v", created.Token)
	}
	var groupTok struct {
		Token  tokenView `json:"token"`
		Secret string    `json:"secret"`
	}
	if status := user.JSON(http.MethodPost, "/api/v1/tokens", map[string]any{"name": "shared", "scopes": []string{"read"}, "owner_group": "builders"}, &groupTok); status != http.StatusCreated {
		t.Fatalf("create group token: %d", status)
	}
	if groupTok.Token.OwnerGroup == nil || *groupTok.Token.OwnerGroup != "builders" || len(groupTok.Token.Repositories) != 0 {
		t.Fatalf("group token = %+v", groupTok.Token)
	}
	tc := env.TokenClient(t, created.Secret)
	var list struct {
		Items []tokenView `json:"items"`
	}
	if status := tc.JSON(http.MethodGet, "/api/v1/tokens", nil, &list); status != http.StatusOK || len(list.Items) != 2 {
		t.Fatalf("token client list: %d %+v", status, list)
	}
	expectError(t, tc, http.MethodPost, "/api/v1/tokens", map[string]any{"name": "nested", "scopes": []string{"read"}}, http.StatusForbidden, apperr.Forbidden)
	clk.Advance(time.Minute)
	list.Items = nil
	if status := user.JSON(http.MethodGet, "/api/v1/tokens", nil, &list); status != http.StatusOK {
		t.Fatalf("list: %d", status)
	}
	used := false
	for _, tk := range list.Items {
		if tk.ID == created.Token.ID && tk.LastUsedAt != nil {
			used = true
		}
	}
	if !used {
		t.Fatalf("last used not reported: %+v", list.Items)
	}
	other, _ := newUser(t, env, admin, "stranger")
	tokenPath := "/api/v1/tokens/" + strconv.FormatInt(created.Token.ID, 10)
	expectError(t, other, http.MethodDelete, tokenPath, nil, http.StatusNotFound, apperr.NotFound)
	if status := user.JSON(http.MethodDelete, tokenPath, nil, nil); status != http.StatusNoContent {
		t.Fatalf("revoke: %d", status)
	}
	expectError(t, tc, http.MethodGet, "/api/v1/tokens", nil, http.StatusUnauthorized, apperr.Unauthenticated)
	if status := admin.JSON(http.MethodDelete, "/api/v1/tokens/"+strconv.FormatInt(groupTok.Token.ID, 10), nil, nil); status != http.StatusNoContent {
		t.Fatalf("admin revoke: %d", status)
	}
	list.Items = nil
	if status := user.JSON(http.MethodGet, "/api/v1/tokens", nil, &list); status != http.StatusOK || len(list.Items) != 0 {
		t.Fatalf("list after revoke: %d %+v", status, list.Items)
	}
}

func testEpochPlusDays(days int) string {
	return testkit.Epoch.AddDate(0, 0, days).Format(time.RFC3339)
}

func TestUserManagementEndpoints(t *testing.T) {
	env, _ := newEnv(t)
	admin := env.Admin(t)
	var me struct {
		UserID int64 `json:"user_id"`
	}
	admin.JSON(http.MethodGet, "/api/v1/session", nil, &me)
	expectError(t, env.Client(t), http.MethodGet, "/api/v1/users", nil, http.StatusUnauthorized, apperr.Unauthenticated)
	var created userView
	in := map[string]any{"username": "zoe", "password": userPass, "display_name": "Zoe", "email": "zoe@example.com", "groups": []string{"devs"}}
	if status := admin.JSON(http.MethodPost, "/api/v1/users", in, &created); status != http.StatusCreated {
		t.Fatalf("create user: %d", status)
	}
	if created.Username != "zoe" || !created.MustChangePassword || created.Status != "active" || created.Source != "local" ||
		created.DisplayName == nil || *created.DisplayName != "Zoe" || created.Email == nil || strings.Join(created.Groups, ",") != "devs" {
		t.Fatalf("created = %+v", created)
	}
	expectError(t, admin, http.MethodPost, "/api/v1/users", in, http.StatusConflict, apperr.Conflict)
	expectError(t, admin, http.MethodPost, "/api/v1/users", map[string]any{"username": "bad name", "password": userPass}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, admin, http.MethodPost, "/api/v1/users", map[string]any{"username": "short", "password": "x"}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, admin, http.MethodPost, "/api/v1/users", map[string]any{"username": 5}, http.StatusBadRequest, apperr.Invalid)
	for _, n := range []string{"user-a", "user-b", "user-c"} {
		createUser(t, admin, n)
	}
	var page struct {
		Items      []userView `json:"items"`
		NextCursor string     `json:"next_cursor"`
	}
	if status := admin.JSON(http.MethodGet, "/api/v1/users?q=user-&limit=2", nil, &page); status != http.StatusOK || len(page.Items) != 2 || page.NextCursor == "" {
		t.Fatalf("users page 1: %d %+v", status, page)
	}
	cursor := page.NextCursor
	page.Items, page.NextCursor = nil, ""
	if status := admin.JSON(http.MethodGet, "/api/v1/users?q=user-&limit=2&cursor="+cursor, nil, &page); status != http.StatusOK || len(page.Items) != 1 || page.Items[0].Username != "user-c" {
		t.Fatalf("users page 2: %d %+v", status, page)
	}
	zoe := login(t, env, "zoe", userPass)
	expectError(t, zoe, http.MethodGet, "/api/v1/tokens", nil, http.StatusForbidden, apperr.PasswordChangeRequired)
	if status := zoe.JSON(http.MethodPut, "/api/v1/session/password", map[string]string{"current_password": userPass, "new_password": "zoe-new-password"}, nil); status != http.StatusNoContent {
		t.Fatalf("zoe change password: %d", status)
	}
	expectError(t, zoe, http.MethodGet, "/api/v1/users", nil, http.StatusForbidden, apperr.Forbidden)
	expectError(t, zoe, http.MethodPost, "/api/v1/users", in, http.StatusForbidden, apperr.Forbidden)
	zoePath := "/api/v1/users/" + strconv.FormatInt(created.ID, 10)
	expectError(t, zoe, http.MethodPatch, zoePath, map[string]any{}, http.StatusForbidden, apperr.Forbidden)
	expectError(t, zoe, http.MethodPut, zoePath+"/password", map[string]any{"password": "whatever-long"}, http.StatusForbidden, apperr.Forbidden)
	var updated userView
	if status := admin.JSON(http.MethodPatch, zoePath, map[string]any{"display_name": "Zoe Q", "email": "q@example.com", "groups": []string{"ops", "devs"}}, &updated); status != http.StatusOK {
		t.Fatalf("update: %d", status)
	}
	if *updated.DisplayName != "Zoe Q" || *updated.Email != "q@example.com" || strings.Join(updated.Groups, ",") != "devs,ops" {
		t.Fatalf("updated = %+v", updated)
	}
	expectError(t, admin, http.MethodPatch, zoePath, map[string]any{"groups": []string{"bad group"}}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, admin, http.MethodPatch, zoePath, map[string]any{"nope": 1}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, admin, http.MethodPatch, "/api/v1/users/999999", map[string]any{}, http.StatusNotFound, apperr.NotFound)
	mePath := "/api/v1/users/" + strconv.FormatInt(me.UserID, 10)
	expectError(t, admin, http.MethodPatch, mePath, map[string]any{"disabled": true}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, admin, http.MethodPatch, mePath, map[string]any{"groups": []string{"devs"}}, http.StatusBadRequest, apperr.Invalid)
	if status := admin.JSON(http.MethodPatch, mePath, map[string]any{"groups": []string{"pkg-admins", "devs"}, "disabled": false}, nil); status != http.StatusOK {
		t.Fatalf("self update keeping admin: %d", status)
	}
	expectError(t, admin, http.MethodPut, zoePath+"/password", map[string]any{"password": "x"}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, admin, http.MethodPut, zoePath+"/password", map[string]any{"pass": "x"}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, admin, http.MethodPut, "/api/v1/users/999999/password", map[string]any{"password": "reset-password-1"}, http.StatusNotFound, apperr.NotFound)
	if status := admin.JSON(http.MethodPut, zoePath+"/password", map[string]any{"password": "reset-password-1"}, nil); status != http.StatusNoContent {
		t.Fatalf("reset: %d", status)
	}
	expectError(t, zoe, http.MethodGet, "/api/v1/session", nil, http.StatusUnauthorized, apperr.Unauthenticated)
	zoe = login(t, env, "zoe", "reset-password-1")
	var sess struct {
		MustChangePassword bool `json:"must_change_password"`
	}
	if status := zoe.JSON(http.MethodGet, "/api/v1/session", nil, &sess); status != http.StatusOK || !sess.MustChangePassword {
		t.Fatalf("after reset: %d %+v", status, sess)
	}
	if status := admin.JSON(http.MethodPatch, zoePath, map[string]any{"disabled": true}, &updated); status != http.StatusOK || updated.Status != "disabled" {
		t.Fatalf("disable: %d %+v", status, updated)
	}
	expectError(t, zoe, http.MethodGet, "/api/v1/session", nil, http.StatusUnauthorized, apperr.Unauthenticated)
	expectError(t, env.Client(t), http.MethodPost, "/api/v1/session", map[string]string{"username": "zoe", "password": "reset-password-1"}, http.StatusUnauthorized, apperr.Unauthenticated)
}

func TestGroupsAndGrantsEndpoints(t *testing.T) {
	env, _ := newEnv(t)
	admin := env.Admin(t)
	user, _ := newUser(t, env, admin, "dev1", "devs")
	var groups struct {
		Items []string `json:"items"`
	}
	if status := admin.JSON(http.MethodGet, "/api/v1/groups", nil, &groups); status != http.StatusOK || strings.Join(groups.Items, ",") != "devs,pkg-admins" {
		t.Fatalf("groups: %+v", groups)
	}
	expectError(t, user, http.MethodGet, "/api/v1/groups", nil, http.StatusForbidden, apperr.Forbidden)
	expectError(t, env.Client(t), http.MethodGet, "/api/v1/groups", nil, http.StatusUnauthorized, apperr.Unauthenticated)
	if status := admin.JSON(http.MethodPost, "/api/v1/repositories", map[string]any{"name": "team-private", "format": "maven", "type": "hosted", "visibility": "private"}, nil); status != http.StatusCreated {
		t.Fatalf("create repo: %d", status)
	}
	expectError(t, user, http.MethodGet, "/api/v1/repositories/team-private", nil, http.StatusNotFound, apperr.NotFound)
	expectError(t, user, http.MethodGet, "/api/v1/grants", nil, http.StatusForbidden, apperr.Forbidden)
	expectError(t, user, http.MethodPost, "/api/v1/grants", map[string]any{"subject_type": "group", "subject": "devs", "action": "read"}, http.StatusForbidden, apperr.Forbidden)
	expectError(t, user, http.MethodDelete, "/api/v1/grants/1", nil, http.StatusForbidden, apperr.Forbidden)
	expectError(t, admin, http.MethodPost, "/api/v1/grants", map[string]any{"subject_type": "group", "subject": "devs", "repository": "ghost", "action": "read"}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, admin, http.MethodPost, "/api/v1/grants", map[string]any{"subject_type": "group", "subject": "devs", "action": "own"}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, admin, http.MethodPost, "/api/v1/grants", map[string]any{"subject_type": "group", "subject": "devs", "action": "read", "path_prefix": "/abs"}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, admin, http.MethodPost, "/api/v1/grants", map[string]any{"subject_type": 1}, http.StatusBadRequest, apperr.Invalid)
	var g grantView
	if status := admin.JSON(http.MethodPost, "/api/v1/grants", map[string]any{"subject_type": "group", "subject": "devs", "repository": "team-private", "path_prefix": "com/acme/", "action": "write"}, &g); status != http.StatusCreated {
		t.Fatalf("create grant: %d", status)
	}
	if g.ID == 0 || g.SubjectType != "group" || g.Subject != "devs" || g.Repository == nil || *g.Repository != "team-private" || *g.PathPrefix != "com/acme/" || g.Action != "write" {
		t.Fatalf("grant = %+v", g)
	}
	var fmtGrant grantView
	if status := admin.JSON(http.MethodPost, "/api/v1/grants", map[string]any{"subject_type": "user", "subject": "dev1", "repository_format": "maven", "action": "read"}, &fmtGrant); status != http.StatusCreated {
		t.Fatalf("create format grant: %d", status)
	}
	var repo repoView
	if status := user.JSON(http.MethodGet, "/api/v1/repositories/team-private", nil, &repo); status != http.StatusOK || !*repo.CanWrite || *repo.CanAdmin || repo.Bucket != nil {
		t.Fatalf("granted repo view: %+v", repo)
	}
	uploadJar(t, user, "team-private", "com.acme", "allowed", "1.0", "ok")
	status, _, eb := upload(t, user, "team-private", append(coords("org.elsewhere", "denied", "1.0"), file("denied.jar", "no"))...)
	if status != http.StatusForbidden {
		t.Fatalf("upload outside prefix: %d %+v", status, eb)
	}
	var list struct {
		Items []grantView `json:"items"`
	}
	if status := admin.JSON(http.MethodGet, "/api/v1/grants", nil, &list); status != http.StatusOK || len(list.Items) != 2 {
		t.Fatalf("grants: %d %+v", status, list)
	}
	if status := admin.JSON(http.MethodDelete, "/api/v1/grants/"+strconv.FormatInt(g.ID, 10), nil, nil); status != http.StatusNoContent {
		t.Fatalf("delete grant: %d", status)
	}
	expectError(t, admin, http.MethodDelete, "/api/v1/grants/"+strconv.FormatInt(g.ID, 10), nil, http.StatusNotFound, apperr.NotFound)
	repo = repoView{}
	if status := user.JSON(http.MethodGet, "/api/v1/repositories/team-private", nil, &repo); status != http.StatusOK || *repo.CanWrite {
		t.Fatalf("after grant delete: %d %+v", status, repo)
	}
}

func TestGroupDetailAndMembership(t *testing.T) {
	env, _ := newEnv(t)
	admin := env.Admin(t)
	dev, devID := newUser(t, env, admin, "dev1", "devs")
	dev2 := createUser(t, admin, "dev2")
	if status := admin.JSON(http.MethodPost, "/api/v1/grants", map[string]any{"subject_type": "group", "subject": "devs", "repository_format": "maven", "action": "write"}, nil); status != http.StatusCreated {
		t.Fatalf("grant: %d", status)
	}
	if status := admin.JSON(http.MethodPost, "/api/v1/grants", map[string]any{"subject_type": "group", "subject": "ops", "action": "read"}, nil); status != http.StatusCreated {
		t.Fatalf("other grant: %d", status)
	}
	if status := admin.JSON(http.MethodPost, "/api/v1/namespaces", map[string]string{"format": "maven", "prefix": "com.devs", "owner_group": "devs"}, nil); status != http.StatusCreated {
		t.Fatalf("namespace: %d", status)
	}
	var groups struct {
		Items     []string `json:"items"`
		Summaries []struct {
			Name    string `json:"name"`
			Members int64  `json:"members"`
			Admin   bool   `json:"admin"`
		} `json:"summaries"`
	}
	if status := admin.JSON(http.MethodGet, "/api/v1/groups", nil, &groups); status != http.StatusOK || len(groups.Summaries) != 2 ||
		groups.Summaries[0].Name != "devs" || groups.Summaries[0].Members != 1 || !groups.Summaries[1].Admin || groups.Summaries[1].Members != 1 {
		t.Fatalf("groups = %+v", groups)
	}
	path := "/api/v1/groups/devs/members/" + strconv.FormatInt(dev2, 10)
	if status := admin.JSON(http.MethodPut, path, nil, nil); status != http.StatusNoContent {
		t.Fatalf("add member: %d", status)
	}
	var detail struct {
		Name    string `json:"name"`
		Admin   bool   `json:"admin"`
		Members []struct {
			Username string `json:"username"`
			Source   string `json:"source"`
			Status   string `json:"status"`
		} `json:"members"`
		Truncated  bool        `json:"members_truncated"`
		Grants     []grantView `json:"grants"`
		Namespaces []struct {
			Prefix string `json:"prefix"`
		} `json:"namespaces"`
	}
	if status := admin.JSON(http.MethodGet, "/api/v1/groups/devs", nil, &detail); status != http.StatusOK {
		t.Fatalf("detail: %d", status)
	}
	if detail.Name != "devs" || detail.Admin || detail.Truncated || len(detail.Members) != 2 || detail.Members[1].Username != "dev2" || detail.Members[1].Source != "local" ||
		len(detail.Grants) != 1 || detail.Grants[0].Action != "write" || len(detail.Namespaces) != 1 || detail.Namespaces[0].Prefix != "com.devs" {
		t.Fatalf("detail = %+v", detail)
	}
	if status := admin.JSON(http.MethodDelete, path, nil, nil); status != http.StatusNoContent {
		t.Fatalf("remove member: %d", status)
	}
	if status := admin.JSON(http.MethodGet, "/api/v1/groups/devs", nil, &detail); status != http.StatusOK || len(detail.Members) != 1 {
		t.Fatalf("after remove: %d %+v", status, detail)
	}
	var empty struct {
		Members []any `json:"members"`
		Grants  []any `json:"grants"`
	}
	if status := admin.JSON(http.MethodGet, "/api/v1/groups/nobody", nil, &empty); status != http.StatusOK || empty.Members == nil || len(empty.Members) != 0 || len(empty.Grants) != 0 {
		t.Fatalf("unknown group = %d %+v", status, empty)
	}
	var me struct {
		UserID int64 `json:"user_id"`
	}
	admin.JSON(http.MethodGet, "/api/v1/session", nil, &me)
	expectError(t, admin, http.MethodDelete, "/api/v1/groups/pkg-admins/members/"+strconv.FormatInt(me.UserID, 10), nil, http.StatusBadRequest, apperr.Invalid)
	expectError(t, admin, http.MethodPut, "/api/v1/groups/devs/members/999999", nil, http.StatusNotFound, apperr.NotFound)
	expectError(t, dev, http.MethodGet, "/api/v1/groups/devs", nil, http.StatusForbidden, apperr.Forbidden)
	expectError(t, dev, http.MethodPut, "/api/v1/groups/pkg-admins/members/"+strconv.FormatInt(devID, 10), nil, http.StatusForbidden, apperr.Forbidden)
}

func TestAuditEndpointPagination(t *testing.T) {
	env, _ := newEnv(t)
	admin := env.Admin(t)
	user, _ := newUser(t, env, admin, "auditor")
	expectError(t, user, http.MethodGet, "/api/v1/audit", nil, http.StatusForbidden, apperr.Forbidden)
	expectError(t, env.Client(t), http.MethodGet, "/api/v1/audit", nil, http.StatusUnauthorized, apperr.Unauthenticated)
	type entry struct {
		Actor      string         `json:"actor"`
		Action     string         `json:"action"`
		Result     string         `json:"result"`
		RemoteAddr *string        `json:"remote_addr"`
		Details    map[string]any `json:"details"`
	}
	var page struct {
		Items      []entry `json:"items"`
		NextCursor string  `json:"next_cursor"`
	}
	if status := admin.JSON(http.MethodGet, "/api/v1/audit?limit=2", nil, &page); status != http.StatusOK || len(page.Items) != 2 || page.NextCursor == "" {
		t.Fatalf("audit page 1: %d %+v", status, page)
	}
	first := page.Items
	cursor := page.NextCursor
	page.Items, page.NextCursor = nil, ""
	if status := admin.JSON(http.MethodGet, "/api/v1/audit?limit=200&cursor="+cursor, nil, &page); status != http.StatusOK || len(page.Items) == 0 || page.NextCursor != "" {
		t.Fatalf("audit page 2: %d %+v", status, page)
	}
	all := append(first, page.Items...)
	sawLogin, sawDetails := false, false
	for _, e := range all {
		if e.Action == "login" && e.Result == "success" && e.RemoteAddr != nil && *e.RemoteAddr == "127.0.0.1" {
			sawLogin = true
		}
		if e.Action == "user_create" && e.Details["username"] == "auditor" {
			sawDetails = true
		}
	}
	if !sawLogin || !sawDetails {
		t.Fatalf("audit entries = %+v", all)
	}
	expectError(t, admin, http.MethodGet, "/api/v1/audit?cursor=%25%25", nil, http.StatusBadRequest, apperr.Invalid)
}

func TestAuditFiltersExportAndFailureDetails(t *testing.T) {
	env, clk := newEnv(t)
	admin := env.Admin(t)
	user, _ := newUser(t, env, admin, "exporter")
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	_ = form.WriteField("bogus", "x")
	_ = form.Close()
	status, _, header := admin.Do(http.MethodPost, "/api/v1/repositories/maven-releases/upload", buf.Bytes(), http.Header{"Content-Type": {form.FormDataContentType()}})
	requestID := header.Get("X-Request-Id")
	if status != http.StatusBadRequest || requestID == "" {
		t.Fatalf("failed upload: %d request id %q", status, requestID)
	}
	type entry struct {
		Actor      string         `json:"actor"`
		Action     string         `json:"action"`
		Repository string         `json:"repository"`
		Result     string         `json:"result"`
		Details    map[string]any `json:"details"`
	}
	var page struct {
		Items      []entry `json:"items"`
		NextCursor string  `json:"next_cursor"`
	}
	if status := admin.JSON(http.MethodGet, "/api/v1/audit?action=upload&result=failure&repository=maven-releases&actor="+apptest.AdminUser, nil, &page); status != http.StatusOK || len(page.Items) != 1 {
		t.Fatalf("filtered audit: %d %+v", status, page)
	}
	failed := page.Items[0]
	if failed.Details["request_id"] != requestID || failed.Details["code"] != "invalid_argument" || failed.Details["reason"] == "" {
		t.Fatalf("failed upload entry = %+v", failed)
	}
	page.Items = nil
	if status := admin.JSON(http.MethodGet, "/api/v1/audit?actor=exporter", nil, &page); status != http.StatusOK || len(page.Items) != 2 || page.Items[0].Action != "password_change" || page.Items[1].Action != "login" {
		t.Fatalf("audit of one user: %d %+v", status, page)
	}
	page.Items = nil
	future := url.QueryEscape(clk.Now().Add(time.Hour).Format(time.RFC3339))
	if status := admin.JSON(http.MethodGet, "/api/v1/audit?since="+future, nil, &page); status != http.StatusOK || len(page.Items) != 0 {
		t.Fatalf("audit since the future: %d %+v", status, page)
	}
	page.Items = nil
	if status := admin.JSON(http.MethodGet, "/api/v1/audit?until="+future+"&limit=1", nil, &page); status != http.StatusOK || len(page.Items) != 1 || page.NextCursor == "" {
		t.Fatalf("audit until the future: %d %+v", status, page)
	}
	expectError(t, user, http.MethodGet, "/api/v1/audit/export", nil, http.StatusForbidden, apperr.Forbidden)
	expectError(t, admin, http.MethodGet, "/api/v1/audit/export?since=yesterday", nil, http.StatusBadRequest, apperr.Invalid)
	status, body, header := admin.Do(http.MethodGet, "/api/v1/audit/export?action=upload", nil, nil)
	if status != http.StatusOK || !strings.HasPrefix(header.Get("Content-Type"), "text/csv") || !strings.Contains(header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("export: %d %v", status, header)
	}
	rows, err := csv.NewReader(bytes.NewReader(body)).ReadAll()
	if err != nil || len(rows) != 2 {
		t.Fatalf("export rows = %q %v", rows, err)
	}
	if strings.Join(rows[0], ",") != "occurred_at,actor,remote_addr,action,repository,path,result,request_id,details" ||
		rows[1][1] != apptest.AdminUser || rows[1][3] != "upload" || rows[1][6] != "failure" || rows[1][7] != requestID || !strings.Contains(rows[1][8], `"code":"invalid_argument"`) {
		t.Fatalf("export = %q", rows)
	}
	status, body, _ = admin.Do(http.MethodGet, "/api/v1/audit/export", nil, nil)
	if rows, err := csv.NewReader(bytes.NewReader(body)).ReadAll(); status != http.StatusOK || err != nil || len(rows) < 4 {
		t.Fatalf("full export: %d %q %v", status, rows, err)
	}
}
