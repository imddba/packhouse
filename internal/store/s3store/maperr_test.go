package s3store

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/obs"
)

func responseError(status int) error {
	return &awshttp.ResponseError{ResponseError: &smithyhttp.ResponseError{
		Response: &smithyhttp.Response{Response: &http.Response{StatusCode: status}},
		Err:      errors.New("http failure"),
	}}
}

func TestMapErr(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		err  error
		code apperr.Code
		msg  string
	}{
		{"no such key", &smithy.GenericAPIError{Code: "NoSuchKey"}, apperr.NotFound, "op: not found"},
		{"not found", &smithy.GenericAPIError{Code: "NotFound"}, apperr.NotFound, "op: not found"},
		{"no such bucket", fmt.Errorf("wrapped: %w", &smithy.GenericAPIError{Code: "NoSuchBucket"}), apperr.NotFound, "op: not found"},
		{"invalid range", &smithy.GenericAPIError{Code: "InvalidRange"}, apperr.Invalid, "op: invalid range"},
		{"other api error", &smithy.GenericAPIError{Code: "AccessDenied"}, apperr.Unavailable, "op failed"},
		{"http 404", responseError(http.StatusNotFound), apperr.NotFound, "op: not found"},
		{"http 500", responseError(http.StatusInternalServerError), apperr.Unavailable, "op failed"},
		{"context canceled", fmt.Errorf("send: %w", context.Canceled), apperr.Unavailable, "op: canceled"},
		{"canceled text", errors.New("operation error S3: context canceled"), apperr.Unavailable, "op: canceled"},
		{"plain", errors.New("connection refused"), apperr.Unavailable, "op failed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := mapErr(c.err, "op")
			if apperr.CodeOf(got) != c.code || apperr.MessageOf(got) != c.msg {
				t.Fatalf("mapErr = %v (%s), want %s %q", got, apperr.CodeOf(got), c.code, c.msg)
			}
			if !errors.Is(got, c.err) {
				t.Fatalf("mapErr must wrap the cause: %v", got)
			}
		})
	}
}

func TestNewUsesProvidedHTTPClient(t *testing.T) {
	t.Parallel()
	client := &http.Client{}
	s := New(Options{Endpoint: "http://127.0.0.1:1", Region: "us-east-1", HTTP: client})
	if s.client.Options().HTTPClient != client {
		t.Fatal("custom HTTP client not used")
	}
	d := New(Options{Endpoint: "http://127.0.0.1:1", Region: "us-east-1"})
	if d.client.Options().HTTPClient == nil || d.uploader == nil {
		t.Fatal("default HTTP client missing")
	}
}

func TestResultClassification(t *testing.T) {
	t.Parallel()
	cases := map[string]error{
		obs.ResultOK:       nil,
		obs.ResultNotFound: apperr.New(apperr.NotFound, "missing"),
		obs.ResultCanceled: mapErr(context.Canceled, "get object"),
		obs.ResultError:    mapErr(errors.New("connection refused"), "get object"),
	}
	for want, err := range cases {
		if got := result(err); got != want {
			t.Errorf("result(%v) = %s, want %s", err, got, want)
		}
	}
	if got := result(fmt.Errorf("wrapped: %w", context.Canceled)); got != obs.ResultCanceled {
		t.Errorf("plain cancellation = %s", got)
	}
}
