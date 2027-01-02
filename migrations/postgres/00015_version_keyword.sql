-- +goose Up
CREATE TABLE version_keyword (
    version_id bigint NOT NULL REFERENCES version (id) ON DELETE CASCADE,
    keyword varchar(64) COLLATE "C" NOT NULL,
    package_id bigint NOT NULL REFERENCES package (id) ON DELETE CASCADE,
    CONSTRAINT pk_version_keyword PRIMARY KEY (version_id, keyword)
);

CREATE INDEX ix_version_keyword_keyword ON version_keyword (keyword, package_id);
CREATE INDEX ix_version_keyword_package ON version_keyword (package_id);

-- +goose Down
DROP TABLE version_keyword;
