//go:build integration

package s3store_test

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/obs"
	"example.com/packhouse/internal/store/s3store"
	"example.com/packhouse/internal/testkit"
)

type failingReader struct {
	err error
}

func (f failingReader) Read([]byte) (int, error) {
	return 0, f.err
}

func wantCode(t *testing.T, err error, code apperr.Code) {
	t.Helper()
	if !apperr.Is(err, code) {
		t.Fatalf("want %s, got %v", code, err)
	}
}

func canceled(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	return ctx
}

func TestPutGetHeadDelete(t *testing.T) {
	t.Parallel()
	env := testkit.S3(t)
	blobs := env.Blobs()
	bucket := env.Bucket(t, "objects")
	ctx := t.Context()

	const key = "releases/org/a/1.0/a-1.0.jar"
	testkit.NoErr(t, blobs.Put(ctx, bucket, key, strings.NewReader("0123456789"), "application/java-archive"), "put")

	head, err := blobs.Head(ctx, bucket, key)
	testkit.NoErr(t, err, "head")
	if head.Size != 10 || head.ETag == "" || head.ContentType != "application/java-archive" || head.LastModified.IsZero() || head.LastModified.Location().String() != "UTC" {
		t.Fatalf("head: %+v", head)
	}

	body, info, err := blobs.Get(ctx, bucket, key, nil)
	testkit.NoErr(t, err, "get")
	data, err := io.ReadAll(body)
	_ = body.Close()
	testkit.NoErr(t, err, "read")
	if string(data) != "0123456789" || info.Size != 10 || info.ETag != head.ETag || info.ContentType != "application/java-archive" || info.LastModified.IsZero() {
		t.Fatalf("get: %q %+v", data, info)
	}

	ranges := []struct {
		name string
		rng  model.ByteRange
		want string
	}{
		{"bounded", model.ByteRange{Start: 2, End: 5}, "2345"},
		{"open ended", model.ByteRange{Start: 7, End: -1}, "789"},
		{"single byte", model.ByteRange{Start: 0, End: 0}, "0"},
	}
	for _, r := range ranges {
		rng := r.rng
		body, info, err := blobs.Get(ctx, bucket, key, &rng)
		testkit.NoErr(t, err, "range %s", r.name)
		data, err := io.ReadAll(body)
		_ = body.Close()
		testkit.NoErr(t, err, "read range %s", r.name)
		if string(data) != r.want || info.Size != int64(len(r.want)) {
			t.Fatalf("range %s: %q %+v", r.name, data, info)
		}
	}

	_, _, err = blobs.Get(ctx, bucket, key, &model.ByteRange{Start: 100, End: 200})
	wantCode(t, err, apperr.Invalid)

	testkit.NoErr(t, blobs.Put(ctx, bucket, "plain", bytes.NewReader([]byte("x")), ""), "put without content type")
	plain, err := blobs.Head(ctx, bucket, "plain")
	testkit.NoErr(t, err, "head plain")
	if plain.Size != 1 {
		t.Fatalf("plain: %+v", plain)
	}

	testkit.NoErr(t, blobs.Put(ctx, bucket, key, strings.NewReader("replaced"), "text/plain"), "overwrite")
	head, err = blobs.Head(ctx, bucket, key)
	testkit.NoErr(t, err, "head overwritten")
	if head.Size != 8 || head.ContentType != "text/plain" {
		t.Fatalf("overwritten: %+v", head)
	}

	testkit.NoErr(t, blobs.Delete(ctx, bucket, key), "delete")
	_, err = blobs.Head(ctx, bucket, key)
	wantCode(t, err, apperr.NotFound)
	_, _, err = blobs.Get(ctx, bucket, key, nil)
	wantCode(t, err, apperr.NotFound)
	testkit.NoErr(t, blobs.Delete(ctx, bucket, key), "delete missing key")
}

func TestMissingBucket(t *testing.T) {
	t.Parallel()
	env := testkit.S3(t)
	blobs := env.Blobs()
	ctx := t.Context()
	missing := env.Prefix + "absent"

	wantCode(t, blobs.CheckBucket(ctx, missing), apperr.NotFound)
	_, err := blobs.Head(ctx, missing, "k")
	wantCode(t, err, apperr.NotFound)
	_, _, err = blobs.Get(ctx, missing, "k", nil)
	wantCode(t, err, apperr.NotFound)
	testkit.NoErr(t, blobs.Delete(ctx, missing, "k"), "delete in missing bucket")
}

func TestBucketManagement(t *testing.T) {
	t.Parallel()
	env := testkit.S3(t)
	blobs := env.Blobs()
	ctx := t.Context()
	name := env.Prefix + "managed"

	testkit.NoErr(t, blobs.CreateBucket(ctx, name), "create")
	testkit.NoErr(t, blobs.CheckBucket(ctx, name), "check")
	testkit.NoErr(t, blobs.CreateBucket(ctx, name), "create existing")

	if err := blobs.CreateBucket(ctx, "Invalid_Bucket_Name!"); err == nil {
		t.Fatal("expected invalid bucket name error")
	}
}

func TestCanceledContextIsUnavailable(t *testing.T) {
	t.Parallel()
	env := testkit.S3(t)
	blobs := env.Blobs()
	bucket := env.Bucket(t, "cancel")
	ctx := canceled(t)

	_, err := blobs.Head(ctx, bucket, "k")
	wantCode(t, err, apperr.Unavailable)
	_, _, err = blobs.Get(ctx, bucket, "k", nil)
	wantCode(t, err, apperr.Unavailable)
	wantCode(t, blobs.Delete(ctx, bucket, "k"), apperr.Unavailable)
	wantCode(t, blobs.CheckBucket(ctx, bucket), apperr.Unavailable)
	wantCode(t, blobs.CreateBucket(ctx, bucket+"-x"), apperr.Unavailable)
	wantCode(t, blobs.Put(ctx, bucket, "k", strings.NewReader("x"), ""), apperr.Unavailable)
}

func TestPutPropagatesBodyAppErr(t *testing.T) {
	t.Parallel()
	env := testkit.S3(t)
	blobs := env.Blobs()
	bucket := env.Bucket(t, "body")

	tooLarge := apperr.New(apperr.TooLarge, "file exceeds limit")
	err := blobs.Put(t.Context(), bucket, "k", io.MultiReader(strings.NewReader("abc"), failingReader{err: tooLarge}), "")
	wantCode(t, err, apperr.TooLarge)
	_, err = blobs.Head(t.Context(), bucket, "k")
	wantCode(t, err, apperr.NotFound)
}

func TestCopy(t *testing.T) {
	t.Parallel()
	env := testkit.S3(t)
	blobs := env.Blobs()
	bucket := env.Bucket(t, "copy")
	ctx := t.Context()
	testkit.NoErr(t, blobs.Put(ctx, bucket, "a/source file+1.jar", strings.NewReader("payload"), ""), "put")
	testkit.NoErr(t, blobs.Copy(ctx, bucket, "a/source file+1.jar", "b/target.jar"), "copy")
	body, _, err := blobs.Get(ctx, bucket, "b/target.jar", nil)
	testkit.NoErr(t, err, "get copy")
	data, _ := io.ReadAll(body)
	_ = body.Close()
	if string(data) != "payload" {
		t.Fatalf("copied content %q", data)
	}
	wantCode(t, blobs.Copy(ctx, bucket, "missing.jar", "c.jar"), apperr.NotFound)
}

func TestOperationsAreMeasured(t *testing.T) {
	t.Parallel()
	env := testkit.S3(t)
	metrics := obs.NewMetrics()
	blobs := s3store.New(s3store.Options{Endpoint: env.Endpoint, Region: "us-east-1", AccessKey: env.AccessKey, SecretKey: env.SecretKey, Metrics: metrics})
	bucket := env.Bucket(t, "measured")
	ctx := t.Context()
	testkit.NoErr(t, blobs.Put(ctx, bucket, "a", strings.NewReader("a"), ""), "put")
	if _, err := blobs.Head(ctx, bucket, "missing"); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("head missing = %v", err)
	}
	testkit.NoErr(t, blobs.Delete(ctx, bucket, "missing"), "delete missing")
	for _, c := range []struct {
		op, result string
	}{{"put", obs.ResultOK}, {"head", obs.ResultNotFound}, {"delete", obs.ResultOK}} {
		if got := testkit.MetricValue(t, metrics.Registry, "pkg_s3_requests_total", map[string]string{"operation": c.op, "bucket": bucket, "result": c.result}); got != 1 {
			t.Errorf("%s %s count = %v, want 1", c.op, c.result, got)
		}
	}
	if n := testkit.MetricValue(t, metrics.Registry, "pkg_s3_request_duration_seconds", nil); n != 3 {
		t.Errorf("duration samples = %v, want 3", n)
	}
}
