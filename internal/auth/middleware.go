package auth

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/pulseops/pulseops/internal/security"
)

const (
	ContextUserIDKey       = "auth_user_id"
	ContextEmailKey        = "auth_email"
	ContextFullNameKey     = "auth_full_name"
	ContextIsSuperAdminKey = "auth_is_super_admin"
)

// AuthMiddleware validates Bearer JWT access tokens and populates user context.
func AuthMiddleware(jwtMgr *security.JWTManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		header := c.GetHeader("Authorization")
		if header == "" || !strings.HasPrefix(header, "Bearer ") {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "missing or invalid authorization header"})
			return
		}

		tokenStr := strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
		claims, err := jwtMgr.ParseAccessToken(tokenStr)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "invalid or expired access token"})
			return
		}

		userID, err := uuid.Parse(claims.UserID)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "invalid user subject in token"})
			return
		}

		c.Set(ContextUserIDKey, userID)
		c.Set(ContextEmailKey, claims.Email)
		c.Set(ContextFullNameKey, claims.FullName)
		c.Set(ContextIsSuperAdminKey, claims.IsSuperAdmin)
		c.Next()
	}
}

// CurrentUserID extracts the authenticated user UUID from the Gin context.
func CurrentUserID(c *gin.Context) (uuid.UUID, bool) {
	v, ok := c.Get(ContextUserIDKey)
	if !ok {
		return uuid.Nil, false
	}
	id, ok := v.(uuid.UUID)
	return id, ok
}

// IsSuperAdmin returns whether the authenticated user holds global super-admin privileges.
func IsSuperAdmin(c *gin.Context) bool {
	v, ok := c.Get(ContextIsSuperAdminKey)
	if !ok {
		return false
	}
	b, _ := v.(bool)
	return b
}
