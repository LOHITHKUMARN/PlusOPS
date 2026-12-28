package database

import "embed"

// MigrationsFS embeds all SQL migration files so the API server can run them automatically.
//
//go:embed migrations/*.sql
var MigrationsFS embed.FS
