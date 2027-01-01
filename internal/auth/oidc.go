package auth

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
)

const (
	OIDCFlowLifetime = 10 * time.Minute
	flowSecretLength = 32
)

type OIDCConfig struct {
	Issuer        string
	ClientID      string
	ClientSecret  string
	RedirectURL   string
	Scopes        []string
	UsernameClaim string
	GroupsClaim   string
	Timeout       time.Duration
	Transport     http.RoundTripper
}

type OIDC struct {
	cfg      OIDCConfig
	clock    clock.Clock
	client   *http.Client
	mu       sync.Mutex
	provider *oidc.Provider
}

func NewOIDC(cfg OIDCConfig, c clock.Clock) *OIDC {
	return &OIDC{cfg: cfg, clock: c, client: &http.Client{Transport: cfg.Transport, Timeout: cfg.Timeout}}
}

type OIDCFlow struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Redirect string `json:"r"`
	Started  int64  `json:"t"`
}

func SafeRedirect(p string) string {
	if !strings.HasPrefix(p, "/") || strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f || r == '\\' }) {
		return "/"
	}
	u, err := url.Parse(p)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || strings.HasPrefix(p, "//") {
		return "/"
	}
	return p
}

func (o *OIDC) NewFlow(redirect string) (OIDCFlow, error) {
	state, err := randomString(flowSecretLength)
	if err != nil {
		return OIDCFlow{}, apperr.Wrap(apperr.Internal, "generate state", err)
	}
	nonce, err := randomString(flowSecretLength)
	if err != nil {
		return OIDCFlow{}, apperr.Wrap(apperr.Internal, "generate nonce", err)
	}
	return OIDCFlow{
		State: state, Nonce: nonce, Verifier: oauth2.GenerateVerifier(), Redirect: SafeRedirect(redirect),
		Started: o.clock.Now().Unix(),
	}, nil
}

func (f OIDCFlow) Encode() string {
	raw, _ := json.Marshal(f)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func (o *OIDC) DecodeFlow(encoded string) (OIDCFlow, error) {
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return OIDCFlow{}, apperr.Wrap(apperr.Unauthenticated, "login state is not valid", err)
	}
	var f OIDCFlow
	if err := json.Unmarshal(raw, &f); err != nil {
		return OIDCFlow{}, apperr.Wrap(apperr.Unauthenticated, "login state is not valid", err)
	}
	if f.State == "" || f.Nonce == "" || f.Verifier == "" {
		return OIDCFlow{}, apperr.New(apperr.Unauthenticated, "login state is incomplete")
	}
	started := time.Unix(f.Started, 0)
	now := o.clock.Now()
	if now.Before(started.Add(-time.Minute)) || now.Sub(started) > OIDCFlowLifetime {
		return OIDCFlow{}, apperr.New(apperr.Unauthenticated, "login state has expired")
	}
	f.Redirect = SafeRedirect(f.Redirect)
	return f, nil
}

func (f OIDCFlow) MatchState(state string) bool {
	return state != "" && subtle.ConstantTimeCompare([]byte(f.State), []byte(state)) == 1
}

func (o *OIDC) discover(ctx context.Context) (*oidc.Provider, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.provider != nil {
		return o.provider, nil
	}
	p, err := oidc.NewProvider(oidc.ClientContext(ctx, o.client), o.cfg.Issuer)
	if err != nil {
		return nil, apperr.Wrap(apperr.Unavailable, "identity provider discovery failed", err)
	}
	o.provider = p
	return p, nil
}

func (o *OIDC) oauthConfig(p *oidc.Provider) *oauth2.Config {
	return &oauth2.Config{
		ClientID: o.cfg.ClientID, ClientSecret: o.cfg.ClientSecret, RedirectURL: o.cfg.RedirectURL,
		Endpoint: p.Endpoint(), Scopes: o.cfg.Scopes,
	}
}

func (o *OIDC) AuthCodeURL(ctx context.Context, f OIDCFlow) (string, error) {
	p, err := o.discover(ctx)
	if err != nil {
		return "", err
	}
	return o.oauthConfig(p).AuthCodeURL(f.State, oidc.Nonce(f.Nonce), oauth2.S256ChallengeOption(f.Verifier)), nil
}

func (o *OIDC) Exchange(ctx context.Context, f OIDCFlow, code string) (ExternalIdentity, error) {
	if code == "" {
		return ExternalIdentity{}, apperr.New(apperr.Unauthenticated, "authorization code is missing")
	}
	p, err := o.discover(ctx)
	if err != nil {
		return ExternalIdentity{}, err
	}
	tok, err := o.oauthConfig(p).Exchange(context.WithValue(ctx, oauth2.HTTPClient, o.client), code, oauth2.VerifierOption(f.Verifier))
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) && (re.Response == nil || re.Response.StatusCode < http.StatusInternalServerError) {
			return ExternalIdentity{}, apperr.Wrap(apperr.Unauthenticated, "identity provider rejected the authorization code", err)
		}
		return ExternalIdentity{}, apperr.Wrap(apperr.Unavailable, "identity provider token request failed", err)
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return ExternalIdentity{}, apperr.New(apperr.Unauthenticated, "identity provider returned no ID token")
	}
	idt, err := p.Verifier(&oidc.Config{ClientID: o.cfg.ClientID, Now: o.clock.Now}).Verify(ctx, raw)
	if err != nil {
		return ExternalIdentity{}, apperr.Wrap(apperr.Unauthenticated, "ID token is not valid", err)
	}
	if subtle.ConstantTimeCompare([]byte(idt.Nonce), []byte(f.Nonce)) != 1 {
		return ExternalIdentity{}, apperr.New(apperr.Unauthenticated, "ID token nonce does not match")
	}
	var claims map[string]any
	if err := idt.Claims(&claims); err != nil {
		return ExternalIdentity{}, apperr.Wrap(apperr.Unauthenticated, "ID token claims are not valid", err)
	}
	id, err := MapClaims(claims, o.cfg.UsernameClaim, o.cfg.GroupsClaim)
	if err != nil {
		return ExternalIdentity{}, err
	}
	id.Subject = idt.Subject
	return id, nil
}

func MapClaims(claims map[string]any, usernameClaim, groupsClaim string) (ExternalIdentity, error) {
	username, _ := claims[usernameClaim].(string)
	username = strings.TrimSpace(username)
	if username == "" {
		return ExternalIdentity{}, apperr.New(apperr.Invalid, "ID token has no "+usernameClaim+" claim")
	}
	id := ExternalIdentity{Username: username}
	id.Subject, _ = claims["sub"].(string)
	id.DisplayName, _ = claims["name"].(string)
	id.Email, _ = claims["email"].(string)
	switch g := claims[groupsClaim].(type) {
	case nil:
	case string:
		id.Groups = []string{g}
	case []any:
		for _, v := range g {
			name, ok := v.(string)
			if !ok {
				return ExternalIdentity{}, apperr.New(apperr.Invalid, "claim "+groupsClaim+" must be a list of strings")
			}
			id.Groups = append(id.Groups, name)
		}
	default:
		return ExternalIdentity{}, apperr.New(apperr.Invalid, "claim "+groupsClaim+" must be a list of strings")
	}
	return id, nil
}
