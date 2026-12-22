package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/hotreload"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// cloudLifecycle is the subset of *sandbox.Service used during hot-reload drain and shutdown.
type cloudLifecycle interface {
	StopLoops()
	Stop()
}

// turnDrainer is the subset of *turn.Coordinator used during hot-reload drain.
type turnDrainer interface {
	ActiveCount() int
	WaitAllIdle(ctx context.Context) error
	Shutdown(ctx context.Context)
}

func asCloudLifecycle(svc *sandbox.Service) cloudLifecycle {
	if svc == nil {
		return nil
	}
	return svc
}

// shutdownHTTPServers gracefully stops the main HTTP server and optional machine listener.
func shutdownHTTPServers(ctx context.Context, httpServer, machineServer *http.Server, logger *log.Logger, label string) {
	if err := httpServer.Shutdown(ctx); err != nil {
		logger.Printf("http server %s shutdown error: %v", label, err)
	}
	if machineServer != nil {
		if err := machineServer.Shutdown(ctx); err != nil {
			logger.Printf("machine listener %s shutdown error: %v", label, err)
		}
	}
}

// beginCloudDrain stops background cloud loops (reconciler, health checks, prebuilds, and
// released-snapshot deletes) before turning down HTTP serving, while keeping active turn lease
// heartbeats running until draining turns finish (TON-271).
func beginCloudDrain(cloud cloudLifecycle) {
	if cloud != nil {
		cloud.StopLoops()
	}
}

// drainTurnsThenStopCloud waits for draining active turns to finish naturally (forcing Shutdown
// only if maxDrain or cancellation fires) and only afterwards calls cloud.Stop() to end any
// remaining turn lease heartbeats (TON-271).
func drainTurnsThenStopCloud(
	turns turnDrainer,
	cloud cloudLifecycle,
	maxDrain time.Duration,
	watch func(ctx context.Context, cancel context.CancelFunc),
	logger *log.Logger,
) {
	if n := turns.ActiveCount(); n > 0 {
		logger.Printf("draining %d active turn(s) in background (pid=%d, cap %s); send SIGTERM to force-stop", n, os.Getpid(), maxDrain)
		drainWaitCtx, cancelDrainWait := context.WithTimeout(context.Background(), maxDrain)
		if watch != nil {
			go watch(drainWaitCtx, cancelDrainWait)
		}
		if err := turns.WaitAllIdle(drainWaitCtx); err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				logger.Printf("drain cap %s reached with %d turn(s) still running; ending them (resumable)", maxDrain, turns.ActiveCount())
			}
			forceCtx, cancelForce := context.WithTimeout(context.Background(), 15*time.Second)
			turns.Shutdown(forceCtx)
			cancelForce()
		}
		cancelDrainWait()
	}
	if cloud != nil {
		cloud.Stop()
	}
}

// continuesAfterRestart: threads whose turns a restart cut go on by themselves, unless
// TON618_CONTINUE_AFTER_RESTART says no.
func continuesAfterRestart(getenv func(string) string) bool {
	switch strings.ToLower(strings.TrimSpace(getenv("TON618_CONTINUE_AFTER_RESTART"))) {
	case "0", "false", "off", "no":
		return false
	}
	return true
}

// drainStart hands a finished reload to the main loop: the drain server this process now
// serves its draining turns on, and the successor that took over the listener.
type drainStart struct {
	srv   *hotreload.DrainServer
	child *hotreload.Child
}

// respawnSuccessor binds addr afresh (the dead successor released it) and starts a new
// generation on it. The child binds its own machine listener (cold path).
func respawnSuccessor(addr, execPath string) (*hotreload.Child, error) {
	var ln net.Listener
	var err error
	for i := 0; i < 25; i++ {
		if ln, err = net.Listen("tcp", addr); err == nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err != nil {
		return nil, fmt.Errorf("listen %s: %w", addr, err)
	}
	defer ln.Close() // the child holds its own copy
	return hotreload.SpawnChild(execPath, os.Args[1:], ln, nil, "", nil, reloadReadyTimeout(os.Getenv))
}

// defaultDrainTimeout caps how long a draining generation waits for its turns (TON-145).
// Turns still running then end as cancelled/server_restarted: resumable, and the UI offers
// Retry. TON618_DRAIN_TIMEOUT overrides it (a Go duration, e.g. 45m).
const defaultDrainTimeout = 30 * time.Minute

func drainTimeout() time.Duration {
	if raw := strings.TrimSpace(os.Getenv("TON618_DRAIN_TIMEOUT")); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			return d
		}
	}
	return defaultDrainTimeout
}
