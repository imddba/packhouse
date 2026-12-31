package model

import (
	"strings"
	"time"
)

type NamespaceStatus string

const (
	NamespacePending  NamespaceStatus = "pending"
	NamespaceApproved NamespaceStatus = "approved"
)

type Namespace struct {
	ID          int64
	Format      Format
	Prefix      string
	OwnerGroup  string
	Status      NamespaceStatus
	RequestedBy string
	ReviewedBy  string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type NamespaceFilter struct {
	Status NamespaceStatus
	Format Format
}

func NamespacePathPrefix(f Format, prefix string) string {
	if prefix == "" {
		return ""
	}
	switch f {
	case FormatMaven:
		return strings.ReplaceAll(strings.Trim(prefix, "."), ".", "/") + "/"
	case FormatGo:
		return escapeGoPath(prefix)
	}
	return ""
}

func (n Namespace) PathPrefix() string {
	return NamespacePathPrefix(n.Format, n.Prefix)
}

func (n Namespace) Covers(f Format, path string) bool {
	if n.Status != NamespaceApproved || n.Format != f {
		return false
	}
	pp := n.PathPrefix()
	return pp != "" && strings.HasPrefix(path, pp)
}

func escapeGoPath(p string) string {
	var b strings.Builder
	for _, r := range p {
		if 'A' <= r && r <= 'Z' {
			b.WriteByte('!')
			b.WriteRune(r + 'a' - 'A')
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
