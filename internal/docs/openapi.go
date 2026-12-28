package docs

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

const openAPISpec = `{
  "openapi": "3.0.3",
  "info": {
    "title": "PulseOps API",
    "version": "0.1.0-phase1",
    "description": "PulseOps — Observe. Detect. Respond. Core authentication, organization, workspace, and RBAC API."
  },
  "servers": [
    { "url": "http://localhost:8080", "description": "Local development" }
  ],
  "components": {
    "securitySchemes": {
      "bearerAuth": {
        "type": "http",
        "scheme": "bearer",
        "bearerFormat": "JWT"
      }
    }
  },
  "paths": {
    "/health": {
      "get": {
        "summary": "Liveness check",
        "responses": { "200": { "description": "Service is healthy" } }
      }
    },
    "/ready": {
      "get": {
        "summary": "Readiness check (PostgreSQL)",
        "responses": { "200": { "description": "Dependencies are ready" } }
      }
    },
    "/api/v1/auth/register": {
      "post": {
        "summary": "Register user and default organization",
        "responses": { "201": { "description": "Registered" }, "409": { "description": "Email exists" } }
      }
    },
    "/api/v1/auth/login": {
      "post": {
        "summary": "Authenticate user and issue JWT tokens",
        "responses": { "200": { "description": "Authenticated" }, "401": { "description": "Invalid credentials" } }
      }
    },
    "/api/v1/auth/refresh": {
      "post": {
        "summary": "Rotate refresh token",
        "responses": { "200": { "description": "Tokens rotated" } }
      }
    },
    "/api/v1/auth/logout": {
      "post": {
        "summary": "Revoke refresh session",
        "responses": { "200": { "description": "Logged out" } }
      }
    },
    "/api/v1/auth/me": {
      "get": {
        "summary": "Get current user and memberships",
        "security": [{ "bearerAuth": [] }],
        "responses": { "200": { "description": "Current user profile" } }
      }
    },
    "/api/v1/organizations": {
      "get": {
        "summary": "List organizations",
        "security": [{ "bearerAuth": [] }],
        "responses": { "200": { "description": "Organization list" } }
      },
      "post": {
        "summary": "Create organization",
        "security": [{ "bearerAuth": [] }],
        "responses": { "201": { "description": "Organization created" } }
      }
    },
    "/api/v1/organizations/{orgId}/workspaces": {
      "get": {
        "summary": "List workspaces in organization",
        "security": [{ "bearerAuth": [] }],
        "responses": { "200": { "description": "Workspace list" } }
      },
      "post": {
        "summary": "Create workspace (org_admin+)",
        "security": [{ "bearerAuth": [] }],
        "responses": { "201": { "description": "Workspace created" } }
      }
    },
    "/api/v1/organizations/{orgId}/members": {
      "get": {
        "summary": "List organization members",
        "security": [{ "bearerAuth": [] }],
        "responses": { "200": { "description": "Member list" } }
      },
      "post": {
        "summary": "Add or update member RBAC role (org_admin+)",
        "security": [{ "bearerAuth": [] }],
        "responses": { "200": { "description": "Member updated" } }
      }
    },
    "/api/v1/organizations/{orgId}/audit-logs": {
      "get": {
        "summary": "List organization audit logs (org_admin+)",
        "security": [{ "bearerAuth": [] }],
        "responses": { "200": { "description": "Audit logs" } }
      }
    }
  }
}`

const swaggerHTML = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>PulseOps API Docs</title>
  <link rel="stylesheet" href="https://unpkg.com/swagger-ui-dist@5/swagger-ui.css" />
  <style>
    body { margin: 0; background: #0b0f19; }
  </style>
</head>
<body>
  <div id="swagger-ui"></div>
  <script src="https://unpkg.com/swagger-ui-dist@5/swagger-ui-bundle.js"></script>
  <script>
    window.onload = function () {
      SwaggerUIBundle({ url: '/openapi.json', dom_id: '#swagger-ui' });
    };
  </script>
</body>
</html>`

// ServeOpenAPISpec returns the OpenAPI 3.0 JSON specification.
func ServeOpenAPISpec(c *gin.Context) {
	c.Data(http.StatusOK, "application/json; charset=utf-8", []byte(openAPISpec))
}

// ServeSwaggerUI serves the interactive Swagger UI page.
func ServeSwaggerUI(c *gin.Context) {
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(swaggerHTML))
}
