-- +goose Up
CREATE TABLE namespace (
    id BIGINT NOT NULL AUTO_INCREMENT,
    format VARCHAR(32) NOT NULL,
    prefix VARCHAR(255) NOT NULL,
    owner_group VARCHAR(128) NOT NULL,
    status VARCHAR(16) NOT NULL,
    requested_by VARCHAR(128) NOT NULL,
    reviewed_by VARCHAR(128) NOT NULL DEFAULT '',
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    CONSTRAINT pk_namespace PRIMARY KEY (id),
    CONSTRAINT uq_namespace_format_prefix UNIQUE (format, prefix),
    INDEX ix_namespace_status (status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

-- +goose Down
DROP TABLE namespace;
