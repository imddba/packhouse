-- +goose Up
CREATE TABLE cached_file (
    repository_id bigint NOT NULL,
    entry_id bigint NOT NULL,
    package_id bigint NOT NULL REFERENCES package (id) ON DELETE CASCADE,
    version_id bigint NOT NULL REFERENCES version (id) ON DELETE CASCADE,
    CONSTRAINT pk_cached_file PRIMARY KEY (repository_id, entry_id),
    CONSTRAINT fk_cached_file_entry FOREIGN KEY (repository_id, entry_id) REFERENCES proxy_entry (repository_id, id) ON DELETE CASCADE
);

CREATE INDEX ix_cached_file_version ON cached_file (version_id);
CREATE INDEX ix_cached_file_package ON cached_file (package_id);
CREATE INDEX ix_package_repository_updated ON package (repository_id, updated_at, id);
CREATE INDEX ix_package_repository_downloads ON package (repository_id, download_count, id);
DROP INDEX ix_package_updated;
DROP INDEX ix_package_downloads;

-- +goose Down
CREATE INDEX ix_package_updated ON package (updated_at, id);
CREATE INDEX ix_package_downloads ON package (download_count, id);
DROP INDEX ix_package_repository_downloads;
DROP INDEX ix_package_repository_updated;
DROP TABLE cached_file;
