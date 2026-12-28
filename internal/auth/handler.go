package auth

import (
	"context"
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
	"github.com/pulseops/pulseops/internal/config"
	"github.com/pulseops/pulseops/internal/rbac"
	"github.com/pulseops/pulseops/internal/security"
)

const (
	RefreshCookieName = "pulseops_refresh_token"
	CSRFCookieName    = "pulseops_csrf_token"
	CSRFHeaderName    = "X-CSRF-Token"
)

var nonSlugChars = regexp.MustCompile(`[^a-z0-9-]+`)

// Handler serves hardened authentication and session management endpoints.
type Handler struct {
	pool   *pgxpool.Pool
	jwtMgr *security.JWTManager
	audit  *audit.Recorder
	cfg    *config.Config
	logger *slog.Logger
}

// NewHandler creates an auth Handler.
func NewHandler(pool *pgxpool.Pool, jwtMgr *security.JWTManager, auditRec *audit.Recorder, cfg *config.Config, logger *slog.Logger) *Handler {
	return &Handler{
		pool:   pool,
		jwtMgr: jwtMgr,
		audit:  auditRec,
		cfg:    cfg,
		logger: logger,
	}
}

type registerRequest struct {
	Email            string `json:"email" binding:"required,email"`
	FullName         string `json:"full_name" binding:"required,min=2,max=100"`
	Password         string `json:"password" binding:"required,min=8,max=128"`
	OrganizationName string `json:"organization_name" binding:"omitempty,min=2,max=100"`
}

type loginRequest struct {
	Email    string `json:"email" binding:"required,email"`
	Password string `json:"password" binding:"required"`
}

type userDTO struct {
	ID           uuid.UUID `json:"id"`
	Email        string    `json:"email"`
	FullName     string    `json:"full_name"`
	IsSuperAdmin bool      `json:"is_super_admin"`
	CreatedAt    time.Time `json:"created_at"`
}

type authResponse struct {
	AccessToken string    `json:"access_token"`
	ExpiresAt   time.Time `json:"expires_at"`
	CSRFToken   string    `json:"csrf_token"`
	User        userDTO   `json:"user"`
}

// Register creates a new user account, default organization & workspace, and issues tokens.
func (h *Handler) Register(c *gin.Context) {
	var req registerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid registration payload", "code": "bad_request", "request_id": c.GetString("request_id")})
		return
	}

	email := strings.ToLower(strings.TrimSpace(req.Email))
	passwordHash, err := security.HashPassword(req.Password)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "weak_password", "request_id": c.GetString("request_id")})
		return
	}

	ctx := c.Request.Context()
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		h.logger.Error("begin register tx failed", "error", err, "request_id", c.GetString("request_id"))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	defer tx.Rollback(ctx)

	var userCount int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&userCount); err != nil {
		h.logger.Error("count users failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	isFirstUser := userCount == 0

	var user userDTO
	err = tx.QueryRow(ctx, `
		INSERT INTO users (email, full_name, password_hash, is_super_admin)
		VALUES ($1, $2, $3, $4)
		RETURNING id, email, full_name, is_super_admin, created_at
	`, email, strings.TrimSpace(req.FullName), passwordHash, isFirstUser).
		Scan(&user.ID, &user.Email, &user.FullName, &user.IsSuperAdmin, &user.CreatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			c.JSON(http.StatusConflict, gin.H{"error": "unable to complete registration with provided email", "code": "email_conflict", "request_id": c.GetString("request_id")})
			return
		}
		h.logger.Error("insert user failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	orgName := strings.TrimSpace(req.OrganizationName)
	if orgName == "" {
		orgName = strings.TrimSpace(req.FullName) + "'s Organization"
	}
	orgSlug := slugify(orgName) + "-" + user.ID.String()[:8]

	var orgID uuid.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO organizations (name, slug, created_by)
		VALUES ($1, $2, $3)
		RETURNING id
	`, orgName, orgSlug, user.ID).Scan(&orgID); err != nil {
		h.logger.Error("insert default org failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	var wsID uuid.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO workspaces (organization_id, name, slug, environment)
		VALUES ($1, 'Production', 'production', 'production')
		RETURNING id
	`, orgID).Scan(&wsID); err != nil {
		h.logger.Error("insert default workspace failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO memberships (user_id, organization_id, role)
		VALUES ($1, $2, $3)
	`, user.ID, orgID, rbac.RoleOrgAdmin); err != nil {
		h.logger.Error("insert org membership failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	if err := tx.Commit(ctx); err != nil {
		h.logger.Error("commit register tx failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	resp, refreshToken, err := h.issueSessionTokens(ctx, user, uuid.New(), c.Request.UserAgent(), c.ClientIP())
	if err != nil {
		h.logger.Error("issue session tokens failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	h.setAuthCookies(c, refreshToken, resp.CSRFToken)
	h.audit.Record(ctx, &orgID, &wsID, &user.ID, "user.registered", "user", user.ID.String(), c.ClientIP(), map[string]any{
		"email": user.Email,
	})
	c.JSON(http.StatusCreated, resp)
}

// Login authenticates a user by email and password, sets HttpOnly refresh cookie, and returns access token.
func (h *Handler) Login(c *gin.Context) {
	var req loginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid login payload", "code": "bad_request", "request_id": c.GetString("request_id")})
		return
	}

	email := strings.ToLower(strings.TrimSpace(req.Email))
	ctx := c.Request.Context()

	var user userDTO
	var passwordHash string
	var isActive bool
	err := h.pool.QueryRow(ctx, `
		SELECT id, email, full_name, password_hash, is_super_admin, is_active, created_at
		FROM users
		WHERE email = $1
	`, email).Scan(&user.ID, &user.Email, &user.FullName, &passwordHash, &user.IsSuperAdmin, &isActive, &user.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			security.DummyVerify()
			c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid email or password", "code": "invalid_credentials", "request_id": c.GetString("request_id")})
			return
		}
		h.logger.Error("query user for login failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	ok, err := security.VerifyPassword(req.Password, passwordHash)
	if err != nil || !ok || !isActive {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid email or password", "code": "invalid_credentials", "request_id": c.GetString("request_id")})
		return
	}

	resp, refreshToken, err := h.issueSessionTokens(ctx, user, uuid.New(), c.Request.UserAgent(), c.ClientIP())
	if err != nil {
		h.logger.Error("issue login tokens failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	h.setAuthCookies(c, refreshToken, resp.CSRFToken)
	h.audit.Record(ctx, nil, nil, &user.ID, "user.login", "user", user.ID.String(), c.ClientIP(), nil)
	c.JSON(http.StatusOK, resp)
}

// Refresh atomically rotates an HttpOnly refresh cookie, detects token reuse, and revokes compromised session families.
func (h *Handler) Refresh(c *gin.Context) {
	if !h.validateCSRF(c) {
		c.JSON(http.StatusForbidden, gin.H{"error": "csrf validation failed", "code": "csrf_failed", "request_id": c.GetString("request_id")})
		return
	}

	rawRefresh, err := c.Cookie(RefreshCookieName)
	if err != nil || strings.TrimSpace(rawRefresh) == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "missing refresh session", "code": "unauthorized", "request_id": c.GetString("request_id")})
		return
	}

	claims, err := h.jwtMgr.ParseRefreshToken(rawRefresh)
	if err != nil {
		h.clearAuthCookies(c)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid or expired refresh token", "code": "invalid_token", "request_id": c.GetString("request_id")})
		return
	}

	tokenHash := security.HashToken(rawRefresh)
	ctx := c.Request.Context()

	tx, err := h.pool.Begin(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	defer tx.Rollback(ctx)

	var sessionID, familyID uuid.UUID
	var expiresAt time.Time
	var revokedAt *time.Time
	var isActive bool
	var user userDTO

	err = tx.QueryRow(ctx, `
		SELECT s.id, s.family_id, s.expires_at, s.revoked_at,
		       u.id, u.email, u.full_name, u.is_super_admin, u.is_active, u.created_at
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.refresh_token_hash = $1
		FOR UPDATE OF s
	`, tokenHash).Scan(
		&sessionID, &familyID, &expiresAt, &revokedAt,
		&user.ID, &user.Email, &user.FullName, &user.IsSuperAdmin, &isActive, &user.CreatedAt,
	)
	if err != nil {
		h.clearAuthCookies(c)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "refresh session is invalid", "code": "invalid_session", "request_id": c.GetString("request_id")})
		return
	}

	// Reuse detection: if a previously rotated/revoked refresh token is replayed, revoke the entire session family.
	if revokedAt != nil {
		_, _ = tx.Exec(ctx, `UPDATE sessions SET revoked_at = NOW() WHERE family_id = $1 AND revoked_at IS NULL`, familyID)
		_ = tx.Commit(ctx)
		h.clearAuthCookies(c)
		h.audit.Record(ctx, nil, nil, &user.ID, "session.reuse_detected", "session_family", familyID.String(), c.ClientIP(), nil)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "refresh token reuse detected; session family revoked", "code": "token_reuse_detected", "request_id": c.GetString("request_id")})
		return
	}

	if !isActive || time.Now().UTC().After(expiresAt) || user.ID.String() != claims.UserID {
		_, _ = tx.Exec(ctx, `UPDATE sessions SET revoked_at = NOW() WHERE id = $1`, sessionID)
		_ = tx.Commit(ctx)
		h.clearAuthCookies(c)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "refresh session is expired or disabled", "code": "session_expired", "request_id": c.GetString("request_id")})
		return
	}

	newSessionID := uuid.New()
	accessToken, accessExp, err := h.jwtMgr.GenerateAccessToken(user.ID.String(), user.Email, user.FullName, user.IsSuperAdmin)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	newRefreshToken, newRefreshExp, err := h.jwtMgr.GenerateRefreshToken(user.ID.String(), newSessionID.String())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	newRefreshHash := security.HashToken(newRefreshToken)
	if _, err := tx.Exec(ctx, `
		INSERT INTO sessions (id, user_id, family_id, refresh_token_hash, user_agent, ip_address, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, newSessionID, user.ID, familyID, newRefreshHash, c.Request.UserAgent(), c.ClientIP(), newRefreshExp); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	if _, err := tx.Exec(ctx, `
		UPDATE sessions SET revoked_at = NOW(), replaced_by_session_id = $1
		WHERE id = $2
	`, newSessionID, sessionID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	if err := tx.Commit(ctx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}

	csrfToken, _ := security.GenerateRandomToken(24)
	h.setAuthCookies(c, newRefreshToken, csrfToken)
	c.JSON(http.StatusOK, authResponse{
		AccessToken: accessToken,
		ExpiresAt:   accessExp,
		CSRFToken:   csrfToken,
		User:        user,
	})
}

// Logout revokes the current refresh cookie session and clears cookies.
func (h *Handler) Logout(c *gin.Context) {
	if !h.validateCSRF(c) {
		c.JSON(http.StatusForbidden, gin.H{"error": "csrf validation failed", "code": "csrf_failed", "request_id": c.GetString("request_id")})
		return
	}

	if rawRefresh, err := c.Cookie(RefreshCookieName); err == nil && rawRefresh != "" {
		tokenHash := security.HashToken(rawRefresh)
		_, _ = h.pool.Exec(c.Request.Context(), `
			UPDATE sessions SET revoked_at = NOW()
			WHERE refresh_token_hash = $1 AND revoked_at IS NULL
		`, tokenHash)
	}

	h.clearAuthCookies(c)
	c.JSON(http.StatusOK, gin.H{"message": "logged out"})
}

// Me returns the authenticated user's profile and organization memberships.
func (h *Handler) Me(c *gin.Context) {
	userID, ok := CurrentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": "unauthorized", "request_id": c.GetString("request_id")})
		return
	}

	ctx := c.Request.Context()
	var user userDTO
	var isActive bool
	err := h.pool.QueryRow(ctx, `
		SELECT id, email, full_name, is_super_admin, is_active, created_at
		FROM users WHERE id = $1
	`, userID).Scan(&user.ID, &user.Email, &user.FullName, &user.IsSuperAdmin, &isActive, &user.CreatedAt)
	if err != nil || !isActive {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "account unavailable", "code": "unauthorized", "request_id": c.GetString("request_id")})
		return
	}

	type membershipItem struct {
		OrganizationID   uuid.UUID `json:"organization_id"`
		OrganizationName string    `json:"organization_name"`
		OrganizationSlug string    `json:"organization_slug"`
		Role             string    `json:"role"`
	}

	rows, err := h.pool.Query(ctx, `
		SELECT o.id, o.name, o.slug, m.role
		FROM memberships m
		JOIN organizations o ON o.id = m.organization_id
		WHERE m.user_id = $1 AND m.workspace_id IS NULL
		ORDER BY o.created_at ASC
	`, userID)
	if err != nil {
		h.logger.Error("query memberships failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error", "code": "internal_error", "request_id": c.GetString("request_id")})
		return
	}
	defer rows.Close()

	memberships := make([]membershipItem, 0)
	for rows.Next() {
		var item membershipItem
		if err := rows.Scan(&item.OrganizationID, &item.OrganizationName, &item.OrganizationSlug, &item.Role); err == nil {
			memberships = append(memberships, item)
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"user":        user,
		"memberships": memberships,
	})
}

func (h *Handler) issueSessionTokens(ctx context.Context, user userDTO, familyID uuid.UUID, userAgent, ipAddr string) (*authResponse, string, error) {
	sessionID := uuid.New()
	accessToken, accessExp, err := h.jwtMgr.GenerateAccessToken(user.ID.String(), user.Email, user.FullName, user.IsSuperAdmin)
	if err != nil {
		return nil, "", err
	}

	refreshToken, refreshExp, err := h.jwtMgr.GenerateRefreshToken(user.ID.String(), sessionID.String())
	if err != nil {
		return nil, "", err
	}

	csrfToken, err := security.GenerateRandomToken(24)
	if err != nil {
		return nil, "", err
	}

	refreshHash := security.HashToken(refreshToken)
	_, err = h.pool.Exec(ctx, `
		INSERT INTO sessions (id, user_id, family_id, refresh_token_hash, user_agent, ip_address, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, sessionID, user.ID, familyID, refreshHash, userAgent, ipAddr, refreshExp)
	if err != nil {
		return nil, "", err
	}

	return &authResponse{
		AccessToken: accessToken,
		ExpiresAt:   accessExp,
		CSRFToken:   csrfToken,
		User:        user,
	}, refreshToken, nil
}

func (h *Handler) setAuthCookies(c *gin.Context, refreshToken, csrfToken string) {
	maxAge := int(h.cfg.JWTRefreshTTL.Seconds())
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(RefreshCookieName, refreshToken, maxAge, "/api/v1/auth", h.cfg.CookieDomain, h.cfg.CookieSecure, true)
	c.SetCookie(CSRFCookieName, csrfToken, maxAge, "/", h.cfg.CookieDomain, h.cfg.CookieSecure, false)
}

func (h *Handler) clearAuthCookies(c *gin.Context) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(RefreshCookieName, "", -1, "/api/v1/auth", h.cfg.CookieDomain, h.cfg.CookieSecure, true)
	c.SetCookie(CSRFCookieName, "", -1, "/", h.cfg.CookieDomain, h.cfg.CookieSecure, false)
}

func (h *Handler) validateCSRF(c *gin.Context) bool {
	csrfCookie, err := c.Cookie(CSRFCookieName)
	csrfHeader := strings.TrimSpace(c.GetHeader(CSRFHeaderName))
	if err != nil || csrfCookie == "" || csrfHeader == "" {
		return false
	}
	return csrfCookie == csrfHeader
}

func slugify(s string) string {
	lower := strings.ToLower(strings.TrimSpace(s))
	slug := nonSlugChars.ReplaceAllString(lower, "-")
	slug = strings.Trim(slug, "-")
	if slug == "" {
		return "org"
	}
	return slug
}
