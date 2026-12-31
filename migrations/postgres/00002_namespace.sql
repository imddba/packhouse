-- +goose Up
CREATE TABLE namespace (
    id bigserial NOT NULL,
    format varchar(32) NOT NULL,
    prefix varchar(255) NOT NULL,
    owner_group varchar(128) NOT NULL,
    status varchar(16) NOT NULL,
    requested_by varchar(128) NOT NULL,
    reviewed_by varchar(128) NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT pk_namespace PRIMARY KEY (id),
    CONSTRAINT uq_namespace_format_prefix UNIQUE (format, prefix)
);

CREATE INDEX ix_namespace_status ON namespace (status);

-- +goose Down
DROP TABLE namespace;
