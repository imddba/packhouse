-- +goose Up
CREATE TABLE version_keyword (
    version_id BIGINT NOT NULL,
    keyword VARCHAR(64) NOT NULL,
    package_id BIGINT NOT NULL,
    CONSTRAINT pk_version_keyword PRIMARY KEY (version_id, keyword),
    CONSTRAINT fk_version_keyword_version FOREIGN KEY (version_id) REFERENCES version (id) ON DELETE CASCADE,
    CONSTRAINT fk_version_keyword_package FOREIGN KEY (package_id) REFERENCES package (id) ON DELETE CASCADE,
    INDEX ix_version_keyword_keyword (keyword, package_id),
    INDEX ix_version_keyword_package (package_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

-- +goose Down
DROP TABLE version_keyword;
