-- +goose Up
CREATE TABLE version_details (
    version_id bigint PRIMARY KEY REFERENCES version (id) ON DELETE CASCADE,
    description text COLLATE "C" NOT NULL DEFAULT '',
    license varchar(255) COLLATE "C" NOT NULL DEFAULT '',
    homepage varchar(2048) COLLATE "C" NOT NULL DEFAULT '',
    repository_url varchar(2048) COLLATE "C" NOT NULL DEFAULT '',
    readme_html text COLLATE "C" NOT NULL DEFAULT '',
    readme_truncated boolean NOT NULL DEFAULT false,
    extra jsonb NOT NULL DEFAULT '{}',
    updated_at timestamptz NOT NULL
);

CREATE TABLE repository_stats (
    repository_id bigint PRIMARY KEY REFERENCES repository (id) ON DELETE CASCADE,
    package_count bigint NOT NULL DEFAULT 0,
    file_count bigint NOT NULL DEFAULT 0,
    total_size bigint NOT NULL DEFAULT 0,
    computed_at timestamptz NOT NULL
);

ALTER TABLE package ADD COLUMN download_count bigint NOT NULL DEFAULT 0;
ALTER TABLE package ADD COLUMN last_downloaded_at timestamptz;

CREATE INDEX ix_package_updated ON package (updated_at, id);
CREATE INDEX ix_package_downloads ON package (download_count, id);

-- +goose StatementBegin
DO $$
BEGIN
  CREATE EXTENSION IF NOT EXISTS pg_trgm;
  CREATE INDEX ix_package_name_trgm ON package USING gin (name_lower gin_trgm_ops);
EXCEPTION WHEN OTHERS THEN
  RAISE NOTICE 'package name search index skipped: %', SQLERRM;
END
$$;
-- +goose StatementEnd

-- +goose Down
DROP INDEX IF EXISTS ix_package_name_trgm;
DROP INDEX ix_package_downloads;
DROP INDEX ix_package_updated;
ALTER TABLE package DROP COLUMN last_downloaded_at;
ALTER TABLE package DROP COLUMN download_count;
DROP TABLE repository_stats;
DROP TABLE version_details;
