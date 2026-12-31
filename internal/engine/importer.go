package engine

import (
	"context"
	"io"
)

type ImportKind string

const (
	ImportFile        ImportKind = "file"
	ImportDerived     ImportKind = "derived"
	ImportUnsupported ImportKind = "unsupported"
)

type ImportRequest struct {
	Repo     Repository
	Path     string
	Body     io.Reader
	Expected Checksums
	Actor    string
}

type ImportResult struct {
	Asset   Asset
	Derived bool
}

type Importer interface {
	Format() Format
	ImportKind(p string) ImportKind
	Import(ctx context.Context, req ImportRequest) (ImportResult, error)
}
