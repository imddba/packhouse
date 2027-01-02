package downloads

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"time"
)

var ErrNotFound = errors.New("download not found")

var namePattern = regexp.MustCompile(`^packhouse-(linux|darwin|windows)-(amd64|arm64)(\.exe)?$`)

type File struct {
	Name    string
	OS      string
	Arch    string
	Size    int64
	ModTime time.Time
	path    string
}

type Catalog struct {
	dir  string
	self string
}

func New(dir, self string) *Catalog {
	return &Catalog{dir: dir, self: self}
}

func Name(goos, goarch string) string {
	n := "packhouse-" + goos + "-" + goarch
	if goos == "windows" {
		n += ".exe"
	}
	return n
}

func SelfName() string {
	return Name(runtime.GOOS, runtime.GOARCH)
}

func (c *Catalog) List() []File {
	if c == nil {
		return nil
	}
	byName := map[string]File{}
	if c.dir != "" {
		entries, _ := os.ReadDir(c.dir)
		for _, e := range entries {
			if f, ok := stat(filepath.Join(c.dir, e.Name()), e.Name()); ok {
				byName[f.Name] = f
			}
		}
	}
	if c.self != "" {
		if f, ok := stat(c.self, SelfName()); ok {
			byName[f.Name] = f
		}
	}
	out := make([]File, 0, len(byName))
	for _, f := range byName {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (c *Catalog) Open(name string) (*os.File, File, error) {
	for _, f := range c.List() {
		if f.Name != name {
			continue
		}
		r, err := os.Open(filepath.Clean(f.path))
		if err != nil {
			return nil, File{}, err
		}
		return r, f, nil
	}
	return nil, File{}, ErrNotFound
}

func stat(path, name string) (File, bool) {
	m := namePattern.FindStringSubmatch(name)
	if m == nil || Name(m[1], m[2]) != name {
		return File{}, false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return File{}, false
	}
	return File{Name: name, OS: m[1], Arch: m[2], Size: info.Size(), ModTime: info.ModTime().UTC(), path: path}, true
}
