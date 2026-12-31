package engine

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/clock"
)

func bareEngine() *Engine {
	return New(Options{Clock: clock.NewFake(unitEpoch), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), NodeID: "unit"})
}

func TestNewWiresDefaults(t *testing.T) {
	t.Parallel()
	e := bareEngine()
	if e.upstreams == nil || e.Downloads() == nil || e.Clock() == nil || e.Store() != nil {
		t.Fatal("New must build upstreams and a download recorder")
	}
}

func TestPutValidatesBeforeTouchingStorage(t *testing.T) {
	t.Parallel()
	e := bareEngine()
	hosted := Repository{ID: 1, Type: TypeHosted, Config: RepoConfig{WritePolicy: WriteDenyRedeploy, AllowedNames: []string{"com.example.*"}}}
	cases := []struct {
		name string
		req  PutRequest
		code apperr.Code
	}{
		{"proxy", PutRequest{Repo: Repository{Type: TypeProxy}, Path: "a"}, apperr.MethodNotAllowed},
		{"group", PutRequest{Repo: Repository{Type: TypeGroup}, Path: "a"}, apperr.MethodNotAllowed},
		{"read-only", PutRequest{Repo: Repository{Type: TypeHosted, Config: RepoConfig{WritePolicy: WriteReadOnly}}, Path: "a"}, apperr.Forbidden},
		{"traversal", PutRequest{Repo: hosted, Path: "a/../b"}, apperr.Invalid},
		{"empty", PutRequest{Repo: hosted, Path: "/"}, apperr.Invalid},
		{"directory", PutRequest{Repo: hosted, Path: "a/b/"}, apperr.Invalid},
		{"disallowed-name", PutRequest{Repo: hosted, Path: "org/x/1/x.jar", Coordinates: &Coordinates{Package: "org.x"}}, apperr.Forbidden},
	}
	for _, c := range cases {
		if _, err := e.Put(context.Background(), c.req); !apperr.Is(err, c.code) {
			t.Fatalf("%s: error = %v, want %s", c.name, err, c.code)
		}
	}
}

func TestOpenRejectsUnknownTypesAndNonProxyRepos(t *testing.T) {
	t.Parallel()
	e := bareEngine()
	if _, err := e.Open(context.Background(), Repository{Type: "mystery"}, nil, "a", OpenOptions{}); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("unknown type error = %v", err)
	}
	if _, err := e.OpenProxy(context.Background(), Repository{Type: TypeHosted}, "a", ProxyOptions{}); !apperr.Is(err, apperr.Invalid) {
		t.Fatalf("non-proxy error = %v", err)
	}
}

func TestOpenGroupSkipsIneligibleMembers(t *testing.T) {
	t.Parallel()
	e := bareEngine()
	members := []Repository{
		{ID: 1, Name: "nested", Type: TypeGroup},
		{ID: 2, Name: "proxy", Type: TypeProxy},
		{ID: 3, Name: "hidden", Type: TypeHosted},
	}
	var asked []string
	opt := OpenOptions{SkipProxy: true, CanRead: func(r Repository) bool {
		asked = append(asked, r.Name)
		return false
	}}
	_, err := e.Open(context.Background(), Repository{Type: TypeGroup}, members, "a", opt)
	if !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("error = %v, want not found", err)
	}
	if len(asked) != 1 || asked[0] != "hidden" {
		t.Fatalf("CanRead consulted for %v", asked)
	}
}

func TestProxyOptionsBindsMemberToExpected(t *testing.T) {
	t.Parallel()
	e := bareEngine()
	member := Repository{ID: 5, Name: "m"}
	if po := e.proxyOptions(member, OpenOptions{}); po.Expected != nil {
		t.Fatal("no expected function must stay nil")
	}
	var seen Repository
	po := e.proxyOptions(member, OpenOptions{Mutable: true, Range: &ByteRange{Start: 1, End: 2}, Expected: func(_ context.Context, r Repository) (Checksums, error) {
		seen = r
		return Checksums{SHA1: "x"}, nil
	}})
	sums, err := po.Expected(context.Background())
	if err != nil || sums.SHA1 != "x" || seen.ID != 5 || !po.Mutable || po.Range.End != 2 {
		t.Fatalf("proxy options = %+v sums=%+v err=%v seen=%+v", po, sums, err, seen)
	}
}

type scriptedSink struct {
	beginErr error
	writeErr error
	info     ObjectInfo
	buf      bytes.Buffer
	writes   int
	aborted  bool
}

func (s *scriptedSink) Begin(info ObjectInfo) error {
	s.info = info
	return s.beginErr
}

func (s *scriptedSink) Write(p []byte) error {
	s.writes++
	if s.writeErr != nil {
		return s.writeErr
	}
	s.buf.Write(p)
	return nil
}

func (s *scriptedSink) Abort() { s.aborted = true }

func TestHeldSinkHoldsBackFinalChunkUntilFinish(t *testing.T) {
	t.Parallel()
	data := bytes.Repeat([]byte("0123456789abcdef"), holdBackSize/8)
	sink := &scriptedSink{}
	h := &heldSink{sink: sink}
	var dst bytes.Buffer
	if err := h.pump(bytes.NewReader(data), &dst, ObjectInfo{Size: int64(len(data))}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(dst.Bytes(), data) {
		t.Fatal("destination must receive every byte")
	}
	if sink.buf.Len() >= len(data) {
		t.Fatal("final chunk must be held back before finish")
	}
	h.finish()
	if !bytes.Equal(sink.buf.Bytes(), data) || !h.started() || sink.info.Size != int64(len(data)) {
		t.Fatalf("sink received %d of %d bytes", sink.buf.Len(), len(data))
	}
	h.abort()
	if !sink.aborted {
		t.Fatal("abort after begin must reach the sink")
	}
}

func TestHeldSinkStopsWritingAfterClientFailure(t *testing.T) {
	t.Parallel()
	data := bytes.Repeat([]byte("x"), holdBackSize*3)
	failing := &scriptedSink{writeErr: errors.New("client gone")}
	h := &heldSink{sink: failing}
	if err := h.pump(bytes.NewReader(data), io.Discard, ObjectInfo{}); err != nil {
		t.Fatal(err)
	}
	h.finish()
	if failing.writes != 1 {
		t.Fatalf("writes after failure = %d, want 1", failing.writes)
	}
	refused := &scriptedSink{beginErr: errors.New("refused")}
	h = &heldSink{sink: refused}
	if err := h.pump(bytes.NewReader(data), io.Discard, ObjectInfo{}); err != nil {
		t.Fatal(err)
	}
	h.finish()
	if refused.writes != 0 {
		t.Fatalf("writes after refused begin = %d", refused.writes)
	}
	small := &scriptedSink{writeErr: errors.New("client gone")}
	h = &heldSink{sink: small}
	if err := h.pump(strings.NewReader("tiny"), io.Discard, ObjectInfo{}); err != nil {
		t.Fatal(err)
	}
	h.finish()
	if small.writes != 1 || h.clientOK {
		t.Fatalf("finish write failure: writes=%d clientOK=%v", small.writes, h.clientOK)
	}
}

type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }

func TestHeldSinkPumpReportsReadAndWriteErrors(t *testing.T) {
	t.Parallel()
	readErr := errors.New("read failed")
	var nilSink *heldSink
	if err := nilSink.pump(io.MultiReader(strings.NewReader("ab"), errReader{readErr}), io.Discard, ObjectInfo{}); !errors.Is(err, readErr) {
		t.Fatalf("read error = %v", err)
	}
	writeErr := errors.New("write failed")
	if err := nilSink.pump(strings.NewReader("ab"), failingWriter{writeErr}, ObjectInfo{}); !errors.Is(err, writeErr) {
		t.Fatalf("write error = %v", err)
	}
	nilSink.finish()
	nilSink.abort()
	if nilSink.started() {
		t.Fatal("nil sink never starts")
	}
	unstarted := &heldSink{sink: &scriptedSink{}}
	unstarted.abort()
	if unstarted.sink.(*scriptedSink).aborted {
		t.Fatal("abort before begin must not reach the sink")
	}
}

func TestAnonymousPrincipal(t *testing.T) {
	t.Parallel()
	if p := Anonymous(); !p.Anonymous || p.Name() != "anonymous" {
		t.Fatalf("Anonymous() = %+v", p)
	}
}
