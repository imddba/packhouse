-- +goose Up
CREATE TABLE asset_deletion (
    repository_id BIGINT NOT NULL,
    asset_id BIGINT NOT NULL,
    deleted_by VARCHAR(255) NOT NULL,
    CONSTRAINT pk_asset_deletion PRIMARY KEY (repository_id, asset_id),
    CONSTRAINT fk_asset_deletion_asset FOREIGN KEY (repository_id, asset_id) REFERENCES asset (repository_id, id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

-- +goose Down
DROP TABLE asset_deletion;
