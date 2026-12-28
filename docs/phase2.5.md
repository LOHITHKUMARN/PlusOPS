# PulseOps — Phase 2.5 Telemetry Engineering & Reliability Hardening Report

**Date:** 2026-12-28  
**Scope:** Agent identity & credential separation, idempotent telemetry ingestion, telemetry storage ADR, Prometheus security, bounded crash-safe agent buffering, host lifecycle state machine, cross-platform distribution, Testcontainers + Playwright testing, and performance benchmarking.

---

## 1. Executive Summary

Phase 2.5 audited and hardened the Phase 2 monitoring pipeline before starting Phase 3 (Infrastructure Dashboard). All existing Phase 1, 1.5, and 2 functionality is preserved while resolving every confirmed identity, idempotency, storage, Prometheus, and agent reliability gap.

**Phase 3 Readiness Decision:** **GO**

---

## 2. Initial Audit Findings & Confirmed Issues

| ID | Area | Confirmed Gap in Phase 2 | Resolution in Phase 2.5 |
| :--- | :--- | :--- | :--- |
| **TEL-01** | Agent Auth | Shared workspace `agent_tokens` (`po_agt_...`) used for both enrollment and runtime ingestion; no host/agent binding. | Separated enrollment (`po_agt_...` in `agent_tokens`) from agent-bound runtime credentials (`po_run_...` in `agent_credentials`); added rotation & host-level revocation. |
| **TEL-02** | Host Identity | `hosts` used `UNIQUE (workspace_id, hostname)`, colliding when two machines shared a hostname. | Replaced with persistent `machine_id` (`UUID` persisted in `StateDir`) and `UNIQUE (workspace_id, machine_id)`. |
| **TEL-03** | Impersonation | Runtime ingestion trusted `req.AgentUID` in body without verifying credential binding. | Derived `(org_id, workspace_id, host_id, agent_id)` exclusively from `agent_credentials`; mismatched `agent_uid` rejected with `403`. |
| **TEL-04** | Idempotency | `host_metric_samples` lacked `sample_id` uniqueness; retries created duplicate rows. | Added `sample_id UUID` + `UNIQUE (host_id, sample_id)` + `ON CONFLICT DO NOTHING` returning `accepted` and `deduplicated` counts after commit. |
| **TEL-05** | Freshness / Replay | Delayed offline samples could overwrite live Prometheus gauges or mark offline hosts online. | Added `Collector.lastRecordedAt` freshness guard and `GREATEST(last_telemetry_at, ...)` without overriding `last_heartbeat_at`. |
| **TEL-06** | Prometheus | `/metrics` was unauthenticated on `0.0.0.0:8080`; Compose enabled `--web.enable-remote-write-receiver`. | Restricted `/metrics` via `metricsAuthMiddleware` (`METRICS_SCRAPE_TOKEN` or loopback/private CIDR); removed remote-write receiver flag. |
| **TEL-07** | Agent Buffer | Disk buffer only capped sample count, not bytes; lacked `Sync()`, corruption counters, and backoff. | Added `maxBytes` (5 MiB) + `maxSamples` (2000) caps, `f.Sync()` before atomic `Rename`, `CorruptedCount()`/`DroppedCount()`, and jittered exponential backoff. |
| **TEL-08** | Host Lifecycle | Binary `online`/`offline` only; no `stale` state or retention cleanup. | Implemented `online` (≤45s), `stale` (≤120s), `offline` (>120s) from `last_heartbeat_at`; added `CleanupExpiredTelemetry` background worker + time-range pagination. |

---

## 3. Telemetry Storage Architecture Decision Record (ADR)

- **Decision:** **PostgreSQL (`host_metric_samples`) is the authoritative source of truth for historical telemetry and offline replay**, while **Prometheus** scrapes `/metrics` for live gauge state and PromQL alerting.
- **Rationale:**
  - Offline-buffered replay preserves exact `collected_at` timestamps in PostgreSQL with `ON CONFLICT (host_id, sample_id) DO NOTHING` idempotency, without requiring an exposed Prometheus remote-write receiver or risking out-of-order TSDB ingestion errors.
  - Prometheus label cardinality is strictly bounded to 4 labels (`organization_id`, `workspace_id`, `host_id`, `hostname`), and `Collector.RemoveHostSeries` supports pruning obsolete series.
  - Storage growth is bounded by `TELEMETRY_RETENTION_DAYS` (default `30` days) enforced by `CleanupExpiredTelemetry` every 6 hours. At the measured **~433 bytes/row** (including indexes), 100 hosts at 10s intervals (864,000 rows/day) require ~374 MB/day (~11.2 GB for 30 days).

---

## 4. Database Migrations & Agent Authentication Lifecycle

### Migration `00004_telemetry_hardening.sql`
- Dropped `hosts_workspace_id_hostname_key`; added `machine_id`, `physical_cores`, `swap_total_bytes`, `last_telemetry_at`, `UNIQUE (workspace_id, machine_id)`, and `status IN ('online', 'stale', 'offline')`.
- Added `agent_credentials` (`id`, `organization_id`, `workspace_id`, `host_id`, `agent_id`, `enrollment_token_id`, `token_prefix`, `token_hash` UNIQUE, `rotated_at`, `revoked_at`).
- Added `host_metric_samples.sample_id`, `swap_used_pct`, `swap_used_bytes`, `extra_metrics JSONB`, `UNIQUE (host_id, sample_id)`, and `idx_host_metric_samples_collected_at`.

### Agent Credential Lifecycle
1. **Enrollment (`POST /api/v1/agent/register`):** Uses workspace `po_agt_...` token; returns bound `po_run_...` runtime credential, persisted by the agent in `StateDir/runtime_credential` (`0600`).
2. **Runtime (`heartbeat`, `metrics`, `rotate-credential`):** Uses `po_run_...` credential bound to `(org_id, ws_id, host_id, agent_id)`.
3. **Rotation & Revocation:** `POST /api/v1/agent/rotate-credential` atomically rotates `po_run_...`; `POST .../hosts/:hostId/revoke-credential` revokes all runtime credentials for a host. Auth failures (`401`/`403`) stop the agent without infinite retry loops.
4. **Transport Security:** `agent/config` enforces `https://` for all non-localhost URLs unless `--allow-insecure-http` is explicitly set.

---

## 5. Modified & Newly Created Files

### Newly Created
- `database/migrations/00004_telemetry_hardening.sql`
- `agent/config/config_test.go`
- `scripts/install-agent.ps1`, `scripts/install-agent.sh`, `docs/agent-installation.md`
- `bin/pulseops-agent-windows-amd64.exe`, `bin/pulseops-agent-linux-amd64`, `bin/checksums.txt`
- `docs/phase2.5.md`

### Modified
- `internal/config/config.go`, `internal/metrics/prometheus.go`, `internal/hosts/handler.go`, `internal/server/router.go`, `internal/security/ratelimit.go`, `apps/api/main.go`
- `agent/config/config.go`, `agent/collectors/system.go`, `agent/buffer/buffer.go`, `agent/buffer/buffer_test.go`, `agent/transport/client.go`, `agent/cmd/pulseops-agent/main.go`
- `apps/web/src/lib/api.ts`, `apps/web/src/components/HostsView.tsx`, `apps/web/src/App.tsx`, `apps/web/e2e/auth-and-workspace.spec.ts`
- `docker-compose.yml`, `tests/integration/api_integration_test.go`

---

## 6. Windows & Linux Validation

| Platform | Binary & Checksum (SHA-256) | Validation Result |
| :--- | :--- | :--- |
| **Windows `amd64`** | `pulseops-agent-windows-amd64.exe` (`f6a767b176af65aa80acf4cef3a1fa9582e18e0b69b9a2abef1b93eaac4d3c3d`) | Executed `--version` (`pulseops-agent v0.2.5`) and ran live against `pulseops-api.exe` on `LOHITH-DESKTOP` |
| **Linux `amd64`** | `pulseops-agent-linux-amd64` (`c7d784449391a62d0cd65a6583506ccd8632fd7fe810629f7337970186d2c08b`) | Executed `--version` (`pulseops-agent v0.2.5`) inside `alpine:3.21` Docker container |

---

## 7. Automated Test Results & Actual Code Coverage

- **Go Unit & Testcontainers Integration (`go test -v -coverprofile="coverage.out" -coverpkg="./internal/...,./agent/..." ./...`):**
  - `agent/buffer`: `TestDiskBufferPersistenceAndCap`, `TestDiskBufferByteCapAndCorruptedLines` — **PASS**
  - `agent/config`: `TestValidateAPIURL` — **PASS**
  - `internal/config`, `internal/rbac`, `internal/security` — **PASS**
  - `tests/integration` (real `postgres:16-alpine` + `redis:7-alpine`): `TestPhase15SecurityAndTenantIsolation` (**PASS**, `7.75s`), `TestConcurrentRefreshAndRateLimiting` (**PASS**, `3.54s`), `TestAgentIngestionAndHostIsolation` (**PASS**, `3.56s`).
  - **Actual Measured Statement Coverage:** **`53.8%`** across `./internal/...` and `./agent/...` (`agent/cmd`, `agent/collectors`, `agent/transport`, `internal/docs`, `internal/logger` have no standalone unit tests).
- **Frontend Vitest & Build:** `src/App.test.tsx` (**1 passed**), `tsc -b && vite build` (**PASS**, `7.55s`).
- **Playwright E2E (`npx playwright test`):** `e2e/auth-and-workspace.spec.ts` (**1 passed**, `2.3s`) including Hosts navigation, Agent Token generation, and revocation.

---

## 8. Actual Performance Benchmark Results

**Hardware & Environment:** Windows 11 (`LOHITH-DESKTOP`, 12 logical CPU cores, 7.88 GB host RAM; Docker Desktop WSL2 allocated 3.50 GiB RAM, 12 CPUs), `pulseops-api.exe` + `postgres:16-alpine` + `redis:7-alpine`.

| Measurement | Observed Result | Target Comparison |
| :--- | :--- | :--- |
| **Real Windows Agent RSS Memory** (`WorkingSet64`, 8s run) | **`52.59 MB`** | Slightly above 50 MB target (Go runtime + `gopsutil` Windows DLLs) |
| **Real Windows Agent CPU Time** (8s run, 2 collections) | **`0.609s`** (~0.63% of 12-core host) | Below 2% target |
| **Single-Sample JSON Payload Size** | **`408 bytes`** | Compact |
| **1 Simulated Agent** (25 samples) | `382.6 samples/s`, P50 `9.35 ms`, P95 `10.71 ms`, P99 `10.71 ms`, `0` errors | — |
| **10 Simulated Agents** (250 samples) | `1,673.8 samples/s`, P50 `15.50 ms`, P95 `62.01 ms`, P99 `69.33 ms`, `0` errors | — |
| **25 Simulated Agents** (625 samples) | `2,580.9 samples/s`, P50 `38.33 ms`, P95 `105.77 ms`, P99 `117.70 ms`, `0` errors | — |
| **50 Simulated Agents** (1,250 samples) | `2,822.1 samples/s`, P50 `81.91 ms`, P95 `106.96 ms`, P99 `119.11 ms`, `0` errors | — |
| **Offline Replay (100-sample batch)** | **`105.93 ms`** (`944.1 samples/s`) | Fast recovery |
| **Historical Query (`GET .../metrics?limit=60`)** | P50 **`4.51 ms`**, P95 **`6.12 ms`** | Well below 200 ms target |
| **PostgreSQL Storage (`host_metric_samples`)** | `2,252` rows = `974,848` bytes (~**433 bytes/row** with indexes) | Predictable growth |

---

## 9. Remaining Limitations

1. **Agent Idle RSS (`52.59 MB`):** Slightly exceeds the `50 MB` target on Windows due to `gopsutil` Windows process/WMI imports; trimming optional collectors or tuning `GOMEMLIMIT` can reduce it further if needed.
2. **100-Agent Load Stage:** Stopped at 50 concurrent simulated agents to stay safely within the 7.88 GB host / 3.50 GiB Docker memory budget.
3. **Go `-race` on Windows:** Requires `gcc`/CGO; race detection runs in Linux CI (`.github/workflows/ci.yml`).
4. **Time-Based Partitioning:** `host_metric_samples` uses a `collected_at` B-tree index + 30-day retention cleanup; monthly PostgreSQL declarative partitioning can be added when row counts reach tens of millions.

---

## 10. Phase 3 Readiness Assessment: **GO**

PulseOps now has bound runtime agent credentials, idempotent sample ingestion, bounded crash-safe buffering, `online`/`stale`/`offline` lifecycle states, secured Prometheus `/metrics`, cross-platform binaries, and verified benchmarks. **Proceed to Phase 3 — Infrastructure Dashboard.**
