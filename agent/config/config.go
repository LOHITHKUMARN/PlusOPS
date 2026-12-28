package config

import (
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const AgentVersion = "0.2.5"

// Config holds runtime configuration for the PulseOps monitoring agent.
type Config struct {
	APIURL            string
	EnrollmentToken   string
	StateDir          string
	BufferFile        string
	Interval          time.Duration
	BatchSize         int
	MaxBuffered       int
	MaxBufferBytes    int64
	AllowInsecureHTTP bool
	CollectPerCore    bool
	CollectTopProcs   int
	CollectPerDisk    bool
	CollectPerNet     bool
	ShowVersion       bool
	Version           string
}

// Load parses flags and environment variables into a validated agent Config.
func Load() (*Config, error) {
	defaultAPI := getEnv("PULSEOPS_API_URL", "http://localhost:8080")
	defaultToken := getEnv("PULSEOPS_AGENT_TOKEN", "")
	defaultStateDir := getEnv("PULSEOPS_STATE_DIR", defaultStateDirectory())
	defaultInterval := getEnvInt("PULSEOPS_INTERVAL_SEC", 10)
	defaultBatch := getEnvInt("PULSEOPS_BATCH_SIZE", 10)
	defaultMaxSamples := getEnvInt("PULSEOPS_BUFFER_MAX_SAMPLES", 2000)
	defaultMaxBytes := getEnvInt64("PULSEOPS_BUFFER_MAX_BYTES", 5*1024*1024)

	apiURL := flag.String("api-url", defaultAPI, "PulseOps API base URL (HTTPS required outside localhost)")
	token := flag.String("token", defaultToken, "Workspace enrollment token (po_agt_...)")
	stateDir := flag.String("state-dir", defaultStateDir, "Directory for persistent agent identity, credentials, and buffer")
	bufferFile := flag.String("buffer-file", getEnv("PULSEOPS_BUFFER_FILE", ""), "Optional override path for offline buffer file")
	intervalSec := flag.Int("interval", defaultInterval, "Metric sampling interval in seconds (5..300)")
	batchSize := flag.Int("batch-size", defaultBatch, "Maximum samples per ingestion batch (1..100)")
	maxSamples := flag.Int("max-buffer-samples", defaultMaxSamples, "Maximum buffered samples")
	maxBytes := flag.Int64("max-buffer-bytes", defaultMaxBytes, "Maximum offline buffer size in bytes")
	allowHTTP := flag.Bool("allow-insecure-http", getEnvBool("PULSEOPS_ALLOW_INSECURE_HTTP", false), "Allow non-localhost HTTP (insecure, dev only)")
	perCore := flag.Bool("collect-per-core", getEnvBool("PULSEOPS_COLLECT_PER_CORE", false), "Collect per-core CPU utilization")
	topProcs := flag.Int("collect-top-procs", getEnvInt("PULSEOPS_COLLECT_TOP_PROCS", 0), "Collect top N CPU/memory processes (0 disables)")
	perDisk := flag.Bool("collect-per-disk", getEnvBool("PULSEOPS_COLLECT_PER_DISK", false), "Collect per-volume disk usage")
	perNet := flag.Bool("collect-per-net", getEnvBool("PULSEOPS_COLLECT_PER_NET", false), "Collect per-interface network stats")
	showVersion := flag.Bool("version", false, "Print agent version and exit")
	flag.Parse()

	if *showVersion {
		return &Config{ShowVersion: true, Version: AgentVersion}, nil
	}

	cleanURL := strings.TrimRight(strings.TrimSpace(*apiURL), "/")
	if err := validateAPIURL(cleanURL, *allowHTTP); err != nil {
		return nil, err
	}

	if *intervalSec < 5 {
		*intervalSec = 5
	}
	if *intervalSec > 300 {
		*intervalSec = 300
	}
	if *batchSize < 1 {
		*batchSize = 1
	}
	if *batchSize > 100 {
		*batchSize = 100
	}

	bufPath := strings.TrimSpace(*bufferFile)
	if bufPath == "" {
		bufPath = filepath.Join(*stateDir, "buffer.jsonl")
	}

	return &Config{
		APIURL:            cleanURL,
		EnrollmentToken:   strings.TrimSpace(*token),
		StateDir:          *stateDir,
		BufferFile:        bufPath,
		Interval:          time.Duration(*intervalSec) * time.Second,
		BatchSize:         *batchSize,
		MaxBuffered:       *maxSamples,
		MaxBufferBytes:    *maxBytes,
		AllowInsecureHTTP: *allowHTTP,
		CollectPerCore:    *perCore,
		CollectTopProcs:   *topProcs,
		CollectPerDisk:    *perDisk,
		CollectPerNet:     *perNet,
		Version:           AgentVersion,
	}, nil
}

func validateAPIURL(raw string, allowInsecure bool) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return fmt.Errorf("invalid api-url: %q", raw)
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme != "http" {
		return fmt.Errorf("unsupported api-url scheme: %s", u.Scheme)
	}
	host := u.Hostname()
	isLocal := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if !isLocal && !allowInsecure {
		return fmt.Errorf("https is required for non-local api-url %q (use --allow-insecure-http only for local testing)", raw)
	}
	return nil
}

func defaultStateDirectory() string {
	if runtime.GOOS == "windows" {
		if appData := os.Getenv("LOCALAPPDATA"); appData != "" {
			return filepath.Join(appData, "PulseOpsAgent")
		}
		return filepath.Join(".", ".pulseops-agent")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".pulseops-agent")
	}
	return "/var/lib/pulseops-agent"
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return n
		}
	}
	return fallback
}

func getEnvInt64(key string, fallback int64) int64 {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			return n
		}
	}
	return fallback
}

func getEnvBool(key string, fallback bool) bool {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return fallback
}
