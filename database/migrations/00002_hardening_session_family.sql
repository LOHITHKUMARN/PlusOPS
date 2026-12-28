-- +goose Up
-- +goose StatementBegin
ALTER TABLE sessions
    ADD COLUMN IF NOT EXISTS family_id UUID NOT NULL DEFAULT gen_random_uuid(),
    ADD COLUMN IF NOT EXISTS replaced_by_session_id UUID REFERENCES sessions(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS idx_sessions_family_id ON sessions(family_id);
CREATE INDEX IF NOT EXISTS idx_audit_logs_actor ON audit_logs(actor_user_id, created_at DESC);

ALTER TABLE users
    DROP CONSTRAINT IF EXISTS chk_users_email_lowercase;
ALTER TABLE users
    ADD CONSTRAINT chk_users_email_lowercase CHECK (email = LOWER(email));
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE users DROP CONSTRAINT IF EXISTS chk_users_email_lowercase;
DROP INDEX IF EXISTS idx_audit_logs_actor;
DROP INDEX IF EXISTS idx_sessions_family_id;
ALTER TABLE sessions
    DROP COLUMN IF EXISTS replaced_by_session_id,
    DROP COLUMN IF EXISTS family_id;
-- +goose StatementEnd
