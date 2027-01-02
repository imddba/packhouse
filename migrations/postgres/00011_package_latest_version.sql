-- +goose Up
ALTER TABLE package ADD COLUMN latest_version varchar(255) COLLATE "C" NOT NULL DEFAULT '';
ALTER TABLE package ADD COLUMN latest_revision bigint NOT NULL DEFAULT -1;

-- +goose Down
ALTER TABLE package DROP COLUMN latest_revision;
ALTER TABLE package DROP COLUMN latest_version;
