package engine

import (
	"context"
	"io"
	"sync"

	"example.com/packhouse/internal/apperr"
)

const maxPendingFills = 10000

type CacheFill struct {
	RepositoryID int64
	EntryID      int64
	Path         string
}

type FillRecorder struct {
	mu      sync.Mutex
	pending map[fillKey]string
	limit   int
	dropped int
}

type fillKey struct {
	repo  int64
	entry int64
}

func NewFillRecorder(limit int) *FillRecorder {
	return &FillRecorder{pending: map[fillKey]string{}, limit: limit}
}

func (f *FillRecorder) Record(repoID, entryID int64, p string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := fillKey{repoID, entryID}
	if _, ok := f.pending[k]; !ok && len(f.pending) >= f.limit {
		f.dropped++
		return
	}
	f.pending[k] = p
}

func (f *FillRecorder) Drain() ([]CacheFill, int) {
	f.mu.Lock()
	pending, dropped := f.pending, f.dropped
	f.pending, f.dropped = map[fillKey]string{}, 0
	f.mu.Unlock()
	out := make([]CacheFill, 0, len(pending))
	for k, p := range pending {
		out = append(out, CacheFill{RepositoryID: k.repo, EntryID: k.entry, Path: p})
	}
	return out, dropped
}

func (e *Engine) CacheFills() *FillRecorder {
	return e.fills
}

func (e *Engine) FindStoredFile(ctx context.Context, repo Repository, p string) (Asset, error) {
	if repo.Type != TypeProxy {
		return e.FindVisibleAsset(ctx, repo, p)
	}
	entry, err := e.store.FindProxyEntry(ctx, repo.ID, p)
	if err != nil {
		return Asset{}, err
	}
	if entry.FetchedAt.IsZero() || entry.Negative {
		return Asset{}, apperr.New(apperr.NotFound, "file not cached")
	}
	return CachedAsset(entry), nil
}

func CachedAsset(e ProxyEntry) Asset {
	return Asset{
		RepositoryID: e.RepositoryID, ID: e.ID, Path: e.Path, Size: e.Size, ContentType: e.ContentType,
		Checksums: Checksums{SHA256: e.SHA256, SHA1: e.SHA1}, Status: AssetVisible,
		DownloadCount: e.Downloads, LastDownloadedAt: e.LastDownload, CreatedAt: e.FetchedAt, UpdatedAt: e.FetchedAt,
	}
}

func (e *Engine) ReadStored(ctx context.Context, repo Repository, p string, limit int64) ([]byte, error) {
	a, err := e.FindStoredFile(ctx, repo, p)
	if err != nil {
		return nil, err
	}
	body, err := e.OpenAsset(ctx, repo, a)
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, apperr.Wrap(apperr.Unavailable, "storage read failed", err)
	}
	if int64(len(data)) > limit {
		return nil, apperr.New(apperr.TooLarge, "stored file is larger than expected")
	}
	return data, nil
}
