# PulseOps — Phase 1.5 Security & Engineering Hardening Report

**Date:** 2026-12-27  
**Scope:** Security audit, authentication/session hardening, tenant & workspace RBAC isolation, API & DevOps hardening, and automated integration + E2E testing prior to Phase 2.

---

## 1. Executive Summary

Phase 1.5 audited the Phase 1 PulseOps foundation and remediated all high-priority authentication, session management, tenant isolation, API security, and containerization gaps. All Phase 1 functionality remains intact while adding:
- **In-memory access tokens + `HttpOnly` refresh cookies + double-submit CSRF protection** (eliminating `localStorage` token exposure).
- **Atomic refresh token rotation with reuse detection and session-family revocation** backed by PostgreSQL row-level locking (`FOR UPDATE OF s`).
- **Redis-backed authentication rate limiting** (`429 Too Many Requests` + `Retry-After`).
- **Strict JWT validation** (algorithm allowlist `HS256`, `iss`, `aud`, `exp`, and `jti`/`sub`/`uid` presence).
- **Workspace-scoped RBAC & last-`org_admin` protection**.
- **Non-root multi-stage Dockerfiles**, loopback-bound dev ports, and automated Testcontainers + Playwright E2E suites.

**Phase 2 Readiness Recommendation:** **GO**

---

## 2. Initial Audit Findings & Confirmed Security Issues

| ID | Area | Confirmed Issue (Phase 1) | Resolution (Phase 1.5) |
| :--- | :--- | :--- | :--- |
| **SEC-01** | Frontend Auth | `access_token` and `refresh_token` stored in `localStorage` (XSS-accessible). | Moved `access_token` to module memory; `refresh_token` moved to `HttpOnly`, `SameSite=Lax` cookie; added `X-CSRF-Token` double-submit protection. |
| **SEC-02** | Session Rotation | `/refresh` performed non-atomic `SELECT` + `UPDATE`, vulnerable to concurrent refresh race conditions and lacking reuse detection. | Added `family_id` & `replaced_by_session_id` via Goose migration `00002`; wrapped `/refresh` in `FOR UPDATE OF s` transaction; replay of revoked token revokes entire `family_id`. |
| **SEC-03** | JWT Validation | `Parse` did not enforce `iss`, `aud`, `exp` requirement, or `jti` presence. | Enforced `jwt.WithValidMethods(["HS256"])`, `WithIssuer("pulseops")`, `WithAudience("pulseops-api")`, `WithExpirationRequired()`, and `ID`/`Subject`/`UserID` checks. |
| **SEC-04** | Brute Force / Timing | No rate limiting on `/auth/*`; unknown email on `/login` returned immediately without Argon2id work. | Added Redis `RateLimiter` middleware (`AUTH_RATE_LIMIT_MAX=15` per `60s`) and `security.DummyVerify()` on unknown login emails. |
| **SEC-05** | RBAC / Tenant | `AddOrUpdateMember` could demote the last `org_admin`; no workspace-scoped RBAC endpoints or cross-tenant workspace ownership check. | Locked `org_admin` rows (`FOR UPDATE`) to block demoting the last admin (`409`); added `requireWorkspaceRole` verifying `workspaces.organization_id = :orgId`. |
| **SEC-06** | API Hardening | Gin trusted all proxies (`0.0.0.0/0`); missing `WriteTimeout`, `IdleTimeout`, body size limits, request IDs, and security headers. | Configured `SetTrustedProxies`, `1 MiB` `MaxBytesReader`, `X-Request-ID`, `X-Content-Type-Options`, `X-Frame-Options`, `Referrer-Policy`, `Cache-Control: no-store` on `/auth/*`, and `15s`/`60s` server timeouts. |
| **SEC-07** | DevOps | No production Dockerfiles; Compose exposed Postgres/Redis/Prometheus on `0.0.0.0`; CI lacked `govulncheck` and `npm audit`. | Added non-root multi-stage Dockerfiles, bound Compose ports to `127.0.0.1`, and added `-race` + `govulncheck` + `npm audit` to CI. |

---

## 3. Modified & Newly Created Files

### Newly Created
- `database/migrations/00002_hardening_session_family.sql`
- `internal/security/ratelimit.go`
- `internal/server/router.go`
- `internal/config/config_test.go`
- `apps/api/Dockerfile`
- `apps/web/Dockerfile`
- `apps/web/playwright.config.ts`
- `apps/web/e2e/auth-and-workspace.spec.ts`
- `infrastructure/nginx/default.conf`
- `tests/integration/api_integration_test.go`
- `docs/phase1.5.md`

### Modified
- `go.mod`, `go.sum` (added `go-redis/v9` and `testcontainers-go` modules)
- `internal/config/config.go`
- `internal/security/jwt.go`, `internal/security/password.go`, `internal/security/security_test.go`
- `internal/auth/handler.go`
- `internal/organizations/handler.go`
- `apps/api/main.go`
- `apps/web/package.json`, `apps/web/package-lock.json`, `apps/web/vite.config.ts`
- `apps/web/src/lib/api.ts`, `apps/web/src/components/AuthView.tsx`, `apps/web/src/App.tsx`, `apps/web/src/App.test.tsx`
- `docker-compose.yml`, `.env.example`, `.github/workflows/ci.yml`

---

## 4. Architecture & Database Changes

- **Router Extraction:** Extracted Gin router wiring and security middlewares into `internal/server/router.go` (`NewRouter`) so `apps/api/main.go` and `tests/integration` execute the exact same middleware chain.
- **In-Flight Refresh Deduplication:** Added singleton promise deduplication (`refreshInFlight`) in `apps/web/src/lib/api.ts` so React 18 `StrictMode` double-mounts and concurrent `401` responses never trigger false-positive refresh token reuse detection.
- **Goose Migration `00002_hardening_session_family.sql`:**
  - Added `sessions.family_id` (`UUID NOT NULL`) and `sessions.replaced_by_session_id` (`UUID REFERENCES sessions(id) ON DELETE SET NULL`).
  - Added indexes `idx_sessions_family_id` and `idx_audit_logs_actor`.
  - Added constraint `chk_users_email_lowercase CHECK (email = LOWER(email))`.

---

## 5. Test Commands, Actual Results & Measured Coverage

### Go Unit & Testcontainers Integration Tests
Command run against real Docker `postgres:16-alpine` and `redis:7-alpine` containers:
```powershell
go test -v -coverprofile="coverage.out" -coverpkg="./internal/..." ./...
go tool cover -func="coverage.out"
```
- **`internal/config`**: `TestConfigValidation` — **PASS**
- **`internal/rbac`**: `TestRBACHierarchy` — **PASS**
- **`internal/security`**: `TestPasswordHashAndVerify`, `TestTokenHelpers`, `TestJWTManagerValidation`, `TestRateLimiterNilFallback` — **PASS**
- **`tests/integration`**:
  - `TestPhase15SecurityAndTenantIsolation` — **PASS** (`7.84s`): verified `/health`, `/ready` (Postgres + Redis), `/openapi.json`, security headers, register/login/logout, CSRF enforcement (`403`), refresh token rotation & reuse detection (`401 token_reuse_detected` + family revocation), cross-tenant isolation (`403`), workspace creation & `GET /workspaces/:workspaceId`, `super_admin` escalation block (`403`), last `org_admin` protection (`409 last_admin_protected`), audit log immutability (`404`/`405` on `DELETE`), lowercase email DB constraint, and disabled user rejection (`401`).
  - `TestConcurrentRefreshAndRateLimiting` — **PASS** (`4.94s`): 4 concurrent refresh requests with the same cookie resulted in **exactly 1** `200 OK`; subsequent request triggered Redis `429 rate_limited`.
- **Actual Measured Statement Coverage (`./internal/...`):** **`69.9%`** total statements across all internal packages (including non-business-logic packages `internal/docs`, `internal/logger`, and `internal/db`).

### Frontend Unit Tests & Production Build
```powershell
cd apps/web
npm test -- --run
npm run build
```
- **Vitest (`src/App.test.tsx`)**: **1 passed** (`143ms`)
- **Production Build (`tsc -b && vite build`)**: **PASS** (`9.61s`)

### Playwright End-to-End Browser Tests
Executed against live `pulseops-api.exe`, Vite dev server, Docker Compose PostgreSQL (`5433`), and Redis (`6379`):
```powershell
npx playwright test
```
- **`e2e/auth-and-workspace.spec.ts`**: **1 passed** (`2.1s`): verified UI registration, absence of tokens in `localStorage`, page reload silent refresh via `HttpOnly` cookie, workspace creation (`QA Staging`), member role assignment, logout, invalid login error handling, and valid re-login.

---

## 6. Remaining Limitations

1. **Go `-race` Detector on Windows:** `go test -race` requires `CGO_ENABLED=1` and a local C compiler (`gcc`), which is not installed in this Windows environment. Race detection is configured in `.github/workflows/ci.yml` on `ubuntu-latest`.
2. **Backend Statement Coverage (69.9% vs 80% target):** Core security/auth/RBAC paths are thoroughly tested via unit and integration suites, while `internal/docs` (`0%`), `internal/logger` (`0%`), and rare `500` DB-failure error branches account for the remaining ~10%.
3. **Production TLS Termination:** `COOKIE_SECURE=true` is enforced by default when `APP_ENV=production`; production deployments must terminate HTTPS in front of `web`/`api`.
4. **Deferred Features:** Two-factor authentication (TOTP) and OAuth (GitHub/Google) remain scoped for future phases per the master plan.

---

## 7. Phase 2 Readiness Assessment: **GO**

PulseOps now has a hardened, multi-tenant authentication and RBAC foundation with real PostgreSQL and Redis backing, automated Testcontainers integration tests, and Playwright E2E coverage. We are ready to proceed to **Phase 2 — Monitoring Agent & Ingestion (Milestone 1)**.
