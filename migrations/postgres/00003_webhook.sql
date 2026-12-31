-- +goose Up
CREATE TABLE webhook (
    id bigserial NOT NULL,
    name varchar(128) NOT NULL,
    url varchar(2048) NOT NULL,
    secret varchar(255) NOT NULL,
    events jsonb NOT NULL DEFAULT '[]',
    repository varchar(200) NOT NULL DEFAULT '',
    package_pattern varchar(512) NOT NULL DEFAULT '',
    enabled boolean NOT NULL DEFAULT true,
    created_by varchar(128) NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT pk_webhook PRIMARY KEY (id),
    CONSTRAINT uq_webhook_name UNIQUE (name)
);

CREATE TABLE webhook_delivery (
    id bigserial NOT NULL,
    webhook_id bigint NOT NULL REFERENCES webhook (id) ON DELETE CASCADE,
    event_id varchar(64) NOT NULL,
    event_type varchar(64) NOT NULL,
    payload text NOT NULL,
    status varchar(16) NOT NULL,
    attempts integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL,
    lease_owner varchar(128) NOT NULL DEFAULT '',
    lease_until timestamptz,
    last_status_code integer NOT NULL DEFAULT 0,
    last_error varchar(1024) NOT NULL DEFAULT '',
    completed_at timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT pk_webhook_delivery PRIMARY KEY (id)
);

CREATE INDEX ix_webhook_delivery_due ON webhook_delivery (status, next_attempt_at);
CREATE INDEX ix_webhook_delivery_webhook ON webhook_delivery (webhook_id, id);
CREATE INDEX ix_webhook_delivery_completed ON webhook_delivery (completed_at);

-- +goose Down
DROP TABLE webhook_delivery;
DROP TABLE webhook;
