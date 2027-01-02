-- +goose Up
CREATE TABLE asset_deletion (
    repository_id bigint NOT NULL,
    asset_id bigint NOT NULL,
    deleted_by varchar(255) COLLATE "C" NOT NULL,
    CONSTRAINT pk_asset_deletion PRIMARY KEY (repository_id, asset_id),
    CONSTRAINT fk_asset_deletion_asset FOREIGN KEY (repository_id, asset_id) REFERENCES asset (repository_id, id) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE asset_deletion;
