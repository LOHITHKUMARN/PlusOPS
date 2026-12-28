package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/pulseops/pulseops/agent/collectors"
)

// APIError classifies HTTP errors so the agent can distinguish auth/permanent failures from retryable ones.
type APIError struct {
	StatusCode  int
	Message     string
	Retryable   bool
	AuthFailure bool
}

func (e *APIError) Error() string {
	return fmt.Sprintf("api status %d: %s", e.StatusCode, e.Message)
}

// Client communicates with the PulseOps ingestion API using enrollment or runtime credentials.
type Client struct {
	baseURL    string
	httpClient *http.Client
}

// NewClient creates a transport Client with a 10s HTTP timeout.
func NewClient(baseURL string) *Client {
	return &Client{
		baseURL: baseURL,
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
		},
	}
}

// RegisterResponse contains server-assigned IDs, bound runtime credential, and remote sampling configuration.
type RegisterResponse struct {
	HostID              string `json:"host_id"`
	AgentID             string `json:"agent_id"`
	RuntimeToken        string `json:"runtime_token"`
	SamplingIntervalSec int    `json:"sampling_interval_sec"`
}

// HeartbeatResponse contains remote sampling configuration.
type HeartbeatResponse struct {
	Status              string `json:"status"`
	SamplingIntervalSec int    `json:"sampling_interval_sec"`
}

// Register enrolls the host and agent using the workspace enrollment token.
func (c *Client) Register(ctx context.Context, enrollmentToken, agentUID, machineID, version string, meta collectors.HostMetadata) (*RegisterResponse, error) {
	payload := map[string]any{
		"agent_uid":          agentUID,
		"machine_id":         machineID,
		"version":            version,
		"hostname":           meta.Hostname,
		"os":                 meta.OS,
		"platform":           meta.Platform,
		"arch":               meta.Arch,
		"ip_address":         meta.IPAddress,
		"cpu_cores":          meta.CPUCores,
		"physical_cores":     meta.PhysicalCores,
		"total_memory_bytes": meta.TotalMemoryBytes,
		"swap_total_bytes":   meta.SwapTotalBytes,
	}
	var res RegisterResponse
	if err := c.postJSON(ctx, enrollmentToken, "/api/v1/agent/register", payload, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// Heartbeat sends an agent liveness signal using the bound runtime credential.
func (c *Client) Heartbeat(ctx context.Context, runtimeToken, agentUID string, bufferDepth int, dropped int64, lastErr string) (*HeartbeatResponse, error) {
	var res HeartbeatResponse
	err := c.postJSON(ctx, runtimeToken, "/api/v1/agent/heartbeat", map[string]any{
		"agent_uid":       agentUID,
		"buffer_depth":    bufferDepth,
		"dropped_samples": dropped,
		"last_error":      lastErr,
	}, &res)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// SendMetrics transmits a batch of collected metric samples using the bound runtime credential.
func (c *Client) SendMetrics(ctx context.Context, runtimeToken, agentUID string, bufferDepth int, dropped int64, samples []collectors.MetricSample) error {
	return c.postJSON(ctx, runtimeToken, "/api/v1/agent/metrics", map[string]any{
		"agent_uid":       agentUID,
		"buffer_depth":    bufferDepth,
		"dropped_samples": dropped,
		"samples":         samples,
	}, nil)
}

func (c *Client) postJSON(ctx context.Context, bearerToken, path string, body any, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+bearerToken)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		retryable := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		authFailure := resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden
		return &APIError{
			StatusCode:  resp.StatusCode,
			Message:     string(respBytes),
			Retryable:   retryable,
			AuthFailure: authFailure,
		}
	}
	if out != nil && len(respBytes) > 0 {
		return json.Unmarshal(respBytes, out)
	}
	return nil
}
