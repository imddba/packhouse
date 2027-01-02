-- +goose Up
ALTER TABLE asset ADD COLUMN deleted_by VARCHAR(255) NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE asset DROP COLUMN deleted_by;
