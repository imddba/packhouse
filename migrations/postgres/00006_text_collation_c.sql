-- +goose Up
-- +goose StatementBegin
DO $$
DECLARE
  col record;
BEGIN
  FOR col IN
    SELECT table_name, column_name, data_type, character_maximum_length
    FROM information_schema.columns
    WHERE table_schema = current_schema()
      AND table_name <> 'goose_db_version'
      AND table_name NOT IN (SELECT c.relname FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = current_schema())
      AND data_type IN ('text', 'character varying')
      AND collation_name IS DISTINCT FROM 'C'
  LOOP
    EXECUTE format(
      'ALTER TABLE %I ALTER COLUMN %I TYPE %s COLLATE "C"',
      col.table_name, col.column_name,
      CASE WHEN col.character_maximum_length IS NULL THEN col.data_type
           ELSE format('%s(%s)', col.data_type, col.character_maximum_length) END
    );
  END LOOP;
END
$$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$
DECLARE
  col record;
BEGIN
  FOR col IN
    SELECT table_name, column_name, data_type, character_maximum_length
    FROM information_schema.columns
    WHERE table_schema = current_schema()
      AND table_name <> 'goose_db_version'
      AND table_name NOT IN (SELECT c.relname FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = current_schema())
      AND data_type IN ('text', 'character varying')
      AND collation_name = 'C'
  LOOP
    EXECUTE format(
      'ALTER TABLE %I ALTER COLUMN %I TYPE %s COLLATE "default"',
      col.table_name, col.column_name,
      CASE WHEN col.character_maximum_length IS NULL THEN col.data_type
           ELSE format('%s(%s)', col.data_type, col.character_maximum_length) END
    );
  END LOOP;
END
$$;
-- +goose StatementEnd
