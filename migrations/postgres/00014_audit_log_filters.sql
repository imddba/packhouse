-- +goose Up
CREATE INDEX IF NOT EXISTS ix_audit_log_actor ON audit_log (actor, occurred_at, id);
CREATE INDEX IF NOT EXISTS ix_audit_log_action ON audit_log (action, occurred_at, id);
CREATE INDEX IF NOT EXISTS ix_audit_log_repository ON audit_log (repository, occurred_at, id);
CREATE INDEX IF NOT EXISTS ix_audit_log_result ON audit_log (result, occurred_at, id);

-- +goose Down
DROP INDEX IF EXISTS ix_audit_log_result;
DROP INDEX IF EXISTS ix_audit_log_repository;
DROP INDEX IF EXISTS ix_audit_log_action;
DROP INDEX IF EXISTS ix_audit_log_actor;
