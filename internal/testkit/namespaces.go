package testkit

import (
	"strings"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

type NamespaceRules struct{}

func (NamespaceRules) NormalizeNamespacePrefix(f model.Format, prefix string) (string, error) {
	switch f {
	case model.FormatMaven:
		if strings.Contains(prefix, "..") || strings.ContainsAny(prefix, "/ ") || strings.HasPrefix(prefix, ".") || strings.HasSuffix(prefix, ".") {
			return "", apperr.New(apperr.Invalid, "prefix must be a groupId prefix such as com.company")
		}
		return prefix, nil
	case model.FormatGo:
		if strings.HasPrefix(prefix, "/") || strings.Contains(prefix, "..") {
			return "", apperr.New(apperr.Invalid, "prefix must be a module path prefix")
		}
		return prefix, nil
	}
	return "", apperr.New(apperr.Invalid, "namespaces are not supported for the "+string(f)+" format")
}

func (NamespaceRules) NamespacePathPrefix(f model.Format, prefix string) string {
	if f == model.FormatMaven {
		return strings.ReplaceAll(strings.Trim(prefix, "."), ".", "/") + "/"
	}
	return prefix
}
