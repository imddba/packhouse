-- +goose Up
CREATE TABLE job_lease (
    name VARCHAR(128) NOT NULL,
    owner VARCHAR(128) NOT NULL DEFAULT '',
    lease_until DATETIME(6) NULL,
    requested_at DATETIME(6) NULL,
    last_started_at DATETIME(6) NULL,
    last_finished_at DATETIME(6) NULL,
    last_result VARCHAR(16) NOT NULL DEFAULT '',
    last_error VARCHAR(1024) NOT NULL DEFAULT '',
    last_items BIGINT NOT NULL DEFAULT 0,
    last_duration_ms BIGINT NOT NULL DEFAULT 0,
    last_summary JSON NOT NULL DEFAULT ('{}'),
    last_report VARCHAR(1024) NOT NULL DEFAULT '',
    state MEDIUMTEXT NOT NULL,
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    CONSTRAINT pk_job_lease PRIMARY KEY (name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE cleanup_policy (
    id BIGINT NOT NULL AUTO_INCREMENT,
    repository_id BIGINT NOT NULL,
    name VARCHAR(200) NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    rules JSON NOT NULL DEFAULT ('{}'),
    created_by VARCHAR(128) NOT NULL,
    previewed_at DATETIME(6) NULL,
    last_run_at DATETIME(6) NULL,
    last_run_deleted BIGINT NOT NULL DEFAULT 0,
    last_run_bytes BIGINT NOT NULL DEFAULT 0,
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    CONSTRAINT pk_cleanup_policy PRIMARY KEY (id),
    CONSTRAINT uq_cleanup_policy_name UNIQUE (repository_id, name),
    CONSTRAINT fk_cleanup_policy_repository FOREIGN KEY (repository_id) REFERENCES repository (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

ALTER TABLE proxy_entry ADD COLUMN last_downloaded_at DATETIME(6) NULL, ADD COLUMN download_count BIGINT NOT NULL DEFAULT 0;
UPDATE proxy_entry SET last_downloaded_at = COALESCE(fetched_at, created_at);
CREATE INDEX ix_proxy_entry_downloaded ON proxy_entry (repository_id, last_downloaded_at, id);

ALTER TABLE audit_log PARTITION BY RANGE COLUMNS (occurred_at) (PARTITION p_max VALUES LESS THAN (MAXVALUE));

-- +goose Down
ALTER TABLE audit_log REMOVE PARTITIONING;
DROP INDEX ix_proxy_entry_downloaded ON proxy_entry;
ALTER TABLE proxy_entry DROP COLUMN download_count, DROP COLUMN last_downloaded_at;
DROP TABLE cleanup_policy;
DROP TABLE job_lease;
