package api

import (
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"

	"example.com/packhouse/internal/adapter/gomod"
	"example.com/packhouse/internal/api/gen"
	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/auth"
	"example.com/packhouse/internal/engine"
)

const maxGoModUpload = 16 << 20

func (s *Server) UploadGoModule(w http.ResponseWriter, r *http.Request, name gen.RepositoryName) {
	ctx := r.Context()
	p := s.identity(r).Principal
	repo, err := s.repos.Get(ctx, name)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if repo.Format != engine.FormatGo {
		s.fail(w, r, apperr.New(apperr.Invalid, "repository is not a Go repository"))
		return
	}
	mt, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/form-data" || params["boundary"] == "" {
		s.fail(w, r, apperr.New(apperr.Invalid, "expected multipart/form-data"))
		return
	}
	target, assets, err := s.streamGoUpload(ctx, multipart.NewReader(r.Body, params["boundary"]), repo, p)
	if err != nil {
		s.auth.Audit(ctx, auth.AuditEntry{Actor: p.Name(), RemoteAddr: remoteAddr(r), Action: "upload", Repository: repo.Name, Result: "failure", Details: map[string]any{"error": apperr.MessageOf(err)}})
		s.fail(w, r, err)
		return
	}
	out := gen.UploadResult{Repository: target.Name, Assets: make([]gen.Asset, 0, len(assets))}
	for _, a := range assets {
		out.Assets = append(out.Assets, s.toAsset(target.Name, a))
		s.auth.Audit(ctx, auth.AuditEntry{Actor: p.Name(), RemoteAddr: remoteAddr(r), Action: "upload", Repository: target.Name, Path: a.Path, Result: "success"})
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) streamGoUpload(ctx context.Context, mr *multipart.Reader, repo engine.Repository, p engine.Principal) (engine.Repository, []engine.Asset, error) {
	pub := gomod.Publication{}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return engine.Repository{}, nil, apperr.New(apperr.Invalid, "the module zip file is required")
		}
		if err != nil {
			return engine.Repository{}, nil, apperr.Wrap(apperr.Invalid, "malformed multipart body", err)
		}
		switch part.FormName() {
		case "module", "version":
			b, err := io.ReadAll(io.LimitReader(part, maxFormField+1))
			_ = part.Close()
			if err != nil || len(b) > maxFormField {
				return engine.Repository{}, nil, apperr.New(apperr.Invalid, "form field "+part.FormName()+" is too large")
			}
			if part.FormName() == "module" {
				pub.Module = strings.TrimSpace(string(b))
			} else {
				pub.Version = strings.TrimSpace(string(b))
			}
		case "mod":
			b, err := io.ReadAll(io.LimitReader(part, maxGoModUpload+1))
			_ = part.Close()
			if err != nil {
				return engine.Repository{}, nil, apperr.Wrap(apperr.Invalid, "read go.mod", err)
			}
			if len(b) > maxGoModUpload {
				return engine.Repository{}, nil, apperr.New(apperr.TooLarge, "go.mod is too large")
			}
			pub.Mod = b
		case "zip":
			pub.Zip = part
			target, assets, err := s.gomod.Upload(ctx, repo, p, pub)
			_ = part.Close()
			return target, assets, err
		default:
			_ = part.Close()
			return engine.Repository{}, nil, apperr.New(apperr.Invalid, "unexpected form field "+part.FormName())
		}
	}
}
