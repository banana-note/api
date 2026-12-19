-- +goose Up
CREATE TABLE notes (
    id uuid PRIMARY KEY,
    schema_version integer NOT NULL CHECK (schema_version > 0),
    revision integer NOT NULL DEFAULT 1 CHECK (revision > 0),
    content jsonb NOT NULL CHECK (jsonb_typeof(content) = 'object'),
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT statement_timestamp()
);

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Destructive rollback is disabled. Restore a reviewed backup into a separate database.';
END $$;
-- +goose StatementEnd
