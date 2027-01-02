-- +goose Up
CREATE TABLE cleanup_preview (
    policy_id BIGINT NOT NULL,
    generation BIGINT NOT NULL,
    status VARCHAR(16) NOT NULL,
    rules_hash VARCHAR(64) NOT NULL DEFAULT '',
    requested_by VARCHAR(128) NOT NULL,
    requested_at DATETIME(6) NOT NULL,
    started_at DATETIME(6) NULL,
    finished_at DATETIME(6) NULL,
    total BIGINT NOT NULL DEFAULT 0,
    total_bytes BIGINT NOT NULL DEFAULT 0,
    truncated BOOLEAN NOT NULL DEFAULT FALSE,
    items JSON NULL,
    error VARCHAR(1000) NOT NULL DEFAULT '',
    updated_at DATETIME(6) NOT NULL,
    CONSTRAINT pk_cleanup_preview PRIMARY KEY (policy_id),
    INDEX ix_cleanup_preview_status (status, requested_at),
    CONSTRAINT fk_cleanup_preview_policy FOREIGN KEY (policy_id) REFERENCES cleanup_policy (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

-- +goose Down
DROP TABLE cleanup_preview;
