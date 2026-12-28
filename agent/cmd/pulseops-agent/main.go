package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/pulseops/pulseops/agent/buffer"
	"github.com/pulseops/pulseops/agent/collectors"
	"github.com/pulseops/pulseops/agent/config"
	"github.com/pulseops/pulseops/agent/transport"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})).
		With("service", "pulseops-agent")

	cfg, err := config.Load()
	if err != nil {
		log.Error("invalid agent configuration", "error", err)
		os.Exit(1)
	}

	if cfg.ShowVersion {
		fmt.Printf("pulseops-agent v%s\n", cfg.Version)
		return
	}

	if err := os.MkdirAll(cfg.StateDir, 0o700); err != nil {
		log.Error("failed to create state directory", "error", err)
		os.Exit(1)
	}

	machineID, err := loadOrCreateID(filepath.Join(cfg.StateDir, "machine_id"))
	if err != nil {
		log.Error("failed to load or persist machine_id", "error", err)
		os.Exit(1)
	}
	agentUID := machineID

	buf, err := buffer.NewDiskBuffer(cfg.BufferFile, cfg.MaxBuffered, cfg.MaxBufferBytes)
	if err != nil {
		log.Error("failed to initialize local buffer", "error", err)
		os.Exit(1)
	}
	if buf.CorruptedCount() > 0 {
		log.Warn("skipped corrupted lines in offline buffer on startup", "corrupted_lines", buf.CorruptedCount())
	}

	collector := collectors.NewSystemCollector(collectors.Options{
		PerCoreCPU:  cfg.CollectPerCore,
		PerDisk:     cfg.CollectPerDisk,
		PerNet:      cfg.CollectPerNet,
		TopProcsNum: cfg.CollectTopProcs,
	})
	client := transport.NewClient(cfg.APIURL)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	credPath := filepath.Join(cfg.StateDir, "runtime_credential")
	runtimeToken := loadSecretFile(credPath)

	meta := collector.HostInfo(ctx)
	log.Info("starting pulseops-agent",
		"version", cfg.Version,
		"machine_id", machineID,
		"hostname", meta.Hostname,
		"os", meta.OS,
		"arch", meta.Arch,
		"interval_sec", int(cfg.Interval.Seconds()),
	)

	enroll := func() (string, int, error) {
		if cfg.EnrollmentToken == "" {
			return "", 0, errors.New("no runtime credential on disk and no enrollment token provided")
		}
		attempt := 0
		for {
			regRes, err := client.Register(ctx, cfg.EnrollmentToken, agentUID, machineID, cfg.Version, meta)
			if err == nil {
				if saveErr := saveSecretFile(credPath, regRes.RuntimeToken); saveErr != nil {
					log.Warn("failed to persist runtime credential", "error", saveErr)
				}
				log.Info("agent enrolled", "host_id", regRes.HostID, "agent_id", regRes.AgentID)
				return regRes.RuntimeToken, regRes.SamplingIntervalSec, nil
			}
			var apiErr *transport.APIError
			if errors.As(err, &apiErr) && apiErr.AuthFailure {
				return "", 0, fmt.Errorf("enrollment rejected (%d): check enrollment token", apiErr.StatusCode)
			}
			attempt++
			waitDur := backoffWithJitter(attempt)
			log.Warn("agent enrollment failed; retrying", "retry_in", waitDur.String(), "error", err)
			select {
			case <-ctx.Done():
				return "", 0, ctx.Err()
			case <-time.After(waitDur):
			}
		}
	}

	if runtimeToken == "" {
		tok, remoteInterval, err := enroll()
		if err != nil {
			log.Error("agent startup aborted", "error", err)
			os.Exit(1)
		}
		runtimeToken = tok
		if remoteInterval >= 5 && remoteInterval <= 300 {
			cfg.Interval = time.Duration(remoteInterval) * time.Second
		}
	}

	// Prime baseline I/O counters so the first reported sample has accurate deltas.
	_, _ = collector.Collect(ctx)

	collectTicker := time.NewTicker(cfg.Interval)
	heartbeatTicker := time.NewTicker(15 * time.Second)
	defer collectTicker.Stop()
	defer heartbeatTicker.Stop()

	var lastErrMsg string
	var consecutiveFailures int

	flush := func() bool {
		for {
			batch := buf.PeekBatch(cfg.BatchSize)
			if len(batch) == 0 {
				return true
			}
			err := client.SendMetrics(ctx, runtimeToken, agentUID, buf.Len(), buf.DroppedCount(), batch)
			if err != nil {
				var apiErr *transport.APIError
				if errors.As(err, &apiErr) && apiErr.AuthFailure {
					log.Error("runtime credential rejected by server; stopping to avoid auth loop", "status", apiErr.StatusCode)
					return false
				}
				consecutiveFailures++
				lastErrMsg = err.Error()
				log.Warn("metric batch delivery failed; buffered locally",
					"buffered", buf.Len(),
					"dropped", buf.DroppedCount(),
					"backoff", backoffWithJitter(consecutiveFailures).String(),
				)
				return true
			}
			if err := buf.Ack(len(batch)); err != nil {
				log.Warn("failed to ack local buffer", "error", err)
				return true
			}
			consecutiveFailures = 0
			lastErrMsg = ""
		}
	}

	for {
		select {
		case <-ctx.Done():
			log.Info("shutting down pulseops-agent cleanly", "buffered_samples", buf.Len(), "dropped_samples", buf.DroppedCount())
			return
		case <-collectTicker.C:
			sample, err := collector.Collect(ctx)
			if err != nil {
				lastErrMsg = err.Error()
				log.Warn("collect metrics failed", "error", err)
				continue
			}
			if err := buf.Enqueue(sample); err != nil {
				log.Warn("enqueue sample failed", "error", err)
				continue
			}
			if !flush() {
				os.Exit(1)
			}
		case <-heartbeatTicker.C:
			hb, err := client.Heartbeat(ctx, runtimeToken, agentUID, buf.Len(), buf.DroppedCount(), lastErrMsg)
			if err != nil {
				var apiErr *transport.APIError
				if errors.As(err, &apiErr) && apiErr.AuthFailure {
					log.Error("heartbeat auth rejected; stopping", "status", apiErr.StatusCode)
					os.Exit(1)
				}
				lastErrMsg = err.Error()
				log.Warn("heartbeat failed", "error", err)
				continue
			}
			if hb.SamplingIntervalSec >= 5 && hb.SamplingIntervalSec <= 300 {
				newDur := time.Duration(hb.SamplingIntervalSec) * time.Second
				if newDur != cfg.Interval {
					cfg.Interval = newDur
					collectTicker.Reset(cfg.Interval)
				}
			}
		}
	}
}

func backoffWithJitter(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if attempt > 6 {
		attempt = 6
	}
	maxWait := time.Duration(1<<uint(attempt)) * time.Second
	if maxWait > 60*time.Second {
		maxWait = 60 * time.Second
	}
	return time.Duration(rand.Int63n(int64(maxWait))) + 500*time.Millisecond
}

func loadOrCreateID(path string) (string, error) {
	if b, err := os.ReadFile(path); err == nil {
		if id := strings.TrimSpace(string(b)); id != "" {
			return id, nil
		}
	}
	id := uuid.NewString()
	if err := os.WriteFile(path, []byte(id+"\n"), 0o600); err != nil {
		return "", err
	}
	return id, nil
}

func loadSecretFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func saveSecretFile(path, secret string) error {
	if err := os.WriteFile(path, []byte(secret+"\n"), 0o600); err != nil {
		return err
	}
	return restrictFilePermissions(path)
}
