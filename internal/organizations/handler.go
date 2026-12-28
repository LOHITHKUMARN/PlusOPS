package organizations

import (
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pulseops/pulseops/internal/audit"
	"github.com/pulseops/pulseops/internal/auth"
	"github.com/pulseops/pulseops/internal/rbac"
)

var nonSlugChars = regexp.MustCompile(`[^a-z0-9-]+`)

// Handler serves organization, workspace, and RBAC membership endpoints.
type Handler struct {
	pool   *pgxpool.Pool
	audit  *audit.Recorder
	logger *slog.Logger
}

// NewHandler creates an organizations Handler.
func NewHandler(pool *pgxpool.Pool, auditRec *audit.Recorder, logger *slog.Logger) *Handler {
	return &Handler{
		pool:   pool,
		audit:  auditRec,
		logger: logger,
	}
}

type organizationDTO struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Slug      string    `json:"slug"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

type workspaceDTO struct {
	ID             uuid.UUID `json:"id"`
	OrganizationID uuid.UUID `json:"organization_id"`
	Name           string    `json:"name"`
	Slug           string    `json:"slug"`
	Environment    string    `json:"environment"`
	CreatedAt      time.Time `json:"created_at"`
}

type memberDTO struct {
	UserID    uuid.UUID `json:"user_id"`
	Email     string    `json:"email"`
	FullName  string    `json:"full_name"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"joined_at"`
}

type createOrgRequest struct {
	Name string `json:"name" binding:"required,min=2,max=100"`
}

type createWorkspaceRequest struct {
	Name        string `json:"name" binding:"required,min=2,max=100"`
	Environment string `json:"environment" binding:"omitempty,oneof=production staging development"`
}

type addMemberRequest struct {
	Email string `json:"email" binding:"required,email"`
	Role  string `json:"role" binding:"required"`
}

// ListOrganizations returns all organizations the authenticated user belongs to.
func (h *Handler) ListOrganizations(c *gin.Context) {
	userID, ok := auth.CurrentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized", "request_id": c.GetString("request_id")})
		return
	}

	rows, err := h.pool.Query(c.Request.Context(), `
		SELECT o.id, o.name, o.slug, m.role, o.created_at
		FROM organizations o
		JOIN memberships m ON m.organization_id = o.id
		WHERE m.user_id = $1 AND m.workspace_id IS NULL
		ORDER BY o.created_at ASC
	`, userID)
	if err != nil {
		h.logger.Error("list organizations failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	defer rows.Close()

	orgs := make([]organizationDTO, 0)
	for rows.Next() {
		var item organizationDTO
		if err := rows.Scan(&item.ID, &item.Name, &item.Slug, &item.Role, &item.CreatedAt); err == nil {
			orgs = append(orgs, item)
		}
	}

	c.JSON(http.StatusOK, gin.H{"organizations": orgs})
}

// CreateOrganization creates a new organization with a default production workspace.
func (h *Handler) CreateOrganization(c *gin.Context) {
	userID, ok := auth.CurrentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized", "request_id": c.GetString("request_id")})
		return
	}

	var req createOrgRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid organization payload", "code": "bad_request", "request_id": c.GetString("request_id")})
		return
	}

	ctx := c.Request.Context()
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	defer tx.Rollback(ctx)

	slug := slugify(req.Name) + "-" + uuid.NewString()[:6]
	var org organizationDTO
	org.Role = rbac.RoleOrgAdmin
	if err := tx.QueryRow(ctx, `
		INSERT INTO organizations (name, slug, created_by)
		VALUES ($1, $2, $3)
		RETURNING id, name, slug, created_at
	`, strings.TrimSpace(req.Name), slug, userID).Scan(&org.ID, &org.Name, &org.Slug, &org.CreatedAt); err != nil {
		h.logger.Error("create organization failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO workspaces (organization_id, name, slug, environment)
		VALUES ($1, 'Production', 'production', 'production')
	`, org.ID); err != nil {
		h.logger.Error("create default workspace failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO memberships (user_id, organization_id, role)
		VALUES ($1, $2, $3)
	`, userID, org.ID, rbac.RoleOrgAdmin); err != nil {
		h.logger.Error("create org membership failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	if err := tx.Commit(ctx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	h.audit.Record(ctx, &org.ID, nil, &userID, "organization.created", "organization", org.ID.String(), c.ClientIP(), map[string]any{
		"name": org.Name,
	})
	c.JSON(http.StatusCreated, gin.H{"organization": org})
}

// ListWorkspaces lists all workspaces in an organization for authorized members.
func (h *Handler) ListWorkspaces(c *gin.Context) {
	orgID, ok := h.requireOrgRole(c, rbac.RoleViewer)
	if !ok {
		return
	}

	rows, err := h.pool.Query(c.Request.Context(), `
		SELECT id, organization_id, name, slug, environment, created_at
		FROM workspaces
		WHERE organization_id = $1
		ORDER BY created_at ASC
	`, orgID)
	if err != nil {
		h.logger.Error("list workspaces failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	defer rows.Close()

	workspaces := make([]workspaceDTO, 0)
	for rows.Next() {
		var ws workspaceDTO
		if err := rows.Scan(&ws.ID, &ws.OrganizationID, &ws.Name, &ws.Slug, &ws.Environment, &ws.CreatedAt); err == nil {
			workspaces = append(workspaces, ws)
		}
	}

	c.JSON(http.StatusOK, gin.H{"workspaces": workspaces})
}

// CreateWorkspace creates a new workspace inside an organization (org_admin+).
func (h *Handler) CreateWorkspace(c *gin.Context) {
	orgID, ok := h.requireOrgRole(c, rbac.RoleOrgAdmin)
	if !ok {
		return
	}
	userID, _ := auth.CurrentUserID(c)

	var req createWorkspaceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid workspace payload", "code": "bad_request", "request_id": c.GetString("request_id")})
		return
	}

	env := req.Environment
	if env == "" {
		env = "production"
	}
	slug := slugify(req.Name)

	var ws workspaceDTO
	err := h.pool.QueryRow(c.Request.Context(), `
		INSERT INTO workspaces (organization_id, name, slug, environment)
		VALUES ($1, $2, $3, $4)
		RETURNING id, organization_id, name, slug, environment, created_at
	`, orgID, strings.TrimSpace(req.Name), slug, env).Scan(&ws.ID, &ws.OrganizationID, &ws.Name, &ws.Slug, &ws.Environment, &ws.CreatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			c.JSON(http.StatusConflict, gin.H{"error": "a workspace with this slug already exists in the organization", "code": "workspace_conflict", "request_id": c.GetString("request_id")})
			return
		}
		h.logger.Error("create workspace failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	h.audit.Record(c.Request.Context(), &orgID, &ws.ID, &userID, "workspace.created", "workspace", ws.ID.String(), c.ClientIP(), map[string]any{
		"name":        ws.Name,
		"environment": ws.Environment,
	})
	c.JSON(http.StatusCreated, gin.H{"workspace": ws})
}

// GetWorkspace returns a single workspace after verifying org+workspace ownership and RBAC.
func (h *Handler) GetWorkspace(c *gin.Context) {
	orgID, wsID, ok := h.requireWorkspaceRole(c, rbac.RoleViewer)
	if !ok {
		return
	}

	var ws workspaceDTO
	err := h.pool.QueryRow(c.Request.Context(), `
		SELECT id, organization_id, name, slug, environment, created_at
		FROM workspaces
		WHERE id = $1 AND organization_id = $2
	`, wsID, orgID).Scan(&ws.ID, &ws.OrganizationID, &ws.Name, &ws.Slug, &ws.Environment, &ws.CreatedAt)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "workspace not found", "code": "not_found", "request_id": c.GetString("request_id")})
		return
	}

	c.JSON(http.StatusOK, gin.H{"workspace": ws})
}

// ListWorkspaceMembers lists workspace-scoped role assignments.
func (h *Handler) ListWorkspaceMembers(c *gin.Context) {
	orgID, wsID, ok := h.requireWorkspaceRole(c, rbac.RoleViewer)
	if !ok {
		return
	}

	rows, err := h.pool.Query(c.Request.Context(), `
		SELECT u.id, u.email, u.full_name, m.role, m.created_at
		FROM memberships m
		JOIN users u ON u.id = m.user_id
		WHERE m.organization_id = $1 AND m.workspace_id = $2
		ORDER BY m.created_at ASC
	`, orgID, wsID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	defer rows.Close()

	members := make([]memberDTO, 0)
	for rows.Next() {
		var m memberDTO
		if err := rows.Scan(&m.UserID, &m.Email, &m.FullName, &m.Role, &m.CreatedAt); err == nil {
			members = append(members, m)
		}
	}
	c.JSON(http.StatusOK, gin.H{"members": members})
}

// AssignWorkspaceMember assigns a workspace-scoped role to an existing org user (org_admin+).
func (h *Handler) AssignWorkspaceMember(c *gin.Context) {
	orgID, wsID, ok := h.requireWorkspaceRole(c, rbac.RoleOrgAdmin)
	if !ok {
		return
	}
	actorID, _ := auth.CurrentUserID(c)

	var req addMemberRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid member payload", "code": "bad_request", "request_id": c.GetString("request_id")})
		return
	}
	if !rbac.IsValidRole(req.Role) || req.Role == rbac.RoleSuperAdmin {
		c.JSON(http.StatusForbidden, gin.H{"error": "role must be one of: org_admin, engineer, developer, viewer", "code": "forbidden_role", "request_id": c.GetString("request_id")})
		return
	}

	ctx := c.Request.Context()
	var targetUserID uuid.UUID
	err := h.pool.QueryRow(ctx, `SELECT id FROM users WHERE email = $1 AND is_active = TRUE`, strings.ToLower(strings.TrimSpace(req.Email))).Scan(&targetUserID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "active user with that email was not found", "code": "not_found", "request_id": c.GetString("request_id")})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	_, err = h.pool.Exec(ctx, `
		INSERT INTO memberships (user_id, organization_id, workspace_id, role)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id, organization_id, workspace_id) WHERE workspace_id IS NOT NULL
		DO UPDATE SET role = EXCLUDED.role, updated_at = NOW()
	`, targetUserID, orgID, wsID, req.Role)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	h.audit.Record(ctx, &orgID, &wsID, &actorID, "workspace_member.role_updated", "membership", targetUserID.String(), c.ClientIP(), map[string]any{
		"target_email": req.Email,
		"role":         req.Role,
	})
	c.JSON(http.StatusOK, gin.H{"message": "workspace member role updated", "user_id": targetUserID, "role": req.Role})
}

// ListMembers lists organization members and their RBAC roles.
func (h *Handler) ListMembers(c *gin.Context) {
	orgID, ok := h.requireOrgRole(c, rbac.RoleViewer)
	if !ok {
		return
	}

	rows, err := h.pool.Query(c.Request.Context(), `
		SELECT u.id, u.email, u.full_name, m.role, m.created_at
		FROM memberships m
		JOIN users u ON u.id = m.user_id
		WHERE m.organization_id = $1 AND m.workspace_id IS NULL
		ORDER BY m.created_at ASC
	`, orgID)
	if err != nil {
		h.logger.Error("list members failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	defer rows.Close()

	members := make([]memberDTO, 0)
	for rows.Next() {
		var m memberDTO
		if err := rows.Scan(&m.UserID, &m.Email, &m.FullName, &m.Role, &m.CreatedAt); err == nil {
			members = append(members, m)
		}
	}

	c.JSON(http.StatusOK, gin.H{"members": members})
}

// AddOrUpdateMember assigns or updates a user's RBAC role in the organization (org_admin+),
// preventing super_admin escalation and demotion of the last org_admin.
func (h *Handler) AddOrUpdateMember(c *gin.Context) {
	orgID, ok := h.requireOrgRole(c, rbac.RoleOrgAdmin)
	if !ok {
		return
	}
	actorID, _ := auth.CurrentUserID(c)

	var req addMemberRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid member payload", "code": "bad_request", "request_id": c.GetString("request_id")})
		return
	}
	if !rbac.IsValidRole(req.Role) || req.Role == rbac.RoleSuperAdmin {
		c.JSON(http.StatusForbidden, gin.H{"error": "role must be one of: org_admin, engineer, developer, viewer", "code": "forbidden_role", "request_id": c.GetString("request_id")})
		return
	}

	ctx := c.Request.Context()
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	defer tx.Rollback(ctx)

	var targetUserID uuid.UUID
	err = tx.QueryRow(ctx, `SELECT id FROM users WHERE email = $1 AND is_active = TRUE`, strings.ToLower(strings.TrimSpace(req.Email))).Scan(&targetUserID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "active user with that email was not found", "code": "not_found", "request_id": c.GetString("request_id")})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	// Lock org_admin rows to prevent race conditions when checking the last org_admin invariant.
	adminRows, err := tx.Query(ctx, `
		SELECT user_id FROM memberships
		WHERE organization_id = $1 AND workspace_id IS NULL AND role = 'org_admin'
		FOR UPDATE
	`, orgID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	var adminCount int
	var targetIsOrgAdmin bool
	for adminRows.Next() {
		var uid uuid.UUID
		if err := adminRows.Scan(&uid); err == nil {
			adminCount++
			if uid == targetUserID {
				targetIsOrgAdmin = true
			}
		}
	}
	adminRows.Close()

	if targetIsOrgAdmin && req.Role != rbac.RoleOrgAdmin && adminCount <= 1 {
		c.JSON(http.StatusConflict, gin.H{"error": "cannot demote the last organization administrator", "code": "last_admin_protected", "request_id": c.GetString("request_id")})
		return
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO memberships (user_id, organization_id, role)
		VALUES ($1, $2, $3)
		ON CONFLICT (user_id, organization_id) WHERE workspace_id IS NULL
		DO UPDATE SET role = EXCLUDED.role, updated_at = NOW()
	`, targetUserID, orgID, req.Role)
	if err != nil {
		h.logger.Error("upsert membership failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	if err := tx.Commit(ctx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	h.audit.Record(ctx, &orgID, nil, &actorID, "member.role_updated", "membership", targetUserID.String(), c.ClientIP(), map[string]any{
		"target_email": req.Email,
		"role":         req.Role,
	})
	c.JSON(http.StatusOK, gin.H{"message": "member role updated", "user_id": targetUserID, "role": req.Role})
}

// ListAuditLogs returns recent security audit logs for the organization (org_admin+).
func (h *Handler) ListAuditLogs(c *gin.Context) {
	orgID, ok := h.requireOrgRole(c, rbac.RoleOrgAdmin)
	if !ok {
		return
	}

	type auditItem struct {
		ID           uuid.UUID  `json:"id"`
		ActorUserID  *uuid.UUID `json:"actor_user_id"`
		Action       string     `json:"action"`
		ResourceType string     `json:"resource_type"`
		ResourceID   string     `json:"resource_id"`
		IPAddress    string     `json:"ip_address"`
		CreatedAt    time.Time  `json:"created_at"`
	}

	rows, err := h.pool.Query(c.Request.Context(), `
		SELECT id, actor_user_id, action, resource_type, resource_id, ip_address, created_at
		FROM audit_logs
		WHERE organization_id = $1
		ORDER BY created_at DESC
		LIMIT 50
	`, orgID)
	if err != nil {
		h.logger.Error("list audit logs failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	defer rows.Close()

	logs := make([]auditItem, 0)
	for rows.Next() {
		var item auditItem
		if err := rows.Scan(&item.ID, &item.ActorUserID, &item.Action, &item.ResourceType, &item.ResourceID, &item.IPAddress, &item.CreatedAt); err == nil {
			logs = append(logs, item)
		}
	}

	c.JSON(http.StatusOK, gin.H{"audit_logs": logs})
}

func (h *Handler) requireOrgRole(c *gin.Context, minRole string) (uuid.UUID, bool) {
	userID, ok := auth.CurrentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized", "request_id": c.GetString("request_id")})
		return uuid.Nil, false
	}

	orgID, err := uuid.Parse(c.Param("orgId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid organization id", "code": "bad_request", "request_id": c.GetString("request_id")})
		return uuid.Nil, false
	}

	if auth.IsSuperAdmin(c) {
		return orgID, true
	}

	var role string
	err = h.pool.QueryRow(c.Request.Context(), `
		SELECT role FROM memberships
		WHERE user_id = $1 AND organization_id = $2 AND workspace_id IS NULL
	`, userID, orgID).Scan(&role)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusForbidden, gin.H{"error": "you do not have access to this organization", "code": "forbidden", "request_id": c.GetString("request_id")})
			return uuid.Nil, false
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return uuid.Nil, false
	}

	if !rbac.HasAtLeast(role, minRole) {
		c.JSON(http.StatusForbidden, gin.H{"error": "insufficient role permissions", "code": "forbidden", "request_id": c.GetString("request_id")})
		return uuid.Nil, false
	}

	return orgID, true
}

func (h *Handler) requireWorkspaceRole(c *gin.Context, minRole string) (uuid.UUID, uuid.UUID, bool) {
	return RequireWorkspaceRole(h.pool, c, minRole)
}

// RequireWorkspaceRole verifies org+workspace ownership and checks that the caller holds at least minRole.
func RequireWorkspaceRole(pool *pgxpool.Pool, c *gin.Context, minRole string) (uuid.UUID, uuid.UUID, bool) {
	userID, ok := auth.CurrentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized", "request_id": c.GetString("request_id")})
		return uuid.Nil, uuid.Nil, false
	}

	orgID, err := uuid.Parse(c.Param("orgId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid organization id", "code": "bad_request", "request_id": c.GetString("request_id")})
		return uuid.Nil, uuid.Nil, false
	}
	wsID, err := uuid.Parse(c.Param("workspaceId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid workspace id", "code": "bad_request", "request_id": c.GetString("request_id")})
		return uuid.Nil, uuid.Nil, false
	}

	// Verify workspace belongs to the requested organization (prevents cross-tenant workspace IDOR).
	var exists bool
	if err := pool.QueryRow(c.Request.Context(), `
		SELECT EXISTS(SELECT 1 FROM workspaces WHERE id = $1 AND organization_id = $2)
	`, wsID, orgID).Scan(&exists); err != nil || !exists {
		c.JSON(http.StatusNotFound, gin.H{"error": "workspace not found in organization", "code": "not_found", "request_id": c.GetString("request_id")})
		return uuid.Nil, uuid.Nil, false
	}

	if auth.IsSuperAdmin(c) {
		return orgID, wsID, true
	}

	// Check both workspace-specific role and org-level role; take the highest privilege.
	rows, err := pool.Query(c.Request.Context(), `
		SELECT role FROM memberships
		WHERE user_id = $1 AND organization_id = $2 AND (workspace_id IS NULL OR workspace_id = $3)
	`, userID, orgID, wsID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return uuid.Nil, uuid.Nil, false
	}
	defer rows.Close()

	authorized := false
	for rows.Next() {
		var role string
		if err := rows.Scan(&role); err == nil && rbac.HasAtLeast(role, minRole) {
			authorized = true
			break
		}
	}

	if !authorized {
		c.JSON(http.StatusForbidden, gin.H{"error": "insufficient workspace permissions", "code": "forbidden", "request_id": c.GetString("request_id")})
		return uuid.Nil, uuid.Nil, false
	}

	return orgID, wsID, true
}

func slugify(s string) string {
	lower := strings.ToLower(strings.TrimSpace(s))
	slug := nonSlugChars.ReplaceAllString(lower, "-")
	slug = strings.Trim(slug, "-")
	if slug == "" {
		return "workspace"
	}
	return slug
}
