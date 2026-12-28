package audit

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Recorder writes append-only security and administrative audit events.
type Recorder struct {
	pool   *pgxpool.Pool
	logger *slog.Logger
}

// NewRecorder creates an audit Recorder.
func NewRecorder(pool *pgxpool.Pool, logger *slog.Logger) *Recorder {
	return &Recorder{pool: pool, logger: logger}
}

// Record inserts an audit log row asynchronously-safe (logs errors without failing the request).
func (r *Recorder) Record(ctx context.Context, orgID, workspaceID, actorUserID *uuid.UUID, action, resourceType, resourceID, ipAddress string, metadata map[string]any) {
	if r == nil || r.pool == nil {
		return
	}
	metaBytes := []byte("{}")
	if len(metadata) > 0 {
		if encoded, err := json.Marshal(metadata); err == nil {
			metaBytes = encoded
		}
	}

	const query = `
		INSERT INTO audit_logs (organization_id, workspace_id, actor_user_id, action, resource_type, resource_id, metadata, ip_address)
		VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8)
	`
	if _, err := r.pool.Exec(ctx, query, orgID, workspaceID, actorUserID, action, resourceType, resourceID, string(metaBytes), ipAddress); err != nil {
		r.logger.Error("failed to record audit log", "action", action, "error", err)
	}
}
