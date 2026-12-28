# PulseOps — Phase 1 Technical Review (`phase1.md`)

**Project:** PulseOps (`Observe. Detect. Respond.`)  
**Phase:** Phase 1 — Project Foundation  
**Status:** Implemented & Validated

---

## 1. Architecture

PulseOps uses a **modular monolith** architecture in Go paired with a decoupled React + TypeScript SPA, designed so domain modules can later be extracted into independent services without rewriting business logic.

```
PlusOPS/
├── apps/
│   ├── api/            # HTTP server entrypoint, routing, middleware, graceful shutdown
│   └── web/            # React + TypeScript + Vite dark-first UI
├── internal/
│   ├── audit/          # Append-only security & administrative audit recorder
│   ├── auth/           # Registration, login, token refresh, logout, JWT middleware
│   ├── config/         # Environment loading & startup validation
│   ├── db/             # pgxpool connection management & Goose migration runner
│   ├── docs/           # OpenAPI 3.0 specification & Swagger UI
│   ├── logger/         # Structured JSON slog configuration
│   ├── organizations/  # Multi-tenant orgs, workspaces, members, audit log queries
│   ├── rbac/           # Role hierarchy & permission evaluation
│   └── security/       # Argon2id password hashing, SHA-256 token hashing, JWT manager
├── database/           # Embedded SQL migrations (embed.FS)
├── infrastructure/     # Prometheus configuration
├── docs/               # Architecture documentation
└── .github/workflows/  # CI pipeline
```

### Design Principles
- **Separation of concerns:** HTTP transport (`apps/api`, `Handler` methods) is separated from cryptography (`internal/security`), authorization rules (`internal/rbac`), persistence (`internal/db`), and audit recording (`internal/audit`).
- **Maintainability:** SQL migrations are embedded directly into the Go binary via `database.MigrationsFS`, eliminating drift between code and schema at startup.
- **Scalability path:** Connection pooling (`pgxpool` with `MaxConns=20`, `MinConns=2`), stateless JWT access tokens, and Redis/Prometheus containers in `docker-compose.yml` prepare the foundation for Phase 2 telemetry ingestion.

---

## 2. Backend (`apps/api` & `internal/*`)

### API Endpoints
| Method | Path | Auth | Description |
| :--- | :--- | :--- | :--- |
| `GET` | `/health` | Public | Liveness check (`service`, `status`, `version`) |
| `GET` | `/ready` | Public | Readiness check (`pgxpool.Ping` with 2s timeout) |
| `GET` | `/openapi.json` | Public | OpenAPI 3.0.3 JSON specification |
| `GET` | `/docs` | Public | Interactive Swagger UI |
| `POST` | `/api/v1/auth/register` | Public | Register user, create default org & `Production` workspace, issue tokens |
| `POST` | `/api/v1/auth/login` | Public | Verify Argon2id password, create session, issue tokens |
| `POST` | `/api/v1/auth/refresh` | Public | Validate & rotate refresh token, revoke previous session |
| `POST` | `/api/v1/auth/logout` | Public | Revoke refresh session |
| `GET` | `/api/v1/auth/me` | Bearer JWT | Current user profile & organization memberships |
| `GET` | `/api/v1/organizations` | Bearer JWT | List organizations for authenticated user |
| `POST` | `/api/v1/organizations` | Bearer JWT | Create organization + default `Production` workspace |
| `GET` | `/api/v1/organizations/:orgId/workspaces` | Bearer JWT (`viewer`+) | List workspaces in organization |
| `POST` | `/api/v1/organizations/:orgId/workspaces` | Bearer JWT (`org_admin`+) | Create workspace (`production`, `staging`, `development`) |
| `GET` | `/api/v1/organizations/:orgId/members` | Bearer JWT (`viewer`+) | List organization members and roles |
| `POST` | `/api/v1/organizations/:orgId/members` | Bearer JWT (`org_admin`+) | Assign or update member RBAC role |
| `GET` | `/api/v1/organizations/:orgId/audit-logs` | Bearer JWT (`org_admin`+) | List latest 50 organization audit events |

### Middleware, Validation & Logging
- **Middleware stack:** `gin.Recovery()`, `requestLogger` (logs `method`, `path`, `status`, `duration_ms`, `ip` as JSON via `log/slog`), `corsMiddleware` (allowlist from `CORS_ALLOWED_ORIGINS`), and `auth.AuthMiddleware(jwtMgr)` for protected routes.
- **Request validation:** Gin struct binding (`email`, `min`, `max`, `oneof`) returns `400 Bad Request` on malformed payloads; PostgreSQL unique violations (`SQLSTATE 23505`) map to `409 Conflict`; missing records/unauthorized access map cleanly to `401`, `403`, or `404`.
- **Lifecycle:** `http.Server` configures `ReadHeaderTimeout: 10s` and handles `SIGINT`/`SIGTERM` with a `10s` graceful shutdown context.

---

## 3. Frontend (`apps/web`)

- **Stack:** React 18, TypeScript (strict mode), Vite 5, Tailwind CSS 3, and `lucide-react` icons.
- **Visual design:** Dark-first observability palette (`#060913` canvas, `#080d1a` sidebar/header, `#0d1322` cards, cyan accents) with a header theme toggle (`dark` class on `<html>`).
- **Navigation & Responsiveness:**
  - `Sidebar.tsx` organizes all 20 planned modules under `OVERVIEW`, `INFRASTRUCTURE`, `OBSERVABILITY`, `INTELLIGENCE`, and `WORKSPACE`, tagging upcoming modules with their target phase badge.
  - `OverviewView.tsx` uses responsive CSS grids (`grid-cols-1 md:grid-cols-4`, `grid-cols-1 lg:grid-cols-2`) for summary cards, workspace creation, and team RBAC assignment.
- **API integration:** `apps/web/src/lib/api.ts` centralizes typed `fetch` calls, JSON error extraction, `Authorization: Bearer` header injection, and `localStorage` token persistence (`pulseops_access_token`, `pulseops_refresh_token`), proxying `/api` and `/health` to `http://localhost:8080` in Vite dev mode.

---

## 4. Database (`database/migrations/00001_init_schema.sql`)

Managed by `pressly/goose/v3` on PostgreSQL 16 (`pgcrypto` enabled for `gen_random_uuid()`):

| Table | Key Columns & Constraints | Indexes |
| :--- | :--- | :--- |
| `users` | `id` PK, `email` UNIQUE, `password_hash`, `is_super_admin`, `is_active` | Implicit unique index on `email` |
| `sessions` | `id` PK, `user_id` FK (`ON DELETE CASCADE`), `refresh_token_hash` UNIQUE, `expires_at`, `revoked_at` | `idx_sessions_user_id` |
| `organizations` | `id` PK, `name`, `slug` UNIQUE, `created_by` FK | Implicit unique index on `slug` |
| `workspaces` | `id` PK, `organization_id` FK (`ON DELETE CASCADE`), `UNIQUE(organization_id, slug)` | `idx_workspaces_org_id` |
| `memberships` | `id` PK, `user_id` FK, `organization_id` FK, `workspace_id` FK, `CHECK (role IN (...))` | Partial unique indexes `idx_memberships_org_user_unique` (`workspace_id IS NULL`) & `idx_memberships_ws_user_unique` (`workspace_id IS NOT NULL`) |
| `api_keys` | `id` PK, `organization_id` FK, `workspace_id` FK, `key_prefix`, `key_hash` UNIQUE, `revoked_at` | `idx_api_keys_org_id` |
| `audit_logs` | `id` PK, `organization_id` FK (`SET NULL`), `workspace_id` FK (`SET NULL`), `actor_user_id` FK (`SET NULL`), `metadata` `JSONB` | `idx_audit_logs_org_created (organization_id, created_at DESC)` |

### Tenant Isolation
- Every organization-scoped query in `internal/organizations/handler.go` passes through `requireOrgRole(c, minRole)`, which parses `:orgId` as a UUID and verifies an active membership row for `(user_id, organization_id)` unless the user has `is_super_admin = true`.

---

## 5. Security

- **Password hashing:** Argon2id (`memory = 64 MiB`, `iterations = 3`, `parallelism = 2`, `16-byte` random salt, `32-byte` key) verified via `crypto/subtle.ConstantTimeCompare`. Minimum password length enforced (`8` characters).
- **JWT expiry & token separation:** Access tokens (`HS256`, default `15m`) and refresh tokens (`HS256`, default `168h`) use **separate** signing secrets (`JWT_ACCESS_SECRET`, `JWT_REFRESH_SECRET`) and enforce `TokenType` (`"access"` vs `"refresh"`) during parsing so an access token cannot be used on `/refresh` or vice versa.
- **Refresh token rotation:** Raw refresh tokens are never stored in PostgreSQL; only their SHA-256 hex digest is stored in `sessions.refresh_token_hash`. Calling `/api/v1/auth/refresh` revokes the existing session (`revoked_at = NOW()`) and issues a fresh token pair.
- **RBAC enforcement:** Five-tier hierarchy (`viewer` < `developer` < `engineer` < `org_admin` < `super_admin`). `AddOrUpdateMember` blocks assigning `super_admin` via org endpoints.
- **Secret management:** `.env` is excluded via `.gitignore`; `.env.example` provides safe local placeholders; `config.Load()` rejects JWT secrets shorter than 32 characters at startup.

---

## 6. DevOps

- **Docker Compose (`docker-compose.yml`):**
  - `postgres` (`postgres:16-alpine`, `5433:5432`, `pg_isready` healthcheck, persistent volume `postgres_data`)
  - `redis` (`redis:7-alpine`, `6379:6379`, `redis-cli ping` healthcheck, persistent volume `redis_data`)
  - `prometheus` (`prom/prometheus:v2.54.1`, `9090:9090`, 30d retention, `--web.enable-remote-write-receiver`, persistent volume `prometheus_data`)
- **GitHub Actions (`.github/workflows/ci.yml`):**
  - `backend` job: `go test ./... -v` and `go build ./apps/api`
  - `frontend` job: `npm ci`, `npm test -- --run`, and `npm run build` in `apps/web`
- **Reproducibility:** `Makefile`, `.env.example`, and embedded Goose migrations allow any developer to boot the stack in 4 commands.

---

## 7. Testing & Validation Results

### Executed Automated Tests
| Suite | Command | Result | Scope |
| :--- | :--- | :--- | :--- |
| Go Security | `go test ./... -v` | **PASS** (`0.801s`) | `TestPasswordHashAndVerify` (Argon2id hash, valid & invalid password), `TestJWTManagerRoundTrip` (access claims, cross-type token rejection) |
| Go RBAC | `go test ./... -v` | **PASS** (`0.370s`) | `TestRBACHierarchy` (valid/unknown roles, `HasAtLeast` hierarchy) |
| Frontend UI | `npm test -- --run` | **PASS** (`145ms`) | `src/App.test.tsx` (renders unauthenticated login view cleanly) |
| Frontend Build | `npm run build` | **PASS** (`10.56s`) | `tsc -b` strict typecheck + Vite production bundle |

### Live End-to-End API Validation (against `pulseops-postgres`)
- `/ready` → `{"postgres":"connected","status":"ready"}`
- `/health` → `{"service":"pulseops-api","status":"ok","version":"0.1.0-phase1"}`
- `/openapi.json` → `PulseOps API v0.1.0-phase1`
- `POST /api/v1/auth/register` → Created user, default org, and `Production` workspace
- `GET /api/v1/auth/me` → Returned user + `org_admin` membership
- `POST /api/v1/organizations/:orgId/workspaces` → Created `Staging (staging)` workspace
- `POST /api/v1/auth/refresh` → Rotated refresh token and issued new `access_token`

### Known Coverage Gaps (Next to Address)
- HTTP handler integration tests (`httptest` / `Testcontainers` against PostgreSQL) for `internal/auth` and `internal/organizations` (including cross-tenant `403` isolation tests).
- Playwright end-to-end browser tests covering registration, workspace creation, and RBAC member assignment.
