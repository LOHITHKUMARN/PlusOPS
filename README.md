# PulseOps

**Observe. Detect. Respond.**

PulseOps is an open-source, self-hosted infrastructure monitoring, observability, and Site Reliability Engineering (SRE) platform built with Go, React, TypeScript, PostgreSQL, Prometheus, and Redis.

## Repository Structure

```
PlusOPS/
├── apps/
│   ├── api/            # Go + Gin modular monolith API server
│   └── web/            # React + TypeScript + Vite dark-first UI
├── agent/              # Cross-platform Go monitoring agent (Phase 2)
├── internal/           # Backend domain modules (auth, organizations, security, etc.)
├── database/           # SQL migrations and queries
├── infrastructure/     # Docker, Prometheus, and deployment configs
├── tests/              # Integration and performance tests
├── docs/               # Architecture and API documentation
└── .github/workflows/  # CI/CD pipelines
```

## Quick Start (Development)

1. **Copy environment variables:**
   ```bash
   cp .env.example .env
   ```

2. **Start infrastructure services (PostgreSQL, Redis, Prometheus):**
   ```bash
   docker compose up -d postgres redis prometheus
   ```

3. **Run the Go backend API:**
   ```bash
   go run ./apps/api
   ```

4. **Run the React frontend:**
   ```bash
   cd apps/web
   npm install
   npm run dev
   ```

5. **Open PulseOps:**
   - Web UI: `http://localhost:5173`
   - API Health: `http://localhost:8080/health`
   - API Docs (OpenAPI): `http://localhost:8080/docs`
