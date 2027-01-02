package pkgmeta

import (
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
)

const bundledPattern = `/api/v1/components/[0-9]+/versions/[^/?#]+/files\?path=[^#&]+$`

var bundledURL = regexp.MustCompile(`^` + bundledPattern)

var bundledImages = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".svg":  "image/svg+xml",
}

var bundledText = map[string]bool{
	"": true, ".md": true, ".markdown": true, ".txt": true, ".rst": true, ".go": true, ".mod": true, ".sum": true,
	".yaml": true, ".yml": true, ".json": true, ".toml": true, ".proto": true, ".sh": true, ".sql": true, ".csv": true,
}

func BundledFileURL(componentID int64, version, name string) string {
	return "/api/v1/components/" + strconv.FormatInt(componentID, 10) + "/versions/" + url.PathEscape(version) + "/files?path=" + url.QueryEscape(name)
}

func BundledImage(name string) bool {
	_, ok := bundledImages[strings.ToLower(path.Ext(name))]
	return ok
}

func BundledFileType(name string) (contentType string, inline bool) {
	ext := strings.ToLower(path.Ext(name))
	if ct, ok := bundledImages[ext]; ok {
		return ct, true
	}
	if bundledText[ext] {
		return "text/plain; charset=utf-8", true
	}
	return "application/octet-stream", false
}
