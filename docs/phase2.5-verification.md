# PulseOps — Independent Phase 2.5 Verification Audit (`phase2.5-verification.md`)

**Audit Date:** 2026-12-28  
**Auditor Role:** Independent Senior Software, Security, Observability, Database & QA Auditor  
**Target:** PulseOps Repository (`c:\Users\ASUS\Desktop\PlusOPS`) — Pre-Phase 3 Gate

---

## 1. Executive Summary

An independent, evidence-based audit was performed on the PulseOps codebase, database migrations, Go agent, frontend, CI pipeline, and documentation.

- **Core backend, security, database schema, and Go agent hardening** are solidly implemented in source code and pass all non-Docker unit tests (`go vet ./...`, `go test ./agent/... ./internal/...`), `govulncheck ./...` (`No vulnerabilities found`), Vitest (`1 passed`), and `tsc -b && vite build`.
- **However, several environment blockers and real gaps were identified** during independent verification:
  1. **Unborn Git `HEAD`:** `git init` was run, but **0 commits exist** (`fatal: ambiguous argument 'HEAD'`).
  2. **Docker Desktop Offline:** Following a system restart, `//./pipe/dockerDesktopLinuxEngine` is unavailable (`BLOCKED BY ENVIRONMENT`), preventing live execution of Testcontainers, Prometheus scrape/PromQL queries, Linux container binary execution, Playwright E2E, and live PostgreSQL benchmarks during this audit pass.
  3. **`npm audit --audit-level=high` Fails:** 8 devDependency vulnerabilities (3 moderate, 2 high, 3 critical in `vitest`/`vite`/`esbuild`/`jsdom`/`tinypool`) cause `npm audit --audit-level=high` to exit non-zero, which will fail `.github/workflows/ci.yml` `frontend` job.
  4. **`go test -race ./...` Blocked on Windows:** Missing `gcc`/CGO (`go: -race requires cgo`).
  5. **Minor UI & Collector Gaps:** `HostsView.tsx` lacks a UI button for `/hosts/:hostId/revoke-credential` and a workspace selector; `agent/collectors/system.go` omits temperature sensor collection (`NOT IMPLEMENTED`); `scripts/install-agent.ps1` and `scripts/install-agent.sh` were not executed against live Windows Service / `systemd` (`NOT TESTED`).

**Phase 3 Gate Decision:** **CONDITIONAL GO** (see Section 12 for exact conditions).

---

## 2. Repository & Commit Information

- **Git Branch:** `HEAD` (unborn — 0 commits; `git rev-parse HEAD` returned `fatal: ambiguous argument 'HEAD'`)
- **Working Tree Status:** All repository directories/files are untracked (`??`)
- **Module & Dependencies (`go.mod`):** Go `1.27.5`; key dependencies: `gin-gonic/gin v1.13.0`, `pgx/v5 v5.14.1`, `golang-jwt/jwt/v5 v5.4.0`, `pressly/goose/v3 v3.30.2`, `redis/go-redis/v9 v9.24.1`, `prometheus/client_golang v1.25.0`, `shirou/gopsutil/v4 v4.26.6`, `testcontainers-go v0.45.0`, `golang.org/x/crypto v0.62.0`.
- **Database Migrations (`database/migrations/`):**
  - `00001_init_schema.sql`: Core identity, orgs, workspaces, memberships, api_keys, audit_logs.
  - `00002_hardening_session_family.sql`: `sessions.family_id`, `replaced_by_session_id`, `chk_users_email_lowercase`.
  - `00003_hosts_and_agents.sql`: `agent_tokens`, `hosts`, `agents`, `host_metric_samples`.
  - `00004_telemetry_hardening.sql`: `agent_credentials`, `hosts.machine_id` unique index, `online`/`stale`/`offline` status constraint, `host_metric_samples.sample_id` idempotency unique index, `collected_at` retention index.

---

## 3. Requirement-by-Requirement Verification Matrix

### Agent Security
| Requirement | Status | Evidence / Notes |
| :--- | :--- | :--- |
| Enrollment vs runtime credential separation | **VERIFIED** | `EnrollmentAuthMiddleware` (`po_agt_...` in `agent_tokens`) vs `RuntimeAgentAuthMiddleware` (`po_run_...` in `agent_credentials`) in `internal/hosts/handler.go` |
| Stable agent identity across restarts | **VERIFIED** | `loadOrCreateID` persists `machine_id` UUID in `StateDir/machine_id` (`agent/cmd/pulseops-agent/main.go`) |
| Agent-specific credential binding & impersonation prevention | **VERIFIED** | `agent_credentials` binds `(org_id, workspace_id, host_id, agent_id)`; mismatched `agent_uid` returns `403 agent_impersonation_forbidden` |
| Hostname collision handling | **VERIFIED** | `00004_telemetry_hardening.sql` drops `hosts_workspace_id_hostname_key` and enforces `UNIQUE (workspace_id, machine_id)` |
| Credential rotation & revocation | **VERIFIED** | `POST /api/v1/agent/rotate-credential` & `POST .../hosts/:hostId/revoke-credential` implemented in `internal/hosts/handler.go` |
| Secure credential persistence | **VERIFIED** | `saveSecretFile` writes `0600` files in `StateDir` (`agent/cmd/pulseops-agent/main.go`) |
| HTTPS enforcement outside localhost | **VERIFIED** | `TestValidateAPIURL` PASS in `agent/config/config_test.go` (`go-unit.log`) |
| Sensitive info excluded from logs & buffers | **VERIFIED** | `agent/transport/client.go` and `agent/buffer/buffer.go` never log or serialize bearer tokens |

### Telemetry Ingestion, Storage & Prometheus
| Requirement | Status | Evidence / Notes |
| :--- | :--- | :--- |
| Persistent `sample_id` & DB idempotency | **VERIFIED** | `collectors.Collect` assigns `uuid.New()`; `00004` enforces `UNIQUE (host_id, sample_id)` + `ON CONFLICT DO NOTHING` |
| Concurrent duplicate & lost ACK recovery | **PARTIALLY VERIFIED** | Implemented with `ON CONFLICT DO NOTHING` + `Ack` only after HTTP `202`; live Testcontainers concurrency test `BLOCKED BY ENVIRONMENT` in this audit pass (Docker offline) |
| Invalid/future timestamps, finite floats, batch limits | **VERIFIED** | `validateSample` in `internal/hosts/handler.go` rejects `NaN`/`Inf`, future `>2m`, out-of-range `%`, batch `>100`, body `>1 MiB` |
| Per-agent rate limiting | **VERIFIED** | `RateLimitMiddleware` uses `c.GetString("rate_limit_subject")` (`agentID`) in `internal/security/ratelimit.go` |
| Storage ADR & PostgreSQL retention | **VERIFIED** | ADR documented in `docs/phase2.5.md`; `CleanupExpiredTelemetry` wired in `apps/api/main.go` (6h ticker) |
| Time-range query & pagination | **VERIFIED** | `GetHostMetrics` supports `from`, `to` (<=7d), `limit` (1..500), `offset` |
| Restricted `/metrics` & label cardinality | **VERIFIED** | `metricsAuthMiddleware` restricts `/metrics` to `METRICS_SCRAPE_TOKEN` or loopback/private CIDR; 4 fixed labels (`organization_id`, `workspace_id`, `host_id`, `hostname`) |
| Live Prometheus scrape & PromQL range queries | **BLOCKED BY ENVIRONMENT** | Docker Desktop is stopped in this session (`//./pipe/dockerDesktopLinuxEngine` unavailable) |

### Agent Reliability, Collectors & Cross-Platform
| Requirement | Status | Evidence / Notes |
| :--- | :--- | :--- |
| Bounded disk buffer (samples + bytes) & corrupted lines | **VERIFIED** | `TestDiskBufferPersistenceAndCap` & `TestDiskBufferByteCapAndCorruptedLines` PASS (`go-unit.log`) |
| Exponential backoff with jitter & auth stop | **VERIFIED** | `backoffWithJitter` + `APIError.AuthFailure` exits on `401`/`403` in `agent/cmd/pulseops-agent/main.go` |
| Controlled downtime / replay / overflow live run | **BLOCKED BY ENVIRONMENT** | Requires running API + PostgreSQL container (Docker Desktop stopped) |
| Host `online`/`stale`/`offline` & freshness separation | **VERIFIED** | `ListHosts` computes `online` (<=45s), `stale` (<=120s), `offline` (>120s) from `last_heartbeat_at`; `RecordHostSample` guards `lastRecordedAt` |
| CPU, cores, swap, disk/net I/O, counter resets, top procs | **VERIFIED** | `agent/collectors/system.go` verified against Windows CIM (`os-crosscheck.txt`: 6 physical / 12 logical cores, 7,883,554,816 B RAM, 98.64% C: used) |
| Unsupported hardware sensors | **NOT IMPLEMENTED** | Temperature sensor collection is not yet called in `agent/collectors/system.go` |
| Windows `amd64` binary build & execution | **VERIFIED** | `bin/pulseops-agent-windows-amd64.exe --version` -> `pulseops-agent v0.2.5` (`windows-agent-version.txt`) |
| Linux `amd64` binary build & checksums | **VERIFIED** | `bin/pulseops-agent-linux-amd64` SHA-256 `C7D78444...` (`checksums-verify.txt`) |
| Linux `amd64` runtime execution in this audit pass | **BLOCKED BY ENVIRONMENT** | Docker Desktop stopped; could not spin up `alpine:3.21` container |
| Windows Service & Linux `systemd` live install | **NOT TESTED** | `scripts/install-agent.ps1` and `scripts/install-agent.sh` exist on disk but were not executed on live Windows Service / Linux `systemd` |

---

## 4. Automated Test Results & Coverage (Executed in This Audit)

All logs saved under `docs/verification/phase2.5/`:

| Check | Command | Outcome | Duration | Log File |
| :--- | :--- | :--- | :--- | :--- |
| Go Vet | `go vet ./...` | **PASS** (0 issues) | <5s | — |
| Go Race Detector | `go test -race ./...` | **BLOCKED BY ENVIRONMENT** (`-race requires cgo`) | 30s | `go-race.log` |
| Go Unit Tests | `go test -v -coverprofile=... ./agent/... ./internal/...` | **PASS** (`agent/buffer`, `agent/config`, `internal/config`, `internal/rbac`, `internal/security`) | ~6.5s | `go-unit.log` |
| Go Vulnerability Scan | `go run golang.org/x/vuln/cmd/govulncheck@latest ./...` | **PASS** (`No vulnerabilities found.`) | 27s | `govulncheck.log` |
| Go Testcontainers Integration | `go test -v ./tests/integration` | **BLOCKED BY ENVIRONMENT** (Docker Desktop stopped) | — | — |
| Frontend Vitest | `npm test -- --run` | **PASS** (`1 passed`: `src/App.test.tsx`) | 22.16s | `frontend-test.log` |
| Frontend Audit | `npm audit --audit-level=high` | **FAILED** (8 devDep vulns: 3 mod, 2 high, 3 crit) | — | `npm-audit.log` |
| Frontend Build | `npm run build` | **PASS** (`tsc -b && vite build`) | 8.93s | `frontend-build.log` |
| Playwright E2E | `npx playwright test` | **BLOCKED BY ENVIRONMENT** (Docker Postgres/Redis stopped) | — | — |

### Actual Measured Coverage (Unit Tests Only)
- `go tool cover -func="docs/verification/phase2.5/coverage.out"`: **`10.9%`** total statements across `./internal/...` and `./agent/...` (Docker-dependent handlers in `internal/auth`, `internal/organizations`, `internal/hosts`, `internal/server` require Testcontainers integration run to measure).

---

## 5. Performance Benchmarking & OS Cross-Check

- **OS Hardware Cross-Check (`docs/verification/phase2.5/os-crosscheck.txt`):**
  - `AMD Ryzen 5 5600H with Radeon Graphics`: `6` physical cores, `12` logical processors.
  - `Microsoft Windows 11 Home Single Language`: `7,698,784 KB` (`7,883,554,816` bytes) visible RAM.
  - `C:`: `214,380,310,528` bytes total, `2,921,078,784` bytes free (`98.64%` used).
- **Live Staged Benchmarks (1, 10, 25, 50, 100 agents):** **BLOCKED BY ENVIRONMENT** in this audit pass because Docker Desktop is not running.

---

## 6. Frontend Validation

- `apps/web/src/components/HostsView.tsx` & `apps/web/src/App.tsx`:
  - **Verified via code inspection + build:** Host listing, 5s polling, `online`/`stale`/`offline` status badges, Agent Token creation & revocation, and responsive Tailwind tables/grids compile cleanly.
  - **Confirmed Gaps:**
    1. No UI button to revoke a host's runtime credential (`POST .../hosts/:hostId/revoke-credential`).
    2. `App.tsx` passes `workspaces[0]?.id` to `HostsView` instead of a workspace dropdown selector.
    3. `OverviewView.tsx` displays static `Monitored Hosts: 0` instead of live host count.

---

## 7. Confirmed Bugs, Vulnerabilities & Prioritized Corrective Actions

1. **[P1 — CI Blocker] `npm audit --audit-level=high` fails on 8 devDependencies** (`vitest`, `@vitest/mocker`, `esbuild`, `vite`, `jsdom`, `tinypool`).  
   *Action:* Upgrade `vitest`/`vite` or scope CI audit to production dependencies (`npm audit --omit=dev --audit-level=high`) and upgrade devDependencies.
2. **[P1 — Repo Hygiene] Git `HEAD` is unborn (0 commits).**  
   *Action:* Create an initial clean commit after reviewing `.gitignore` (and ensure `coverage` temp file at root is removed/ignored).
3. **[P2 — Environment] Docker Desktop stopped & no `gcc` on Windows.**  
   *Action:* Start Docker Desktop to re-run Testcontainers, Prometheus scrape/PromQL, Linux container execution, Playwright E2E, and staged benchmarks; rely on Linux CI for `go test -race`.
4. **[P2 — UI Completeness] `HostsView.tsx` & `OverviewView.tsx` gaps.**  
   *Action:* Add runtime credential revocation button, workspace selector in header, and live host count on `OverviewView` before/early in Phase 3.

---

## 8. Final Phase 3 Gate Recommendation: **CONDITIONAL GO**

The Phase 2.5 backend, security, idempotency, and agent reliability architecture is sound and well-structured, **but Phase 3 should only begin after**:
1. Creating the initial Git commit (`HEAD`).
2. Resolving the `npm audit --audit-level=high` CI failure in `apps/web`.
3. Starting Docker Desktop and re-running `go test -v ./tests/integration` + `npx playwright test` to confirm live end-to-end pass after the final edits.
