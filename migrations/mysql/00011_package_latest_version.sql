-- +goose Up
SET SESSION innodb_ft_enable_stopword = OFF;

ALTER TABLE package ADD COLUMN latest_version VARCHAR(255) NOT NULL DEFAULT '', ADD COLUMN latest_revision BIGINT NOT NULL DEFAULT -1;

SET SESSION innodb_ft_enable_stopword = ON;

-- +goose Down
SET SESSION innodb_ft_enable_stopword = OFF;

ALTER TABLE package DROP COLUMN latest_revision, DROP COLUMN latest_version;

SET SESSION innodb_ft_enable_stopword = ON;
