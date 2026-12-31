package engine

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	"example.com/packhouse/internal/clock"
)

type recordingAssetStore struct {
	AssetStore
	calls [][]DownloadCount
	err   error
}

func (s *recordingAssetStore) RecordDownloads(_ context.Context, counts []DownloadCount) error {
	s.calls = append(s.calls, counts)
	return s.err
}

func sortedCounts(cs []DownloadCount) []DownloadCount {
	sort.Slice(cs, func(i, j int) bool { return cs[i].AssetID < cs[j].AssetID })
	return cs
}

func TestDownloadRecorderDrainAggregatesAndResets(t *testing.T) {
	t.Parallel()
	clk := clock.NewFake(unitEpoch)
	d := NewDownloadRecorder(clk)
	d.Record(1, 10)
	d.Record(1, 10)
	d.Record(1, 11)
	clk.Advance(time.Minute)
	got := sortedCounts(d.Drain())
	if len(got) != 2 || got[0].Count != 2 || got[1].Count != 1 || got[0].RepositoryID != 1 {
		t.Fatalf("drain = %+v", got)
	}
	if !got[0].At.Equal(unitEpoch.Add(time.Minute)) {
		t.Fatalf("At = %v", got[0].At)
	}
	if again := d.Drain(); len(again) != 0 {
		t.Fatalf("second drain = %+v", again)
	}
}

func TestDownloadRecorderFlushSkipsEmptyAndRetainsOnFailure(t *testing.T) {
	t.Parallel()
	d := NewDownloadRecorder(clock.NewFake(unitEpoch))
	s := &recordingAssetStore{}
	if err := d.Flush(context.Background(), s); err != nil || len(s.calls) != 0 {
		t.Fatalf("empty flush: err=%v calls=%d", err, len(s.calls))
	}
	d.Record(2, 20)
	s.err = errors.New("db down")
	if err := d.Flush(context.Background(), s); !errors.Is(err, s.err) {
		t.Fatalf("flush error = %v", err)
	}
	d.Record(2, 20)
	s.err = nil
	if err := d.Flush(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	last := s.calls[len(s.calls)-1]
	if len(last) != 1 || last[0].Count != 2 || last[0].AssetID != 20 {
		t.Fatalf("retried flush = %+v", last)
	}
	if err := d.Flush(context.Background(), s); err != nil || len(s.calls) != 2 {
		t.Fatalf("flush after success: err=%v calls=%d", err, len(s.calls))
	}
}
