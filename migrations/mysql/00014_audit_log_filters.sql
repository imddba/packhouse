-- +goose Up
ALTER TABLE audit_log
    ADD INDEX ix_audit_log_actor (actor, occurred_at, id),
    ADD INDEX ix_audit_log_action (action, occurred_at, id),
    ADD INDEX ix_audit_log_repository (repository, occurred_at, id),
    ADD INDEX ix_audit_log_result (result, occurred_at, id);

-- +goose Down
ALTER TABLE audit_log
    DROP INDEX ix_audit_log_result,
    DROP INDEX ix_audit_log_repository,
    DROP INDEX ix_audit_log_action,
    DROP INDEX ix_audit_log_actor;
