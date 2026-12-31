-- +goose Up
CREATE TABLE migration_job (
    id bigserial NOT NULL,
    name varchar(200) NOT NULL,
    mode varchar(16) NOT NULL,
    status varchar(16) NOT NULL,
    nexus_url varchar(2048) NOT NULL,
    nexus_username varchar(255) NOT NULL DEFAULT '',
    nexus_password varchar(1024) NOT NULL DEFAULT '',
    options jsonb NOT NULL DEFAULT '{}',
    repositories jsonb NOT NULL DEFAULT '[]',
    cursor_index integer NOT NULL DEFAULT 0,
    cursor_token text NOT NULL DEFAULT '',
    error varchar(1024) NOT NULL DEFAULT '',
    lease_owner varchar(128) NOT NULL DEFAULT '',
    lease_until timestamptz,
    created_by varchar(128) NOT NULL,
    created_at timestamptz NOT NULL,
    started_at timestamptz,
    finished_at timestamptz,
    updated_at timestamptz NOT NULL,
    CONSTRAINT pk_migration_job PRIMARY KEY (id)
);

CREATE INDEX ix_migration_job_status ON migration_job (status, id);

CREATE TABLE migration_item (
    id bigserial NOT NULL,
    job_id bigint NOT NULL REFERENCES migration_job (id) ON DELETE CASCADE,
    item_key bytea NOT NULL,
    repository varchar(200) NOT NULL,
    target varchar(200) NOT NULL,
    path text NOT NULL,
    status varchar(16) NOT NULL,
    reason varchar(1024) NOT NULL DEFAULT '',
    size bigint NOT NULL DEFAULT 0,
    sha1 varchar(40) NOT NULL DEFAULT '',
    sha256 varchar(64) NOT NULL DEFAULT '',
    checksum varchar(16) NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    CONSTRAINT pk_migration_item PRIMARY KEY (id),
    CONSTRAINT uq_migration_item_key UNIQUE (job_id, item_key)
);

CREATE INDEX ix_migration_item_job ON migration_item (job_id, id);
CREATE INDEX ix_migration_item_status ON migration_item (job_id, status, id);

-- +goose Down
DROP TABLE migration_item;
DROP TABLE migration_job;
