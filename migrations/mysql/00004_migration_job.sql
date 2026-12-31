-- +goose Up
CREATE TABLE migration_job (
    id BIGINT NOT NULL AUTO_INCREMENT,
    name VARCHAR(200) NOT NULL,
    mode VARCHAR(16) NOT NULL,
    status VARCHAR(16) NOT NULL,
    nexus_url VARCHAR(2048) NOT NULL,
    nexus_username VARCHAR(255) NOT NULL DEFAULT '',
    nexus_password VARCHAR(1024) NOT NULL DEFAULT '',
    options JSON NOT NULL DEFAULT ('{}'),
    repositories JSON NOT NULL DEFAULT ('[]'),
    cursor_index INT NOT NULL DEFAULT 0,
    cursor_token TEXT NOT NULL,
    error VARCHAR(1024) NOT NULL DEFAULT '',
    lease_owner VARCHAR(128) NOT NULL DEFAULT '',
    lease_until DATETIME(6) NULL,
    created_by VARCHAR(128) NOT NULL,
    created_at DATETIME(6) NOT NULL,
    started_at DATETIME(6) NULL,
    finished_at DATETIME(6) NULL,
    updated_at DATETIME(6) NOT NULL,
    CONSTRAINT pk_migration_job PRIMARY KEY (id),
    INDEX ix_migration_job_status (status, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE migration_item (
    id BIGINT NOT NULL AUTO_INCREMENT,
    job_id BIGINT NOT NULL,
    item_key VARBINARY(32) NOT NULL,
    repository VARCHAR(200) NOT NULL,
    target VARCHAR(200) NOT NULL,
    path TEXT NOT NULL,
    status VARCHAR(16) NOT NULL,
    reason VARCHAR(1024) NOT NULL DEFAULT '',
    size BIGINT NOT NULL DEFAULT 0,
    sha1 VARCHAR(40) NOT NULL DEFAULT '',
    sha256 VARCHAR(64) NOT NULL DEFAULT '',
    checksum VARCHAR(16) NOT NULL DEFAULT '',
    created_at DATETIME(6) NOT NULL,
    CONSTRAINT pk_migration_item PRIMARY KEY (id),
    CONSTRAINT uq_migration_item_key UNIQUE (job_id, item_key),
    CONSTRAINT fk_migration_item_job FOREIGN KEY (job_id) REFERENCES migration_job (id) ON DELETE CASCADE,
    INDEX ix_migration_item_job (job_id, id),
    INDEX ix_migration_item_status (job_id, status, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

-- +goose Down
DROP TABLE migration_item;
DROP TABLE migration_job;
