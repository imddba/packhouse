package sqlstore

import (
	"context"
	"strconv"
	"strings"
	"time"
	"unicode"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
)

const (
	fulltextIndex = "ft_package_name"
	keywordRank   = 3
)

type searchCursor struct {
	rank      int
	updatedAt time.Time
	downloads int64
	id        int64
}

func (c searchCursor) encode(sort model.SearchSort) string {
	if sort == model.SortDownloads {
		return encodeCursor("d|" + strconv.FormatInt(c.downloads, 10) + "|" + strconv.FormatInt(c.id, 10))
	}
	return encodeCursor("r|" + strconv.Itoa(c.rank) + "|" + strconv.FormatInt(c.updatedAt.UnixMicro(), 10) + "|" + strconv.FormatInt(c.id, 10))
}

func parseSearchCursor(raw string, sort model.SearchSort) (*searchCursor, error) {
	if raw == "" {
		return nil, nil
	}
	s, err := decodeCursor(raw)
	if err != nil {
		return nil, err
	}
	invalid := apperr.New(apperr.Invalid, "invalid cursor")
	parts := strings.Split(s, "|")
	nums := make([]int64, 0, 3)
	for _, p := range parts[1:] {
		n, err := strconv.ParseInt(p, 10, 64)
		if err != nil {
			return nil, invalid
		}
		nums = append(nums, n)
	}
	switch {
	case sort == model.SortDownloads && parts[0] == "d" && len(nums) == 2:
		return &searchCursor{downloads: nums[0], id: nums[1]}, nil
	case sort != model.SortDownloads && parts[0] == "r" && len(nums) == 3:
		return &searchCursor{rank: int(nums[0]), updatedAt: time.UnixMicro(nums[1]).UTC(), id: nums[2]}, nil
	}
	return nil, invalid
}

func (s *Store) hasFulltext(ctx context.Context) (bool, int) {
	if s.driver != MySQL {
		return false, 0
	}
	s.fulltextOnce.Do(func() {
		var n int64
		err := s.db.WithContext(ctx).Raw(`SELECT count(*) FROM information_schema.statistics
			WHERE table_schema = DATABASE() AND table_name = 'package' AND index_name = ?`, fulltextIndex).Scan(&n).Error
		if err != nil || n == 0 {
			return
		}
		var size int
		if err := s.db.WithContext(ctx).Raw(`SELECT @@ngram_token_size`).Scan(&size).Error; err != nil || size <= 0 {
			return
		}
		s.fulltext, s.ngramSize = true, size
	})
	return s.fulltext, s.ngramSize
}

func fulltextTerms(q string, size int) string {
	var terms []string
	for _, run := range strings.FieldsFunc(q, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if len([]rune(run)) >= size {
			terms = append(terms, `+"`+run+`"`)
		}
	}
	return strings.Join(terms, " ")
}

func (s *Store) SearchPackages(ctx context.Context, q model.SearchQuery) (model.Page[model.PackageSummary], error) {
	limit := clampLimit(q.Limit, 50, 200)
	cursor, err := parseSearchCursor(q.Cursor, q.Sort)
	if err != nil {
		return model.Page[model.PackageSummary]{}, err
	}
	if q.Repositories != nil && len(q.Repositories) == 0 {
		return model.Page[model.PackageSummary]{}, nil
	}
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	text := strings.ToLower(strings.TrimSpace(q.Text))
	rank, rankArgs := "0", []any{}
	if text != "" {
		esc := likeEscaper.Replace(text)
		rank = `CASE WHEN p.name_lower = ? OR p.name_lower LIKE ?` + likeEscape + ` OR p.name_lower LIKE ?` + likeEscape + ` THEN 0
			WHEN p.name_lower LIKE ?` + likeEscape + ` OR p.name_lower LIKE ?` + likeEscape + ` OR p.name_lower LIKE ?` + likeEscape + ` THEN 1 ELSE 2 END`
		rankArgs = []any{text, "%:" + esc, "%/" + esc, esc + "%", "%:" + esc + "%", "%/" + esc + "%"}
	}
	inner := s.searchBranch(q, "p.id, p.updated_at, p.download_count, "+rank+" AS rnk", rankArgs...)
	if text != "" {
		inner = inner.Where(`p.name_lower LIKE ?`+likeEscape, likeContains(text))
		if ok, size := s.hasFulltext(ctx); ok {
			if terms := fulltextTerms(text, size); terms != "" {
				inner = inner.Where(`MATCH (p.name_lower) AGAINST (? IN BOOLEAN MODE)`, terms)
			}
		}
		if len([]rune(text)) <= maxKeyword {
			byKeyword := s.searchBranch(q, "p.id, p.updated_at, p.download_count, "+strconv.Itoa(keywordRank)+" AS rnk").
				Where("p.id IN (SELECT k.package_id FROM version_keyword k WHERE k.keyword = ?)", text).
				Where(`p.name_lower NOT LIKE ?`+likeEscape, likeContains(text))
			inner = s.db.Raw("? UNION ALL ?", inner, byKeyword)
		}
	}
	outer := s.db.WithContext(ctx).Table("(?) s", inner).Select("s.id, s.updated_at, s.download_count, s.rnk")
	order := "s.rnk, s.updated_at DESC, s.id DESC"
	if q.Sort == model.SortDownloads {
		order = "s.download_count DESC, s.id DESC"
		if cursor != nil {
			outer = outer.Where("s.download_count < ? OR (s.download_count = ? AND s.id < ?)", cursor.downloads, cursor.downloads, cursor.id)
		}
	} else if cursor != nil {
		outer = outer.Where("s.rnk > ? OR (s.rnk = ? AND s.updated_at < ?) OR (s.rnk = ? AND s.updated_at = ? AND s.id < ?)",
			cursor.rank, cursor.rank, cursor.updatedAt, cursor.rank, cursor.updatedAt, cursor.id)
	}
	type keyRow struct {
		ID            int64
		UpdatedAt     time.Time
		DownloadCount int64
		Rnk           int
	}
	var keys []keyRow
	if err := outer.Order(order).Limit(limit + 1).Scan(&keys).Error; err != nil {
		return model.Page[model.PackageSummary]{}, translate(err, "package")
	}
	page := model.Page[model.PackageSummary]{}
	if len(keys) > limit {
		last := keys[limit-1]
		page.NextCursor = searchCursor{rank: last.Rnk, updatedAt: last.UpdatedAt, downloads: last.DownloadCount, id: last.ID}.encode(q.Sort)
		keys = keys[:limit]
	}
	if len(keys) == 0 {
		return page, nil
	}
	ids := make([]int64, 0, len(keys))
	for _, k := range keys {
		ids = append(ids, k.ID)
	}
	byID, err := s.packageSummaries(s.db.WithContext(ctx), ids, false)
	if err != nil {
		return model.Page[model.PackageSummary]{}, err
	}
	for _, id := range ids {
		if sum, ok := byID[id]; ok {
			page.Items = append(page.Items, sum)
		}
	}
	return page, nil
}

func (s *Store) searchBranch(q model.SearchQuery, columns string, args ...any) *gorm.DB {
	db := s.db.Table("package p").Select(columns, args...).
		Where("EXISTS (SELECT " + s.driver.pick("", "/*+ NO_SEMIJOIN() */ ") + "1 FROM asset a WHERE a.package_id = p.id AND a.status = 'visible')")
	if q.Checksum != "" {
		db = db.Where("EXISTS (SELECT 1 FROM asset a WHERE a.package_id = p.id AND a.status = 'visible' AND (a.sha256 = ? OR a.sha1 = ?))", q.Checksum, q.Checksum)
	}
	if q.Repositories != nil {
		db = db.Where("p.repository_id IN ?", q.Repositories)
	}
	if q.Namespace != "" {
		db = db.Where("p.namespace = ?", q.Namespace)
	}
	if name := strings.ToLower(q.Name); name != "" {
		esc := likeEscaper.Replace(name)
		db = db.Where(`(p.name_lower = ? OR p.name_lower LIKE ?`+likeEscape+` OR p.name_lower LIKE ?`+likeEscape+`)`, name, "%:"+esc, "%/"+esc)
	}
	return db
}

func (s *Store) packageSummaries(db *gorm.DB, ids []int64, withMetadata bool) (map[int64]model.PackageSummary, error) {
	type row struct {
		ID               int64
		RepositoryID     int64
		Name             string
		Namespace        string
		Revision         int64
		Metadata         []byte
		DownloadCount    int64
		LastDownloadedAt *time.Time
		CreatedAt        time.Time
		UpdatedAt        time.Time
		RepositoryName   string
		Format           string
		VersionCount     int
		LatestVersion    string
		LatestRevision   int64
		Description      *string
	}
	metadata := "NULL AS metadata"
	if withMetadata {
		metadata = "p.metadata"
	}
	var rows []row
	err := db.Table("package p").
		Select(`p.id, p.repository_id, p.name, p.namespace, p.revision, `+metadata+`, p.download_count, p.last_downloaded_at, p.created_at, p.updated_at,
			r.name AS repository_name, r.format AS format,
			(SELECT count(*) FROM version v WHERE v.package_id = p.id AND v.status <> 'purged') AS version_count,
			COALESCE(pl.version, '') AS latest_version, COALESCE(pl.revision, -1) AS latest_revision,
			(SELECT d.description FROM version v JOIN version_details d ON d.version_id = v.id WHERE v.package_id = p.id AND v.version = pl.version) AS description`).
		Joins("JOIN repository r ON r.id = p.repository_id").
		Joins("LEFT JOIN package_latest pl ON pl.package_id = p.id").
		Where("p.id IN ?", ids).Scan(&rows).Error
	if err != nil {
		return nil, translate(err, "package")
	}
	out := make(map[int64]model.PackageSummary, len(rows))
	for _, r := range rows {
		out[r.ID] = model.PackageSummary{
			Package: model.Package{
				ID: r.ID, RepositoryID: r.RepositoryID, Name: r.Name, Namespace: r.Namespace, Revision: r.Revision, Metadata: r.Metadata,
				DownloadCount: r.DownloadCount, LastDownloadedAt: r.LastDownloadedAt, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
			},
			RepositoryName: r.RepositoryName, Format: model.Format(r.Format),
			LatestVersion: r.LatestVersion, LatestCurrent: r.LatestRevision == r.Revision, Description: deref(r.Description), VersionCount: r.VersionCount, UpdatedAt: r.UpdatedAt,
		}
	}
	return out, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (s *Store) GetPackageSummary(ctx context.Context, id int64) (model.PackageSummary, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	byID, err := s.packageSummaries(s.db.WithContext(ctx), []int64{id}, true)
	if err != nil {
		return model.PackageSummary{}, err
	}
	sum, ok := byID[id]
	if !ok {
		return model.PackageSummary{}, apperr.New(apperr.NotFound, "package not found")
	}
	return sum, nil
}

type packageLatestRow struct {
	PackageID int64 `gorm:"primaryKey"`
	Version   string
	Revision  int64
}

func (packageLatestRow) TableName() string { return "package_latest" }

func (s *Store) SetLatestVersion(ctx context.Context, packageID, revision int64, version string) error {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	var current []int64
	if err := s.db.WithContext(ctx).Table("package").Where("id = ?", packageID).Pluck("revision", &current).Error; err != nil {
		return translate(err, "package")
	}
	if len(current) == 0 || current[0] != revision {
		return nil
	}
	return translate(s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "package_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"version", "revision"}),
	}).Create(&packageLatestRow{PackageID: packageID, Version: version, Revision: revision}).Error, "package")
}

func (s *Store) ListStaleLatest(ctx context.Context, afterID int64, limit int) ([]model.PackageSummary, error) {
	ctx, cancel := s.ctx(ctx)
	defer cancel()
	type row struct {
		ID           int64
		RepositoryID int64
		Name         string
		Revision     int64
		Metadata     []byte
		Format       string
	}
	var rows []row
	err := s.db.WithContext(ctx).Table("package p").Select("p.id, p.repository_id, p.name, p.revision, p.metadata, r.format").
		Joins("JOIN repository r ON r.id = p.repository_id").
		Joins("LEFT JOIN package_latest pl ON pl.package_id = p.id").
		Where("p.id > ? AND (pl.package_id IS NULL OR pl.revision <> p.revision)", afterID).Order("p.id").Limit(limit).Scan(&rows).Error
	if err != nil {
		return nil, translate(err, "package")
	}
	out := make([]model.PackageSummary, 0, len(rows))
	for _, r := range rows {
		out = append(out, model.PackageSummary{
			Package: model.Package{ID: r.ID, RepositoryID: r.RepositoryID, Name: r.Name, Revision: r.Revision, Metadata: r.Metadata},
			Format:  model.Format(r.Format),
		})
	}
	return out, nil
}
