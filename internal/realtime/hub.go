package realtime

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pulseops/pulseops/internal/rbac"
	"github.com/pulseops/pulseops/internal/security"
)

// Event represents a real-time telemetry or host lifecycle message pushed to workspace clients.
type Event struct {
	Type        string    `json:"type"`
	WorkspaceID uuid.UUID `json:"workspace_id"`
	HostID      uuid.UUID `json:"host_id"`
	Hostname    string    `json:"hostname,omitempty"`
	Timestamp   time.Time `json:"timestamp"`
	Payload     any       `json:"payload,omitempty"`
}

type wsClient struct {
	wsID uuid.UUID
	conn *websocket.Conn
	send chan []byte
}

// Hub manages workspace-scoped WebSocket subscribers.
type Hub struct {
	mu      sync.RWMutex
	clients map[uuid.UUID]map[*wsClient]struct{}
	logger  *slog.Logger
}

// NewHub creates a real-time WebSocket Hub.
func NewHub(logger *slog.Logger) *Hub {
	return &Hub{
		clients: make(map[uuid.UUID]map[*wsClient]struct{}),
		logger:  logger,
	}
}

// Broadcast sends an Event to all connected clients in workspaceID without blocking slow consumers.
func (h *Hub) Broadcast(workspaceID uuid.UUID, ev Event) {
	if h == nil {
		return
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return
	}

	h.mu.RLock()
	subs := h.clients[workspaceID]
	for cl := range subs {
		select {
		case cl.send <- raw:
		default:
			// Drop frame for slow client to protect ingestion latency.
		}
	}
	h.mu.RUnlock()
}

func (h *Hub) register(cl *wsClient) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.clients[cl.wsID] == nil {
		h.clients[cl.wsID] = make(map[*wsClient]struct{})
	}
	h.clients[cl.wsID][cl] = struct{}{}
}

func (h *Hub) unregister(cl *wsClient) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if subs, ok := h.clients[cl.wsID]; ok {
		if _, exists := subs[cl]; exists {
			delete(subs, cl)
			close(cl.send)
		}
		if len(subs) == 0 {
			delete(h.clients, cl.wsID)
		}
	}
}

// ServeWS upgrades HTTP to WebSocket, authenticates via first-frame JWT, verifies workspace RBAC, and streams events.
func (h *Hub) ServeWS(pool *pgxpool.Pool, jwtMgr *security.JWTManager, allowedOrigins []string) gin.HandlerFunc {
	allowed := make(map[string]struct{}, len(allowedOrigins))
	for _, o := range allowedOrigins {
		allowed[o] = struct{}{}
	}

	upgrader := websocket.Upgrader{
		ReadBufferSize:  1024,
		WriteBufferSize: 4096,
		CheckOrigin: func(r *http.Request) bool {
			origin := r.Header.Get("Origin")
			if origin == "" {
				return true
			}
			_, ok := allowed[origin]
			return ok
		},
	}

	return func(c *gin.Context) {
		orgID, err := uuid.Parse(c.Param("orgId"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid organization id"})
			return
		}
		wsID, err := uuid.Parse(c.Param("workspaceId"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid workspace id"})
			return
		}

		conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			return
		}

		// Authenticate via first-frame JSON `{ "type": "auth", "token": "<jwt>" }` so JWT is never in URL query logs.
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		var authMsg struct {
			Type  string `json:"type"`
			Token string `json:"token"`
		}
		if err := conn.ReadJSON(&authMsg); err != nil || authMsg.Type != "auth" || authMsg.Token == "" {
			_ = conn.WriteJSON(gin.H{"type": "error", "error": "authentication required"})
			_ = conn.Close()
			return
		}

		claims, err := jwtMgr.ParseAccessToken(authMsg.Token)
		if err != nil {
			_ = conn.WriteJSON(gin.H{"type": "error", "error": "invalid or expired token"})
			_ = conn.Close()
			return
		}
		userID, err := uuid.Parse(claims.UserID)
		if err != nil {
			_ = conn.Close()
			return
		}

		if err := authorizeWorkspace(c, pool, userID, claims.IsSuperAdmin, orgID, wsID); err != nil {
			_ = conn.WriteJSON(gin.H{"type": "error", "error": "forbidden"})
			_ = conn.Close()
			return
		}

		_ = conn.SetReadDeadline(time.Time{})
		_ = conn.WriteJSON(gin.H{"type": "auth_ok", "workspace_id": wsID})

		cl := &wsClient{
			wsID: wsID,
			conn: conn,
			send: make(chan []byte, 64),
		}
		h.register(cl)

		go h.writePump(cl)
		h.readPump(cl)
	}
}

func (h *Hub) readPump(cl *wsClient) {
	defer func() {
		h.unregister(cl)
		_ = cl.conn.Close()
	}()
	cl.conn.SetReadLimit(4096)
	_ = cl.conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	cl.conn.SetPongHandler(func(string) error {
		_ = cl.conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		return nil
	})
	for {
		if _, _, err := cl.conn.ReadMessage(); err != nil {
			break
		}
	}
}

func (h *Hub) writePump(cl *wsClient) {
	ticker := time.NewTicker(25 * time.Second)
	defer func() {
		ticker.Stop()
		_ = cl.conn.Close()
	}()
	for {
		select {
		case msg, ok := <-cl.send:
			_ = cl.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if !ok {
				_ = cl.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			if err := cl.conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
		case <-ticker.C:
			_ = cl.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := cl.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

func authorizeWorkspace(c *gin.Context, pool *pgxpool.Pool, userID uuid.UUID, isSuperAdmin bool, orgID, wsID uuid.UUID) error {
	var exists bool
	if err := pool.QueryRow(c.Request.Context(), `
		SELECT EXISTS(SELECT 1 FROM workspaces WHERE id = $1 AND organization_id = $2)
	`, wsID, orgID).Scan(&exists); err != nil || !exists {
		return errors.New("workspace not found")
	}
	if isSuperAdmin {
		return nil
	}
	rows, err := pool.Query(c.Request.Context(), `
		SELECT role FROM memberships
		WHERE user_id = $1 AND organization_id = $2 AND (workspace_id IS NULL OR workspace_id = $3)
	`, userID, orgID, wsID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var role string
		if err := rows.Scan(&role); err == nil && rbac.HasAtLeast(role, rbac.RoleViewer) {
			return nil
		}
	}
	return errors.New("forbidden")
}
