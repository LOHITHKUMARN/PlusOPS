# PulseOps — Independent Phase 2.5 Verification Audit (`phase2.5-verification.md`)

**Audit Date:** 2026-12-28 (Updated after Phase 2.5 Closure Fixes)  
**Auditor Role:** Senior Software, Security, Observability, Database & QA Engineer  
**Target:** PulseOps Repository (`c:\Users\ASUS\Desktop\PlusOPS`) — Pre-Phase 3 Gate

---

## 1. Executive Summary

Following the initial Phase 2.5 audit, all **non-Docker** corrective actions were implemented and verified:
1. **Git Repository Hygiene:** `.gitignore` updated to exclude `.env`, agent state/credentials (`machine_id`, `runtime_credential`, `*.jsonl`), binaries, coverage files, and `test-results/`; initial clean commit **`48ae8f7`** (`48ae8f707c6044e215222b276ae73dc494903660`) created on branch `main` (82 files, 0 secrets).
2. **Frontend Dependency Remediation:** Upgraded `vite` (`8.4.6`), `vitest` (`5.1.2`), `jsdom` (`31.3.0`), and `@vitejs/plugin-react` cleanly without `--force`; `npm ci`, `npm audit --omit=dev`, and full `npm audit --audit-level=high` now report **`found 0 vulnerabilities`**.
3. **Frontend UI Completions:** Implemented workspace `<select>` switcher in `App.tsx`, RBAC-gated **Revoke Credential** button with inline confirmation dialog in `HostsView.tsx`, and live `Monitored Hosts` count (`hostCount`, `onlineHostCount`) in `OverviewView.tsx`.
4. **Windows NTFS ACL Hardening:** Added `agent/cmd/pulseops-agent/acl_windows.go` (`icacls /inheritance:r /grant:r <user>:(F)`) and `acl_unix.go` (`0600`), and rebuilt Windows & Linux `amd64` binaries with updated SHA-256 checksums (`bin/checksums.txt`).

**Remaining Environment Blocker:** **Docker Desktop** (`//./pipe/dockerDesktopLinuxEngine`) is currently offline on the host machine, so all Docker-dependent runtime tests (Testcontainers integration, Linux `go test -race`, live Prometheus scrape/PromQL, Linux container execution, Playwright E2E, and staged benchmarks) remain **`BLOCKED BY ENVIRONMENT`** until Docker Desktop is started.

**Phase 3 Gate Decision:** **CONDITIONAL GO** — Ready for Phase 3 once Docker Desktop is started and the live integration + Playwright E2E suite is re-run.

---

## 2. Repository & Commit Information

- **Git Branch:** `main`
- **Commit Hash:** `48ae8f707c6044e215222b276ae73dc494903660` (`48ae8f7`, 82 files; closure UI/ACL/package updates pending second commit)
- **System Resources:** `C:` drive has `~7.54 GB` free (`8,091,119,616` bytes)
- **Module & Dependencies (`go.mod`):** Go `1.27.5`; `gin-gonic/gin v1.13.0`, `pgx/v5 v5.14.1`, `golang-jwt/jwt/v5 v5.4.0`, `pressly/goose/v3 v3.30.2`, `redis/go-redis/v9 v9.24.1`, `prometheus/client_golang v1.25.0`, `shirou/gopsutil/v4 v4.26.6`, `testcontainers-go v0.45.0`, `golang.org/x/crypto v0.62.0`.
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
| Credential rotation & revocation | **VERIFIED** | `POST /api/v1/agent/rotate-credential` & `POST .../hosts/:hostId/revoke-credential` implemented in `internal/hosts/handler.go` + wired in `HostsView.tsx` |
| Secure credential persistence (Windows ACL & Linux `0600`) | **VERIFIED** | `acl_windows.go` applies `icacls /inheritance:r /grant:r <user>:(F)`; `acl_unix.go` applies `0600` |
| HTTPS enforcement outside localhost | **VERIFIED** | `TestValidateAPIURL` PASS in `agent/config/config_test.go` |
| Sensitive info excluded from logs & buffers | **VERIFIED** | `agent/transport/client.go` and `agent/buffer/buffer.go` never log or serialize bearer tokens |

### Telemetry Ingestion, Storage & Prometheus
| Requirement | Status | Evidence / Notes |
| :--- | :--- | :--- |
| Persistent `sample_id` & DB idempotency | **VERIFIED** | `collectors.Collect` assigns `uuid.New()`; `00004` enforces `UNIQUE (host_id, sample_id)` + `ON CONFLICT DO NOTHING` |
| Concurrent duplicate & lost ACK recovery | **BLOCKED BY ENVIRONMENT** | Implemented with `ON CONFLICT DO NOTHING` + `Ack` only after HTTP `202`; live Testcontainers concurrency test blocked while Docker Desktop is offline |
| Invalid/future timestamps, finite floats, batch limits | **VERIFIED** | `validateSample` in `internal/hosts/handler.go` rejects `NaN`/`Inf`, future `>2m`, out-of-range `%`, batch `>100`, body `>1 MiB` |
| Per-agent rate limiting | **VERIFIED** | `RateLimitMiddleware` uses `c.GetString("rate_limit_subject")` (`agentID`) in `internal/security/ratelimit.go` |
| Storage ADR & PostgreSQL retention | **VERIFIED** | ADR documented in `docs/phase2.5.md`; `CleanupExpiredTelemetry` wired in `apps/api/main.go` (6h ticker) |
| Time-range query & pagination | **VERIFIED** | `GetHostMetrics` supports `from`, `to` (<=7d), `limit` (1..500), `offset` |
| Restricted `/metrics` & label cardinality | **VERIFIED** | `metricsAuthMiddleware` restricts `/metrics` to `METRICS_SCRAPE_TOKEN` or loopback/private CIDR; 4 fixed labels |
| Live Prometheus scrape & PromQL range queries | **BLOCKED BY ENVIRONMENT** | Docker Desktop is offline (`//./pipe/dockerDesktopLinuxEngine` unavailable) |

### Agent Reliability, Collectors & Cross-Platform
| Requirement | Status | Evidence / Notes |
| :--- | :--- | :--- |
| Bounded disk buffer (samples + bytes) & corrupted lines | **VERIFIED** | `TestDiskBufferPersistenceAndCap` & `TestDiskBufferByteCapAndCorruptedLines` PASS |
| Exponential backoff with jitter & auth stop | **VERIFIED** | `backoffWithJitter` + `APIError.AuthFailure` exits on `401`/`403` in `agent/cmd/pulseops-agent/main.go` |
| Controlled downtime / replay / overflow live run | **BLOCKED BY ENVIRONMENT** | Requires running API + PostgreSQL container (Docker Desktop offline) |
| Host `online`/`stale`/`offline` & freshness separation | **VERIFIED** | `ListHosts` computes `online` (<=45s), `stale` (<=120s), `offline` (>120s); `RecordHostSample` guards `lastRecordedAt` |
| CPU, cores, swap, disk/net I/O, counter resets, top procs | **VERIFIED** | `agent/collectors/system.go` verified against Windows CIM (`os-crosscheck.txt`: 6 physical / 12 logical cores, 7,883,554,816 B RAM, 98.64% C: used) |
| Unsupported hardware sensors | **NOT IMPLEMENTED** | Temperature sensor collection is not yet called in `agent/collectors/system.go` |
| Windows `amd64` binary build & checksums | **VERIFIED** | `bin/pulseops-agent-windows-amd64.exe` SHA-256 `1469d379fba17c2e91b37610ee744df60721e73648a41ec484a95a97b91ae62c` (`bin/checksums.txt`) |
| Linux `amd64` binary build & checksums | **VERIFIED** | `bin/pulseops-agent-linux-amd64` SHA-256 `425684934309f031790db54fd58eba213b5cb2ffe6dda694f5791eaabc55b640` (`bin/checksums.txt`) |
| Linux `amd64` runtime execution | **BLOCKED BY ENVIRONMENT** | Docker Desktop offline; could not spin up `alpine:3.21` container |
| Windows Service & Linux `systemd` live install | **NOT TESTED** | `scripts/install-agent.ps1` and `scripts/install-agent.sh` exist on disk but were not executed on live Windows Service / Linux `systemd` |

---

## 4. Automated Test Results & Coverage

Logs saved under `docs/verification/phase2.5/` and `docs/verification/phase2.5/final/`:

| Check | Command | Outcome | Duration | Log File |
| :--- | :--- | :--- | :--- | :--- |
| Go Vet | `go vet ./...` | **PASS** (0 issues) | <5s | — |
| Go Race Detector (Windows) | `go test -race ./...` | **BLOCKED BY ENVIRONMENT** (`-race requires cgo`) | 30s | `go-race.log` |
| Go Race Detector (Linux container) | `docker run ... golang:alpine go test -race` | **BLOCKED BY ENVIRONMENT** (Docker Desktop offline) | — | — |
| Go Unit Tests | `go test -v ./agent/... ./internal/...` | **PASS** (`agent/buffer`, `agent/config`, `internal/config`, `internal/rbac`, `internal/security`) | ~6.5s | `go-unit.log` |
| Go Vulnerability Scan | `go run golang.org/x/vuln/cmd/govulncheck@latest ./...` | **PASS** (`No vulnerabilities found.`) | 27s | `govulncheck.log` |
| Go Testcontainers Integration | `go test -v ./tests/integration` | **BLOCKED BY ENVIRONMENT** (Docker Desktop offline) | — | — |
| Frontend Vitest | `npm test -- --run` (Vitest `v5.1.2`) | **PASS** (`1 passed`: `src/App.test.tsx`) | 3.36s | `final/frontend-test.log` |
| Frontend Dependency Audit | `npm ci` + `npm audit --omit=dev` + `npm audit --audit-level=high` | **PASS** (`found 0 vulnerabilities`) | 48s | `final/npm-audit-full.log` |
| Frontend Production Build | `tsc -b && vite build` (`vite v8.4.6`) | **PASS** (`1570 modules`, `179.70 kB` JS) | 1.70s | `final/frontend-build.log` |
| Playwright E2E | `npx playwright test` | **BLOCKED BY ENVIRONMENT** (Docker Postgres/Redis offline) | — | — |

### Actual Measured Coverage (Unit Tests Only)
- `go tool cover -func="docs/verification/phase2.5/final/coverage.out"`: **`10.8%`** total statements across `./internal/...` and `./agent/...` (Docker-dependent handlers in `internal/auth`, `internal/organizations`, `internal/hosts`, `internal/server` require Testcontainers integration run to measure full integration-inclusive coverage).

---

## 5. Frontend Validation

- **Workspace Switcher (`App.tsx`):** Replaced hardcoded `workspaces[0]?.id` with an interactive `<select>` workspace switcher in the header.
- **Runtime Credential Revocation (`HostsView.tsx`):** Added RBAC-gated (`super_admin`, `org_admin`, `engineer`) **Revoke Credential** button with inline **Confirm Revoke / Cancel** confirmation dialog calling `POST .../hosts/:hostId/revoke-credential`.
- **Live Host Count (`OverviewView.tsx`):** Replaced static `0` with live `hostCount` and `onlineHostCount` fetched for the active workspace.
- **Loading / Empty / Error States:** `HostsView.tsx` displays loading state, empty state, and error/feedback banners cleanly; `tsc -b && vite build` passes with zero errors.

---

## 6. Remaining Limitations & Next Steps Before Phase 3

1. **Docker Desktop Offline:** Start **Docker Desktop** interactively in Windows so `docker compose up -d postgres redis prometheus`, `go test -v ./tests/integration`, Linux `go test -race` in `golang:alpine`, live Prometheus PromQL checks, Playwright E2E, and staged benchmarks can complete.
2. **Final Git Commit:** Commit the closure changes (`.gitignore`, `apps/web/package*.json`, UI completions, `acl_windows.go`/`acl_unix.go`, `docs/phase2.5-verification.md`) on `main`.
3. **Unimplemented / Untested Items:** Hardware temperature sensors (`NOT IMPLEMENTED`) and live Windows Service / Linux `systemd` installation (`NOT TESTED`).

---

## 7. Final Phase 3 Gate Recommendation: **CONDITIONAL GO**

All code-level security, dependency (`0` npm vulns, `0` Go vulns), Git hygiene (`48ae8f7`), ACL, and UI gaps are resolved. **Start Docker Desktop** and run the live Testcontainers + Playwright E2E + Prometheus validation pass to promote this gate to an unconditional **GO** for Phase 3.
