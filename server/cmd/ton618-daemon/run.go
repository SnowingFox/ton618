package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/node"
)

// runSaved runs with the saved pairing (the service's command, or `run` by hand).
func runSaved(args []string) int {
	fs := flag.NewFlagSet("ton618-daemon run", flag.ContinueOnError)
	configPath := fs.String("config", defaultConfigPath(), "Pairing saved by `ton618-daemon pair`")
	server := fs.String("server", "", "Server URL when multiple servers are paired")
	service := fs.String("service", "", "Set by the background service: its label")
	runsAs := fs.String("runs-as", "", "How this run is kept alive: service | desktop | terminal")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	cfgPath := *configPath
	if *service == "" && !isExplicitConfig(fs) {
		targets, matched, err := resolveServiceTargets(fs, *configPath, "", *server)
		if err != nil {
			return fatalf("run: %v", err)
		}
		if strings.TrimSpace(*server) != "" && !matched {
			return fatalf("run: this computer is not paired with %s", *server)
		}
		if len(targets) > 1 {
			return fatalf("run: multiple servers are paired; pass --server <url> (see `ton618-daemon status`)")
		}
		if len(targets) == 1 {
			cfgPath = targets[0].ConfigPath
		}
	}
	// A version the self-update just installed gets one trial (TON-198): after too many failed
	// starts the previous binary is put back before anything else can fail.
	if *service != "" && trialOnStart(cfgPath, newLogger().Printf) {
		return 3 // the service manager starts the restored binary
	}
	saved, err := loadSavedConfig(cfgPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if *service != "" {
				// The pairing was removed (uninstall, desktop sign-out) but the service is still
				// loaded: idle instead of exiting, so launchd/systemd do not restart us in a loop.
				return idleWithoutPairing(cfgPath)
			}
			return fatalf("run: no pairing at %s; run `ton618-daemon pair --server <url>` first", cfgPath)
		}
		return fatalf("run: %v", err)
	}
	mode := strings.TrimSpace(*runsAs)
	if mode == "" {
		mode = "terminal"
		if *service != "" {
			mode = "service"
			if saved.ManagedBy == "desktop" {
				mode = "desktop"
			}
		}
	}
	ctx, stop := signalContext()
	defer stop()
	return runWithConfig(ctx, cfgPath, saved, mode, *service)
}

// idleWithoutPairing waits (as a service with nothing to run) until the pairing appears or the
// process is stopped. Exiting instead would make launchd/systemd restart it every few seconds.
func idleWithoutPairing(configPath string) int {
	logger := newLogger()
	logger.Printf("no pairing at %s; waiting (run `ton618-daemon pair` or `ton618-daemon uninstall`)", configPath)
	ctx, stop := signalContext()
	defer stop()
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return 0
		case <-ticker.C:
			if _, err := loadSavedConfig(configPath); err == nil {
				logger.Printf("pairing found; restarting")
				return 1 // the service manager restarts us with the pairing
			}
		}
	}
}

// revokedRetry is how long a daemon whose token was rejected waits between attempts.
const revokedRetry = 5 * time.Minute

func runWithConfig(ctx context.Context, configPath string, saved savedConfig, runsAs, label string) int {
	wsURL, err := wsURLFor(saved.Server)
	if err != nil {
		return fatalf("%v", err)
	}
	kind := saved.Kind
	if kind == "" {
		kind = "device"
	}
	logger := newLogger()

	// One daemon per pairing.
	lock, ok, err := tryLock(lockPathFor(configPath))
	if err != nil {
		return fatalf("lock %s: %v", lockPathFor(configPath), err)
	}
	if !ok {
		st, _ := readState(statePathFor(configPath))
		how := "another ton618-daemon"
		if st.RunsAs != "" {
			how = fmt.Sprintf("ton618-daemon (%s, pid %d)", st.RunsAs, st.PID)
		}
		if label != "" {
			// Someone else runs it (a terminal): stay out of the way without exiting, so the
			// service manager does not restart us in a loop.
			logger.Printf("%s already runs this pairing; waiting for it to stop", how)
			return waitForLock(ctx, configPath, saved, runsAs, label, logger)
		}
		return fatalf("%s already runs this pairing (%s). Check it with `ton618-daemon status`.", how, configPath)
	}
	defer lock.release()
	return runLocked(ctx, configPath, saved, wsURL, kind, runsAs, label, logger)
}

// waitForLock waits until the other daemon releases the pairing, then runs.
func waitForLock(ctx context.Context, configPath string, saved savedConfig, runsAs, label string, logger interface{ Printf(string, ...any) }) int {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return 0
		case <-ticker.C:
		}
		lock, ok, err := tryLock(lockPathFor(configPath))
		if err != nil || !ok {
			continue
		}
		defer lock.release()
		wsURL, _ := wsURLFor(saved.Server)
		kind := saved.Kind
		if kind == "" {
			kind = "device"
		}
		return runLocked(ctx, configPath, saved, wsURL, kind, runsAs, label, newLogger())
	}
}

func runLocked(ctx context.Context, configPath string, saved savedConfig, wsURL, kind, runsAs, label string, logger *log.Logger) int {
	bin, binErr := daemonBinaryPath()
	mode, reason, target := decideUpdateMode(modeInput{
		Binary: bin, Version: version, RunsAs: runsAs, Service: label != "" && binErr == nil, ManagedBy: saved.ManagedBy,
	})
	if binErr != nil {
		mode, reason = modeDev, binErr.Error()
	}
	state := newStateWriter(statePathFor(configPath), daemonState{
		PID:        os.Getpid(),
		RunsAs:     runsAs,
		Label:      label,
		NodeID:     saved.NodeID,
		Server:     saved.Server,
		Version:    version,
		StartedAt:  time.Now().UTC().Format(time.RFC3339Nano),
		UpdateMode: string(mode),
	})

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	var upgraded atomic.Bool
	restartOnNewVersion := func() {
		upgraded.Store(true)
		cancelRun()
	}

	var client *node.DaemonClient
	upd := newUpdater(updaterConfig{
		ConfigPath: configPath,
		Server:     saved.Server,
		Mode:       mode,
		Reason:     reason,
		Binary:     target,
		Logf:       logger.Printf,
		Report: func(st updateStatus) {
			state.update(func(s *daemonState) { cp := st; s.Update = &cp })
			if client != nil {
				client.SendEvent("update.status", st.eventData())
			}
		},
		Connected: func() bool { return client != nil && client.Connected() },
	})
	upd.initialStatus()

	client = node.NewDaemonClient(node.DaemonConfig{
		ServerWSURL:   wsURL,
		NodeID:        saved.NodeID,
		WorkspaceID:   saved.WorkspaceID,
		Name:          saved.Name,
		SSHControlDir: config.DefaultSSHControlDir(),
		WorktreeRoot:  config.ExpandHome("~/.ton618/worktrees"),
		Logger:        logger,
		Token:         saved.Token,
		Kind:          kind,
		Version:       version,
		RunsAs:        runsAs,
		UpdateMode:    string(mode),
		Metrics:       node.NewHostMetrics("", ""),
		OnConnected: func(context.Context) {
			state.connected()
			upd.markConnected()
			if st, ok := upd.lastStatus(); ok {
				client.SendEvent("update.status", st.eventData())
			}
		},
		OnDisconnected: state.disconnected,
		StreamGrace:    deviceStreamGrace(logger),
		SleepGap:       5 * time.Second,
		ProbeInterval:  30 * time.Second,
		Drops:          state.drops,
		OnUpdateCheck:  upd.requestNow,
		RetryAfter: func(err error) time.Duration {
			if err != nil && tokenRejected(err.Error()) {
				return revokedRetry
			}
			return 0
		},
	})

	// A service restarts itself on a new binary once it is idle (install.sh, an update).
	if label != "" && binErr == nil {
		go binaryWatcher{
			path:      bin,
			idle:      func() bool { return client.ActiveWork() == 0 },
			verify:    verifyBinary,
			onPending: func() { state.update(func(st *daemonState) { st.UpgradePending = true }) },
			restart: func() {
				upd.startRestartWatchdog(label, configPath)
				logger.Printf("restarting on the new version")
				restartOnNewVersion()
			},
			logf: logger.Printf,
		}.run(runCtx)
		go upd.watchTrial(runCtx, func() bool { return client.ActiveWork() == 0 }, func() {
			logger.Printf("restarting on the previous version")
			restartOnNewVersion()
		})
	}
	go upd.run(runCtx)

	logger.Printf("starting %s node %s %s (server=%s, %s, updates: %s)", kind, saved.NodeID, version, wsURL, runsAs, mode)
	err := client.RunWithReconnect(runCtx)
	state.stopped()
	if upgraded.Load() {
		// Exit non-zero: launchd KeepAlive and systemd Restart=always start the new binary.
		return 3
	}
	if err != nil && ctx.Err() == nil {
		logger.Printf("daemon exited with error: %v", err)
		return 1
	}
	logger.Printf("daemon stopped cleanly")
	return 0
}
