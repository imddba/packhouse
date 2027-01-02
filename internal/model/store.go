package model

import "time"

type CommitAsset struct {
	Asset       Asset
	Coordinates *Coordinates
	Directories []string
	ReusePurged bool
	Now         time.Time
}

type CachedFile struct {
	RepositoryID int64
	EntryID      int64
	Coordinates  Coordinates
	Actor        string
	At           time.Time
}

type DownloadCount struct {
	RepositoryID int64
	AssetID      int64
	Count        int64
	At           time.Time
}

type SearchSort string

const (
	SortRelevance SearchSort = ""
	SortDownloads SearchSort = "downloads"
)

type SearchQuery struct {
	Text         string
	Repositories []int64
	Proxies      []int64
	Checksum     string
	Namespace    string
	Name         string
	Sort         SearchSort
	Cursor       string
	Limit        int
}

type ObjectInfo struct {
	Size         int64
	ETag         string
	ContentType  string
	LastModified time.Time
}

type ByteRange struct {
	Start int64
	End   int64
}

type ListedObject struct {
	Key          string
	Size         int64
	LastModified time.Time
}

type ObjectPage struct {
	Objects   []ListedObject
	Truncated bool
}
