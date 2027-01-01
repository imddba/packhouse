package auth

import (
	"net/http"
	"testing"

	"example.com/packhouse/internal/engine"
)

func TestTokenPermitsMethod(t *testing.T) {
	session := engine.Principal{Username: "a", Admin: true}
	read := engine.Principal{Username: "a", ViaToken: true, TokenScopes: []engine.Action{engine.ActionRead}}
	write := engine.Principal{Username: "a", ViaToken: true, TokenScopes: []engine.Action{engine.ActionWrite}}
	del := engine.Principal{Username: "a", ViaToken: true, TokenScopes: []engine.Action{engine.ActionDelete}}
	cases := []struct {
		name   string
		p      engine.Principal
		method string
		action engine.Action
		ok     bool
	}{
		{"session", session, http.MethodPost, "", true},
		{"read get", read, http.MethodGet, engine.ActionRead, true},
		{"read head", read, http.MethodHead, engine.ActionRead, true},
		{"read post", read, http.MethodPost, engine.ActionWrite, false},
		{"read put", read, http.MethodPut, engine.ActionWrite, false},
		{"read patch", read, http.MethodPatch, engine.ActionWrite, false},
		{"read delete", read, http.MethodDelete, engine.ActionDelete, false},
		{"write post", write, http.MethodPost, engine.ActionWrite, true},
		{"write delete", write, http.MethodDelete, engine.ActionDelete, false},
		{"delete delete", del, http.MethodDelete, engine.ActionDelete, true},
		{"delete get", del, http.MethodGet, engine.ActionRead, true},
		{"no scopes", engine.Principal{ViaToken: true}, http.MethodGet, engine.ActionRead, false},
	}
	for _, c := range cases {
		action, ok := TokenPermitsMethod(c.p, c.method)
		if action != c.action || ok != c.ok {
			t.Errorf("%s: got %q %v, want %q %v", c.name, action, ok, c.action, c.ok)
		}
	}
}
