-- +goose Up
CREATE TABLE package_latest (
    package_id bigint NOT NULL REFERENCES package (id) ON DELETE CASCADE,
    version varchar(255) COLLATE "C" NOT NULL,
    revision bigint NOT NULL,
    CONSTRAINT pk_package_latest PRIMARY KEY (package_id)
);

-- +goose Down
DROP TABLE package_latest;
