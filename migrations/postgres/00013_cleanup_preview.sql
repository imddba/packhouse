-- +goose Up
CREATE TABLE cleanup_preview (
    policy_id bigint NOT NULL REFERENCES cleanup_policy (id) ON DELETE CASCADE,
    generation bigint NOT NULL,
    status varchar(16) COLLATE "C" NOT NULL,
    rules_hash varchar(64) COLLATE "C" NOT NULL DEFAULT '',
    requested_by varchar(128) COLLATE "C" NOT NULL,
    requested_at timestamptz NOT NULL,
    started_at timestamptz,
    finished_at timestamptz,
    total bigint NOT NULL DEFAULT 0,
    total_bytes bigint NOT NULL DEFAULT 0,
    truncated boolean NOT NULL DEFAULT false,
    items jsonb,
    error varchar(1000) COLLATE "C" NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL,
    CONSTRAINT pk_cleanup_preview PRIMARY KEY (policy_id)
);
CREATE INDEX ix_cleanup_preview_status ON cleanup_preview (status, requested_at);

-- +goose Down
DROP TABLE cleanup_preview;
