-- +goose Up
CREATE TABLE package_latest (
    package_id BIGINT NOT NULL,
    version VARCHAR(255) NOT NULL,
    revision BIGINT NOT NULL,
    CONSTRAINT pk_package_latest PRIMARY KEY (package_id),
    CONSTRAINT fk_package_latest_package FOREIGN KEY (package_id) REFERENCES package (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

-- +goose Down
DROP TABLE package_latest;
