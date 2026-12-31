package testkit

import (
	"crypto/sha1" //nolint:gosec
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type Upstream struct {
	URL    string
	mu     sync.Mutex
	files  map[string][]byte
	hits   map[string]int
	status int
	auth   string
	block  chan struct{}
	server *httptest.Server
}

func NewUpstream(t testing.TB) *Upstream {
	t.Helper()
	u := &Upstream{files: map[string][]byte{}, hits: map[string]int{}}
	u.server = httptest.NewServer(http.HandlerFunc(u.serve))
	u.URL = u.server.URL + "/"
	t.Cleanup(u.server.Close)
	return u
}

func (u *Upstream) Put(path string, content []byte) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.files[strings.TrimPrefix(path, "/")] = content
}

func (u *Upstream) PutWithSHA1(path string, content []byte) {
	sum := sha1.Sum(content) //nolint:gosec
	u.Put(path, content)
	u.Put(path+".sha1", []byte(hex.EncodeToString(sum[:])))
}

func (u *Upstream) Remove(path string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	delete(u.files, strings.TrimPrefix(path, "/"))
}

func (u *Upstream) FailWith(status int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.status = status
}

func (u *Upstream) RequireAuth(header string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.auth = header
}

func (u *Upstream) Block() func() {
	ch := make(chan struct{})
	u.mu.Lock()
	u.block = ch
	u.mu.Unlock()
	return func() {
		u.mu.Lock()
		u.block = nil
		u.mu.Unlock()
		close(ch)
	}
}

func (u *Upstream) Hits(path string) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.hits[strings.TrimPrefix(path, "/")]
}

func (u *Upstream) Close() {
	u.server.Close()
}

func (u *Upstream) serve(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/")
	u.mu.Lock()
	u.hits[p]++
	status, auth, block := u.status, u.auth, u.block
	content, ok := u.files[p]
	u.mu.Unlock()
	if block != nil {
		<-block
	}
	if auth != "" && r.Header.Get("Authorization") != auth {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if status != 0 {
		w.WriteHeader(status)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	sum := sha1.Sum(content) //nolint:gosec
	etag := `"` + hex.EncodeToString(sum[:]) + `"`
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(content)
}
