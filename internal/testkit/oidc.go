package testkit

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/coreos/go-oidc/v3/oidc/oidctest"

	"example.com/packhouse/internal/clock"
)

const (
	OIDCClientID     = "packhouse-test"
	OIDCClientSecret = "packhouse-test-secret"
	oidcKeyID        = "test-key"
	oidcTokenTTL     = 5 * time.Minute
)

type OIDCProvider struct {
	URL          string
	ClientID     string
	ClientSecret string

	clock    clock.Clock
	key      *rsa.PrivateKey
	otherKey *rsa.PrivateKey

	mu          sync.Mutex
	claims      map[string]any
	codes       map[string]oidcGrant
	deny        string
	tamper      func(map[string]any)
	wrongKey    bool
	tokenStatus int
	noIDToken   bool
	authorizes  int
	exchanges   int
	server      *httptest.Server
}

type oidcGrant struct {
	nonce     string
	challenge string
	redirect  string
	claims    map[string]any
}

func NewOIDCProvider(t testing.TB, clk clock.Clock) *OIDCProvider {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	p := &OIDCProvider{
		ClientID: OIDCClientID, ClientSecret: OIDCClientSecret, clock: clk, key: key, otherKey: other,
		codes: map[string]oidcGrant{}, claims: map[string]any{"preferred_username": "sso-user", "groups": []string{}},
	}
	meta := &oidctest.Server{PublicKeys: []oidctest.PublicKey{{PublicKey: key.Public(), KeyID: oidcKeyID, Algorithm: oidc.RS256}}}
	mux := http.NewServeMux()
	mux.Handle("GET /.well-known/openid-configuration", meta)
	mux.Handle("GET /keys", meta)
	mux.HandleFunc("GET /auth", p.authorize)
	mux.HandleFunc("POST /token", p.token)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	meta.SetIssuer(srv.URL)
	p.URL = srv.URL
	p.server = srv
	return p
}

func (p *OIDCProvider) Stop() {
	p.server.Close()
}

func (p *OIDCProvider) SetUser(claims map[string]any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.claims = maps.Clone(claims)
}

func (p *OIDCProvider) SetDeny(code string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.deny = code
}

func (p *OIDCProvider) SetTamper(fn func(claims map[string]any)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tamper = fn
}

func (p *OIDCProvider) SetWrongKey(on bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.wrongKey = on
}

func (p *OIDCProvider) SetTokenStatus(status int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tokenStatus = status
}

func (p *OIDCProvider) SetOmitIDToken(on bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.noIDToken = on
}

func (p *OIDCProvider) Calls() (authorizes, exchanges int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.authorizes, p.exchanges
}

func (p *OIDCProvider) SignIDToken(claims map[string]any) string {
	raw, err := json.Marshal(claims)
	if err != nil {
		panic(err)
	}
	return oidctest.SignIDToken(p.key, oidcKeyID, oidc.RS256, string(raw))
}

func (p *OIDCProvider) Authorize(t testing.TB, authURL string) string {
	t.Helper()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(authURL)
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("authorize: status %d", resp.StatusCode)
	}
	return resp.Header.Get("Location")
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (p *OIDCProvider) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	redirect, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || redirect.Scheme == "" {
		http.Error(w, "redirect_uri is required", http.StatusBadRequest)
		return
	}
	if q.Get("response_type") != "code" || q.Get("client_id") != p.ClientID || q.Get("code_challenge_method") != "S256" ||
		q.Get("code_challenge") == "" || q.Get("nonce") == "" {
		http.Error(w, "unsupported authorization request", http.StatusBadRequest)
		return
	}
	p.mu.Lock()
	p.authorizes++
	back := redirect.Query()
	back.Set("state", q.Get("state"))
	if p.deny != "" {
		back.Set("error", p.deny)
		back.Set("error_description", "denied by test provider")
	} else {
		code := randomHex(16)
		p.codes[code] = oidcGrant{nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), redirect: redirect.String(), claims: maps.Clone(p.claims)}
		back.Set("code", code)
	}
	p.mu.Unlock()
	redirect.RawQuery = back.Encode()
	http.Redirect(w, r, redirect.String(), http.StatusFound) //nolint:gosec
}

func tokenError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}

func (p *OIDCProvider) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		tokenError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	if id != p.ClientID || secret != p.ClientSecret {
		tokenError(w, http.StatusUnauthorized, "invalid_client")
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.exchanges++
	if p.tokenStatus != 0 {
		tokenError(w, p.tokenStatus, "server_error")
		return
	}
	code := r.PostForm.Get("code")
	grant, found := p.codes[code]
	delete(p.codes, code)
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	if !found || r.PostForm.Get("grant_type") != "authorization_code" || r.PostForm.Get("redirect_uri") != grant.redirect ||
		base64.RawURLEncoding.EncodeToString(sum[:]) != grant.challenge {
		tokenError(w, http.StatusBadRequest, "invalid_grant")
		return
	}
	now := p.clock.Now()
	claims := map[string]any{
		"iss": p.URL, "aud": p.ClientID, "iat": now.Unix(), "exp": now.Add(oidcTokenTTL).Unix(), "nonce": grant.nonce,
	}
	if name, ok := grant.claims["preferred_username"].(string); ok {
		claims["sub"] = "sub-" + name
	}
	maps.Copy(claims, grant.claims)
	if p.tamper != nil {
		p.tamper(claims)
	}
	raw, err := json.Marshal(claims)
	if err != nil {
		tokenError(w, http.StatusInternalServerError, "server_error")
		return
	}
	key := p.key
	if p.wrongKey {
		key = p.otherKey
	}
	body := map[string]any{"access_token": randomHex(16), "token_type": "Bearer", "expires_in": int(oidcTokenTTL.Seconds())}
	if !p.noIDToken {
		body["id_token"] = oidctest.SignIDToken(key, oidcKeyID, oidc.RS256, string(raw))
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}
