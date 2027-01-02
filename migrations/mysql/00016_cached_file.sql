-- +goose Up
CREATE TABLE cached_file (
    repository_id BIGINT NOT NULL,
    entry_id BIGINT NOT NULL,
    package_id BIGINT NOT NULL,
    version_id BIGINT NOT NULL,
    CONSTRAINT pk_cached_file PRIMARY KEY (repository_id, entry_id),
    CONSTRAINT fk_cached_file_entry FOREIGN KEY (repository_id, entry_id) REFERENCES proxy_entry (repository_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_cached_file_package FOREIGN KEY (package_id) REFERENCES package (id) ON DELETE CASCADE,
    CONSTRAINT fk_cached_file_version FOREIGN KEY (version_id) REFERENCES version (id) ON DELETE CASCADE,
    INDEX ix_cached_file_version (version_id),
    INDEX ix_cached_file_package (package_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE INDEX ix_package_repository_updated ON package (repository_id, updated_at, id);
CREATE INDEX ix_package_repository_downloads ON package (repository_id, download_count, id);
DROP INDEX ix_package_updated ON package;
DROP INDEX ix_package_downloads ON package;

-- +goose Down
CREATE INDEX ix_package_updated ON package (updated_at, id);
CREATE INDEX ix_package_downloads ON package (download_count, id);
DROP INDEX ix_package_repository_downloads ON package;
DROP INDEX ix_package_repository_updated ON package;
DROP TABLE cached_file;
