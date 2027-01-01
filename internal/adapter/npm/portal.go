package npm

import (
	"context"
	"errors"
	"io"
	"mime/multipart"
	"strings"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/model"
)

const maxFormField = 256

func (a *Adapter) PortalUpload(ctx context.Context, repo model.Repository, who model.Principal, form *multipart.Reader) (format.UploadResult, error) {
	tag := "latest"
	for {
		part, err := form.NextPart()
		if errors.Is(err, io.EOF) {
			return format.UploadResult{}, apperr.New(apperr.Invalid, "the package tarball is required")
		}
		if err != nil {
			return format.UploadResult{}, apperr.Wrap(apperr.Invalid, "malformed multipart body", err)
		}
		switch part.FormName() {
		case "tag":
			b, err := io.ReadAll(io.LimitReader(part, maxFormField+1))
			_ = part.Close()
			if err != nil || len(b) > maxFormField {
				return format.UploadResult{}, apperr.New(apperr.Invalid, "form field tag is too large")
			}
			if t := strings.TrimSpace(string(b)); t != "" {
				if !ValidTag(t) {
					return format.UploadResult{}, apperr.New(apperr.Invalid, "dist-tag "+strconvQuote(t)+" is not valid")
				}
				tag = t
			}
		case "tarball":
			res, err := a.portalTarball(ctx, repo, who, part, tag)
			_ = part.Close()
			return res, err
		default:
			_ = part.Close()
			return format.UploadResult{}, apperr.New(apperr.Invalid, "unexpected form field "+part.FormName())
		}
	}
}

func (a *Adapter) portalTarball(ctx context.Context, repo model.Repository, who model.Principal, body io.Reader, tag string) (format.UploadResult, error) {
	if repo.Format != model.FormatNpm {
		return format.UploadResult{}, apperr.New(apperr.Invalid, "repository is not an npm repository")
	}
	target, err := a.writeTarget(ctx, repo)
	if err != nil {
		return format.UploadResult{}, err
	}
	f, err := spool(body, tarballLimit(target))
	if err != nil {
		return format.UploadResult{}, err
	}
	defer discard(f)
	manifest, err := readManifest(f)
	if err != nil {
		return format.UploadResult{}, err
	}
	n, version, err := manifestIdentity(manifest)
	if err != nil {
		return format.UploadResult{}, err
	}
	if !a.authz.Can(ctx, who, target, n.TarballPath(version), engine.ActionWrite) {
		return format.UploadResult{}, denied(who)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return format.UploadResult{}, apperr.Wrap(apperr.Internal, "rewind temporary file", err)
	}
	asset, err := a.Release(ctx, target, release{Name: n, Version: version, Manifest: manifest, Tags: []string{tag}, Tarball: f, Actor: who.Name()})
	if err != nil {
		return format.UploadResult{}, err
	}
	return format.UploadResult{Target: target, Assets: []model.Asset{asset}}, nil
}
