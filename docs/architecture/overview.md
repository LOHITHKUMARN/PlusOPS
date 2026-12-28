# PulseOps Architecture Overview (Phase 1)

PulseOps starts as a **modular monolith** in Go (`apps/api` + `internal/*`) paired with a React + TypeScript frontend (`apps/web`).

## Storage Strategy
- **PostgreSQL**: Identity, organizations, workspaces, RBAC memberships, sessions, and audit logs.
- **Redis**: Caching, session/token revocation, and rate-limiting state.
- **Prometheus**: Time-series infrastructure and application metrics (Phase 2+).

## Security
- Passwords hashed with **Argon2id**.
- Stateless **JWT** access tokens + database-backed **refresh tokens** with rotation.
- Tenant isolation enforced via organization/workspace membership and **RBAC** (`super_admin`, `org_admin`, `engineer`, `developer`, `viewer`).
