package apperr

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
)

func TestCodeOfAndMessage(t *testing.T) {
	t.Parallel()
	base := errors.New("boom")
	cases := []struct {
		name    string
		err     error
		code    Code
		message string
	}{
		{"nil", nil, "", "internal error"},
		{"plain", base, Internal, "internal error"},
		{"typed", New(NotFound, "repository not found"), NotFound, "repository not found"},
		{"wrapped", fmt.Errorf("ctx: %w", Wrap(Conflict, "exists", base)), Conflict, "exists"},
		{"internal hides message", Wrap(Internal, "secret detail", base), Internal, "internal error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := CodeOf(tc.err); got != tc.code {
				t.Fatalf("CodeOf(%v) = %q, want %q", tc.err, got, tc.code)
			}
			if tc.err == nil {
				return
			}
			if got := MessageOf(tc.err); got != tc.message {
				t.Fatalf("MessageOf(%v) = %q, want %q", tc.err, got, tc.message)
			}
		})
	}
}

func TestErrorStringAndUnwrap(t *testing.T) {
	t.Parallel()
	base := errors.New("io failure")
	e := Wrap(Unavailable, "storage down", base)
	if e.Error() != "storage down: io failure" {
		t.Fatalf("Error() = %q", e.Error())
	}
	if !errors.Is(e, base) {
		t.Fatal("errors.Is did not find wrapped error")
	}
	if New(Invalid, "bad").Error() != "bad" {
		t.Fatal("New().Error() should equal message")
	}
	if !Is(e, Unavailable) || Is(nil, Unavailable) || Is(e, NotFound) {
		t.Fatal("Is returned wrong result")
	}
}

func TestHTTPStatus(t *testing.T) {
	t.Parallel()
	cases := map[Code]int{
		NotFound:               http.StatusNotFound,
		Conflict:               http.StatusConflict,
		Invalid:                http.StatusBadRequest,
		ChecksumMismatch:       http.StatusBadRequest,
		Unauthenticated:        http.StatusUnauthorized,
		Forbidden:              http.StatusForbidden,
		PasswordChangeRequired: http.StatusForbidden,
		TooLarge:               http.StatusRequestEntityTooLarge,
		MethodNotAllowed:       http.StatusMethodNotAllowed,
		Unavailable:            http.StatusServiceUnavailable,
		BadGateway:             http.StatusBadGateway,
		AccountLocked:          http.StatusLocked,
		RateLimited:            http.StatusTooManyRequests,
		Internal:               http.StatusInternalServerError,
		Code("other"):          http.StatusInternalServerError,
	}
	for code, want := range cases {
		if got := HTTPStatus(code); got != want {
			t.Errorf("HTTPStatus(%q) = %d, want %d", code, got, want)
		}
	}
}

func TestReasonOf(t *testing.T) {
	t.Parallel()
	base := errors.New("boom")
	typed := New(Conflict, "exists").WithReason(VersionExists, map[string]any{"version": "1.0.1"})
	reason, details := ReasonOf(fmt.Errorf("ctx: %w", typed))
	if reason != VersionExists || details["version"] != "1.0.1" {
		t.Fatalf("ReasonOf = %q %v", reason, details)
	}
	if reason, details := ReasonOf(Wrap(Internal, "secret", base).WithReason(VersionExists, map[string]any{"x": 1})); reason != "" || details != nil {
		t.Fatalf("internal errors must not expose a reason: %q %v", reason, details)
	}
	if reason, details := ReasonOf(base); reason != "" || details != nil {
		t.Fatalf("plain errors have no reason: %q %v", reason, details)
	}
}
