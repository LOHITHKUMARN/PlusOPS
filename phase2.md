# PulseOps — Phase 2 Technical Review (`phase2.md`)

**Project:** PulseOps (`Observe. Detect. Respond.`)  
**Phase:** Phase 2 — Monitoring Agent & Telemetry Ingestion (Milestone 1)  
**Status:** Implemented & Validated on Live Windows Host

---

## 1. Milestone 1 Objective

Deliver a real end-to-end infrastructure monitoring pipeline with no mock data:

```
Windows Computer (LOHITH-DESKTOP)
   └──► PulseOps Go Agent (gopsutil/v4 + disk offline buffer)
          └──► POST /api/v1/agent/{register,heartbeat,metrics} (po_agt_... Bearer token)
                 ├──► PostgreSQL (hosts, agents, host_metric_samples)
                 └──► Prometheus Registry (/metrics gauge exposition)
                        └──► PulseOps Hosts Dashboard (apps/web)
```

---

## 2. Database Schema (`database/migrations/00003_hosts_and_agents.sql`)

Applied automatically via embedded Goose migrations:

| Table | Purpose & Key Columns | Constraints & Indexes |
| :--- | :--- | :--- |
| `agent_tokens` | Workspace-scoped agent credentials (`id`, `organization_id`, `workspace_id`, `name`, `token_prefix`, `token_hash`, `created_by`, `last_used_at`, `revoked_at`) | `token_hash` `UNIQUE`; `idx_agent_tokens_ws` |
| `hosts` | Monitored machines (`id`, `organization_id`, `workspace_id`, `hostname`, `os`, `platform`, `arch`, `ip_address`, `cpu_cores`, `total_memory_bytes`, `status`, `last_seen_at`) | `UNIQUE (workspace_id, hostname)`; `CHECK (status IN ('online', 'offline'))`; `idx_hosts_ws_last_seen` |
| `agents` | Registered agent instances (`id`, `organization_id`, `workspace_id`, `host_id`, `agent_uid`, `version`, `sampling_interval_sec`, `status`, `last_heartbeat_at`) | `UNIQUE (workspace_id, agent_uid)`; `CHECK (status IN ('active', 'inactive'))` |
| `host_metric_samples` | Time-ordered telemetry snapshots (`collected_at`, `cpu_usage_pct`, `memory_used_pct`, `memory_used_bytes`, `disk_used_pct`, `disk_read_bytes_sec`, `disk_write_bytes_sec`, `net_rx_bytes_sec`, `net_tx_bytes_sec`, `uptime_seconds`, `process_count`) | `idx_host_metric_samples_host_time (host_id, collected_at DESC)` |

---

## 3. Backend APIs & Prometheus Integration

### Agent Ingestion Endpoints (`Authorization: Bearer po_agt_...`)
Validated by `hosts.Handler.AgentAuthMiddleware()` against SHA-256 `token_hash` in `agent_tokens` (rejecting missing, malformed, or revoked tokens with `401`):
- `POST /api/v1/agent/register` — Upserts host & agent records, returns `host_id`, `agent_id`, and `sampling_interval_sec`.
- `POST /api/v1/agent/heartbeat` — Updates `agents.last_heartbeat_at` and `hosts.last_seen_at`, returns remote `sampling_interval_sec`.
- `POST /api/v1/agent/metrics` — Accepts batched samples (`1..100` per batch, bounded percentages `0..100` and non-negative counters), persists to `host_metric_samples`, updates `hosts.last_seen_at`, and updates Prometheus gauges.

### Workspace Host & Token Management Endpoints (Bearer JWT + RBAC)
Protected by `organizations.RequireWorkspaceRole`:
- `POST /api/v1/organizations/:orgId/workspaces/:workspaceId/agent-tokens` (`engineer`+) — Issues `po_agt_<random>` token (raw token returned once; SHA-256 hash stored; audit-logged).
- `GET /api/v1/organizations/:orgId/workspaces/:workspaceId/agent-tokens` (`viewer`+) — Lists workspace tokens.
- `DELETE /api/v1/organizations/:orgId/workspaces/:workspaceId/agent-tokens/:tokenId` (`engineer`+) — Revokes token (audit-logged).
- `GET /api/v1/organizations/:orgId/workspaces/:workspaceId/hosts` (`viewer`+) — Lists workspace hosts with computed `online`/`offline` status (`last_seen_at > NOW() - 60s`) and latest telemetry snapshot via `LATERAL` join.
- `GET /api/v1/organizations/:orgId/workspaces/:workspaceId/hosts/:hostId/metrics` (`viewer`+) — Returns up to 60 recent telemetry samples.

### Prometheus Exposition (`internal/metrics/prometheus.go`)
Served at `GET /metrics` via `promhttp.HandlerFor` on a dedicated `prometheus.Registry` with labels `organization_id`, `workspace_id`, `host_id`, `hostname`:
- `pulseops_host_cpu_usage_percent`
- `pulseops_host_memory_usage_percent`
- `pulseops_host_memory_used_bytes`
- `pulseops_host_disk_usage_percent`
- `pulseops_host_disk_read_bytes_per_sec`
- `pulseops_host_disk_write_bytes_per_sec`
- `pulseops_host_network_rx_bytes_per_sec`
- `pulseops_host_network_tx_bytes_per_sec`
- `pulseops_host_uptime_seconds`
- `pulseops_host_process_count`

---

## 4. PulseOps Go Monitoring Agent (`agent/`)

| File | Responsibility |
| :--- | :--- |
| `agent/cmd/pulseops-agent/main.go` | Startup registration retry loop, collection & heartbeat tickers, batch flushing, `SIGINT`/`SIGTERM` graceful shutdown |
| `agent/config/config.go` | CLI flags & env vars (`PULSEOPS_API_URL`, `PULSEOPS_AGENT_TOKEN`, `PULSEOPS_AGENT_UID`, `PULSEOPS_INTERVAL_SEC`, `PULSEOPS_BATCH_SIZE`, `PULSEOPS_BUFFER_FILE`) |
| `agent/collectors/system.go` | `gopsutil/v4` collector for CPU %, RAM usage/bytes, root disk usage %, disk read/write B/s, network Rx/Tx B/s, uptime, process count, and host metadata |
| `agent/buffer/buffer.go` | Thread-safe disk-backed JSONL offline buffer (`Enqueue`, `PeekBatch`, `Ack`, capped at `MaxBuffered=1000`) with atomic temp-file rename |
| `agent/transport/client.go` | HTTP/HTTPS client (`10s` timeout) for `/register`, `/heartbeat`, and `/metrics` |

---

## 5. Frontend (`apps/web/src/components/HostsView.tsx`)

- Wired into `App.tsx` under **INFRASTRUCTURE → Hosts** and typed in `apps/web/src/lib/api.ts`.
- Polls workspace hosts and agent tokens every `5s`.
- Displays monitored hosts table (`online`/`offline` badge, OS/Platform/Arch, CPU %, Memory %, Disk %, Net Rx/Tx).
- Clicking a host opens the **Live Telemetry** summary panel (`CPU Utilization`, `Memory & Disk`, `Recent Samples`).
- **Agent Tokens** panel allows generating new tokens (displaying a copyable `go run ./agent/cmd/pulseops-agent --token ...` command) and revoking existing tokens.

---

## 6. Automated Tests & Live Windows Validation

### Executed Automated Tests
| Suite | Command | Result | Scope |
| :--- | :--- | :--- | :--- |
| Agent Buffer Unit Test | `go test -v ./agent/buffer` | **PASS** (`0.51s`) | `TestDiskBufferPersistenceAndCap` (FIFO cap eviction, disk persistence & reload, `PeekBatch`/`Ack`) |
| Testcontainers Integration | `go test -v ./tests/integration` | **PASS** (`26.37s`) | `TestPhase15SecurityAndTenantIsolation`, `TestConcurrentRefreshAndRateLimiting`, `TestAgentIngestionAndHostIsolation` (token creation, invalid/revoked token `401`, register/heartbeat/ingest, `/metrics` Prometheus exposition, `ListHosts`/`GetHostMetrics`) |
| Frontend Unit & Build | `npm test -- --run && npm run build` | **PASS** (`9.00s` build) | `src/App.test.tsx` (`1 passed`), `tsc -b`, Vite production bundle |

### Live Windows Host Validation (`bin/pulseops-agent.exe` → `bin/pulseops-api.exe`)
- **Registered Host:** `LOHITH-DESKTOP` (`Microsoft Windows 11 Home Single Language 26H2`, `windows/amd64`, `12` CPU cores, `7,883,554,816` bytes RAM, `status: online`)
- **Observed Live Metrics:** CPU `52.55%`, Memory `90%`, Disk `98.81%`, Net Rx `1299.37 B/s`, Net Tx `1281.87 B/s`, `364` processes, `1881s` uptime
- **Observed Prometheus `/metrics` Output:**
  ```
  pulseops_host_cpu_usage_percent{host_id="cd9048df-26e0-4ee0-897f-1163626081b7",hostname="LOHITH-DESKTOP",organization_id="0063c453-456a-411a-8c06-5e6e121ea7e2",workspace_id="89284169-79b7-4ab1-bec8-5dc1e8ac4760"} 52.55102040816326
  ```
