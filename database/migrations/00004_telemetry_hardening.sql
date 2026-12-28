-- +goose Up
-- +goose StatementBegin
ALTER TABLE hosts DROP CONSTRAINT IF EXISTS hosts_workspace_id_hostname_key;
ALTER TABLE hosts DROP CONSTRAINT IF EXISTS hosts_status_check;

ALTER TABLE hosts
    ADD COLUMN IF NOT EXISTS machine_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS physical_cores INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS swap_total_bytes BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS last_telemetry_at TIMESTAMPTZ;

UPDATE hosts SET machine_id = id::text WHERE machine_id = '';

CREATE UNIQUE INDEX IF NOT EXISTS idx_hosts_ws_machine_id ON hosts(workspace_id, machine_id);
CREATE INDEX IF NOT EXISTS idx_hosts_ws_hostname ON hosts(workspace_id, hostname);

ALTER TABLE hosts
    ADD CONSTRAINT hosts_status_check CHECK (status IN ('online', 'stale', 'offline'));

ALTER TABLE agents
    ADD COLUMN IF NOT EXISTS last_error TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS buffer_depth INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS dropped_samples BIGINT NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS agent_credentials (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    workspace_id UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    host_id UUID NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    agent_id UUID NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    enrollment_token_id UUID REFERENCES agent_tokens(id) ON DELETE SET NULL,
    token_prefix TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    last_used_at TIMESTAMPTZ,
    rotated_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_agent_credentials_agent ON agent_credentials(agent_id);

ALTER TABLE host_metric_samples
    ADD COLUMN IF NOT EXISTS sample_id UUID NOT NULL DEFAULT gen_random_uuid(),
    ADD COLUMN IF NOT EXISTS swap_used_pct DOUBLE PRECISION NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS swap_used_bytes BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS extra_metrics JSONB NOT NULL DEFAULT '{}'::jsonb;

CREATE UNIQUE INDEX IF NOT EXISTS idx_host_metric_samples_idempotency
    ON host_metric_samples(host_id, sample_id);

CREATE INDEX IF NOT EXISTS idx_host_metric_samples_collected_at
    ON host_metric_samples(collected_at);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_host_metric_samples_collected_at;
DROP INDEX IF EXISTS idx_host_metric_samples_idempotency;
ALTER TABLE host_metric_samples
    DROP COLUMN IF EXISTS extra_metrics,
    DROP COLUMN IF EXISTS swap_used_bytes,
    DROP COLUMN IF EXISTS swap_used_pct,
    DROP COLUMN IF EXISTS sample_id;

DROP TABLE IF EXISTS agent_credentials;

ALTER TABLE agents
    DROP COLUMN IF EXISTS dropped_samples,
    DROP COLUMN IF EXISTS buffer_depth,
    DROP COLUMN IF EXISTS last_error;

ALTER TABLE hosts DROP CONSTRAINT IF EXISTS hosts_status_check;
DROP INDEX IF EXISTS idx_hosts_ws_hostname;
DROP INDEX IF EXISTS idx_hosts_ws_machine_id;
ALTER TABLE hosts
    DROP COLUMN IF EXISTS last_telemetry_at,
    DROP COLUMN IF EXISTS swap_total_bytes,
    DROP COLUMN IF EXISTS physical_cores,
    DROP COLUMN IF EXISTS machine_id;
-- +goose StatementEnd
