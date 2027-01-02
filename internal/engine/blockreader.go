package engine

import (
	"context"
	"errors"
	"io"
	"sync"
)

const (
	readerBlockSize = 256 << 10
	readerBlocks    = 8
)

type RangeOpener func(ctx context.Context, rng ByteRange) (io.ReadCloser, error)

type BlockReader struct {
	ctx    context.Context
	size   int64
	open   RangeOpener
	mu     sync.Mutex
	blocks map[int64][]byte
	order  []int64
	reads  int
}

func NewBlockReader(ctx context.Context, size int64, open RangeOpener) *BlockReader {
	return &BlockReader{ctx: ctx, size: size, open: open, blocks: map[int64][]byte{}}
}

func (e *Engine) AssetReaderAt(ctx context.Context, repo Repository, a Asset) *BlockReader {
	return NewBlockReader(ctx, a.Size, func(ctx context.Context, rng ByteRange) (io.ReadCloser, error) {
		body, _, err := e.blobs.Get(ctx, repo.Bucket, repo.ObjectKey(a.Path), &rng)
		return body, err
	})
}

func (r *BlockReader) Size() int64 { return r.size }

func (r *BlockReader) Reads() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reads
}

func (r *BlockReader) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("negative offset")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for n < len(p) && off < r.size {
		idx := off / readerBlockSize
		b, err := r.block(idx)
		if err != nil {
			return n, err
		}
		c := copy(p[n:], b[off-idx*readerBlockSize:])
		n += c
		off += int64(c)
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func (r *BlockReader) block(idx int64) ([]byte, error) {
	if b, ok := r.blocks[idx]; ok {
		return b, nil
	}
	start := idx * readerBlockSize
	end := min(start+readerBlockSize, r.size)
	body, err := r.open(r.ctx, ByteRange{Start: start, End: end - 1})
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	r.reads++
	b, err := io.ReadAll(io.LimitReader(body, end-start))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) != end-start {
		return nil, io.ErrUnexpectedEOF
	}
	if len(r.order) == readerBlocks {
		delete(r.blocks, r.order[0])
		r.order = r.order[1:]
	}
	r.blocks[idx] = b
	r.order = append(r.order, idx)
	return b, nil
}
