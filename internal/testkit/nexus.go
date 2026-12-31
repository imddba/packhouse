package testkit

import (
	"bytes"
	"crypto/md5"  //nolint:gosec
	"crypto/sha1" //nolint:gosec
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type NexusRepo struct {
	Name          string
	Format        string
	Type          string
	RemoteURL     string
	Members       []string
	WritePolicy   string
	VersionPolicy string
}

type NexusAsset struct {
	Path         string
	Content      []byte
	SHA1         string
	SHA256       string
	MD5          string
	LastModified time.Time
	ContentType  string
}

type NexusRequest struct {
	Method        string
	Path          string
	Query         string
	Authorization string
	Body          []byte
}

type Nexus struct {
	URL           string
	mu            sync.Mutex
	repos         []NexusRepo
	assets        map[string][]*NexusAsset
	pageSize      int
	user          string
	pass          string
	anonymousRead bool
	noSettings    bool
	assetFailures []int
	downloadFail  map[string]int
	corrupt       map[string]bool
	statusFor     map[string]int
	requests      []NexusRequest
	server        *httptest.Server
}

func NewNexus(t testing.TB) *Nexus {
	t.Helper()
	n := &Nexus{
		assets: map[string][]*NexusAsset{}, pageSize: 10, anonymousRead: true,
		downloadFail: map[string]int{}, corrupt: map[string]bool{}, statusFor: map[string]int{},
	}
	n.server = httptest.NewServer(http.HandlerFunc(n.serve))
	n.URL = n.server.URL
	t.Cleanup(n.server.Close)
	return n
}

func (n *Nexus) AddRepository(r NexusRepo) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.repos = append(n.repos, r)
}

func (n *Nexus) RequireAuth(user, pass string, anonymousRead bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.user, n.pass, n.anonymousRead = user, pass, anonymousRead
}

func (n *Nexus) SetPageSize(size int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.pageSize = size
}

func (n *Nexus) DisableSettingsAPI() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.noSettings = true
}

func (n *Nexus) FailAssetListing(statuses ...int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.assetFailures = append(n.assetFailures, statuses...)
}

func (n *Nexus) FailDownload(repo, path string, status int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.downloadFail[repo+"/"+path] = status
}

func (n *Nexus) Corrupt(repo, path string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.corrupt[repo+"/"+path] = true
}

func (n *Nexus) RespondWith(repo, path string, status int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.statusFor[repo+"/"+path] = status
}

func NexusChecksums(content []byte) (sha1Hex, sha256Hex, md5Hex string) {
	s1 := sha1.Sum(content) //nolint:gosec
	s256 := sha256.Sum256(content)
	m := md5.Sum(content) //nolint:gosec
	return hex.EncodeToString(s1[:]), hex.EncodeToString(s256[:]), hex.EncodeToString(m[:])
}

func (n *Nexus) Put(repo, path string, content []byte, modified time.Time) *NexusAsset {
	s1, s256, m := NexusChecksums(content)
	return n.PutAsset(repo, &NexusAsset{Path: path, Content: content, SHA1: s1, SHA256: s256, MD5: m, LastModified: modified})
}

func (n *Nexus) PutAsset(repo string, a *NexusAsset) *NexusAsset {
	n.mu.Lock()
	defer n.mu.Unlock()
	a.Path = strings.TrimPrefix(a.Path, "/")
	list := n.assets[repo]
	for i, existing := range list {
		if existing.Path == a.Path {
			list[i] = a
			return a
		}
	}
	n.assets[repo] = append(list, a)
	return a
}

func (n *Nexus) File(repo, path string) ([]byte, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	a := n.find(repo, path)
	if a == nil {
		return nil, false
	}
	return a.Content, true
}

func (n *Nexus) Requests() []NexusRequest {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.requests)
}

func (n *Nexus) ResetRequests() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.requests = nil
}

func (n *Nexus) find(repo, path string) *NexusAsset {
	for _, a := range n.assets[repo] {
		if a.Path == path {
			return a
		}
	}
	return nil
}

func (n *Nexus) repo(name string) (NexusRepo, bool) {
	for _, r := range n.repos {
		if r.Name == name {
			return r, true
		}
	}
	return NexusRepo{}, false
}

func (n *Nexus) authorized(r *http.Request) bool {
	if n.user == "" {
		return true
	}
	u, p, ok := r.BasicAuth()
	return ok && u == n.user && p == n.pass
}

func (n *Nexus) challenge(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `BASIC realm="Sonatype Nexus Repository Manager"`)
	http.Error(w, "unauthorized", http.StatusUnauthorized)
}

func (n *Nexus) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	n.mu.Lock()
	defer n.mu.Unlock()
	n.requests = append(n.requests, NexusRequest{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Authorization: r.Header.Get("Authorization"), Body: body})
	switch {
	case r.URL.Path == "/service/rest/v1/repositories":
		n.serveRepositories(w, r, false)
	case r.URL.Path == "/service/rest/v1/repositorySettings":
		if n.noSettings {
			http.NotFound(w, r)
			return
		}
		n.serveRepositories(w, r, true)
	case r.URL.Path == "/service/rest/v1/assets":
		n.serveAssets(w, r)
	case strings.HasPrefix(r.URL.Path, "/repository/"):
		n.serveContent(w, r, body)
	default:
		http.NotFound(w, r)
	}
}

func (n *Nexus) serveRepositories(w http.ResponseWriter, r *http.Request, settings bool) {
	if !n.authorized(r) {
		n.challenge(w)
		return
	}
	out := make([]map[string]any, 0, len(n.repos))
	for _, repo := range n.repos {
		m := map[string]any{"name": repo.Name, "format": repo.Format, "type": repo.Type, "url": n.URL + "/repository/" + repo.Name, "attributes": map[string]any{}}
		if settings {
			m["online"] = true
			if repo.Type == "hosted" {
				m["storage"] = map[string]any{"blobStoreName": "default", "strictContentTypeValidation": true, "writePolicy": repo.WritePolicy}
			}
			if repo.Type == "proxy" {
				m["proxy"] = map[string]any{"remoteUrl": repo.RemoteURL, "contentMaxAge": 1440, "metadataMaxAge": 1440}
			}
			if repo.Type == "group" {
				m["group"] = map[string]any{"memberNames": repo.Members}
			}
			if repo.Format == "maven2" {
				m["maven"] = map[string]any{"versionPolicy": repo.VersionPolicy, "layoutPolicy": "STRICT"}
			}
		}
		out = append(out, m)
	}
	writeNexusJSON(w, out)
}

func writeNexusJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (n *Nexus) serveAssets(w http.ResponseWriter, r *http.Request) {
	if !n.authorized(r) {
		n.challenge(w)
		return
	}
	if len(n.assetFailures) > 0 {
		status := n.assetFailures[0]
		n.assetFailures = n.assetFailures[1:]
		http.Error(w, "injected failure", status)
		return
	}
	name := r.URL.Query().Get("repository")
	repo, ok := n.repo(name)
	if !ok {
		http.Error(w, `"Repository not found"`, http.StatusNotFound)
		return
	}
	offset := 0
	if tok := r.URL.Query().Get("continuationToken"); tok != "" {
		raw, err := hex.DecodeString(tok)
		if err != nil {
			http.Error(w, "bad continuation token", http.StatusNotAcceptable)
			return
		}
		offset, _ = strconv.Atoi(string(raw))
	}
	list := n.assets[name]
	end := min(offset+n.pageSize, len(list))
	items := make([]map[string]any, 0, end-offset)
	for _, a := range list[offset:end] {
		items = append(items, map[string]any{
			"downloadUrl": n.URL + "/repository/" + name + "/" + a.Path,
			"path":        a.Path,
			"id":          base64.RawURLEncoding.EncodeToString([]byte(name + ":" + a.Path)),
			"repository":  name,
			"format":      repo.Format,
			"checksum":    map[string]string{"sha1": a.SHA1, "sha256": a.SHA256, "md5": a.MD5},
			"contentType": contentTypeOr(a.ContentType),
			"lastModified": func() any {
				if a.LastModified.IsZero() {
					return nil
				}
				return a.LastModified.UTC().Format("2006-01-02T15:04:05.000+00:00")
			}(),
			"fileSize": len(a.Content),
			"uploader": "admin",
		})
	}
	var token any
	if end < len(list) {
		token = hex.EncodeToString([]byte(strconv.Itoa(end)))
	}
	writeNexusJSON(w, map[string]any{"items": items, "continuationToken": token})
}

func contentTypeOr(ct string) string {
	if ct == "" {
		return "application/octet-stream"
	}
	return ct
}

func (n *Nexus) resolve(name, path string) (*NexusAsset, string) {
	repo, ok := n.repo(name)
	if !ok {
		return nil, ""
	}
	if repo.Type == "group" {
		for _, m := range repo.Members {
			if a, src := n.resolve(m, path); a != nil {
				return a, src
			}
		}
		return nil, ""
	}
	return n.find(name, path), name
}

func (n *Nexus) serveContent(w http.ResponseWriter, r *http.Request, body []byte) {
	rest := strings.TrimPrefix(r.URL.Path, "/repository/")
	name, path, _ := strings.Cut(rest, "/")
	if _, ok := n.repo(name); !ok {
		http.NotFound(w, r)
		return
	}
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	if !n.authorized(r) && (!read || !n.anonymousRead || r.Header.Get("Authorization") != "") {
		n.challenge(w)
		return
	}
	if status, ok := n.statusFor[name+"/"+path]; ok {
		http.Error(w, "injected status", status)
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		if status, ok := n.downloadFail[name+"/"+path]; ok {
			http.Error(w, "injected download failure", status)
			return
		}
		a, src := n.resolve(name, path)
		if a == nil {
			http.NotFound(w, r)
			return
		}
		content := a.Content
		if n.corrupt[src+"/"+path] {
			content = append([]byte("corrupted:"), content...)
		}
		w.Header().Set("Content-Type", contentTypeOr(a.ContentType))
		w.Header().Set("ETag", `"`+a.SHA1+`"`)
		http.ServeContent(w, r, path, a.LastModified, bytes.NewReader(content))
	case http.MethodPut:
		s1, s256, m := NexusChecksums(body)
		asset := &NexusAsset{Path: path, Content: body, SHA1: s1, SHA256: s256, MD5: m, LastModified: time.Unix(0, 0).UTC(), ContentType: r.Header.Get("Content-Type")}
		list := n.assets[name]
		replaced := false
		for i, existing := range list {
			if existing.Path == path {
				list[i], replaced = asset, true
			}
		}
		if !replaced {
			n.assets[name] = append(list, asset)
		}
		w.WriteHeader(http.StatusCreated)
	case http.MethodDelete:
		list := n.assets[name]
		for i, existing := range list {
			if existing.Path == path {
				n.assets[name] = append(list[:i], list[i+1:]...)
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		http.NotFound(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
