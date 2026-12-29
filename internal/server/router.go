package server

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/pulseops/pulseops/internal/audit"
	"github.com/pulseops/pulseops/internal/auth"
	"github.com/pulseops/pulseops/internal/config"
	"github.com/pulseops/pulseops/internal/docs"
	"github.com/pulseops/pulseops/internal/hosts"
	"github.com/pulseops/pulseops/internal/metrics"
	"github.com/pulseops/pulseops/internal/organizations"
	"github.com/pulseops/pulseops/internal/realtime"
	"github.com/pulseops/pulseops/internal/security"
)

// NewRouter builds the hardened Gin engine used by both production and integration tests.
func NewRouter(cfg *config.Config, pool *pgxpool.Pool, redisClient *redis.Client, log *slog.Logger) (*gin.Engine, error) {
	if cfg.AppEnv == "production" {
		gin.SetMode(gin.ReleaseMode)
	}

	jwtMgr := security.NewJWTManager(cfg.JWTAccessSecret, cfg.JWTRefreshSecret, cfg.JWTAccessTTL, cfg.JWTRefreshTTL)
	rateLimiter := security.NewRateLimiter(redisClient)
	auditRec := audit.NewRecorder(pool, log)
	collector := metrics.NewCollector()
	hub := realtime.NewHub(log)
	authHandler := auth.NewHandler(pool, jwtMgr, auditRec, cfg, log)
	orgHandler := organizations.NewHandler(pool, auditRec, log)
	hostsHandler := hosts.NewHandler(pool, collector, hub, auditRec, cfg, log)

	router := gin.New()
	if err := router.SetTrustedProxies(cfg.TrustedProxies); err != nil {
		return nil, err
	}

	router.Use(gin.Recovery())
	router.Use(requestIDMiddleware())
	router.Use(securityHeadersMiddleware())
	router.Use(bodyLimitMiddleware(cfg.MaxRequestBodyBytes))
	router.Use(requestLogger(log))
	router.Use(corsMiddleware(cfg.CORSAllowedOrigins))

	router.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status":  "ok",
			"service": "pulseops-api",
			"version": "0.1.5-hardened",
		})
	})

	router.GET("/ready", func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()

		if err := pool.Ping(ctx); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "degraded", "postgres": "unreachable"})
			return
		}
		if redisClient != nil {
			if err := redisClient.Ping(ctx).Err(); err != nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{"status": "degraded", "postgres": "connected", "redis": "unreachable"})
				return
			}
		}
		c.JSON(http.StatusOK, gin.H{"status": "ready", "postgres": "connected", "redis": "connected"})
	})

	router.GET("/openapi.json", docs.ServeOpenAPISpec)
	router.GET("/docs", docs.ServeSwaggerUI)
	router.GET("/metrics", metricsAuthMiddleware(cfg.MetricsScrapeToken), collector.Handler())

	v1 := router.Group("/api/v1")
	{
		agentRL := security.RateLimitMiddleware(rateLimiter, "agent", cfg.AgentRateLimitMax, time.Minute)
		agentGroup := v1.Group("/agent")
		{
			agentGroup.POST("/register", hostsHandler.EnrollmentAuthMiddleware(), agentRL, hostsHandler.RegisterAgent)

			runtimeAgent := agentGroup.Group("")
			runtimeAgent.Use(hostsHandler.RuntimeAgentAuthMiddleware(), agentRL)
			{
				runtimeAgent.POST("/heartbeat", hostsHandler.Heartbeat)
				runtimeAgent.POST("/metrics", hostsHandler.IngestMetrics)
				runtimeAgent.POST("/rotate-credential", hostsHandler.RotateRuntimeCredential)
			}
		}
		authGroup := v1.Group("/auth")
		authGroup.Use(noStoreMiddleware())
		{
			authRL := security.RateLimitMiddleware(rateLimiter, "auth", cfg.AuthRateLimitMax, cfg.AuthRateLimitWindow)
			authGroup.POST("/register", authRL, authHandler.Register)
			authGroup.POST("/login", authRL, authHandler.Login)
			authGroup.POST("/refresh", authRL, authHandler.Refresh)
			authGroup.POST("/logout", authHandler.Logout)
			authGroup.GET("/me", auth.AuthMiddleware(jwtMgr), authHandler.Me)
		}

		protected := v1.Group("")
		protected.Use(auth.AuthMiddleware(jwtMgr))
		{
			protected.GET("/organizations", orgHandler.ListOrganizations)
			protected.POST("/organizations", orgHandler.CreateOrganization)
			protected.GET("/organizations/:orgId/workspaces", orgHandler.ListWorkspaces)
			protected.POST("/organizations/:orgId/workspaces", orgHandler.CreateWorkspace)
			protected.GET("/organizations/:orgId/workspaces/:workspaceId", orgHandler.GetWorkspace)
			protected.GET("/organizations/:orgId/workspaces/:workspaceId/members", orgHandler.ListWorkspaceMembers)
			protected.POST("/organizations/:orgId/workspaces/:workspaceId/members", orgHandler.AssignWorkspaceMember)
			protected.GET("/organizations/:orgId/members", orgHandler.ListMembers)
			protected.POST("/organizations/:orgId/members", orgHandler.AddOrUpdateMember)
			protected.GET("/organizations/:orgId/audit-logs", orgHandler.ListAuditLogs)

			protected.GET("/organizations/:orgId/workspaces/:workspaceId/agent-tokens", hostsHandler.ListAgentTokens)
			protected.POST("/organizations/:orgId/workspaces/:workspaceId/agent-tokens", hostsHandler.CreateAgentToken)
			protected.DELETE("/organizations/:orgId/workspaces/:workspaceId/agent-tokens/:tokenId", hostsHandler.RevokeAgentToken)
			protected.GET("/organizations/:orgId/workspaces/:workspaceId/hosts", hostsHandler.ListHosts)
			protected.GET("/organizations/:orgId/workspaces/:workspaceId/hosts/:hostId", hostsHandler.GetHostDetail)
			protected.GET("/organizations/:orgId/workspaces/:workspaceId/hosts/:hostId/metrics", hostsHandler.GetHostMetrics)
			protected.POST("/organizations/:orgId/workspaces/:workspaceId/hosts/:hostId/revoke-credential", hostsHandler.RevokeHostCredential)
		}

		v1.GET("/ws/organizations/:orgId/workspaces/:workspaceId", hub.ServeWS(pool, jwtMgr, cfg.CORSAllowedOrigins))
	}

	return router, nil
}

func metricsAuthMiddleware(scrapeToken string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if scrapeToken != "" {
			header := c.GetHeader("Authorization")
			if header == "Bearer "+scrapeToken {
				c.Next()
				return
			}
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized metrics scrape"})
			return
		}
		// If no token is configured, restrict /metrics to loopback and private Docker networks.
		ip := net.ParseIP(c.ClientIP())
		if ip != nil && (ip.IsLoopback() || ip.IsPrivate()) {
			c.Next()
			return
		}
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "metrics endpoint restricted to trusted infrastructure"})
	}
}

func requestIDMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		reqID := c.GetHeader("X-Request-ID")
		if reqID == "" {
			reqID = uuid.NewString()
		}
		c.Set("request_id", reqID)
		c.Header("X-Request-ID", reqID)
		c.Next()
	}
}

func securityHeadersMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Referrer-Policy", "strict-origin-when-cross-origin")
		c.Header("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		c.Next()
	}
}

func noStoreMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Header("Pragma", "no-cache")
		c.Next()
	}
}

func bodyLimitMiddleware(maxBytes int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if maxBytes > 0 && c.Request.Body != nil {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
		}
		c.Next()
	}
}

func requestLogger(log *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		log.Info("http_request",
			"request_id", c.GetString("request_id"),
			"method", c.Request.Method,
			"path", c.Request.URL.Path,
			"status", c.Writer.Status(),
			"duration_ms", time.Since(start).Milliseconds(),
			"ip", c.ClientIP(),
		)
	}
}

func corsMiddleware(allowedOrigins []string) gin.HandlerFunc {
	allowed := make(map[string]struct{}, len(allowedOrigins))
	for _, o := range allowedOrigins {
		allowed[o] = struct{}{}
	}

	return func(c *gin.Context) {
		origin := c.GetHeader("Origin")
		if _, ok := allowed[origin]; ok {
			c.Header("Access-Control-Allow-Origin", origin)
			c.Header("Access-Control-Allow-Credentials", "true")
			c.Header("Access-Control-Allow-Headers", "Authorization, Content-Type, X-CSRF-Token, X-Request-ID")
			c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			c.Header("Vary", "Origin")
		}
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}
