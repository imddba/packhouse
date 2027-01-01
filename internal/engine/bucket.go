package engine

const (
	CacheBucket    = "cache"
	MetadataBucket = "meta"
)

func BucketName(prefix string, format Format, typ RepoType) string {
	switch typ {
	case TypeHosted:
		return prefix + string(format) + "-hosted"
	case TypeProxy:
		return prefix + CacheBucket
	}
	return ""
}
