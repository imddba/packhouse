package engine

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"testing/iotest"
)

func rangeOver(data []byte) RangeOpener {
	return func(_ context.Context, rng ByteRange) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(data[rng.Start : rng.End+1])), nil
	}
}

func TestBlockReaderReadsAcrossBlocksAndCaches(t *testing.T) {
	data := make([]byte, readerBlockSize*3+100)
	for i := range data {
		data[i] = byte(i * 7)
	}
	r := NewBlockReader(context.Background(), int64(len(data)), rangeOver(data))
	if r.Size() != int64(len(data)) {
		t.Fatalf("size = %d", r.Size())
	}
	buf := make([]byte, 1000)
	off := int64(readerBlockSize - 500)
	if n, err := r.ReadAt(buf, off); n != len(buf) || err != nil {
		t.Fatalf("ReadAt = %d, %v", n, err)
	}
	if !bytes.Equal(buf, data[off:off+1000]) {
		t.Fatal("ReadAt across a block boundary returned the wrong bytes")
	}
	if _, err := r.ReadAt(buf[:10], off+20); err != nil || r.Reads() != 2 {
		t.Fatalf("cached read made %d requests, err %v", r.Reads(), err)
	}
	tail := make([]byte, 200)
	n, err := r.ReadAt(tail, int64(len(data)-100))
	if n != 100 || !errors.Is(err, io.EOF) || !bytes.Equal(tail[:100], data[len(data)-100:]) {
		t.Fatalf("tail read = %d, %v", n, err)
	}
	if n, err := r.ReadAt(tail, int64(len(data))); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("read past the end = %d, %v", n, err)
	}
	if _, err := r.ReadAt(tail, -1); err == nil {
		t.Fatal("negative offsets must fail")
	}
}

func TestBlockReaderEvictsOldBlocks(t *testing.T) {
	data := make([]byte, readerBlockSize*(readerBlocks+2))
	r := NewBlockReader(context.Background(), int64(len(data)), rangeOver(data))
	one := make([]byte, 1)
	for i := range readerBlocks + 1 {
		if _, err := r.ReadAt(one, int64(i*readerBlockSize)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.ReadAt(one, 0); err != nil || r.Reads() != readerBlocks+2 {
		t.Fatalf("evicted block was not read again: %d requests, err %v", r.Reads(), err)
	}
}

func TestBlockReaderReportsShortAndFailedReads(t *testing.T) {
	boom := errors.New("boom")
	failing := NewBlockReader(context.Background(), 10, func(context.Context, ByteRange) (io.ReadCloser, error) { return nil, boom })
	if _, err := failing.ReadAt(make([]byte, 4), 0); !errors.Is(err, boom) {
		t.Fatalf("open error = %v", err)
	}
	short := NewBlockReader(context.Background(), 10, func(context.Context, ByteRange) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader([]byte("abc"))), nil
	})
	if _, err := short.ReadAt(make([]byte, 4), 0); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("short body error = %v", err)
	}
	broken := NewBlockReader(context.Background(), 10, func(context.Context, ByteRange) (io.ReadCloser, error) {
		return io.NopCloser(io.MultiReader(bytes.NewReader([]byte("ab")), iotest.ErrReader(boom))), nil
	})
	if _, err := broken.ReadAt(make([]byte, 4), 0); !errors.Is(err, boom) {
		t.Fatalf("body error = %v", err)
	}
}
