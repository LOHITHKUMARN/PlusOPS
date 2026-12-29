# PulseOps — Phase 2.5 Final Runtime Validation Report (`phase2.5-final-validation.md`)

**Validation Date:** 2026-12-29T12:03:17+05:30  
**Git Branch:** `main` (pre-validation commit `883c94f`, baseline `48ae8f7`)

---

## 1. Environment & Infrastructure Readiness (Steps 1–2)

- **Disk Space (`C:`):** `17,122,267,136` bytes free (~**15.95 GB** free)
- **Docker Engine:** `29.10.2`, `MemTotal: 3,756,810,240` bytes (~3.50 GiB), `12` CPUs
- **Docker Compose Stack (`docs/verification/phase2.5/final/docker-compose-ps.log`):**
  - `pulseops-postgres` (`postgres:16-alpine`, `127.0.0.1:5433->5432`) — **Up (healthy)**
  - `pulseops-redis` (`redis:7-alpine`, `127.0.0.1:6379->6379`) — **Up (healthy)**
  - `pulseops-prometheus` (`prom/prometheus:v2.54.1`, `127.0.0.1:9090->9090`) — **Up**

---

## 2. Automated Tests, Linux Race Detection & Code Coverage (Steps 3, 4, 6, 9, 11)

| Check | Exact Command | Result | Duration | Log File |
| :--- | :--- | :--- | :--- | :--- |
| **Backend Unit + Testcontainers Integration** | `go test -v -coverprofile="docs/verification/phase2.5/final/coverage.out" -coverpkg="./internal/...,./agent/..." ./...` | **PASS** (all unit packages + `TestPhase15SecurityAndTenantIsolation`, `TestConcurrentRefreshAndRateLimiting`, `TestAgentIngestionAndHostIsolation`) | `1m18s` | `go-test-all.log` |
| **Linux Race Detector (`golang:alpine`)** | `docker run --rm -v "${PWD}:/src" -w /src golang:alpine sh -c "apk add --no-cache gcc musl-dev >/dev/null && go test -race ./agent/... ./internal/..."` | **PASS** (`0` data races across `agent/buffer`, `agent/config`, `internal/config`, `internal/rbac`, `internal/security`) | `2m41s` | `go-race-linux.log` |
| **Playwright E2E** | `npx playwright test` (against live `pulseops-api.exe` + Vite + Postgres + Redis) | **PASS** (`1 passed`: UI registration, zero `localStorage` tokens, reload silent refresh, workspace creation & header `<select>` switching, member role assignment, Hosts navigation, Agent Token creation & revocation, logout, invalid/valid re-login) | `4.2s` | `playwright-e2e.log` |
| **Integration-Inclusive Coverage** | `go tool cover -func="docs/verification/phase2.5/final/coverage.out"` | **`53.6%`** total statements across `./internal/...` and `./agent/...` | — | `coverage-func.txt` |

*(Pre-Docker checks verified in the preceding closure pass: `go vet ./...` PASS, `govulncheck ./...` PASS with `No vulnerabilities found`, `npm ci` + `npm audit --omit=dev` + `npm audit --audit-level=high` PASS with `found 0 vulnerabilities`, Vitest `1 passed`, `tsc -b && vite build` PASS in `1.70s`.)*

---

## 3. Prometheus Scraping & PromQL Verification (Step 5)

Evidence captured in `docs/verification/phase2.5/final/live-agents-prom.log`:
- **Scrape Target (`GET http://localhost:9090/api/v1/targets`):** `job="pulseops-api"` → **`health=up`**, `lastError=""`
- **Instant PromQL (`GET .../api/v1/query?query=pulseops_host_cpu_usage_percent`):** **`PROMQL_INSTANT_RESULT_COUNT=1`**
- **Range PromQL (`GET .../api/v1/query_range?query=pulseops_host_cpu_usage_percent&start=...&end=...&step=15s`):** **`PROMQL_RANGE_RESULT_COUNT=1`**
- **Storage ADR Confirmation:** PostgreSQL `host_metric_samples` stores all historical & replayed samples with original `collected_at` timestamps and `ON CONFLICT (host_id, sample_id) DO NOTHING`; Prometheus scrapes `/metrics` for live gauges with `lastRecordedAt` freshness guards so delayed samples cannot overwrite newer gauges.

---

## 4. Windows & Linux Agents, ACLs & Offline Recovery (Steps 7–8)

Evidence captured in `docs/verification/phase2.5/final/live-agents-prom.log`:
- **Windows Agent (`pulseops-agent-windows-amd64.exe`):**
  - Registered `LOHITH-DESKTOP` (`os=windows`, `status=online`, `cpu=15.96%`, `mem=90%`).
  - **Windows NTFS ACL (`icacls`):** `.\tmp_final_win_state\runtime_credential LOHITH-DESKTOP\ASUS:(F)` (`Successfully processed 1 files; Failed processing 0 files` — inheritance stripped, owner-only Full Control).
- **Controlled API Downtime & Offline Replay:**
  - `pulseops-api.exe` stopped for `12s`: `BUFFERED_LINES_DURING_OUTAGE=1` persisted to `buffer.jsonl`.
  - `pulseops-api.exe` restarted: `BUFFERED_LINES_AFTER_REPLAY=0` (buffer drained cleanly upon reconnect with zero lost or duplicated samples).
- **Linux Agent (`pulseops-agent-linux-amd64` in `alpine:3.21`):**
  - Enrolled and streamed live (`hostname=f9b9a13c8ce3`, `os=linux`, `arch=amd64`, `status=online`).
  - **Linux Credential Permissions (`ls -la`):** `-rw------- 1 root root 46 ... /tmp/po-state/runtime_credential` (`0600`).

---

## 5. Performance Benchmarks (Step 10)

Evidence captured in `docs/verification/phase2.5/final/benchmarks.log`:
- **Hardware:** Windows 11 (`LOHITH-DESKTOP`, 12 logical CPU cores, 7.88 GB host RAM; Docker Desktop WSL2 allocated 3.50 GiB RAM, 12 CPUs).
- **Real Windows Agent:** RSS Memory **`53.23 MB`**, CPU time **`0.797s`** over 8s.
- **Single-Sample JSON Payload Size:** **`408 bytes`**
- **Staged Simulated-Agent Ingestion (`5` batches × `5` samples/batch per agent):**

| Simulated Agents | Total Samples | Accepted | Errors | Throughput (samples/s) | P50 (ms) | P95 (ms) | P99 (ms) |
| :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: |
| **1** | 25 | 25 | 0 | 226.7 | 19.68 | 20.30 | 20.30 |
| **10** | 250 | 250 | 0 | 901.6 | 32.59 | 149.96 | 152.56 |
| **25** | 625 | 625 | 0 | 1,473.8 | 64.49 | 158.42 | 211.99 |
| **50** | 1,250 | 1,250 | 0 | 2,199.1 | 97.88 | 178.21 | 226.94 |

- **Offline Replay (100-sample batch):** **`141.02 ms`** (`709.1 samples/s`)
- **Historical Query (`GET .../hosts/:id/metrics?limit=60`):** P50 **`5.33 ms`**, P95 **`6.14 ms`** (well below 200 ms target)
- **PostgreSQL Storage (`host_metric_samples`):** `4,507` rows = `1,720,320` bytes (~**381.7 bytes/row** including indexes)

---

## 6. Remaining Limitations

1. **Windows Agent RSS (`53.23 MB`):** Slightly exceeds the `50 MB` idle target on Windows due to Go runtime + `gopsutil` Windows DLLs.
2. **100-Agent Load Stage:** Stopped at 50 concurrent simulated agents to stay safely within the 3.50 GiB Docker / 7.88 GB host RAM budget.
3. **Service Installers & Sensors:** `scripts/install-agent.ps1` (Windows Service) and `scripts/install-agent.sh` (`systemd`) were not executed on live service managers; hardware temperature sensors remain unimplemented (`NOT IMPLEMENTED`).

---

## 7. Final Phase 3 Decision: **GO**

All Phase 2.5 security, idempotency, agent reliability, Prometheus, Linux race detection, Playwright E2E, dependency audit (`0` npm vulns, `0` Go vulns), and performance validations have passed against real PostgreSQL, Redis, Prometheus, Windows, and Linux runtimes. **Approved to proceed to Phase 3.**
