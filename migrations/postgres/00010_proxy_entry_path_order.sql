-- +goose Up
CREATE INDEX IF NOT EXISTS ix_proxy_entry_path_order ON proxy_entry (repository_id, path);

-- +goose Down
DROP INDEX IF EXISTS ix_proxy_entry_path_order;
