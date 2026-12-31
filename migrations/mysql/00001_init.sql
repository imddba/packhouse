-- +goose Up
CREATE TABLE repository (
    id BIGINT NOT NULL AUTO_INCREMENT,
    name VARCHAR(200) NOT NULL,
    format VARCHAR(32) NOT NULL,
    type VARCHAR(16) NOT NULL,
    config JSON NOT NULL DEFAULT ('{}'),
    bucket VARCHAR(255) NOT NULL,
    migration_state VARCHAR(16) NOT NULL DEFAULT 'local',
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    CONSTRAINT pk_repository PRIMARY KEY (id),
    CONSTRAINT uq_repository_name UNIQUE (name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE repository_member (
    group_id BIGINT NOT NULL,
    member_id BIGINT NOT NULL,
    priority INT NOT NULL,
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    CONSTRAINT pk_repository_member PRIMARY KEY (group_id, member_id),
    CONSTRAINT fk_repository_member_group FOREIGN KEY (group_id) REFERENCES repository (id) ON DELETE CASCADE,
    CONSTRAINT fk_repository_member_member FOREIGN KEY (member_id) REFERENCES repository (id) ON DELETE RESTRICT,
    INDEX ix_repository_member_member (member_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE package (
    id BIGINT NOT NULL AUTO_INCREMENT,
    repository_id BIGINT NOT NULL,
    name VARCHAR(512) NOT NULL,
    name_lower VARCHAR(512) NOT NULL,
    namespace VARCHAR(512) NOT NULL DEFAULT '',
    revision BIGINT NOT NULL DEFAULT 0,
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    CONSTRAINT pk_package PRIMARY KEY (id),
    CONSTRAINT uq_package_repository_name UNIQUE (repository_id, name),
    CONSTRAINT fk_package_repository FOREIGN KEY (repository_id) REFERENCES repository (id) ON DELETE CASCADE,
    INDEX ix_package_name_lower (name_lower)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE version (
    id BIGINT NOT NULL AUTO_INCREMENT,
    package_id BIGINT NOT NULL,
    version VARCHAR(255) NOT NULL,
    status VARCHAR(16) NOT NULL DEFAULT 'normal',
    metadata JSON NOT NULL DEFAULT ('{}'),
    published_by VARCHAR(255) NOT NULL DEFAULT '',
    published_at DATETIME(6) NOT NULL,
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    CONSTRAINT pk_version PRIMARY KEY (id),
    CONSTRAINT uq_version_package_version UNIQUE (package_id, version),
    CONSTRAINT fk_version_package FOREIGN KEY (package_id) REFERENCES package (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE asset (
    repository_id BIGINT NOT NULL,
    id BIGINT NOT NULL AUTO_INCREMENT,
    path VARCHAR(1024) NOT NULL,
    path_hash VARBINARY(32) NOT NULL,
    parent_hash VARBINARY(32) NOT NULL,
    name VARCHAR(512) NOT NULL,
    size BIGINT NOT NULL DEFAULT 0,
    sha256 CHAR(64) NOT NULL DEFAULT '',
    sha1 CHAR(40) NOT NULL DEFAULT '',
    md5 CHAR(32) NOT NULL DEFAULT '',
    sha512 CHAR(128) NOT NULL DEFAULT '',
    content_type VARCHAR(255) NOT NULL DEFAULT '',
    package_id BIGINT NULL,
    version_id BIGINT NULL,
    status VARCHAR(16) NOT NULL,
    uploaded_by VARCHAR(255) NOT NULL DEFAULT '',
    deleted_at DATETIME(6) NULL,
    last_downloaded_at DATETIME(6) NULL,
    download_count BIGINT NOT NULL DEFAULT 0,
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    CONSTRAINT pk_asset PRIMARY KEY (repository_id, id),
    CONSTRAINT uq_asset_repository_path UNIQUE (repository_id, path_hash),
    CONSTRAINT fk_asset_repository FOREIGN KEY (repository_id) REFERENCES repository (id) ON DELETE CASCADE,
    CONSTRAINT fk_asset_package FOREIGN KEY (package_id) REFERENCES package (id) ON DELETE SET NULL,
    CONSTRAINT fk_asset_version FOREIGN KEY (version_id) REFERENCES version (id) ON DELETE SET NULL,
    INDEX ix_asset_id (id),
    INDEX ix_asset_parent (repository_id, parent_hash, name),
    INDEX ix_asset_version (version_id),
    INDEX ix_asset_package (package_id),
    INDEX ix_asset_sha256 (sha256),
    INDEX ix_asset_sha1 (sha1),
    INDEX ix_asset_status_deleted (status, deleted_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE directory (
    repository_id BIGINT NOT NULL,
    path_hash VARBINARY(32) NOT NULL,
    parent_hash VARBINARY(32) NOT NULL,
    path VARCHAR(1024) NOT NULL,
    name VARCHAR(512) NOT NULL,
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    CONSTRAINT pk_directory PRIMARY KEY (repository_id, path_hash),
    CONSTRAINT fk_directory_repository FOREIGN KEY (repository_id) REFERENCES repository (id) ON DELETE CASCADE,
    INDEX ix_directory_parent (repository_id, parent_hash, name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE proxy_entry (
    repository_id BIGINT NOT NULL,
    id BIGINT NOT NULL AUTO_INCREMENT,
    path VARCHAR(1024) NOT NULL,
    path_hash VARBINARY(32) NOT NULL,
    mutable BOOLEAN NOT NULL DEFAULT FALSE,
    etag VARCHAR(512) NOT NULL DEFAULT '',
    last_modified VARCHAR(64) NOT NULL DEFAULT '',
    content_type VARCHAR(255) NOT NULL DEFAULT '',
    size BIGINT NOT NULL DEFAULT 0,
    sha256 CHAR(64) NOT NULL DEFAULT '',
    sha1 CHAR(40) NOT NULL DEFAULT '',
    negative BOOLEAN NOT NULL DEFAULT FALSE,
    fetched_at DATETIME(6) NULL,
    expires_at DATETIME(6) NULL,
    lease_owner VARCHAR(128) NOT NULL DEFAULT '',
    lease_until DATETIME(6) NULL,
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    CONSTRAINT pk_proxy_entry PRIMARY KEY (repository_id, id),
    CONSTRAINT uq_proxy_entry_repository_path UNIQUE (repository_id, path_hash),
    CONSTRAINT fk_proxy_entry_repository FOREIGN KEY (repository_id) REFERENCES repository (id) ON DELETE CASCADE,
    INDEX ix_proxy_entry_id (id),
    INDEX ix_proxy_entry_path (repository_id, path(700))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE user_account (
    id BIGINT NOT NULL AUTO_INCREMENT,
    username VARCHAR(128) NOT NULL,
    source VARCHAR(16) NOT NULL,
    display_name VARCHAR(255) NOT NULL DEFAULT '',
    email VARCHAR(255) NOT NULL DEFAULT '',
    password_hash VARCHAR(255) NOT NULL DEFAULT '',
    must_change_password BOOLEAN NOT NULL DEFAULT FALSE,
    status VARCHAR(16) NOT NULL DEFAULT 'active',
    failed_logins INT NOT NULL DEFAULT 0,
    locked_until DATETIME(6) NULL,
    last_login_at DATETIME(6) NULL,
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    CONSTRAINT pk_user_account PRIMARY KEY (id),
    CONSTRAINT uq_user_account_username UNIQUE (username)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE local_group (
    id BIGINT NOT NULL AUTO_INCREMENT,
    name VARCHAR(128) NOT NULL,
    description VARCHAR(512) NOT NULL DEFAULT '',
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    CONSTRAINT pk_local_group PRIMARY KEY (id),
    CONSTRAINT uq_local_group_name UNIQUE (name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE user_group (
    user_id BIGINT NOT NULL,
    group_name VARCHAR(128) NOT NULL,
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    CONSTRAINT pk_user_group PRIMARY KEY (user_id, group_name),
    CONSTRAINT fk_user_group_user FOREIGN KEY (user_id) REFERENCES user_account (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE session (
    id VARBINARY(64) NOT NULL,
    user_id BIGINT NOT NULL,
    remote_addr VARCHAR(64) NOT NULL DEFAULT '',
    user_agent VARCHAR(512) NOT NULL DEFAULT '',
    last_seen_at DATETIME(6) NOT NULL,
    expires_at DATETIME(6) NOT NULL,
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    CONSTRAINT pk_session PRIMARY KEY (id),
    CONSTRAINT fk_session_user FOREIGN KEY (user_id) REFERENCES user_account (id) ON DELETE CASCADE,
    INDEX ix_session_user (user_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE token (
    id BIGINT NOT NULL AUTO_INCREMENT,
    name VARCHAR(128) NOT NULL,
    hash VARBINARY(64) NOT NULL,
    display_prefix VARCHAR(16) NOT NULL,
    owner_user_id BIGINT NULL,
    owner_group VARCHAR(128) NOT NULL DEFAULT '',
    scopes VARCHAR(64) NOT NULL,
    repositories JSON NOT NULL DEFAULT ('[]'),
    expires_at DATETIME(6) NOT NULL,
    last_used_at DATETIME(6) NULL,
    revoked_at DATETIME(6) NULL,
    created_by VARCHAR(128) NOT NULL,
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    CONSTRAINT pk_token PRIMARY KEY (id),
    CONSTRAINT uq_token_hash UNIQUE (hash),
    CONSTRAINT fk_token_owner_user FOREIGN KEY (owner_user_id) REFERENCES user_account (id) ON DELETE CASCADE,
    INDEX ix_token_owner_user (owner_user_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE access_grant (
    id BIGINT NOT NULL AUTO_INCREMENT,
    subject_type VARCHAR(16) NOT NULL,
    subject VARCHAR(128) NOT NULL,
    repository VARCHAR(200) NOT NULL DEFAULT '',
    repository_format VARCHAR(32) NOT NULL DEFAULT '',
    path_prefix VARCHAR(1024) NOT NULL DEFAULT '',
    action VARCHAR(16) NOT NULL,
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    CONSTRAINT pk_access_grant PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE setting (
    `key` VARCHAR(128) NOT NULL,
    value JSON NOT NULL,
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    CONSTRAINT pk_setting PRIMARY KEY (`key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE audit_log (
    id BIGINT NOT NULL AUTO_INCREMENT,
    occurred_at DATETIME(6) NOT NULL,
    actor VARCHAR(128) NOT NULL,
    remote_addr VARCHAR(64) NOT NULL DEFAULT '',
    action VARCHAR(64) NOT NULL,
    repository VARCHAR(200) NOT NULL DEFAULT '',
    path VARCHAR(2048) NOT NULL DEFAULT '',
    result VARCHAR(16) NOT NULL,
    details JSON NOT NULL DEFAULT ('{}'),
    CONSTRAINT pk_audit_log PRIMARY KEY (id, occurred_at),
    INDEX ix_audit_log_occurred (occurred_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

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
