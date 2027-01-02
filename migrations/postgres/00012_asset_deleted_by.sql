-- +goose Up
ALTER TABLE asset ADD COLUMN deleted_by varchar(255) COLLATE "C" NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE asset DROP COLUMN deleted_by;
