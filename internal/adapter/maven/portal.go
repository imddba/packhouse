package maven

import (
	"context"
	"errors"
	"io"
	"mime/multipart"
	"strconv"
	"strings"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/format"
	"example.com/packhouse/internal/model"
)

const maxFormField = 4096

func (a *Adapter) PortalUpload(ctx context.Context, repo model.Repository, who model.Principal, form *multipart.Reader) (format.UploadResult, error) {
	fields := map[string]string{}
	var classifiers, extensions []string
	var session *UploadSession
	fileIndex := 0
	for {
		part, err := form.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return format.UploadResult{}, apperr.Wrap(apperr.Invalid, "malformed multipart body", err)
		}
		name := part.FormName()
		if part.FileName() == "" {
			b, err := io.ReadAll(io.LimitReader(part, maxFormField+1))
			_ = part.Close()
			if err != nil || len(b) > maxFormField {
				return format.UploadResult{}, apperr.New(apperr.Invalid, "form field "+name+" is too large")
			}
			switch name {
			case "classifiers":
				classifiers = append(classifiers, string(b))
			case "extensions":
				extensions = append(extensions, string(b))
			default:
				fields[name] = string(b)
			}
			continue
		}
		if name != "files" {
			_ = part.Close()
			return format.UploadResult{}, apperr.New(apperr.Invalid, "unexpected file field "+name)
		}
		if session == nil {
			gen, _ := strconv.ParseBool(fields["generate_pom"])
			session, err = a.BeginUpload(ctx, repo, who, UploadCoordinates{
				GroupID: strings.TrimSpace(fields["group_id"]), ArtifactID: strings.TrimSpace(fields["artifact_id"]),
				Version: strings.TrimSpace(fields["version"]), Packaging: strings.TrimSpace(fields["packaging"]), GeneratePOM: gen,
			})
			if err != nil {
				_ = part.Close()
				return format.UploadResult{}, err
			}
		}
		classifier, ext := "", ""
		if fileIndex < len(classifiers) {
			classifier = classifiers[fileIndex]
		}
		if fileIndex < len(extensions) {
			ext = extensions[fileIndex]
		}
		if ext == "" {
			ext = guessExtension(part.FileName())
		}
		_, err = session.Add(ctx, classifier, ext, part)
		_ = part.Close()
		if err != nil {
			return format.UploadResult{}, err
		}
		fileIndex++
	}
	if session == nil {
		return format.UploadResult{}, apperr.New(apperr.Invalid, "at least one file is required")
	}
	assets, err := session.Finish(ctx)
	return format.UploadResult{Target: session.Target(), Assets: assets}, err
}

func guessExtension(filename string) string {
	for _, compound := range []string{".tar.gz", ".tar.bz2", ".tar.xz"} {
		if strings.HasSuffix(filename, compound) {
			return compound[1:]
		}
	}
	if i := strings.LastIndex(filename, "."); i >= 0 && i < len(filename)-1 {
		return filename[i+1:]
	}
	return ""
}
