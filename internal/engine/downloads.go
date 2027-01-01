package engine

import (
	"context"
	"sync"

	"example.com/packhouse/internal/clock"
)

type downloadKey struct {
	repo  int64
	asset int64
}

type DownloadRecorder struct {
	mu     sync.Mutex
	clock  clock.Clock
	counts map[downloadKey]int64
}

func NewDownloadRecorder(c clock.Clock) *DownloadRecorder {
	return &DownloadRecorder{clock: c, counts: map[downloadKey]int64{}}
}

func (d *DownloadRecorder) Record(repoID, assetID int64) {
	d.mu.Lock()
	d.counts[downloadKey{repoID, assetID}]++
	d.mu.Unlock()
}

func (d *DownloadRecorder) Drain() []DownloadCount {
	d.mu.Lock()
	pending := d.counts
	d.counts = map[downloadKey]int64{}
	d.mu.Unlock()
	now := d.clock.Now()
	out := make([]DownloadCount, 0, len(pending))
	for k, n := range pending {
		out = append(out, DownloadCount{RepositoryID: k.repo, AssetID: k.asset, Count: n, At: now})
	}
	return out
}

func (d *DownloadRecorder) Flush(ctx context.Context, s AssetStore) error {
	return d.FlushTo(ctx, s.RecordDownloads)
}

func (d *DownloadRecorder) FlushTo(ctx context.Context, write func(context.Context, []DownloadCount) error) error {
	counts := d.Drain()
	if len(counts) == 0 {
		return nil
	}
	if err := write(ctx, counts); err != nil {
		d.mu.Lock()
		for _, c := range counts {
			d.counts[downloadKey{c.RepositoryID, c.AssetID}] += c.Count
		}
		d.mu.Unlock()
		return err
	}
	return nil
}
