package gomod

import (
	"context"
	"errors"
	"io"
	"mime/multipart"
	"strings"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/model"
)

const (
	maxFormField   = 4096
	maxPortalGoMod = 16 << 20
)

func (a *Adapter) PortalUpload(ctx context.Context, repo model.Repository, who model.Principal, form *multipart.Reader) (format.UploadResult, error) {
	pub := Publication{}
	for {
		part, err := form.NextPart()
		if errors.Is(err, io.EOF) {
			return format.UploadResult{}, apperr.New(apperr.Invalid, "the module zip file is required")
		}
		if err != nil {
			return format.UploadResult{}, apperr.Wrap(apperr.Invalid, "malformed multipart body", err)
		}
		switch part.FormName() {
		case "module", "version":
			b, err := io.ReadAll(io.LimitReader(part, maxFormField+1))
			_ = part.Close()
			if err != nil || len(b) > maxFormField {
				return format.UploadResult{}, apperr.New(apperr.Invalid, "form field "+part.FormName()+" is too large")
			}
			if part.FormName() == "module" {
				pub.Module = strings.TrimSpace(string(b))
			} else {
				pub.Version = strings.TrimSpace(string(b))
			}
		case "mod":
			b, err := io.ReadAll(io.LimitReader(part, maxPortalGoMod+1))
			_ = part.Close()
			if err != nil {
				return format.UploadResult{}, apperr.Wrap(apperr.Invalid, "read go.mod", err)
			}
			if len(b) > maxPortalGoMod {
				return format.UploadResult{}, apperr.New(apperr.TooLarge, "go.mod is too large")
			}
			pub.Mod = b
		case "zip":
			pub.Zip = part
			target, assets, err := a.Upload(ctx, repo, who, pub)
			_ = part.Close()
			return format.UploadResult{Target: target, Assets: assets}, err
		default:
			_ = part.Close()
			return format.UploadResult{}, apperr.New(apperr.Invalid, "unexpected form field "+part.FormName())
		}
	}
}
