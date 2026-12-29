package hosts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pulseops/pulseops/internal/audit"
	"github.com/pulseops/pulseops/internal/auth"
	"github.com/pulseops/pulseops/internal/config"
	"github.com/pulseops/pulseops/internal/metrics"
	"github.com/pulseops/pulseops/internal/organizations"
	"github.com/pulseops/pulseops/internal/rbac"
	"github.com/pulseops/pulseops/internal/realtime"
	"github.com/pulseops/pulseops/internal/security"
)

const (
	contextAgentOrgIDKey       = "agent_org_id"
	contextAgentWorkspaceIDKey = "agent_workspace_id"
	contextAgentTokenIDKey     = "agent_token_id"
	contextAgentIDKey          = "agent_id"
	contextAgentUIDKey         = "agent_uid"
	contextAgentHostIDKey      = "agent_host_id"
	contextAgentHostnameKey    = "agent_hostname"
	contextAgentCredIDKey      = "agent_cred_id"

	defaultSamplingSec = 10
	minSamplingSec     = 5
	maxSamplingSec     = 300
	maxBatchSamples    = 100
)

// Handler serves agent token management, host queries, and hardened agent telemetry ingestion.
type Handler struct {
	pool      *pgxpool.Pool
	collector *metrics.Collector
	hub       *realtime.Hub
	audit     *audit.Recorder
	cfg       *config.Config
	logger    *slog.Logger
}

// NewHandler creates a hosts Handler.
func NewHandler(pool *pgxpool.Pool, collector *metrics.Collector, hub *realtime.Hub, auditRec *audit.Recorder, cfg *config.Config, logger *slog.Logger) *Handler {
	return &Handler{
		pool:      pool,
		collector: collector,
		hub:       hub,
		audit:     auditRec,
		cfg:       cfg,
		logger:    logger,
	}
}

// EnrollmentAuthMiddleware validates workspace enrollment tokens (`po_agt_...`) for /agent/register only.
func (h *Handler) EnrollmentAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		rawToken, ok := extractBearer(c)
		if !ok || !strings.HasPrefix(rawToken, "po_agt_") {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "missing or invalid enrollment token", "code": "unauthorized", "request_id": c.GetString("request_id")})
			return
		}

		tokenHash := security.HashToken(rawToken)
		var tokenID, orgID, wsID uuid.UUID
		var revokedAt *time.Time
		err := h.pool.QueryRow(c.Request.Context(), `
			SELECT id, organization_id, workspace_id, revoked_at
			FROM agent_tokens
			WHERE token_hash = $1
		`, tokenHash).Scan(&tokenID, &orgID, &wsID, &revokedAt)
		if err != nil || revokedAt != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "invalid or revoked enrollment token", "code": "unauthorized", "request_id": c.GetString("request_id")})
			return
		}

		_, _ = h.pool.Exec(c.Request.Context(), `UPDATE agent_tokens SET last_used_at = NOW() WHERE id = $1`, tokenID)
		c.Set(contextAgentTokenIDKey, tokenID)
		c.Set(contextAgentOrgIDKey, orgID)
		c.Set(contextAgentWorkspaceIDKey, wsID)
		c.Next()
	}
}

// RuntimeAgentAuthMiddleware validates agent-bound runtime credentials (`po_run_...`) for heartbeat/metrics/rotate.
func (h *Handler) RuntimeAgentAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		rawToken, ok := extractBearer(c)
		if !ok || !strings.HasPrefix(rawToken, "po_run_") {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "missing or invalid runtime credential", "code": "unauthorized", "request_id": c.GetString("request_id")})
			return
		}

		tokenHash := security.HashToken(rawToken)
		var credID, orgID, wsID, hostID, agentID uuid.UUID
		var agentUID, hostname, agentStatus string
		var revokedAt *time.Time

		err := h.pool.QueryRow(c.Request.Context(), `
			SELECT ac.id, ac.organization_id, ac.workspace_id, ac.host_id, ac.agent_id,
			       ac.revoked_at, a.agent_uid, a.status, h.hostname
			FROM agent_credentials ac
			JOIN agents a ON a.id = ac.agent_id
			JOIN hosts h ON h.id = ac.host_id
			WHERE ac.token_hash = $1
		`, tokenHash).Scan(&credID, &orgID, &wsID, &hostID, &agentID, &revokedAt, &agentUID, &agentStatus, &hostname)
		if err != nil || revokedAt != nil || agentStatus != "active" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "invalid or revoked agent credential", "code": "unauthorized", "request_id": c.GetString("request_id")})
			return
		}

		_, _ = h.pool.Exec(c.Request.Context(), `UPDATE agent_credentials SET last_used_at = NOW() WHERE id = $1`, credID)
		c.Set(contextAgentCredIDKey, credID)
		c.Set(contextAgentOrgIDKey, orgID)
		c.Set(contextAgentWorkspaceIDKey, wsID)
		c.Set(contextAgentHostIDKey, hostID)
		c.Set(contextAgentIDKey, agentID)
		c.Set(contextAgentUIDKey, agentUID)
		c.Set(contextAgentHostnameKey, hostname)
		// Set client identity for per-agent rate limiting
		c.Set("rate_limit_subject", agentID.String())
		c.Next()
	}
}

func extractBearer(c *gin.Context) (string, bool) {
	header := c.GetHeader("Authorization")
	if header == "" || !strings.HasPrefix(header, "Bearer ") {
		return "", false
	}
	tok := strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
	return tok, tok != ""
}

type createTokenRequest struct {
	Name string `json:"name" binding:"required,min=2,max=80"`
}

type agentTokenDTO struct {
	ID          uuid.UUID  `json:"id"`
	Name        string     `json:"name"`
	TokenPrefix string     `json:"token_prefix"`
	LastUsedAt  *time.Time `json:"last_used_at"`
	RevokedAt   *time.Time `json:"revoked_at"`
	CreatedAt   time.Time  `json:"created_at"`
}

// CreateAgentToken issues a workspace-scoped enrollment token (`po_agt_...`, engineer+).
func (h *Handler) CreateAgentToken(c *gin.Context) {
	orgID, wsID, ok := organizations.RequireWorkspaceRole(h.pool, c, rbac.RoleEngineer)
	if !ok {
		return
	}
	userID, _ := auth.CurrentUserID(c)

	var req createTokenRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid token name", "code": "bad_request", "request_id": c.GetString("request_id")})
		return
	}

	secretPart, err := security.GenerateRandomToken(24)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	rawToken := "po_agt_" + secretPart
	prefix := rawToken[:14]
	tokenHash := security.HashToken(rawToken)

	var dto agentTokenDTO
	err = h.pool.QueryRow(c.Request.Context(), `
		INSERT INTO agent_tokens (organization_id, workspace_id, name, token_prefix, token_hash, created_by)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, name, token_prefix, last_used_at, revoked_at, created_at
	`, orgID, wsID, strings.TrimSpace(req.Name), prefix, tokenHash, userID).
		Scan(&dto.ID, &dto.Name, &dto.TokenPrefix, &dto.LastUsedAt, &dto.RevokedAt, &dto.CreatedAt)
	if err != nil {
		h.logger.Error("create agent token failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	h.audit.Record(c.Request.Context(), &orgID, &wsID, &userID, "agent_token.created", "agent_token", dto.ID.String(), c.ClientIP(), map[string]any{
		"name": dto.Name,
	})
	c.JSON(http.StatusCreated, gin.H{
		"agent_token": dto,
		"raw_token":   rawToken,
	})
}

// ListAgentTokens lists workspace enrollment tokens (viewer+).
func (h *Handler) ListAgentTokens(c *gin.Context) {
	orgID, wsID, ok := organizations.RequireWorkspaceRole(h.pool, c, rbac.RoleViewer)
	if !ok {
		return
	}

	rows, err := h.pool.Query(c.Request.Context(), `
		SELECT id, name, token_prefix, last_used_at, revoked_at, created_at
		FROM agent_tokens
		WHERE organization_id = $1 AND workspace_id = $2
		ORDER BY created_at DESC
	`, orgID, wsID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	defer rows.Close()

	tokens := make([]agentTokenDTO, 0)
	for rows.Next() {
		var t agentTokenDTO
		if err := rows.Scan(&t.ID, &t.Name, &t.TokenPrefix, &t.LastUsedAt, &t.RevokedAt, &t.CreatedAt); err == nil {
			tokens = append(tokens, t)
		}
	}
	c.JSON(http.StatusOK, gin.H{"agent_tokens": tokens})
}

// RevokeAgentToken revokes a workspace enrollment token (engineer+).
func (h *Handler) RevokeAgentToken(c *gin.Context) {
	orgID, wsID, ok := organizations.RequireWorkspaceRole(h.pool, c, rbac.RoleEngineer)
	if !ok {
		return
	}
	userID, _ := auth.CurrentUserID(c)

	tokenID, err := uuid.Parse(c.Param("tokenId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid token id", "code": "bad_request", "request_id": c.GetString("request_id")})
		return
	}

	tag, err := h.pool.Exec(c.Request.Context(), `
		UPDATE agent_tokens SET revoked_at = NOW()
		WHERE id = $1 AND organization_id = $2 AND workspace_id = $3 AND revoked_at IS NULL
	`, tokenID, orgID, wsID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	if tag.RowsAffected() == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "agent token not found or already revoked", "code": "not_found", "request_id": c.GetString("request_id")})
		return
	}

	h.audit.Record(c.Request.Context(), &orgID, &wsID, &userID, "agent_token.revoked", "agent_token", tokenID.String(), c.ClientIP(), nil)
	c.JSON(http.StatusOK, gin.H{"message": "agent token revoked"})
}

// RevokeHostCredential revokes all runtime credentials for a host's agent (engineer+).
func (h *Handler) RevokeHostCredential(c *gin.Context) {
	orgID, wsID, ok := organizations.RequireWorkspaceRole(h.pool, c, rbac.RoleEngineer)
	if !ok {
		return
	}
	userID, _ := auth.CurrentUserID(c)

	hostID, err := uuid.Parse(c.Param("hostId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid host id", "code": "bad_request", "request_id": c.GetString("request_id")})
		return
	}

	tag, err := h.pool.Exec(c.Request.Context(), `
		UPDATE agent_credentials SET revoked_at = NOW()
		WHERE organization_id = $1 AND workspace_id = $2 AND host_id = $3 AND revoked_at IS NULL
	`, orgID, wsID, hostID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	if tag.RowsAffected() == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "no active runtime credentials for host", "code": "not_found", "request_id": c.GetString("request_id")})
		return
	}

	h.audit.Record(c.Request.Context(), &orgID, &wsID, &userID, "agent_credential.revoked", "host", hostID.String(), c.ClientIP(), nil)
	c.JSON(http.StatusOK, gin.H{"message": "host runtime credentials revoked"})
}

type registerAgentRequest struct {
	AgentUID         string `json:"agent_uid" binding:"required,min=3,max=128"`
	MachineID        string `json:"machine_id" binding:"max=128"`
	Version          string `json:"version" binding:"required,max=32"`
	Hostname         string `json:"hostname" binding:"required,min=1,max=255"`
	OS               string `json:"os" binding:"required,max=64"`
	Platform         string `json:"platform" binding:"max=128"`
	Arch             string `json:"arch" binding:"required,max=32"`
	IPAddress        string `json:"ip_address" binding:"max=64"`
	CPUCores         int    `json:"cpu_cores" binding:"min=0,max=4096"`
	PhysicalCores    int    `json:"physical_cores" binding:"min=0,max=4096"`
	TotalMemoryBytes int64  `json:"total_memory_bytes" binding:"min=0"`
	SwapTotalBytes   int64  `json:"swap_total_bytes" binding:"min=0"`
}

// RegisterAgent enrolls a host + agent using an enrollment token and issues a bound runtime credential (`po_run_...`).
func (h *Handler) RegisterAgent(c *gin.Context) {
	orgID := c.MustGet(contextAgentOrgIDKey).(uuid.UUID)
	wsID := c.MustGet(contextAgentWorkspaceIDKey).(uuid.UUID)
	enrollTokenID := c.MustGet(contextAgentTokenIDKey).(uuid.UUID)

	var req registerAgentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid agent registration payload", "code": "bad_request", "request_id": c.GetString("request_id")})
		return
	}

	machineID := strings.TrimSpace(req.MachineID)
	if machineID == "" {
		machineID = strings.TrimSpace(req.AgentUID)
	}
	ipAddr := strings.TrimSpace(req.IPAddress)
	if ipAddr == "" {
		ipAddr = c.ClientIP()
	}

	ctx := c.Request.Context()
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	defer tx.Rollback(ctx)

	var hostID uuid.UUID
	err = tx.QueryRow(ctx, `
		INSERT INTO hosts (
			organization_id, workspace_id, machine_id, hostname, os, platform, arch, ip_address,
			cpu_cores, physical_cores, total_memory_bytes, swap_total_bytes, status, last_seen_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, 'online', NOW())
		ON CONFLICT (workspace_id, machine_id)
		DO UPDATE SET hostname = EXCLUDED.hostname, os = EXCLUDED.os, platform = EXCLUDED.platform,
		              arch = EXCLUDED.arch, ip_address = EXCLUDED.ip_address,
		              cpu_cores = EXCLUDED.cpu_cores, physical_cores = EXCLUDED.physical_cores,
		              total_memory_bytes = EXCLUDED.total_memory_bytes, swap_total_bytes = EXCLUDED.swap_total_bytes,
		              status = 'online', last_seen_at = NOW(), updated_at = NOW()
		RETURNING id
	`, orgID, wsID, machineID, strings.TrimSpace(req.Hostname), req.OS, req.Platform, req.Arch, ipAddr,
		req.CPUCores, req.PhysicalCores, req.TotalMemoryBytes, req.SwapTotalBytes).Scan(&hostID)
	if err != nil {
		h.logger.Error("upsert host failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	var agentID uuid.UUID
	var interval int
	err = tx.QueryRow(ctx, `
		INSERT INTO agents (organization_id, workspace_id, host_id, agent_uid, version, sampling_interval_sec, status, last_heartbeat_at)
		VALUES ($1, $2, $3, $4, $5, $6, 'active', NOW())
		ON CONFLICT (workspace_id, agent_uid)
		DO UPDATE SET host_id = EXCLUDED.host_id, version = EXCLUDED.version, status = 'active',
		              last_heartbeat_at = NOW(), updated_at = NOW()
		RETURNING id, sampling_interval_sec
	`, orgID, wsID, hostID, strings.TrimSpace(req.AgentUID), req.Version, defaultSamplingSec).Scan(&agentID, &interval)
	if err != nil {
		h.logger.Error("upsert agent failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	// Issue a new runtime credential bound to (orgID, wsID, hostID, agentID).
	secretPart, err := security.GenerateRandomToken(28)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	runtimeToken := "po_run_" + secretPart
	runtimePrefix := runtimeToken[:14]
	runtimeHash := security.HashToken(runtimeToken)

	if _, err := tx.Exec(ctx, `
		INSERT INTO agent_credentials (organization_id, workspace_id, host_id, agent_id, enrollment_token_id, token_prefix, token_hash)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, orgID, wsID, hostID, agentID, enrollTokenID, runtimePrefix, runtimeHash); err != nil {
		h.logger.Error("insert agent credential failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	if err := tx.Commit(ctx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	interval = clampSamplingInterval(interval)
	c.JSON(http.StatusOK, gin.H{
		"host_id":               hostID,
		"agent_id":              agentID,
		"runtime_token":         runtimeToken,
		"sampling_interval_sec": interval,
	})
}

// RotateRuntimeCredential atomically rotates an agent's runtime credential.
func (h *Handler) RotateRuntimeCredential(c *gin.Context) {
	orgID := c.MustGet(contextAgentOrgIDKey).(uuid.UUID)
	wsID := c.MustGet(contextAgentWorkspaceIDKey).(uuid.UUID)
	hostID := c.MustGet(contextAgentHostIDKey).(uuid.UUID)
	agentID := c.MustGet(contextAgentIDKey).(uuid.UUID)
	credID := c.MustGet(contextAgentCredIDKey).(uuid.UUID)

	secretPart, err := security.GenerateRandomToken(28)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	newToken := "po_run_" + secretPart
	newPrefix := newToken[:14]
	newHash := security.HashToken(newToken)

	ctx := c.Request.Context()
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `UPDATE agent_credentials SET rotated_at = NOW(), revoked_at = NOW() WHERE id = $1`, credID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO agent_credentials (organization_id, workspace_id, host_id, agent_id, token_prefix, token_hash)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, orgID, wsID, hostID, agentID, newPrefix, newHash); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	if err := tx.Commit(ctx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	c.JSON(http.StatusOK, gin.H{"runtime_token": newToken})
}

type heartbeatRequest struct {
	AgentUID       string `json:"agent_uid"`
	BufferDepth    int    `json:"buffer_depth" binding:"min=0"`
	DroppedSamples int64  `json:"dropped_samples" binding:"min=0"`
	LastError      string `json:"last_error" binding:"max=512"`
}

// Heartbeat updates agent liveness and returns bounded remote sampling config.
func (h *Handler) Heartbeat(c *gin.Context) {
	agentID := c.MustGet(contextAgentIDKey).(uuid.UUID)
	hostID := c.MustGet(contextAgentHostIDKey).(uuid.UUID)
	boundUID := c.GetString(contextAgentUIDKey)

	var req heartbeatRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid heartbeat payload", "code": "bad_request", "request_id": c.GetString("request_id")})
		return
	}
	if req.AgentUID != "" && req.AgentUID != boundUID {
		c.JSON(http.StatusForbidden, gin.H{"error": "credential is not bound to this agent", "code": "agent_impersonation_forbidden", "request_id": c.GetString("request_id")})
		return
	}

	ctx := c.Request.Context()
	var interval int
	err := h.pool.QueryRow(ctx, `
		UPDATE agents
		SET last_heartbeat_at = NOW(), updated_at = NOW(), status = 'active',
		    buffer_depth = $2, dropped_samples = $3, last_error = $4
		WHERE id = $1
		RETURNING sampling_interval_sec
	`, agentID, req.BufferDepth, req.DroppedSamples, req.LastError).Scan(&interval)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	_, _ = h.pool.Exec(ctx, `UPDATE hosts SET status = 'online', last_seen_at = NOW(), updated_at = NOW() WHERE id = $1`, hostID)
	h.hub.Broadcast(c.MustGet(contextAgentWorkspaceIDKey).(uuid.UUID), realtime.Event{
		Type:        "host_heartbeat",
		WorkspaceID: c.MustGet(contextAgentWorkspaceIDKey).(uuid.UUID),
		HostID:      hostID,
		Hostname:    c.GetString(contextAgentHostnameKey),
		Timestamp:   time.Now().UTC(),
		Payload:     gin.H{"status": "online", "buffer_depth": req.BufferDepth},
	})
	c.JSON(http.StatusOK, gin.H{
		"status":                "ok",
		"sampling_interval_sec": clampSamplingInterval(interval),
	})
}

type metricSampleInput struct {
	SampleID          uuid.UUID      `json:"sample_id" binding:"required"`
	CollectedAt       time.Time      `json:"collected_at" binding:"required"`
	CPUUsagePct       float64        `json:"cpu_usage_pct"`
	MemoryUsedPct     float64        `json:"memory_used_pct"`
	MemoryUsedBytes   int64          `json:"memory_used_bytes"`
	SwapUsedPct       float64        `json:"swap_used_pct"`
	SwapUsedBytes     int64          `json:"swap_used_bytes"`
	DiskUsedPct       float64        `json:"disk_used_pct"`
	DiskReadBytesSec  float64        `json:"disk_read_bytes_sec"`
	DiskWriteBytesSec float64        `json:"disk_write_bytes_sec"`
	NetRxBytesSec     float64        `json:"net_rx_bytes_sec"`
	NetTxBytesSec     float64        `json:"net_tx_bytes_sec"`
	UptimeSeconds     int64          `json:"uptime_seconds"`
	ProcessCount      int            `json:"process_count"`
	ExtraMetrics      map[string]any `json:"extra_metrics,omitempty"`
}

type ingestMetricsRequest struct {
	AgentUID       string              `json:"agent_uid"`
	BufferDepth    int                 `json:"buffer_depth" binding:"min=0"`
	DroppedSamples int64               `json:"dropped_samples" binding:"min=0"`
	Samples        []metricSampleInput `json:"samples" binding:"required,min=1,max=100,dive"`
}

// IngestMetrics performs idempotent, validated telemetry ingestion bound to the authenticated agent credential.
func (h *Handler) IngestMetrics(c *gin.Context) {
	orgID := c.MustGet(contextAgentOrgIDKey).(uuid.UUID)
	wsID := c.MustGet(contextAgentWorkspaceIDKey).(uuid.UUID)
	hostID := c.MustGet(contextAgentHostIDKey).(uuid.UUID)
	agentID := c.MustGet(contextAgentIDKey).(uuid.UUID)
	boundUID := c.GetString(contextAgentUIDKey)
	hostname := c.GetString(contextAgentHostnameKey)

	var req ingestMetricsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid metrics batch payload", "code": "bad_request", "request_id": c.GetString("request_id")})
		return
	}
	if req.AgentUID != "" && req.AgentUID != boundUID {
		c.JSON(http.StatusForbidden, gin.H{"error": "credential is not bound to this agent", "code": "agent_impersonation_forbidden", "request_id": c.GetString("request_id")})
		return
	}
	if len(req.Samples) > maxBatchSamples {
		c.JSON(http.StatusBadRequest, gin.H{"error": "batch exceeds maximum sample count", "code": "batch_too_large", "request_id": c.GetString("request_id")})
		return
	}

	now := time.Now().UTC()
	maxFuture := now.Add(2 * time.Minute)
	minPast := now.Add(-time.Duration(h.cfg.TelemetryRetentionDays) * 24 * time.Hour)

	for _, s := range req.Samples {
		if err := validateSample(s, minPast, maxFuture); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "invalid_metric_sample", "request_id": c.GetString("request_id")})
			return
		}
	}

	ctx := c.Request.Context()
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	defer tx.Rollback(ctx)

	var accepted, deduplicated int
	var latest metricSampleInput
	for _, s := range req.Samples {
		extraBytes := []byte("{}")
		if len(s.ExtraMetrics) > 0 {
			if b, err := json.Marshal(s.ExtraMetrics); err == nil {
				extraBytes = b
			}
		}

		tag, err := tx.Exec(ctx, `
			INSERT INTO host_metric_samples (
				organization_id, workspace_id, host_id, sample_id, collected_at,
				cpu_usage_pct, memory_used_pct, memory_used_bytes, swap_used_pct, swap_used_bytes,
				disk_used_pct, disk_read_bytes_sec, disk_write_bytes_sec, net_rx_bytes_sec, net_tx_bytes_sec,
				uptime_seconds, process_count, extra_metrics
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18::jsonb)
			ON CONFLICT (host_id, sample_id) DO NOTHING
		`, orgID, wsID, hostID, s.SampleID, s.CollectedAt,
			s.CPUUsagePct, s.MemoryUsedPct, s.MemoryUsedBytes, s.SwapUsedPct, s.SwapUsedBytes,
			s.DiskUsedPct, s.DiskReadBytesSec, s.DiskWriteBytesSec, s.NetRxBytesSec, s.NetTxBytesSec,
			s.UptimeSeconds, s.ProcessCount, string(extraBytes),
		)
		if err != nil {
			h.logger.Error("insert metric sample failed", "error", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
			return
		}
		if tag.RowsAffected() > 0 {
			accepted++
		} else {
			deduplicated++
		}
		if latest.CollectedAt.IsZero() || s.CollectedAt.After(latest.CollectedAt) {
			latest = s
		}
	}

	// Only advance last_telemetry_at if newer; never mark an offline host online from old replayed samples.
	_, _ = tx.Exec(ctx, `
		UPDATE hosts
		SET last_telemetry_at = GREATEST(COALESCE(last_telemetry_at, $2), $2),
		    updated_at = NOW()
		WHERE id = $1
	`, hostID, latest.CollectedAt)

	_, _ = tx.Exec(ctx, `
		UPDATE agents
		SET buffer_depth = $2, dropped_samples = $3, updated_at = NOW()
		WHERE id = $1
	`, agentID, req.BufferDepth, req.DroppedSamples)

	if err := tx.Commit(ctx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	// Freshness guard inside RecordHostSample prevents delayed samples from overwriting newer Prometheus gauges.
	h.collector.RecordHostSample(orgID.String(), wsID.String(), hostID.String(), hostname, metrics.Sample{
		CollectedAt:       latest.CollectedAt,
		CPUUsagePct:       latest.CPUUsagePct,
		MemoryUsedPct:     latest.MemoryUsedPct,
		MemoryUsedBytes:   latest.MemoryUsedBytes,
		SwapUsedPct:       latest.SwapUsedPct,
		DiskUsedPct:       latest.DiskUsedPct,
		DiskReadBytesSec:  latest.DiskReadBytesSec,
		DiskWriteBytesSec: latest.DiskWriteBytesSec,
		NetRxBytesSec:     latest.NetRxBytesSec,
		NetTxBytesSec:     latest.NetTxBytesSec,
		UptimeSeconds:     latest.UptimeSeconds,
		ProcessCount:      latest.ProcessCount,
		BufferDepth:       req.BufferDepth,
		DroppedSamples:    req.DroppedSamples,
	})

	h.hub.Broadcast(wsID, realtime.Event{
		Type:        "metric_sample",
		WorkspaceID: wsID,
		HostID:      hostID,
		Hostname:    hostname,
		Timestamp:   latest.CollectedAt,
		Payload:     latest,
	})

	c.JSON(http.StatusAccepted, gin.H{
		"accepted":     accepted,
		"deduplicated": deduplicated,
	})
}

func validateSample(s metricSampleInput, minPast, maxFuture time.Time) error {
	if s.SampleID == uuid.Nil {
		return errors.New("sample_id must be a valid non-nil UUID")
	}
	if s.CollectedAt.After(maxFuture) {
		return errors.New("collected_at cannot be in the future")
	}
	if s.CollectedAt.Before(minPast) {
		return errors.New("collected_at is older than configured retention window")
	}
	for _, f := range []float64{
		s.CPUUsagePct, s.MemoryUsedPct, s.SwapUsedPct, s.DiskUsedPct,
		s.DiskReadBytesSec, s.DiskWriteBytesSec, s.NetRxBytesSec, s.NetTxBytesSec,
	} {
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return errors.New("metric values must be finite numbers")
		}
	}
	if s.CPUUsagePct < 0 || s.CPUUsagePct > 100 ||
		s.MemoryUsedPct < 0 || s.MemoryUsedPct > 100 ||
		s.SwapUsedPct < 0 || s.SwapUsedPct > 100 ||
		s.DiskUsedPct < 0 || s.DiskUsedPct > 100 {
		return errors.New("percentage metrics must be between 0 and 100")
	}
	if s.MemoryUsedBytes < 0 || s.SwapUsedBytes < 0 || s.UptimeSeconds < 0 || s.ProcessCount < 0 ||
		s.DiskReadBytesSec < 0 || s.DiskWriteBytesSec < 0 || s.NetRxBytesSec < 0 || s.NetTxBytesSec < 0 {
		return errors.New("counter and size metrics cannot be negative")
	}
	return nil
}

type hostSummaryDTO struct {
	ID               uuid.UUID  `json:"id"`
	MachineID        string     `json:"machine_id"`
	Hostname         string     `json:"hostname"`
	OS               string     `json:"os"`
	Platform         string     `json:"platform"`
	Arch             string     `json:"arch"`
	IPAddress        string     `json:"ip_address"`
	CPUCores         int        `json:"cpu_cores"`
	PhysicalCores    int        `json:"physical_cores"`
	TotalMemoryBytes int64      `json:"total_memory_bytes"`
	SwapTotalBytes   int64      `json:"swap_total_bytes"`
	Status           string     `json:"status"`
	LastSeenAt       time.Time  `json:"last_seen_at"`
	LastHeartbeatAt  *time.Time `json:"last_heartbeat_at"`
	LastTelemetryAt  *time.Time `json:"last_telemetry_at"`
	AgentVersion     string     `json:"agent_version"`
	BufferDepth      int        `json:"buffer_depth"`
	DroppedSamples   int64      `json:"dropped_samples"`
	CPUUsagePct      float64    `json:"cpu_usage_pct"`
	MemoryUsedPct    float64    `json:"memory_used_pct"`
	SwapUsedPct      float64    `json:"swap_used_pct"`
	DiskUsedPct      float64    `json:"disk_used_pct"`
	NetRxBytesSec    float64    `json:"net_rx_bytes_sec"`
	NetTxBytesSec    float64    `json:"net_tx_bytes_sec"`
	UptimeSeconds    int64      `json:"uptime_seconds"`
	ProcessCount     int        `json:"process_count"`
}

// ListHosts returns all hosts in the workspace with online/stale/offline lifecycle state (viewer+).
func (h *Handler) ListHosts(c *gin.Context) {
	orgID, wsID, ok := organizations.RequireWorkspaceRole(h.pool, c, rbac.RoleViewer)
	if !ok {
		return
	}

	staleSec := h.cfg.HostStaleAfterSec
	offlineSec := h.cfg.HostOfflineAfterSec

	rows, err := h.pool.Query(c.Request.Context(), `
		SELECT h.id, h.machine_id, h.hostname, h.os, h.platform, h.arch, h.ip_address,
		       h.cpu_cores, h.physical_cores, h.total_memory_bytes, h.swap_total_bytes,
		       CASE
		           WHEN COALESCE(a.last_heartbeat_at, h.last_seen_at) > NOW() - make_interval(secs => $3) THEN 'online'
		           WHEN COALESCE(a.last_heartbeat_at, h.last_seen_at) > NOW() - make_interval(secs => $4) THEN 'stale'
		           ELSE 'offline'
		       END AS lifecycle_status,
		       h.last_seen_at, a.last_heartbeat_at, h.last_telemetry_at,
		       COALESCE(a.version, ''), COALESCE(a.buffer_depth, 0), COALESCE(a.dropped_samples, 0),
		       COALESCE(m.cpu_usage_pct, 0), COALESCE(m.memory_used_pct, 0), COALESCE(m.swap_used_pct, 0),
		       COALESCE(m.disk_used_pct, 0), COALESCE(m.net_rx_bytes_sec, 0), COALESCE(m.net_tx_bytes_sec, 0),
		       COALESCE(m.uptime_seconds, 0), COALESCE(m.process_count, 0)
		FROM hosts h
		LEFT JOIN agents a ON a.host_id = h.id
		LEFT JOIN LATERAL (
			SELECT cpu_usage_pct, memory_used_pct, swap_used_pct, disk_used_pct,
			       net_rx_bytes_sec, net_tx_bytes_sec, uptime_seconds, process_count
			FROM host_metric_samples s
			WHERE s.host_id = h.id
			ORDER BY s.collected_at DESC
			LIMIT 1
		) m ON TRUE
		WHERE h.organization_id = $1 AND h.workspace_id = $2
		ORDER BY h.last_seen_at DESC
	`, orgID, wsID, staleSec, offlineSec)
	if err != nil {
		h.logger.Error("list hosts failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	defer rows.Close()

	hosts := make([]hostSummaryDTO, 0)
	for rows.Next() {
		var item hostSummaryDTO
		if err := rows.Scan(
			&item.ID, &item.MachineID, &item.Hostname, &item.OS, &item.Platform, &item.Arch, &item.IPAddress,
			&item.CPUCores, &item.PhysicalCores, &item.TotalMemoryBytes, &item.SwapTotalBytes,
			&item.Status, &item.LastSeenAt, &item.LastHeartbeatAt, &item.LastTelemetryAt,
			&item.AgentVersion, &item.BufferDepth, &item.DroppedSamples,
			&item.CPUUsagePct, &item.MemoryUsedPct, &item.SwapUsedPct,
			&item.DiskUsedPct, &item.NetRxBytesSec, &item.NetTxBytesSec,
			&item.UptimeSeconds, &item.ProcessCount,
		); err == nil {
			hosts = append(hosts, item)
		}
	}

	c.JSON(http.StatusOK, gin.H{"hosts": hosts})
}

// GetHostDetail returns a single host's metadata, lifecycle state, and latest snapshot (viewer+).
func (h *Handler) GetHostDetail(c *gin.Context) {
	orgID, wsID, ok := organizations.RequireWorkspaceRole(h.pool, c, rbac.RoleViewer)
	if !ok {
		return
	}
	hostID, err := uuid.Parse(c.Param("hostId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid host id", "code": "bad_request", "request_id": c.GetString("request_id")})
		return
	}

	var item hostSummaryDTO
	err = h.pool.QueryRow(c.Request.Context(), `
		SELECT h.id, h.machine_id, h.hostname, h.os, h.platform, h.arch, h.ip_address,
		       h.cpu_cores, h.physical_cores, h.total_memory_bytes, h.swap_total_bytes,
		       CASE
		           WHEN COALESCE(a.last_heartbeat_at, h.last_seen_at) > NOW() - make_interval(secs => $4) THEN 'online'
		           WHEN COALESCE(a.last_heartbeat_at, h.last_seen_at) > NOW() - make_interval(secs => $5) THEN 'stale'
		           ELSE 'offline'
		       END AS lifecycle_status,
		       h.last_seen_at, a.last_heartbeat_at, h.last_telemetry_at,
		       COALESCE(a.version, ''), COALESCE(a.buffer_depth, 0), COALESCE(a.dropped_samples, 0),
		       COALESCE(m.cpu_usage_pct, 0), COALESCE(m.memory_used_pct, 0), COALESCE(m.swap_used_pct, 0),
		       COALESCE(m.disk_used_pct, 0), COALESCE(m.net_rx_bytes_sec, 0), COALESCE(m.net_tx_bytes_sec, 0),
		       COALESCE(m.uptime_seconds, 0), COALESCE(m.process_count, 0)
		FROM hosts h
		LEFT JOIN agents a ON a.host_id = h.id
		LEFT JOIN LATERAL (
			SELECT cpu_usage_pct, memory_used_pct, swap_used_pct, disk_used_pct,
			       net_rx_bytes_sec, net_tx_bytes_sec, uptime_seconds, process_count
			FROM host_metric_samples s
			WHERE s.host_id = h.id
			ORDER BY s.collected_at DESC
			LIMIT 1
		) m ON TRUE
		WHERE h.organization_id = $1 AND h.workspace_id = $2 AND h.id = $3
	`, orgID, wsID, hostID, h.cfg.HostStaleAfterSec, h.cfg.HostOfflineAfterSec).Scan(
		&item.ID, &item.MachineID, &item.Hostname, &item.OS, &item.Platform, &item.Arch, &item.IPAddress,
		&item.CPUCores, &item.PhysicalCores, &item.TotalMemoryBytes, &item.SwapTotalBytes,
		&item.Status, &item.LastSeenAt, &item.LastHeartbeatAt, &item.LastTelemetryAt,
		&item.AgentVersion, &item.BufferDepth, &item.DroppedSamples,
		&item.CPUUsagePct, &item.MemoryUsedPct, &item.SwapUsedPct,
		&item.DiskUsedPct, &item.NetRxBytesSec, &item.NetTxBytesSec,
		&item.UptimeSeconds, &item.ProcessCount,
	)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "host not found", "code": "not_found", "request_id": c.GetString("request_id")})
		return
	}

	c.JSON(http.StatusOK, gin.H{"host": item})
}

// GetHostMetrics returns bounded, paginated historical telemetry samples from PostgreSQL (viewer+).
func (h *Handler) GetHostMetrics(c *gin.Context) {
	orgID, wsID, ok := organizations.RequireWorkspaceRole(h.pool, c, rbac.RoleViewer)
	if !ok {
		return
	}

	hostID, err := uuid.Parse(c.Param("hostId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid host id", "code": "bad_request", "request_id": c.GetString("request_id")})
		return
	}

	to := time.Now().UTC()
	from := to.Add(-1 * time.Hour)
	if rawFrom := c.Query("from"); rawFrom != "" {
		parsed, err := time.Parse(time.RFC3339, rawFrom)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid 'from' timestamp (RFC3339 required)", "code": "bad_request", "request_id": c.GetString("request_id")})
			return
		}
		from = parsed.UTC()
	}
	if rawTo := c.Query("to"); rawTo != "" {
		parsed, err := time.Parse(time.RFC3339, rawTo)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid 'to' timestamp (RFC3339 required)", "code": "bad_request", "request_id": c.GetString("request_id")})
			return
		}
		to = parsed.UTC()
	}
	if to.Sub(from) > 7*24*time.Hour {
		c.JSON(http.StatusBadRequest, gin.H{"error": "query window cannot exceed 7 days", "code": "window_too_large", "request_id": c.GetString("request_id")})
		return
	}

	limit := 60
	if rawLimit := c.Query("limit"); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n >= 1 && n <= 500 {
			limit = n
		} else {
			c.JSON(http.StatusBadRequest, gin.H{"error": "limit must be between 1 and 500", "code": "bad_request", "request_id": c.GetString("request_id")})
			return
		}
	}
	offset := 0
	if rawOffset := c.Query("offset"); rawOffset != "" {
		if n, err := strconv.Atoi(rawOffset); err == nil && n >= 0 {
			offset = n
		} else {
			c.JSON(http.StatusBadRequest, gin.H{"error": "offset must be >= 0", "code": "bad_request", "request_id": c.GetString("request_id")})
			return
		}
	}

	ctx := c.Request.Context()
	var total int
	if err := h.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM host_metric_samples
		WHERE organization_id = $1 AND workspace_id = $2 AND host_id = $3
		  AND collected_at >= $4 AND collected_at <= $5
	`, orgID, wsID, hostID, from, to).Scan(&total); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	rows, err := h.pool.Query(ctx, `
		SELECT sample_id, collected_at, cpu_usage_pct, memory_used_pct, memory_used_bytes,
		       swap_used_pct, swap_used_bytes, disk_used_pct,
		       disk_read_bytes_sec, disk_write_bytes_sec, net_rx_bytes_sec, net_tx_bytes_sec,
		       uptime_seconds, process_count
		FROM host_metric_samples
		WHERE organization_id = $1 AND workspace_id = $2 AND host_id = $3
		  AND collected_at >= $4 AND collected_at <= $5
		ORDER BY collected_at DESC
		LIMIT $6 OFFSET $7
	`, orgID, wsID, hostID, from, to, limit, offset)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	defer rows.Close()

	samples := make([]metricSampleInput, 0)
	for rows.Next() {
		var s metricSampleInput
		if err := rows.Scan(
			&s.SampleID, &s.CollectedAt, &s.CPUUsagePct, &s.MemoryUsedPct, &s.MemoryUsedBytes,
			&s.SwapUsedPct, &s.SwapUsedBytes, &s.DiskUsedPct,
			&s.DiskReadBytesSec, &s.DiskWriteBytesSec, &s.NetRxBytesSec, &s.NetTxBytesSec,
			&s.UptimeSeconds, &s.ProcessCount,
		); err == nil {
			samples = append(samples, s)
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"source":  "postgresql",
		"samples": samples,
		"pagination": gin.H{
			"total":  total,
			"limit":  limit,
			"offset": offset,
		},
	})
}

// CleanupExpiredTelemetry deletes telemetry samples older than retentionDays.
func CleanupExpiredTelemetry(ctx context.Context, pool *pgxpool.Pool, retentionDays int) (int64, error) {
	if retentionDays < 1 {
		return 0, fmt.Errorf("retentionDays must be >= 1")
	}
	tag, err := pool.Exec(ctx, `
		DELETE FROM host_metric_samples
		WHERE collected_at < NOW() - make_interval(days => $1)
	`, retentionDays)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func clampSamplingInterval(v int) int {
	if v < minSamplingSec {
		return minSamplingSec
	}
	if v > maxSamplingSec {
		return maxSamplingSec
	}
	return v
}
