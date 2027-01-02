//go:build integration

package api_test

import (
	"net/http"
	"strconv"
	"testing"

	"example.com/packhouse/internal/apperr"
)

type namespaceView struct {
	ID          int64   `json:"id"`
	Format      string  `json:"format"`
	Prefix      string  `json:"prefix"`
	OwnerGroup  string  `json:"owner_group"`
	Status      string  `json:"status"`
	RequestedBy string  `json:"requested_by"`
	ReviewedBy  *string `json:"reviewed_by"`
}

type namespaceList struct {
	Items []namespaceView `json:"items"`
}

func TestNamespaceRequestApprovalFlow(t *testing.T) {
	t.Parallel()
	env, _ := newEnv(t)
	admin := env.Admin(t)
	dev, _ := newUser(t, env, admin, "dev", "team-a")
	anon := env.Client(t)

	expectError(t, anon, http.MethodGet, "/api/v1/namespaces", nil, http.StatusUnauthorized, apperr.Unauthenticated)
	expectError(t, anon, http.MethodPost, "/api/v1/namespaces", map[string]string{"format": "maven", "prefix": "com.a", "owner_group": "team-a"}, http.StatusUnauthorized, apperr.Unauthenticated)
	expectError(t, dev, http.MethodPost, "/api/v1/namespaces", map[string]string{"format": "maven", "prefix": "com.a", "owner_group": "team-b"}, http.StatusForbidden, apperr.Forbidden)
	expectError(t, dev, http.MethodPost, "/api/v1/namespaces", map[string]string{"format": "maven", "prefix": "com..a", "owner_group": "team-a"}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, dev, http.MethodPost, "/api/v1/namespaces", map[string]string{"format": "cargo", "prefix": "@a", "owner_group": "team-a"}, http.StatusBadRequest, apperr.Invalid)
	expectError(t, dev, http.MethodPost, "/api/v1/namespaces", map[string]any{"format": "maven"}, http.StatusForbidden, apperr.Forbidden)

	var pending namespaceView
	if status := dev.JSON(http.MethodPost, "/api/v1/namespaces", map[string]string{"format": "maven", "prefix": "com.a", "owner_group": "team-a"}, &pending); status != http.StatusCreated {
		t.Fatalf("request: status %d", status)
	}
	if pending.Status != "pending" || pending.RequestedBy != "dev" || pending.ReviewedBy != nil || pending.Format != "maven" {
		t.Fatalf("pending = %+v", pending)
	}
	if eb := expectReason(t, admin, http.MethodPost, "/api/v1/namespaces", map[string]string{"format": "maven", "prefix": "com.a", "owner_group": "x"}, http.StatusConflict, apperr.Conflict, apperr.NamespaceTaken); eb.Details["prefix"] == nil {
		t.Fatalf("namespace conflict details = %v", eb.Details)
	}

	var goNS namespaceView
	if status := admin.JSON(http.MethodPost, "/api/v1/namespaces", map[string]string{"format": "go", "prefix": "git.example.com/", "owner_group": "anyone"}, &goNS); status != http.StatusCreated {
		t.Fatalf("admin request: status %d", status)
	}
	if goNS.Status != "approved" || goNS.ReviewedBy == nil || *goNS.ReviewedBy != "admin" {
		t.Fatalf("admin namespace = %+v", goNS)
	}
	var toReject namespaceView
	dev.JSON(http.MethodPost, "/api/v1/namespaces", map[string]string{"format": "maven", "prefix": "org.reject", "owner_group": "team-a"}, &toReject)

	var list namespaceList
	if status := dev.JSON(http.MethodGet, "/api/v1/namespaces", nil, &list); status != http.StatusOK || len(list.Items) != 3 || list.Items[0].Format != "go" {
		t.Fatalf("list: %d %+v", status, list.Items)
	}
	dev.JSON(http.MethodGet, "/api/v1/namespaces?status=pending&format=maven", nil, &list)
	if len(list.Items) != 2 {
		t.Fatalf("pending maven: %+v", list.Items)
	}
	expectError(t, dev, http.MethodGet, "/api/v1/namespaces?status=bogus", nil, http.StatusBadRequest, apperr.Invalid)

	id := func(n namespaceView) string { return strconv.FormatInt(n.ID, 10) }
	expectError(t, dev, http.MethodPost, "/api/v1/namespaces/"+id(pending)+"/approve", nil, http.StatusForbidden, apperr.Forbidden)
	expectError(t, dev, http.MethodPost, "/api/v1/namespaces/"+id(pending)+"/reject", nil, http.StatusForbidden, apperr.Forbidden)
	expectError(t, dev, http.MethodDelete, "/api/v1/namespaces/"+id(pending), nil, http.StatusForbidden, apperr.Forbidden)

	var approved namespaceView
	if status := admin.JSON(http.MethodPost, "/api/v1/namespaces/"+id(pending)+"/approve", nil, &approved); status != http.StatusOK {
		t.Fatalf("approve: status %d", status)
	}
	if approved.Status != "approved" || approved.ReviewedBy == nil || *approved.ReviewedBy != "admin" {
		t.Fatalf("approved = %+v", approved)
	}
	expectError(t, admin, http.MethodPost, "/api/v1/namespaces/"+id(pending)+"/approve", nil, http.StatusConflict, apperr.Conflict)
	expectError(t, admin, http.MethodPost, "/api/v1/namespaces/"+id(pending)+"/reject", nil, http.StatusConflict, apperr.Conflict)
	expectError(t, admin, http.MethodPost, "/api/v1/namespaces/999999/approve", nil, http.StatusNotFound, apperr.NotFound)
	expectError(t, admin, http.MethodPost, "/api/v1/namespaces/999999/reject", nil, http.StatusNotFound, apperr.NotFound)
	expectError(t, admin, http.MethodDelete, "/api/v1/namespaces/999999", nil, http.StatusNotFound, apperr.NotFound)

	if status := admin.JSON(http.MethodPost, "/api/v1/namespaces/"+id(toReject)+"/reject", nil, nil); status != http.StatusNoContent {
		t.Fatalf("reject: status %d", status)
	}
	if status := admin.JSON(http.MethodDelete, "/api/v1/namespaces/"+id(goNS), nil, nil); status != http.StatusNoContent {
		t.Fatalf("delete: status %d", status)
	}
	dev.JSON(http.MethodGet, "/api/v1/namespaces", nil, &list)
	if len(list.Items) != 1 || list.Items[0].Prefix != "com.a" {
		t.Fatalf("after reject and delete: %+v", list.Items)
	}

	var audit struct {
		Items []struct {
			Action  string         `json:"action"`
			Actor   string         `json:"actor"`
			Details map[string]any `json:"details"`
		} `json:"items"`
	}
	admin.JSON(http.MethodGet, "/api/v1/audit", nil, &audit)
	seen := map[string]string{}
	for _, e := range audit.Items {
		if prefix, ok := e.Details["prefix"].(string); ok {
			seen[e.Action+" "+prefix] = e.Actor
		}
	}
	for key, actor := range map[string]string{
		"namespace_request com.a": "dev", "namespace_approve com.a": "admin",
		"namespace_reject org.reject": "admin", "namespace_delete git.example.com/": "admin",
	} {
		if seen[key] != actor {
			t.Errorf("audit %q actor = %q, want %q (all: %v)", key, seen[key], actor, seen)
		}
	}
}

func TestRepositoryUpstreamNameCheckSetting(t *testing.T) {
	t.Parallel()
	env, _ := newEnv(t)
	admin := env.Admin(t)
	var repo struct {
		UpstreamNameCheck *bool `json:"upstream_name_check"`
	}
	admin.JSON(http.MethodGet, "/api/v1/repositories/maven-releases", nil, &repo)
	if repo.UpstreamNameCheck == nil || !*repo.UpstreamNameCheck {
		t.Fatalf("default upstream_name_check = %v", repo.UpstreamNameCheck)
	}
	if status := admin.JSON(http.MethodPut, "/api/v1/repositories/maven-releases", map[string]any{"upstream_name_check": false}, &repo); status != http.StatusOK || repo.UpstreamNameCheck == nil || *repo.UpstreamNameCheck {
		t.Fatalf("disable: %d %v", status, repo.UpstreamNameCheck)
	}
	repo.UpstreamNameCheck = nil
	admin.JSON(http.MethodGet, "/api/v1/repositories/maven-releases", nil, &repo)
	if repo.UpstreamNameCheck == nil || *repo.UpstreamNameCheck {
		t.Fatalf("persisted upstream_name_check = %v", repo.UpstreamNameCheck)
	}
	body := map[string]any{"name": "checked-off", "format": "maven", "type": "hosted", "upstream_name_check": false}
	repo.UpstreamNameCheck = nil
	if status := admin.JSON(http.MethodPost, "/api/v1/repositories", body, &repo); status != http.StatusCreated || repo.UpstreamNameCheck == nil || *repo.UpstreamNameCheck {
		t.Fatalf("create: %d %v", status, repo.UpstreamNameCheck)
	}
	repo.UpstreamNameCheck = nil
	admin.JSON(http.MethodGet, "/api/v1/repositories/maven-central", nil, &repo)
	if repo.UpstreamNameCheck != nil {
		t.Fatalf("proxy repositories have no name check: %v", *repo.UpstreamNameCheck)
	}
}

func TestPortalUploadOfNameThatExistsUpstreamIsRejected(t *testing.T) {
	t.Parallel()
	env, up := newUpstreamEnv(t)
	admin := env.Admin(t)
	up.Put("org/taken/lib/maven-metadata.xml", []byte("<metadata/>"))
	parts := append(coords("org.taken", "lib", "1.0"), field("generate_pom", "true"), file("lib.jar", "jar"))
	status, _, eb := upload(t, admin, "maven-releases", parts...)
	if status != http.StatusConflict || eb.Code != string(apperr.Conflict) {
		t.Fatalf("upload taken name: %d %+v", status, eb)
	}
	uploadJar(t, admin, "maven-releases", "org.free", "lib", "1.0", "jar")
}
