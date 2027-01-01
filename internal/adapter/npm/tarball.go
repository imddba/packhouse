package npm

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path"
	"strings"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/engine"
)

const (
	maxPackageJSON  = 8 << 20
	maxManifestScan = 1 << 30
)

var errScanLimit = errors.New("decompressed size limit reached")

type scanLimit struct {
	r    io.Reader
	left int64
}

func (s *scanLimit) Read(p []byte) (int, error) {
	if s.left <= 0 {
		return 0, errScanLimit
	}
	if int64(len(p)) > s.left {
		p = p[:s.left]
	}
	n, err := s.r.Read(p)
	s.left -= int64(n)
	return n, err
}

func readManifest(r io.Reader) (map[string]json.RawMessage, error) {
	return readManifestWithin(r, maxManifestScan)
}

func readManifestWithin(r io.Reader, limit int64) (map[string]json.RawMessage, error) {
	invalid := func(msg string, err error) error {
		if errors.Is(err, errScanLimit) {
			return apperr.Wrap(apperr.TooLarge, "the decompressed tarball is too large", err)
		}
		return apperr.Wrap(apperr.Invalid, "the tarball is not an npm package: "+msg, err)
	}
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, invalid("not gzip compressed", err)
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(&scanLimit{r: gz, left: limit})
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, invalid("package/package.json is missing", nil)
		}
		if err != nil {
			return nil, invalid("malformed tar archive", err)
		}
		name := strings.TrimPrefix(path.Clean("/"+h.Name), "/")
		dir, file := path.Split(name)
		if file != "package.json" || strings.Count(dir, "/") != 1 || h.Typeflag != tar.TypeReg {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(tr, maxPackageJSON+1))
		if err != nil {
			return nil, invalid("unreadable package.json", err)
		}
		if len(data) > maxPackageJSON {
			return nil, apperr.New(apperr.TooLarge, "package.json is too large")
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(data, &m); err != nil || m == nil {
			return nil, invalid("package.json is not a JSON object", err)
		}
		return m, nil
	}
}

func manifestIdentity(m map[string]json.RawMessage) (Name, string, error) {
	var id struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	b, _ := json.Marshal(map[string]json.RawMessage{"name": m["name"], "version": m["version"]})
	_ = json.Unmarshal(b, &id)
	if id.Name == "" || id.Version == "" {
		return Name{}, "", apperr.New(apperr.Invalid, "package.json must have a name and a version")
	}
	n, err := ParseName(id.Name)
	if err != nil {
		return Name{}, "", err
	}
	return n, id.Version, nil
}

type tarballUpload struct {
	Want     Name
	File     string
	Body     io.Reader
	Tags     []string
	Expected engine.Checksums
	Actor    string
	Import   bool
}

func (a *Adapter) publishTarball(ctx context.Context, target engine.Repository, up tarballUpload) (engine.Asset, error) {
	f, err := spool(up.Body, tarballLimit(target))
	if err != nil {
		return engine.Asset{}, err
	}
	defer discard(f)
	manifest, err := readManifest(f)
	if err != nil {
		return engine.Asset{}, err
	}
	n, version, err := manifestIdentity(manifest)
	if err != nil {
		return engine.Asset{}, err
	}
	if up.Want.Full != "" && up.Want.Full != n.Full {
		return engine.Asset{}, apperr.New(apperr.Invalid, "the tarball contains "+n.Full+", not "+up.Want.Full)
	}
	if up.File != "" && up.File != n.TarballName(version) {
		return engine.Asset{}, apperr.New(apperr.Invalid, "the tarball for "+n.Full+"@"+version+" must be named "+n.TarballName(version))
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return engine.Asset{}, apperr.Wrap(apperr.Internal, "rewind temporary file", err)
	}
	return a.Release(ctx, target, release{
		Name: n, Version: version, Manifest: manifest, Tags: up.Tags, Tarball: f,
		Expected: up.Expected, Actor: up.Actor, Import: up.Import,
	})
}
