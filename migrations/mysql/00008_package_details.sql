-- +goose Up
CREATE TABLE version_details (
    version_id BIGINT NOT NULL,
    description TEXT NOT NULL,
    license VARCHAR(255) NOT NULL DEFAULT '',
    homepage VARCHAR(2048) NOT NULL DEFAULT '',
    repository_url VARCHAR(2048) NOT NULL DEFAULT '',
    readme_html MEDIUMTEXT NOT NULL,
    readme_truncated BOOLEAN NOT NULL DEFAULT FALSE,
    extra JSON NOT NULL DEFAULT ('{}'),
    updated_at DATETIME(6) NOT NULL,
    CONSTRAINT pk_version_details PRIMARY KEY (version_id),
    CONSTRAINT fk_version_details_version FOREIGN KEY (version_id) REFERENCES version (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE repository_stats (
    repository_id BIGINT NOT NULL,
    package_count BIGINT NOT NULL DEFAULT 0,
    file_count BIGINT NOT NULL DEFAULT 0,
    total_size BIGINT NOT NULL DEFAULT 0,
    computed_at DATETIME(6) NOT NULL,
    CONSTRAINT pk_repository_stats PRIMARY KEY (repository_id),
    CONSTRAINT fk_repository_stats_repository FOREIGN KEY (repository_id) REFERENCES repository (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

ALTER TABLE package
    ADD COLUMN download_count BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN last_downloaded_at DATETIME(6) NULL,
    ADD INDEX ix_package_updated (updated_at, id),
    ADD INDEX ix_package_downloads (download_count, id);

SET SESSION innodb_ft_enable_stopword = OFF;

ALTER TABLE package ADD FULLTEXT INDEX ft_package_name (name_lower) WITH PARSER ngram;

SET SESSION innodb_ft_enable_stopword = ON;

-- +goose Down
ALTER TABLE package DROP INDEX ft_package_name;
ALTER TABLE package
    DROP INDEX ix_package_downloads,
    DROP INDEX ix_package_updated,
    DROP COLUMN last_downloaded_at,
    DROP COLUMN download_count;
DROP TABLE repository_stats;
DROP TABLE version_details;
