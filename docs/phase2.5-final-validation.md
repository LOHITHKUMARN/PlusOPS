# PulseOps — Phase 2.5 Final Runtime Validation Report (`phase2.5-final-validation.md`)

**Validation Date:** 2026-12-28T17:42:29+05:30  
**Git Branch:** `main` (base commit `48ae8f707c6044e215222b276ae73dc494903660`)

---

## 1. Environment & Resource Check (Step 1)

### Exact Commands Executed
```powershell
Get-PSDrive C | Select-Object Used, Free
docker info --format "Server={{.ServerVersion}} Mem={{.MemTotal}} CPUs={{.NCPU}}"
```

### Actual Observed Results
- **Disk Space (`C:`):** `Used: 212,162,338,816` bytes (~197.59 GB), **`Free: 2,217,971,712` bytes (~2.07 GB)**
- **Docker Desktop:** **UNAVAILABLE** — exited with code `1`:
  ```text
  failed to connect to the docker API at npipe:////./pipe/dockerDesktopLinuxEngine; check if the path is correct and if the daemon is running: open //./pipe/dockerDesktopLinuxEngine: The system cannot find the file specified.
  ```

---

## 2. Runtime Validation Status (Steps 2–11)

Because **Docker Desktop** is not running and `C:` has only **~2.07 GB free**, all Docker-dependent runtime validations could not execute in this run:

| Step | Requirement | Status | Exact Reason |
| :--- | :--- | :--- | :--- |
| **Step 2** | Start PostgreSQL, Redis & Prometheus (`docker compose up -d`) | **BLOCKED BY ENVIRONMENT** | `dockerDesktopLinuxEngine` pipe not found |
| **Step 3** | Backend Testcontainers integration tests (`go test -v ./tests/integration`) | **BLOCKED BY ENVIRONMENT** | Requires Docker Desktop |
| **Step 4** | Playwright E2E tests (`npx playwright test`) | **BLOCKED BY ENVIRONMENT** | Requires live API + PostgreSQL + Redis |
| **Step 5** | Prometheus scraping & historical PromQL queries | **BLOCKED BY ENVIRONMENT** | Requires running Prometheus + API |
| **Step 6** | Live duplicate, tenant isolation, impersonation & offline recovery | **BLOCKED BY ENVIRONMENT** | Requires running PostgreSQL + Redis + API |
| **Step 7** | Live Windows & Linux agent execution | **BLOCKED BY ENVIRONMENT** | Requires running API + PostgreSQL + `alpine:3.21` container |
| **Step 8** | Live Windows `icacls` credential ACL & rotation verification | **BLOCKED BY ENVIRONMENT** | Runtime credential is issued upon live `/agent/register` |
| **Step 9** | Linux-based Go race detection (`go test -race` in `golang:alpine`) | **BLOCKED BY ENVIRONMENT** | Requires Docker Desktop (`golang:alpine` container) |
| **Step 10** | Live agent CPU/memory, ingestion throughput & API latency benchmarks | **BLOCKED BY ENVIRONMENT** | Requires running API + PostgreSQL + Redis |
| **Step 11** | Integration-inclusive code coverage (`go test -coverprofile=... ./...`) | **BLOCKED BY ENVIRONMENT** | Integration suite requires Docker Desktop |

*(Note: Non-Docker unit tests, `go vet ./...`, `govulncheck ./...`, `npm ci`, `npm audit` = `0` vulnerabilities, Vitest `1 passed`, and `tsc -b && vite build` were already verified in the preceding closure pass and recorded in `docs/phase2.5-verification.md`.)*

---

## 3. Remaining Limitations & Blockers

1. **Docker Desktop Offline:** `//./pipe/dockerDesktopLinuxEngine` is not running; Docker Desktop must be launched interactively in the Windows desktop session.
2. **Low Free Disk Space (`~2.07 GB` free on `C:`):** Freeing additional disk space (recommended >= 10 GB free) is advised before starting Docker Desktop WSL2 VHDX and running Testcontainers/Prometheus/Playwright.

---

## 4. Final Phase 3 Decision: **NO-GO (Blocked by Environment)**

Phase 3 **must not start** until:
1. Sufficient disk space is freed on `C:` (currently `~2.07 GB` free).
2. **Docker Desktop** is started and `docker compose up -d postgres redis prometheus` is healthy.
3. Steps 2–11 above are executed live and all tests pass without fabrication.
