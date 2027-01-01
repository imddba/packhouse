-- +goose Up
CREATE TABLE job_lease (
    name varchar(128) COLLATE "C" NOT NULL,
    owner varchar(128) COLLATE "C" NOT NULL DEFAULT '',
    lease_until timestamptz,
    requested_at timestamptz,
    last_started_at timestamptz,
    last_finished_at timestamptz,
    last_result varchar(16) COLLATE "C" NOT NULL DEFAULT '',
    last_error varchar(1024) COLLATE "C" NOT NULL DEFAULT '',
    last_items bigint NOT NULL DEFAULT 0,
    last_duration_ms bigint NOT NULL DEFAULT 0,
    last_summary jsonb NOT NULL DEFAULT '{}',
    last_report varchar(1024) COLLATE "C" NOT NULL DEFAULT '',
    state text COLLATE "C" NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT pk_job_lease PRIMARY KEY (name)
);

CREATE TABLE cleanup_policy (
    id bigserial NOT NULL,
    repository_id bigint NOT NULL REFERENCES repository (id) ON DELETE CASCADE,
    name varchar(200) COLLATE "C" NOT NULL,
    enabled boolean NOT NULL DEFAULT false,
    rules jsonb NOT NULL DEFAULT '{}',
    created_by varchar(128) COLLATE "C" NOT NULL,
    previewed_at timestamptz,
    last_run_at timestamptz,
    last_run_deleted bigint NOT NULL DEFAULT 0,
    last_run_bytes bigint NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT pk_cleanup_policy PRIMARY KEY (id),
    CONSTRAINT uq_cleanup_policy_name UNIQUE (repository_id, name)
);

ALTER TABLE proxy_entry ADD COLUMN last_downloaded_at timestamptz;
ALTER TABLE proxy_entry ADD COLUMN download_count bigint NOT NULL DEFAULT 0;
UPDATE proxy_entry SET last_downloaded_at = COALESCE(fetched_at, created_at);
CREATE INDEX ix_proxy_entry_downloaded ON proxy_entry (repository_id, last_downloaded_at NULLS FIRST, id);

-- +goose Down
DROP INDEX ix_proxy_entry_downloaded;
ALTER TABLE proxy_entry DROP COLUMN download_count;
ALTER TABLE proxy_entry DROP COLUMN last_downloaded_at;
DROP TABLE cleanup_policy;
DROP TABLE job_lease;
