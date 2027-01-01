package auth_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/auth"
	"example.com/packhouse/internal/clock"
	"example.com/packhouse/internal/testkit"
)

const testCallback = "http://packhouse.test/api/v1/auth/oidc/callback"

type oidcFixture struct {
	provider *testkit.OIDCProvider
	client   *auth.OIDC
	clk      *clock.Fake
}

func newOIDCFixture(t *testing.T) *oidcFixture {
	t.Helper()
	clk := clock.NewFake(testkit.Epoch)
	p := testkit.NewOIDCProvider(t, clock.NewFake(testkit.Epoch))
	c := auth.NewOIDC(auth.OIDCConfig{
		Issuer: p.URL, ClientID: p.ClientID, ClientSecret: p.ClientSecret, RedirectURL: testCallback,
		Scopes: []string{"openid", "profile"}, UsernameClaim: "preferred_username", GroupsClaim: "groups", Timeout: 5 * time.Second,
	}, clk)
	return &oidcFixture{provider: p, client: c, clk: clk}
}

func (f *oidcFixture) authorize(t *testing.T, redirect string) (auth.OIDCFlow, url.Values) {
	t.Helper()
	flow, err := f.client.NewFlow(redirect)
	if err != nil {
		t.Fatal(err)
	}
	target, err := f.client.AuthCodeURL(context.Background(), flow)
	if err != nil {
		t.Fatalf("auth code url: %v", err)
	}
	u, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("nonce") != flow.Nonce || q.Get("state") != flow.State || q.Get("scope") != "openid profile" {
		t.Fatalf("authorization request = %v", q)
	}
	back, err := url.Parse(f.provider.Authorize(t, target))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(back.String(), testCallback) {
		t.Fatalf("callback = %s", back)
	}
	return flow, back.Query()
}

func TestOIDCExchangeMapsClaims(t *testing.T) {
	t.Parallel()
	f := newOIDCFixture(t)
	f.provider.SetUser(map[string]any{
		"preferred_username": "alice", "name": "Alice Liddell", "email": "alice@example.com", "groups": []string{"team-a", "pkg-admins"},
	})
	flow, q := f.authorize(t, "/tokens")
	if !flow.MatchState(q.Get("state")) || flow.MatchState("other") || flow.MatchState("") {
		t.Fatal("state matching is wrong")
	}
	id, err := f.client.Exchange(context.Background(), flow, q.Get("code"))
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	want := auth.ExternalIdentity{Subject: "sub-alice", Username: "alice", DisplayName: "Alice Liddell", Email: "alice@example.com", Groups: []string{"team-a", "pkg-admins"}}
	if !reflect.DeepEqual(id, want) {
		t.Fatalf("identity = %+v", id)
	}
	if _, err := f.client.Exchange(context.Background(), flow, q.Get("code")); !apperr.Is(err, apperr.Unauthenticated) {
		t.Fatalf("reused code: %v", err)
	}
}

func TestOIDCExchangeRejectsBadTokens(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		setup func(f *oidcFixture)
		code  apperr.Code
	}{
		{"nonce", func(f *oidcFixture) { f.provider.SetTamper(func(c map[string]any) { c["nonce"] = "forged" }) }, apperr.Unauthenticated},
		{"audience", func(f *oidcFixture) { f.provider.SetTamper(func(c map[string]any) { c["aud"] = "someone-else" }) }, apperr.Unauthenticated},
		{"issuer", func(f *oidcFixture) {
			f.provider.SetTamper(func(c map[string]any) { c["iss"] = "https://evil.example" })
		}, apperr.Unauthenticated},
		{"signature", func(f *oidcFixture) { f.provider.SetWrongKey(true) }, apperr.Unauthenticated},
		{"expired by injected clock", func(f *oidcFixture) { f.clk.Advance(10 * time.Minute) }, apperr.Unauthenticated},
		{"missing id token", func(f *oidcFixture) { f.provider.SetOmitIDToken(true) }, apperr.Unauthenticated},
		{"missing username", func(f *oidcFixture) { f.provider.SetUser(map[string]any{"email": "x@example.com"}) }, apperr.Invalid},
		{"provider error", func(f *oidcFixture) { f.provider.SetTokenStatus(http.StatusBadGateway) }, apperr.Unavailable},
		{"rejected code", func(f *oidcFixture) { f.provider.SetTokenStatus(http.StatusBadRequest) }, apperr.Unauthenticated},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newOIDCFixture(t)
			tc.setup(f)
			flow, q := f.authorize(t, "/")
			if _, err := f.client.Exchange(context.Background(), flow, q.Get("code")); !apperr.Is(err, tc.code) {
				t.Fatalf("exchange error = %v, want %s", err, tc.code)
			}
		})
	}
}

func TestOIDCExchangeChecksInputs(t *testing.T) {
	t.Parallel()
	f := newOIDCFixture(t)
	flow, _ := f.authorize(t, "/")
	if _, err := f.client.Exchange(context.Background(), flow, ""); !apperr.Is(err, apperr.Unauthenticated) {
		t.Fatalf("empty code: %v", err)
	}
	flow.Verifier = "wrong-verifier-wrong-verifier-wrong-verifier-123"
	_, q := f.authorize(t, "/")
	if _, err := f.client.Exchange(context.Background(), flow, q.Get("code")); !apperr.Is(err, apperr.Unauthenticated) {
		t.Fatalf("wrong verifier: %v", err)
	}
	if a, e := f.provider.Calls(); a != 2 || e == 0 {
		t.Fatalf("calls = %d authorizes, %d exchanges", a, e)
	}
}

func TestOIDCDiscoveryFailureIsUnavailableAndRetried(t *testing.T) {
	t.Parallel()
	clk := clock.NewFake(testkit.Epoch)
	down := httptest.NewServer(http.NotFoundHandler())
	c := auth.NewOIDC(auth.OIDCConfig{Issuer: down.URL, ClientID: "x", RedirectURL: testCallback, Scopes: []string{"openid"}}, clk)
	flow, err := c.NewFlow("/")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.AuthCodeURL(context.Background(), flow); !apperr.Is(err, apperr.Unavailable) {
		t.Fatalf("auth code url: %v", err)
	}
	if _, err := c.Exchange(context.Background(), flow, "code"); !apperr.Is(err, apperr.Unavailable) {
		t.Fatalf("exchange: %v", err)
	}
	down.Close()
	if _, err := c.AuthCodeURL(context.Background(), flow); !apperr.Is(err, apperr.Unavailable) {
		t.Fatalf("closed provider: %v", err)
	}
}

func TestOIDCTokenEndpointUnreachable(t *testing.T) {
	t.Parallel()
	f := newOIDCFixture(t)
	flow, q := f.authorize(t, "/")
	broken := auth.NewOIDC(auth.OIDCConfig{
		Issuer: f.provider.URL, ClientID: f.provider.ClientID, ClientSecret: f.provider.ClientSecret, RedirectURL: testCallback,
		Scopes: []string{"openid"}, UsernameClaim: "preferred_username", GroupsClaim: "groups",
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, "/token") {
				return nil, context.DeadlineExceeded
			}
			return http.DefaultTransport.RoundTrip(r)
		}),
	}, f.clk)
	if _, err := broken.Exchange(context.Background(), flow, q.Get("code")); !apperr.Is(err, apperr.Unavailable) {
		t.Fatalf("exchange: %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestOIDCFlowEncoding(t *testing.T) {
	t.Parallel()
	clk := clock.NewFake(testkit.Epoch)
	c := auth.NewOIDC(auth.OIDCConfig{}, clk)
	flow, err := c.NewFlow("//evil.example/x")
	if err != nil {
		t.Fatal(err)
	}
	if flow.Redirect != "/" || len(flow.State) < 32 || len(flow.Nonce) < 32 || len(flow.Verifier) < 43 {
		t.Fatalf("flow = %+v", flow)
	}
	decoded, err := c.DecodeFlow(flow.Encode())
	if err != nil || decoded != flow {
		t.Fatalf("round trip = %+v, %v", decoded, err)
	}
	for name, raw := range map[string]string{
		"not base64": "%%%",
		"not json":   "bm90LWpzb24",
		"incomplete": auth.OIDCFlow{State: "s", Started: testkit.Epoch.Unix()}.Encode(),
		"future":     auth.OIDCFlow{State: "s", Nonce: "n", Verifier: "v", Started: testkit.Epoch.Add(time.Hour).Unix()}.Encode(),
	} {
		if _, err := c.DecodeFlow(raw); !apperr.Is(err, apperr.Unauthenticated) {
			t.Errorf("%s: %v", name, err)
		}
	}
	unsafe := auth.OIDCFlow{State: "s", Nonce: "n", Verifier: "v", Redirect: "https://evil.example", Started: testkit.Epoch.Unix()}
	if got, err := c.DecodeFlow(unsafe.Encode()); err != nil || got.Redirect != "/" {
		t.Fatalf("unsafe redirect decoded as %+v, %v", got, err)
	}
	clk.Advance(auth.OIDCFlowLifetime + time.Second)
	if _, err := c.DecodeFlow(flow.Encode()); !apperr.Is(err, apperr.Unauthenticated) {
		t.Fatalf("expired flow: %v", err)
	}
}

func TestSafeRedirect(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{ //nolint:gosec
		"/tokens?x=1":          "/tokens?x=1",
		"":                     "/",
		"tokens":               "/",
		"//evil.example":       "/",
		"/\\evil.example":      "/",
		"https://evil.example": "/",
		"/ok\r\nSet-Cookie: x": "/",
		"/\t/evil.example":     "/",
		"/%09/evil.example":    "/%09/evil.example",
		"/a\\b":                "/",
		"/\x7f/evil.example":   "/",
		"/\u00a0ok":            "/\u00a0ok",
		"/search?q=a b#frag":   "/search?q=a b#frag",
	} {
		if got := auth.SafeRedirect(in); got != want {
			t.Errorf("SafeRedirect(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMapClaims(t *testing.T) {
	t.Parallel()
	id, err := auth.MapClaims(map[string]any{"sub": "42", "upn": " bob ", "name": "Bob", "email": "bob@example.com", "roles": "ops"}, "upn", "roles")
	if err != nil {
		t.Fatal(err)
	}
	if want := (auth.ExternalIdentity{Subject: "42", Username: "bob", DisplayName: "Bob", Email: "bob@example.com", Groups: []string{"ops"}}); !reflect.DeepEqual(id, want) {
		t.Fatalf("identity = %+v", id)
	}
	id, err = auth.MapClaims(map[string]any{"preferred_username": "carol"}, "preferred_username", "groups")
	if err != nil || id.Username != "carol" || id.Groups != nil {
		t.Fatalf("no groups: %+v, %v", id, err)
	}
	for name, claims := range map[string]map[string]any{
		"missing username": {"groups": []any{"a"}},
		"blank username":   {"preferred_username": "  "},
		"numeric username": {"preferred_username": 7},
		"groups not list":  {"preferred_username": "dave", "groups": 3},
		"groups mixed":     {"preferred_username": "dave", "groups": []any{"a", 1}},
	} {
		if _, err := auth.MapClaims(claims, "preferred_username", "groups"); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
