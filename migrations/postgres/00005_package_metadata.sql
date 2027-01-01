-- +goose Up
ALTER TABLE package ADD COLUMN metadata jsonb NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE package DROP COLUMN metadata;
