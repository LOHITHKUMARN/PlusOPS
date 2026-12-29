package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/redis/go-redis/v9"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	tcredis "github.com/testcontainers/testcontainers-go/modules/redis"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/pulseops/pulseops/internal/auth"
	"github.com/pulseops/pulseops/internal/config"
	"github.com/pulseops/pulseops/internal/db"
	"github.com/pulseops/pulseops/internal/hosts"
	"github.com/pulseops/pulseops/internal/server"
)

type testEnv struct {
	srv         *httptest.Server
	poolClose   func()
	redisClient *redis.Client
	dbExec      func(sql string, args ...any) error
}

func setupTestEnv(t *testing.T, rateLimitMax int) *testEnv {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	pgContainer, err := postgres.Run(ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("pulseops_test"),
		postgres.WithUsername("pulseops"),
		postgres.WithPassword("pulseops_test_pw"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(60*time.Second),
		),
	)
	if err != nil {
		t.Fatalf("start postgres container: %v", err)
	}
	t.Cleanup(func() { _ = pgContainer.Terminate(context.Background()) })

	connStr, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("postgres connection string: %v", err)
	}

	redisContainer, err := tcredis.Run(ctx, "redis:7-alpine")
	if err != nil {
		t.Fatalf("start redis container: %v", err)
	}
	t.Cleanup(func() { _ = redisContainer.Terminate(context.Background()) })

	redisEndpoint, err := redisContainer.Endpoint(ctx, "")
	if err != nil {
		t.Fatalf("redis endpoint: %v", err)
	}

	pool, err := db.Connect(ctx, connStr)
	if err != nil {
		t.Fatalf("db.Connect: %v", err)
	}
	t.Cleanup(pool.Close)

	if err := db.Migrate(pool); err != nil {
		t.Fatalf("db.Migrate: %v", err)
	}

	redisClient := redis.NewClient(&redis.Options{Addr: redisEndpoint})
	t.Cleanup(func() { _ = redisClient.Close() })

	cfg := &config.Config{
		AppEnv:                 "test",
		AppPort:                "0",
		DatabaseURL:            connStr,
		RedisAddr:              redisEndpoint,
		JWTAccessSecret:        "test_access_secret_key_at_least_32_characters_long",
		JWTRefreshSecret:       "test_refresh_secret_key_at_least_32_characters_long",
		JWTAccessTTL:           15 * time.Minute,
		JWTRefreshTTL:          24 * time.Hour,
		CORSAllowedOrigins:     []string{"http://localhost:5173"},
		TrustedProxies:         []string{"127.0.0.1", "::1"},
		MaxRequestBodyBytes:    1048576,
		CookieSecure:           false,
		AuthRateLimitMax:       rateLimitMax,
		AuthRateLimitWindow:    time.Minute,
		AgentRateLimitMax:      200,
		MetricsScrapeToken:     "test_metrics_scrape_secret",
		TelemetryRetentionDays: 30,
		HostStaleAfterSec:      45,
		HostOfflineAfterSec:    120,
	}

	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	router, err := server.NewRouter(cfg, pool, redisClient, log)
	if err != nil {
		t.Fatalf("server.NewRouter: %v", err)
	}

	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)

	return &testEnv{
		srv:         srv,
		poolClose:   pool.Close,
		redisClient: redisClient,
		dbExec: func(sql string, args ...any) error {
			_, err := pool.Exec(context.Background(), sql, args...)
			return err
		},
	}
}

func setupTestEnvWithPool(t *testing.T, rateLimitMax int) (*testEnv, func(context.Context, int) (int64, error)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	pgContainer, err := postgres.Run(ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("pulseops_test"),
		postgres.WithUsername("pulseops"),
		postgres.WithPassword("pulseops_test_pw"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(60*time.Second),
		),
	)
	if err != nil {
		t.Fatalf("start postgres container: %v", err)
	}
	t.Cleanup(func() { _ = pgContainer.Terminate(context.Background()) })

	connStr, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("postgres connection string: %v", err)
	}
	redisContainer, err := tcredis.Run(ctx, "redis:7-alpine")
	if err != nil {
		t.Fatalf("start redis container: %v", err)
	}
	t.Cleanup(func() { _ = redisContainer.Terminate(context.Background()) })
	redisEndpoint, _ := redisContainer.Endpoint(ctx, "")

	pool, err := db.Connect(ctx, connStr)
	if err != nil {
		t.Fatalf("db.Connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := db.Migrate(pool); err != nil {
		t.Fatalf("db.Migrate: %v", err)
	}
	redisClient := redis.NewClient(&redis.Options{Addr: redisEndpoint})
	t.Cleanup(func() { _ = redisClient.Close() })

	cfg := &config.Config{
		AppEnv:                 "test",
		AppPort:                "0",
		DatabaseURL:            connStr,
		RedisAddr:              redisEndpoint,
		JWTAccessSecret:        "test_access_secret_key_at_least_32_characters_long",
		JWTRefreshSecret:       "test_refresh_secret_key_at_least_32_characters_long",
		JWTAccessTTL:           15 * time.Minute,
		JWTRefreshTTL:          24 * time.Hour,
		CORSAllowedOrigins:     []string{"http://localhost:5173"},
		TrustedProxies:         []string{"127.0.0.1", "::1"},
		MaxRequestBodyBytes:    1048576,
		CookieSecure:           false,
		AuthRateLimitMax:       rateLimitMax,
		AuthRateLimitWindow:    time.Minute,
		AgentRateLimitMax:      200,
		MetricsScrapeToken:     "test_metrics_scrape_secret",
		TelemetryRetentionDays: 30,
		HostStaleAfterSec:      45,
		HostOfflineAfterSec:    120,
	}
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	router, err := server.NewRouter(cfg, pool, redisClient, log)
	if err != nil {
		t.Fatalf("server.NewRouter: %v", err)
	}
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)

	return &testEnv{
		srv:         srv,
		poolClose:   pool.Close,
		redisClient: redisClient,
		dbExec: func(sql string, args ...any) error {
			_, err := pool.Exec(context.Background(), sql, args...)
			return err
		},
	}, func(c context.Context, days int) (int64, error) {
		return hosts.CleanupExpiredTelemetry(c, pool, days)
	}
}

func newClient(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar: %v", err)
	}
	return &http.Client{Jar: jar}
}

func doJSON(t *testing.T, client *http.Client, method, url, token, csrf string, body any) (*http.Response, map[string]any) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if csrf != "" {
		req.Header.Set(auth.CSRFHeaderName, csrf)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("client.Do %s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var parsed map[string]any
	_ = json.Unmarshal(raw, &parsed)
	return resp, parsed
}

func TestPhase15SecurityAndTenantIsolation(t *testing.T) {
	env := setupTestEnv(t, 100)

	// 1. Health & Readiness
	c := newClient(t)
	resp, data := doJSON(t, c, http.MethodGet, env.srv.URL+"/health", "", "", nil)
	if resp.StatusCode != http.StatusOK || data["status"] != "ok" {
		t.Fatalf("unexpected /health response: %d %v", resp.StatusCode, data)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("missing security headers")
	}

	resp, data = doJSON(t, c, http.MethodGet, env.srv.URL+"/ready", "", "", nil)
	if resp.StatusCode != http.StatusOK || data["postgres"] != "connected" || data["redis"] != "connected" {
		t.Fatalf("unexpected /ready response: %d %v", resp.StatusCode, data)
	}
	resp, _ = doJSON(t, c, http.MethodGet, env.srv.URL+"/openapi.json", "", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected /openapi.json status: %d", resp.StatusCode)
	}

	// 2. Register User A (first user -> is_super_admin=true; let's also register User B & C as non-super-admin)
	cA := newClient(t)
	resp, regA := doJSON(t, cA, http.MethodPost, env.srv.URL+"/api/v1/auth/register", "", "", map[string]any{
		"email":             "admin-a@pulseops.io",
		"full_name":         "Admin A",
		"password":          "StrongPass123!",
		"organization_name": "Org Alpha",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register A failed: %d %v", resp.StatusCode, regA)
	}
	tokenA := regA["access_token"].(string)
	csrfA := regA["csrf_token"].(string)

	// Register User B (non-super-admin)
	cB := newClient(t)
	resp, regB := doJSON(t, cB, http.MethodPost, env.srv.URL+"/api/v1/auth/register", "", "", map[string]any{
		"email":             "user-b@pulseops.io",
		"full_name":         "User B",
		"password":          "StrongPass123!",
		"organization_name": "Org Beta",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register B failed: %d %v", resp.StatusCode, regB)
	}
	tokenB := regB["access_token"].(string)
	csrfB := regB["csrf_token"].(string)

	// Register User C (non-super-admin)
	cC := newClient(t)
	resp, regC := doJSON(t, cC, http.MethodPost, env.srv.URL+"/api/v1/auth/register", "", "", map[string]any{
		"email":             "viewer-c@pulseops.io",
		"full_name":         "Viewer C",
		"password":          "StrongPass123!",
		"organization_name": "Org Gamma",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register C failed: %d %v", resp.StatusCode, regC)
	}
	tokenC := regC["access_token"].(string)

	// Fetch Org B ID & exercise org/workspace/member listing endpoints
	resp, meB := doJSON(t, cB, http.MethodGet, env.srv.URL+"/api/v1/auth/me", tokenB, "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/me B failed: %d", resp.StatusCode)
	}
	orgBID := meB["memberships"].([]any)[0].(map[string]any)["organization_id"].(string)

	resp, orgsB := doJSON(t, cB, http.MethodGet, env.srv.URL+"/api/v1/organizations", tokenB, "", nil)
	if resp.StatusCode != http.StatusOK || len(orgsB["organizations"].([]any)) == 0 {
		t.Fatalf("list orgs B failed: %d", resp.StatusCode)
	}
	resp, newOrgB := doJSON(t, cB, http.MethodPost, env.srv.URL+"/api/v1/organizations", tokenB, "", map[string]any{"name": "Org Beta Two"})
	if resp.StatusCode != http.StatusCreated || newOrgB["organization"] == nil {
		t.Fatalf("create org B failed: %d", resp.StatusCode)
	}
	resp, wsListB := doJSON(t, cB, http.MethodGet, fmt.Sprintf("%s/api/v1/organizations/%s/workspaces", env.srv.URL, orgBID), tokenB, "", nil)
	if resp.StatusCode != http.StatusOK || len(wsListB["workspaces"].([]any)) == 0 {
		t.Fatalf("list workspaces B failed: %d", resp.StatusCode)
	}
	resp, memListB := doJSON(t, cB, http.MethodGet, fmt.Sprintf("%s/api/v1/organizations/%s/members", env.srv.URL, orgBID), tokenB, "", nil)
	if resp.StatusCode != http.StatusOK || len(memListB["members"].([]any)) == 0 {
		t.Fatalf("list members B failed: %d", resp.StatusCode)
	}

	// 3. Invalid login -> 401
	resp, _ = doJSON(t, newClient(t), http.MethodPost, env.srv.URL+"/api/v1/auth/login", "", "", map[string]any{
		"email":    "user-b@pulseops.io",
		"password": "WrongPassword!",
	})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong password, got %d", resp.StatusCode)
	}

	// 4. Refresh without CSRF -> 403
	resp, _ = doJSON(t, cB, http.MethodPost, env.srv.URL+"/api/v1/auth/refresh", "", "", nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 when CSRF header is missing, got %d", resp.StatusCode)
	}

	// 5. Valid refresh + Reuse Detection
	// Save old cookie and old CSRF before rotating
	oldCookies := cB.Jar.Cookies(resp.Request.URL)
	oldCSRF := csrfB
	resp, refB := doJSON(t, cB, http.MethodPost, env.srv.URL+"/api/v1/auth/refresh", "", csrfB, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on valid refresh, got %d %v", resp.StatusCode, refB)
	}
	tokenB = refB["access_token"].(string)
	csrfB = refB["csrf_token"].(string)

	// Replay old refresh cookie -> 401 token_reuse_detected + revokes family
	replayClient := newClient(t)
	replayClient.Jar.SetCookies(resp.Request.URL, oldCookies)
	resp, replayBody := doJSON(t, replayClient, http.MethodPost, env.srv.URL+"/api/v1/auth/refresh", "", oldCSRF, nil)
	if resp.StatusCode != http.StatusUnauthorized || replayBody["code"] != "token_reuse_detected" {
		t.Fatalf("expected 401 token_reuse_detected on replay, got %d %v", resp.StatusCode, replayBody)
	}

	// Now the legitimate rotated cookie on cB must also be revoked!
	resp, _ = doJSON(t, cB, http.MethodPost, env.srv.URL+"/api/v1/auth/refresh", "", csrfB, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected session family to be revoked after reuse, got %d", resp.StatusCode)
	}

	// Re-login User B for remaining tests
	resp, loginB := doJSON(t, cB, http.MethodPost, env.srv.URL+"/api/v1/auth/login", "", "", map[string]any{
		"email":    "user-b@pulseops.io",
		"password": "StrongPass123!",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("re-login B failed: %d", resp.StatusCode)
	}
	tokenB = loginB["access_token"].(string)
	csrfB = loginB["csrf_token"].(string)

	// 6. Cross-tenant isolation: User C (non-super-admin) cannot access Org B
	resp, _ = doJSON(t, cC, http.MethodGet, fmt.Sprintf("%s/api/v1/organizations/%s/workspaces", env.srv.URL, orgBID), tokenC, "", nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 cross-tenant access, got %d", resp.StatusCode)
	}

	// 7. Workspace creation & Workspace-level RBAC
	resp, wsCreated := doJSON(t, cB, http.MethodPost, fmt.Sprintf("%s/api/v1/organizations/%s/workspaces", env.srv.URL, orgBID), tokenB, "", map[string]any{
		"name":        "Staging",
		"environment": "staging",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create workspace failed: %d %v", resp.StatusCode, wsCreated)
	}
	wsID := wsCreated["workspace"].(map[string]any)["id"].(string)

	// Privilege escalation check: org_admin B cannot assign super_admin
	resp, _ = doJSON(t, cB, http.MethodPost, fmt.Sprintf("%s/api/v1/organizations/%s/members", env.srv.URL, orgBID), tokenB, "", map[string]any{
		"email": "viewer-c@pulseops.io",
		"role":  "super_admin",
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 when assigning super_admin, got %d", resp.StatusCode)
	}

	// Last org_admin protection: B cannot demote themselves as the sole org_admin
	resp, demoteBody := doJSON(t, cB, http.MethodPost, fmt.Sprintf("%s/api/v1/organizations/%s/members", env.srv.URL, orgBID), tokenB, "", map[string]any{
		"email": "user-b@pulseops.io",
		"role":  "viewer",
	})
	if resp.StatusCode != http.StatusConflict || demoteBody["code"] != "last_admin_protected" {
		t.Fatalf("expected 409 last_admin_protected, got %d %v", resp.StatusCode, demoteBody)
	}

	// Assign User C as workspace viewer only
	resp, _ = doJSON(t, cB, http.MethodPost, fmt.Sprintf("%s/api/v1/organizations/%s/workspaces/%s/members", env.srv.URL, orgBID, wsID), tokenB, "", map[string]any{
		"email": "viewer-c@pulseops.io",
		"role":  "viewer",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("assign workspace member failed: %d", resp.StatusCode)
	}

	// User C can GET that workspace and list workspace members, but cannot assign members (requires org_admin)
	resp, _ = doJSON(t, cC, http.MethodGet, fmt.Sprintf("%s/api/v1/organizations/%s/workspaces/%s", env.srv.URL, orgBID, wsID), tokenC, "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected workspace viewer C to read workspace, got %d", resp.StatusCode)
	}
	resp, wsMems := doJSON(t, cC, http.MethodGet, fmt.Sprintf("%s/api/v1/organizations/%s/workspaces/%s/members", env.srv.URL, orgBID, wsID), tokenC, "", nil)
	if resp.StatusCode != http.StatusOK || len(wsMems["members"].([]any)) == 0 {
		t.Fatalf("expected workspace viewer C to list workspace members, got %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, cC, http.MethodPost, fmt.Sprintf("%s/api/v1/organizations/%s/workspaces/%s/members", env.srv.URL, orgBID, wsID), tokenC, "", map[string]any{
		"email": "admin-a@pulseops.io",
		"role":  "viewer",
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected workspace viewer C to be blocked from assigning members, got %d", resp.StatusCode)
	}

	// 8. Audit logs exist and cannot be modified via API
	resp, logsBody := doJSON(t, cB, http.MethodGet, fmt.Sprintf("%s/api/v1/organizations/%s/audit-logs", env.srv.URL, orgBID), tokenB, "", nil)
	if resp.StatusCode != http.StatusOK || len(logsBody["audit_logs"].([]any)) == 0 {
		t.Fatalf("expected audit logs for Org B, got %d %v", resp.StatusCode, logsBody)
	}
	resp, _ = doJSON(t, cB, http.MethodDelete, fmt.Sprintf("%s/api/v1/organizations/%s/audit-logs", env.srv.URL, orgBID), tokenB, "", nil)
	if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("expected audit logs DELETE to be rejected, got %d", resp.StatusCode)
	}

	// 9. Database constraint check (lowercase email constraint)
	if err := env.dbExec(`INSERT INTO users (email, full_name, password_hash) VALUES ('UPPER@TEST.IO', 'Upper', 'hash')`); err == nil {
		t.Fatalf("expected chk_users_email_lowercase constraint to reject uppercase email")
	}

	// 10. Disabled user cannot login or refresh
	if err := env.dbExec(`UPDATE users SET is_active = FALSE WHERE email = 'user-b@pulseops.io'`); err != nil {
		t.Fatalf("disable user B: %v", err)
	}
	resp, _ = doJSON(t, cB, http.MethodPost, env.srv.URL+"/api/v1/auth/refresh", "", csrfB, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected disabled user refresh to fail with 401, got %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, newClient(t), http.MethodPost, env.srv.URL+"/api/v1/auth/login", "", "", map[string]any{
		"email":    "user-b@pulseops.io",
		"password": "StrongPass123!",
	})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected disabled user login to fail with 401, got %d", resp.StatusCode)
	}

	// 11. Logout revokes session and clears cookies
	_ = tokenA
	preLogoutCookies := cA.Jar.Cookies(resp.Request.URL)
	resp, _ = doJSON(t, cA, http.MethodPost, env.srv.URL+"/api/v1/auth/logout", "", csrfA, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected logout 200, got %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, cA, http.MethodPost, env.srv.URL+"/api/v1/auth/refresh", "", csrfA, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected refresh after logout without CSRF cookie to fail with 403, got %d", resp.StatusCode)
	}
	postLogoutReplay := newClient(t)
	postLogoutReplay.Jar.SetCookies(resp.Request.URL, preLogoutCookies)
	resp, _ = doJSON(t, postLogoutReplay, http.MethodPost, env.srv.URL+"/api/v1/auth/refresh", "", csrfA, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected replayed pre-logout refresh cookie to fail with 401, got %d", resp.StatusCode)
	}
}

func TestConcurrentRefreshAndRateLimiting(t *testing.T) {
	env := setupTestEnv(t, 5)
	c := newClient(t)

	resp, reg := doJSON(t, c, http.MethodPost, env.srv.URL+"/api/v1/auth/register", "", "", map[string]any{
		"email":     "race@pulseops.io",
		"full_name": "Race Tester",
		"password":  "StrongPass123!",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register failed: %d", resp.StatusCode)
	}
	csrf := reg["csrf_token"].(string)
	cookies := c.Jar.Cookies(resp.Request.URL)

	// Concurrent refresh race with same refresh cookie
	var wg sync.WaitGroup
	statuses := make([]int, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			rc := newClient(t)
			rc.Jar.SetCookies(resp.Request.URL, cookies)
			r, _ := doJSON(t, rc, http.MethodPost, env.srv.URL+"/api/v1/auth/refresh", "", csrf, nil)
			statuses[idx] = r.StatusCode
		}(i)
	}
	wg.Wait()

	okCount := 0
	for _, st := range statuses {
		if st == http.StatusOK {
			okCount++
		}
	}
	if okCount != 1 {
		t.Fatalf("expected exactly 1 concurrent refresh to succeed, got %d (statuses=%v)", okCount, statuses)
	}

	// Rate limiting check (limit=5, we already made 1 register + 4 refresh = 5 requests)
	r, body := doJSON(t, c, http.MethodPost, env.srv.URL+"/api/v1/auth/login", "", "", map[string]any{
		"email":    "race@pulseops.io",
		"password": "WrongPassword!",
	})
	if r.StatusCode != http.StatusTooManyRequests || !strings.Contains(fmt.Sprint(body["code"]), "rate_limited") {
		t.Fatalf("expected 429 rate_limited, got %d %v", r.StatusCode, body)
	}
}

func TestAgentIngestionAndHostIsolation(t *testing.T) {
	env, cleanupFn := setupTestEnvWithPool(t, 100)
	cB := newClient(t)

	_, regB := doJSON(t, cB, http.MethodPost, env.srv.URL+"/api/v1/auth/register", "", "", map[string]any{
		"email":     "host-user-b@pulseops.io",
		"full_name": "Host User B",
		"password":  "StrongPass123!",
	})
	tokenB := regB["access_token"].(string)

	_, meB := doJSON(t, cB, http.MethodGet, env.srv.URL+"/api/v1/auth/me", tokenB, "", nil)
	orgBID := meB["memberships"].([]any)[0].(map[string]any)["organization_id"].(string)
	_, wsListB := doJSON(t, cB, http.MethodGet, fmt.Sprintf("%s/api/v1/organizations/%s/workspaces", env.srv.URL, orgBID), tokenB, "", nil)
	wsBID := wsListB["workspaces"].([]any)[0].(map[string]any)["id"].(string)

	// 1. Create enrollment token (`po_agt_...`)
	resp, tokRes := doJSON(t, cB, http.MethodPost, fmt.Sprintf("%s/api/v1/organizations/%s/workspaces/%s/agent-tokens", env.srv.URL, orgBID, wsBID), tokenB, "", map[string]any{
		"name": "win-dev-box",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create agent token failed: %d %v", resp.StatusCode, tokRes)
	}
	enrollToken := tokRes["raw_token"].(string)

	// 2. Reject invalid enrollment token & reject enrollment token on /metrics
	resp, _ = doJSON(t, newClient(t), http.MethodPost, env.srv.URL+"/api/v1/agent/register", "po_agt_invalid", "", map[string]any{})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for invalid enrollment token, got %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, newClient(t), http.MethodPost, env.srv.URL+"/api/v1/agent/metrics", enrollToken, "", map[string]any{})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected enrollment token to be rejected on /agent/metrics, got %d", resp.StatusCode)
	}

	// 3. Enroll Host 1 & Host 2 with IDENTICAL hostnames but distinct machine_ids
	resp, regAgent1 := doJSON(t, newClient(t), http.MethodPost, env.srv.URL+"/api/v1/agent/register", enrollToken, "", map[string]any{
		"agent_uid": "machine-1", "machine_id": "machine-1", "version": "0.2.5",
		"hostname": "SHARED-HOST", "os": "windows", "arch": "amd64", "cpu_cores": 12,
	})
	if resp.StatusCode != http.StatusOK || regAgent1["runtime_token"] == "" {
		t.Fatalf("agent 1 register failed: %d %v", resp.StatusCode, regAgent1)
	}
	host1ID := regAgent1["host_id"].(string)
	runTok1 := regAgent1["runtime_token"].(string)

	resp, _ = doJSON(t, newClient(t), http.MethodPost, env.srv.URL+"/api/v1/agent/register", enrollToken, "", map[string]any{
		"agent_uid": "machine-2", "machine_id": "machine-2", "version": "0.2.5",
		"hostname": "SHARED-HOST", "os": "linux", "arch": "amd64", "cpu_cores": 4,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("agent 2 register failed: %d", resp.StatusCode)
	}

	// 4. Same-workspace impersonation blocked (runTok1 claiming agent_uid=machine-2 -> 403)
	resp, _ = doJSON(t, newClient(t), http.MethodPost, env.srv.URL+"/api/v1/agent/heartbeat", runTok1, "", map[string]any{
		"agent_uid": "machine-2",
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 agent_impersonation_forbidden, got %d", resp.StatusCode)
	}

	// 5. Invalid & future-dated metrics rejected
	resp, _ = doJSON(t, newClient(t), http.MethodPost, env.srv.URL+"/api/v1/agent/metrics", runTok1, "", map[string]any{
		"samples": []map[string]any{{
			"sample_id":     uuid.NewString(),
			"collected_at":  time.Now().UTC().Add(10 * time.Minute),
			"cpu_usage_pct": 10.0,
		}},
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for future-dated metric, got %d", resp.StatusCode)
	}

	// 6. Idempotent & concurrent duplicate submission
	dupSampleID := uuid.NewString()
	liveTS := time.Now().UTC()
	payload := map[string]any{
		"samples": []map[string]any{{
			"sample_id":         dupSampleID,
			"collected_at":      liveTS,
			"cpu_usage_pct":     42.5,
			"memory_used_pct":   60.0,
			"memory_used_bytes": 4000000000,
			"disk_used_pct":     50.0,
		}},
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	totalAccepted := 0
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, b := doJSON(t, newClient(t), http.MethodPost, env.srv.URL+"/api/v1/agent/metrics", runTok1, "", payload)
			if r.StatusCode != http.StatusAccepted {
				t.Errorf("expected 202 on concurrent ingest, got %d %v", r.StatusCode, b)
				return
			}
			mu.Lock()
			totalAccepted += int(b["accepted"].(float64))
			mu.Unlock()
		}()
	}
	wg.Wait()
	if totalAccepted != 1 {
		t.Fatalf("expected exactly 1 accepted across 4 concurrent duplicate batches, got %d", totalAccepted)
	}

	// 7. Delayed historical sample must NOT overwrite newer live Prometheus gauge (42.5)
	oldSample := map[string]any{
		"samples": []map[string]any{{
			"sample_id":     uuid.NewString(),
			"collected_at":  liveTS.Add(-10 * time.Minute),
			"cpu_usage_pct": 99.9,
		}},
	}
	resp, _ = doJSON(t, newClient(t), http.MethodPost, env.srv.URL+"/api/v1/agent/metrics", runTok1, "", oldSample)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("delayed sample ingest failed: %d", resp.StatusCode)
	}

	// 8. Prometheus /metrics security: unauthenticated -> 401; with token -> 200 and still 42.5 (not 99.9)
	unauthProm, _ := http.Get(env.srv.URL + "/metrics")
	unauthProm.Body.Close()
	if unauthProm.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected /metrics without scrape token to return 401, got %d", unauthProm.StatusCode)
	}
	reqProm, _ := http.NewRequest(http.MethodGet, env.srv.URL+"/metrics", nil)
	reqProm.Header.Set("Authorization", "Bearer test_metrics_scrape_secret")
	authProm, err := http.DefaultClient.Do(reqProm)
	if err != nil || authProm.StatusCode != http.StatusOK {
		t.Fatalf("expected /metrics with scrape token to return 200")
	}
	promBody, _ := io.ReadAll(authProm.Body)
	authProm.Body.Close()
	if !strings.Contains(string(promBody), "42.5") || strings.Contains(string(promBody), "99.9") {
		t.Fatalf("expected live gauge 42.5 preserved over delayed 99.9")
	}

	// 9. Verify 2 hosts exist despite identical hostname + pagination query
	resp, hostsRes := doJSON(t, cB, http.MethodGet, fmt.Sprintf("%s/api/v1/organizations/%s/workspaces/%s/hosts", env.srv.URL, orgBID, wsBID), tokenB, "", nil)
	if resp.StatusCode != http.StatusOK || len(hostsRes["hosts"].([]any)) != 2 {
		t.Fatalf("expected 2 distinct hosts for SHARED-HOST, got %d %v", resp.StatusCode, hostsRes)
	}
	resp, metricsRes := doJSON(t, cB, http.MethodGet, fmt.Sprintf("%s/api/v1/organizations/%s/workspaces/%s/hosts/%s/metrics?limit=1&offset=0", env.srv.URL, orgBID, wsBID, host1ID), tokenB, "", nil)
	if resp.StatusCode != http.StatusOK || len(metricsRes["samples"].([]any)) != 1 {
		t.Fatalf("paginated GetHostMetrics failed: %d %v", resp.StatusCode, metricsRes)
	}

	// 10. Host lifecycle transitions (online -> stale -> offline)
	_ = env.dbExec(`UPDATE agents SET last_heartbeat_at = NOW() - INTERVAL '60 seconds' WHERE agent_uid = 'machine-1'`)
	_, hostsStale := doJSON(t, cB, http.MethodGet, fmt.Sprintf("%s/api/v1/organizations/%s/workspaces/%s/hosts", env.srv.URL, orgBID, wsBID), tokenB, "", nil)
	foundStale := false
	for _, item := range hostsStale["hosts"].([]any) {
		m := item.(map[string]any)
		if m["id"] == host1ID && m["status"] == "stale" {
			foundStale = true
		}
	}
	if !foundStale {
		t.Fatalf("expected host1 to transition to stale")
	}
	_ = env.dbExec(`UPDATE agents SET last_heartbeat_at = NOW() - INTERVAL '300 seconds' WHERE agent_uid = 'machine-1'`)
	_, hostsOffline := doJSON(t, cB, http.MethodGet, fmt.Sprintf("%s/api/v1/organizations/%s/workspaces/%s/hosts", env.srv.URL, orgBID, wsBID), tokenB, "", nil)
	foundOffline := false
	for _, item := range hostsOffline["hosts"].([]any) {
		m := item.(map[string]any)
		if m["id"] == host1ID && m["status"] == "offline" {
			foundOffline = true
		}
	}
	if !foundOffline {
		t.Fatalf("expected host1 to transition to offline")
	}

	// 11. Runtime credential rotation + admin revocation
	resp, rotRes := doJSON(t, newClient(t), http.MethodPost, env.srv.URL+"/api/v1/agent/rotate-credential", runTok1, "", nil)
	if resp.StatusCode != http.StatusOK || rotRes["runtime_token"] == "" {
		t.Fatalf("rotate credential failed: %d %v", resp.StatusCode, rotRes)
	}
	newRunTok1 := rotRes["runtime_token"].(string)
	resp, _ = doJSON(t, newClient(t), http.MethodPost, env.srv.URL+"/api/v1/agent/heartbeat", runTok1, "", map[string]any{})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected old rotated credential to fail with 401, got %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, cB, http.MethodPost, fmt.Sprintf("%s/api/v1/organizations/%s/workspaces/%s/hosts/%s/revoke-credential", env.srv.URL, orgBID, wsBID, host1ID), tokenB, "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin revoke host credential failed: %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, newClient(t), http.MethodPost, env.srv.URL+"/api/v1/agent/heartbeat", newRunTok1, "", map[string]any{})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected admin-revoked credential to fail with 401, got %d", resp.StatusCode)
	}

	// 12. Retention cleanup
	_ = env.dbExec(`UPDATE host_metric_samples SET collected_at = NOW() - INTERVAL '45 days' WHERE host_id = $1`, host1ID)
	deleted, err := cleanupFn(context.Background(), 30)
	if err != nil || deleted == 0 {
		t.Fatalf("expected retention cleanup to delete aged samples, deleted=%d err=%v", deleted, err)
	}
}

func TestGetHostDetailAndWebSocketStreaming(t *testing.T) {
	env := setupTestEnv(t, 100)
	c := newClient(t)

	_, reg := doJSON(t, c, http.MethodPost, env.srv.URL+"/api/v1/auth/register", "", "", map[string]any{
		"email": "ws-user@pulseops.io", "full_name": "WS User", "password": "StrongPass123!",
	})
	jwtTok := reg["access_token"].(string)
	_, me := doJSON(t, c, http.MethodGet, env.srv.URL+"/api/v1/auth/me", jwtTok, "", nil)
	orgID := me["memberships"].([]any)[0].(map[string]any)["organization_id"].(string)
	_, wsList := doJSON(t, c, http.MethodGet, fmt.Sprintf("%s/api/v1/organizations/%s/workspaces", env.srv.URL, orgID), jwtTok, "", nil)
	wsID := wsList["workspaces"].([]any)[0].(map[string]any)["id"].(string)

	_, tokRes := doJSON(t, c, http.MethodPost, fmt.Sprintf("%s/api/v1/organizations/%s/workspaces/%s/agent-tokens", env.srv.URL, orgID, wsID), jwtTok, "", map[string]any{
		"name": "ws-agent",
	})
	enrollTok := tokRes["raw_token"].(string)
	_, regAgent := doJSON(t, newClient(t), http.MethodPost, env.srv.URL+"/api/v1/agent/register", enrollTok, "", map[string]any{
		"agent_uid": "ws-box-1", "machine_id": "ws-box-1", "version": "0.2.5",
		"hostname": "WS-HOST", "os": "windows", "arch": "amd64", "cpu_cores": 8,
	})
	hostID := regAgent["host_id"].(string)
	runTok := regAgent["runtime_token"].(string)

	// Verify GetHostDetail endpoint
	resp, detail := doJSON(t, c, http.MethodGet, fmt.Sprintf("%s/api/v1/organizations/%s/workspaces/%s/hosts/%s", env.srv.URL, orgID, wsID, hostID), jwtTok, "", nil)
	if resp.StatusCode != http.StatusOK || detail["host"].(map[string]any)["hostname"] != "WS-HOST" {
		t.Fatalf("GetHostDetail failed: %d %v", resp.StatusCode, detail)
	}

	// Connect WebSocket and authenticate
	wsURL := "ws" + strings.TrimPrefix(env.srv.URL, "http") + fmt.Sprintf("/api/v1/ws/organizations/%s/workspaces/%s", orgID, wsID)
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("websocket dial failed: %v", err)
	}
	defer conn.Close()

	if err := conn.WriteJSON(map[string]any{"type": "auth", "token": jwtTok}); err != nil {
		t.Fatalf("write auth frame: %v", err)
	}
	var authAck map[string]any
	if err := conn.ReadJSON(&authAck); err != nil || authAck["type"] != "auth_ok" {
		t.Fatalf("expected auth_ok, got %v err=%v", authAck, err)
	}

	// Ingest metric sample -> expect real-time WebSocket broadcast
	resp, _ = doJSON(t, newClient(t), http.MethodPost, env.srv.URL+"/api/v1/agent/metrics", runTok, "", map[string]any{
		"samples": []map[string]any{{
			"sample_id":       uuid.NewString(),
			"collected_at":    time.Now().UTC(),
			"cpu_usage_pct":   77.7,
			"memory_used_pct": 55.5,
		}},
	})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("ingest failed: %d", resp.StatusCode)
	}

	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var ev map[string]any
	if err := conn.ReadJSON(&ev); err != nil {
		t.Fatalf("read ws broadcast failed: %v", err)
	}
	if ev["type"] != "metric_sample" || ev["hostname"] != "WS-HOST" {
		t.Fatalf("unexpected ws event: %v", ev)
	}
}
