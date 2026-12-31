-- +goose Up
CREATE TABLE repository (
    id bigserial PRIMARY KEY,
    name varchar(200) NOT NULL,
    format varchar(32) NOT NULL,
    type varchar(16) NOT NULL,
    config jsonb NOT NULL DEFAULT '{}',
    bucket varchar(255) NOT NULL,
    migration_state varchar(16) NOT NULL DEFAULT 'local',
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT uq_repository_name UNIQUE (name)
);

CREATE TABLE repository_member (
    group_id bigint NOT NULL REFERENCES repository (id) ON DELETE CASCADE,
    member_id bigint NOT NULL REFERENCES repository (id) ON DELETE RESTRICT,
    priority integer NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT pk_repository_member PRIMARY KEY (group_id, member_id)
);

CREATE INDEX ix_repository_member_member ON repository_member (member_id);

CREATE TABLE package (
    id bigserial PRIMARY KEY,
    repository_id bigint NOT NULL REFERENCES repository (id) ON DELETE CASCADE,
    name varchar(512) NOT NULL,
    name_lower varchar(512) NOT NULL,
    namespace varchar(512) NOT NULL DEFAULT '',
    revision bigint NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT uq_package_repository_name UNIQUE (repository_id, name)
);

CREATE INDEX ix_package_name_lower ON package (name_lower text_pattern_ops);

CREATE TABLE version (
    id bigserial PRIMARY KEY,
    package_id bigint NOT NULL REFERENCES package (id) ON DELETE CASCADE,
    version varchar(255) NOT NULL,
    status varchar(16) NOT NULL DEFAULT 'normal',
    metadata jsonb NOT NULL DEFAULT '{}',
    published_by varchar(255) NOT NULL DEFAULT '',
    published_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT uq_version_package_version UNIQUE (package_id, version)
);

CREATE TABLE asset (
    repository_id bigint NOT NULL REFERENCES repository (id) ON DELETE CASCADE,
    id bigserial NOT NULL,
    path text NOT NULL,
    path_hash bytea NOT NULL,
    parent_hash bytea NOT NULL,
    name varchar(512) NOT NULL,
    size bigint NOT NULL DEFAULT 0,
    sha256 char(64) NOT NULL DEFAULT '',
    sha1 char(40) NOT NULL DEFAULT '',
    md5 char(32) NOT NULL DEFAULT '',
    sha512 char(128) NOT NULL DEFAULT '',
    content_type varchar(255) NOT NULL DEFAULT '',
    package_id bigint REFERENCES package (id) ON DELETE SET NULL,
    version_id bigint REFERENCES version (id) ON DELETE SET NULL,
    status varchar(16) NOT NULL,
    uploaded_by varchar(255) NOT NULL DEFAULT '',
    deleted_at timestamptz,
    last_downloaded_at timestamptz,
    download_count bigint NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT pk_asset PRIMARY KEY (repository_id, id),
    CONSTRAINT uq_asset_repository_path UNIQUE (repository_id, path_hash)
);

CREATE INDEX ix_asset_parent ON asset (repository_id, parent_hash, name);
CREATE INDEX ix_asset_version ON asset (version_id);
CREATE INDEX ix_asset_package ON asset (package_id);
CREATE INDEX ix_asset_sha256 ON asset (sha256);
CREATE INDEX ix_asset_sha1 ON asset (sha1);
CREATE INDEX ix_asset_status_deleted ON asset (status, deleted_at);

CREATE TABLE directory (
    repository_id bigint NOT NULL REFERENCES repository (id) ON DELETE CASCADE,
    path_hash bytea NOT NULL,
    parent_hash bytea NOT NULL,
    path text NOT NULL,
    name varchar(512) NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT pk_directory PRIMARY KEY (repository_id, path_hash)
);

CREATE INDEX ix_directory_parent ON directory (repository_id, parent_hash, name);

CREATE TABLE proxy_entry (
    repository_id bigint NOT NULL REFERENCES repository (id) ON DELETE CASCADE,
    id bigserial NOT NULL,
    path text NOT NULL,
    path_hash bytea NOT NULL,
    mutable boolean NOT NULL DEFAULT false,
    etag varchar(512) NOT NULL DEFAULT '',
    last_modified varchar(64) NOT NULL DEFAULT '',
    content_type varchar(255) NOT NULL DEFAULT '',
    size bigint NOT NULL DEFAULT 0,
    sha256 char(64) NOT NULL DEFAULT '',
    sha1 char(40) NOT NULL DEFAULT '',
    negative boolean NOT NULL DEFAULT false,
    fetched_at timestamptz,
    expires_at timestamptz,
    lease_owner varchar(128) NOT NULL DEFAULT '',
    lease_until timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT pk_proxy_entry PRIMARY KEY (repository_id, id),
    CONSTRAINT uq_proxy_entry_repository_path UNIQUE (repository_id, path_hash)
);

CREATE INDEX ix_proxy_entry_path ON proxy_entry (repository_id, path text_pattern_ops);

CREATE TABLE user_account (
    id bigserial PRIMARY KEY,
    username varchar(128) NOT NULL,
    source varchar(16) NOT NULL,
    display_name varchar(255) NOT NULL DEFAULT '',
    email varchar(255) NOT NULL DEFAULT '',
    password_hash varchar(255) NOT NULL DEFAULT '',
    must_change_password boolean NOT NULL DEFAULT false,
    status varchar(16) NOT NULL DEFAULT 'active',
    failed_logins integer NOT NULL DEFAULT 0,
    locked_until timestamptz,
    last_login_at timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT uq_user_account_username UNIQUE (username)
);

CREATE TABLE local_group (
    id bigserial PRIMARY KEY,
    name varchar(128) NOT NULL,
    description varchar(512) NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT uq_local_group_name UNIQUE (name)
);

CREATE TABLE user_group (
    user_id bigint NOT NULL REFERENCES user_account (id) ON DELETE CASCADE,
    group_name varchar(128) NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT pk_user_group PRIMARY KEY (user_id, group_name)
);

CREATE TABLE session (
    id bytea PRIMARY KEY,
    user_id bigint NOT NULL REFERENCES user_account (id) ON DELETE CASCADE,
    remote_addr varchar(64) NOT NULL DEFAULT '',
    user_agent varchar(512) NOT NULL DEFAULT '',
    last_seen_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE INDEX ix_session_user ON session (user_id);

CREATE TABLE token (
    id bigserial PRIMARY KEY,
    name varchar(128) NOT NULL,
    hash bytea NOT NULL,
    display_prefix varchar(16) NOT NULL,
    owner_user_id bigint REFERENCES user_account (id) ON DELETE CASCADE,
    owner_group varchar(128) NOT NULL DEFAULT '',
    scopes varchar(64) NOT NULL,
    repositories jsonb NOT NULL DEFAULT '[]',
    expires_at timestamptz NOT NULL,
    last_used_at timestamptz,
    revoked_at timestamptz,
    created_by varchar(128) NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT uq_token_hash UNIQUE (hash)
);

CREATE INDEX ix_token_owner_user ON token (owner_user_id);

CREATE TABLE access_grant (
    id bigserial PRIMARY KEY,
    subject_type varchar(16) NOT NULL,
    subject varchar(128) NOT NULL,
    repository varchar(200) NOT NULL DEFAULT '',
    repository_format varchar(32) NOT NULL DEFAULT '',
    path_prefix varchar(1024) NOT NULL DEFAULT '',
    action varchar(16) NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE TABLE setting (
    key varchar(128) PRIMARY KEY,
    value jsonb NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE TABLE audit_log (
    id bigserial NOT NULL,
    occurred_at timestamptz NOT NULL,
    actor varchar(128) NOT NULL,
    remote_addr varchar(64) NOT NULL DEFAULT '',
    action varchar(64) NOT NULL,
    repository varchar(200) NOT NULL DEFAULT '',
    path text NOT NULL DEFAULT '',
    result varchar(16) NOT NULL,
    details jsonb NOT NULL DEFAULT '{}',
    CONSTRAINT pk_audit_log PRIMARY KEY (id, occurred_at)
) PARTITION BY RANGE (occurred_at);

CREATE TABLE audit_log_default PARTITION OF audit_log DEFAULT;

CREATE INDEX ix_audit_log_occurred ON audit_log (occurred_at);

-- +goose Down
DROP TABLE audit_log;
DROP TABLE setting;
DROP TABLE access_grant;
DROP TABLE token;
DROP TABLE session;
DROP TABLE user_group;
DROP TABLE local_group;
DROP TABLE user_account;
DROP TABLE proxy_entry;
DROP TABLE directory;
DROP TABLE asset;
DROP TABLE version;
DROP TABLE package;
DROP TABLE repository_member;
DROP TABLE repository;
