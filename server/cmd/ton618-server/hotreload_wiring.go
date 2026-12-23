package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/SnowingFox/ton618/server/internal/api"
	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/browserhost"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/envs"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/gitwatch"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/hotreload"
	"github.com/SnowingFox/ton618/server/internal/jobs"
	"github.com/SnowingFox/ton618/server/internal/machines/lifecycle"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sdnotify"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// peerTurnTokens adapts PeerHub (raw principal JSON) to auth.TurnTokenPeers.
type peerTurnTokens struct{ hub *hotreload.PeerHub }

func (p peerTurnTokens) LookupTurnToken(ctx context.Context, hash string) (auth.Principal, time.Time, bool) {
	raw, expires, ok := p.hub.LookupTurnToken(ctx, hash)
	if !ok {
		return auth.Principal{}, time.Time{}, false
	}
	var pr auth.Principal
	if err := json.Unmarshal(raw, &pr); err != nil {
		return auth.Principal{}, time.Time{}, false
	}
	return pr, expires, true
}

func newReloadPeerHub(
	reloadDir string,
	realtimeHub *realtime.Hub,
	store *db.DB,
	coordinatorRef *atomic.Pointer[turn.Coordinator],
	apiServerRef *atomic.Pointer[api.Server],
	gitWatcherRef *atomic.Pointer[gitwatch.Watcher],
	logger *log.Logger,
) *hotreload.PeerHub {
	return hotreload.NewPeerHub(hotreload.PeerHubConfig{
		Dir:         reloadDir,
		Broadcaster: realtimeHub,
		OnTurnDone: func(threadID string) {
			if srv := apiServerRef.Load(); srv != nil {
				srv.InvalidateThreadContextCache(threadID)
			}
			if gw := gitWatcherRef.Load(); gw != nil {
				gw.CheckThread(threadID)
			}
		},
		OnCrewWake: func(botID, message string, source *protocol.MessageSource) {
			// A draining older server finished a crew turn and handed off its [crew update] wake;
			// run the Captain turn on this active generation (wait briefly if coordinator is still wiring).
			for i := 0; i < 40; i++ {
				if c := coordinatorRef.Load(); c != nil {
					c.DeliverForwardedCrewWake(botID, message, source)
					return
				}
				time.Sleep(50 * time.Millisecond)
			}
		},
		OnPeerDropped: func(turns map[string]string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			stats, err := store.ReconcileOrphanedTurns(ctx, turns)
			if err != nil {
				logger.Printf("warning: the turns of a lost draining peer are not recorded as cut yet: %s", errkind.Of(err))
				return err
			}
			logger.Printf("reconciled dropped draining peer: turns=%d threads=%d", stats.TurnsCancelled, stats.ThreadsReset)
			if c := coordinatorRef.Load(); c != nil {
				for id := range turns {
					c.NotifyQueueChanged(ctx, id)
				}
			}
			return nil
		},
	})
}

type hotReloadController struct {
	reloadMu     sync.Mutex
	reloading    atomic.Bool
	drainStartCh chan drainStart
	activeDrain  atomic.Pointer[hotreload.DrainServer]

	execPath         string
	reloadDir        string
	cfg              config.Config
	ln               net.Listener
	machineLn        net.Listener
	coordinator      *turn.Coordinator
	relayBroadcaster *hotreload.RelayBroadcaster
	authSvc          *auth.Service
	nodeHub          *node.NodeHub
}

func newHotReloadController(
	execPath, reloadDir string,
	cfg config.Config,
	ln, machineLn net.Listener,
	coordinator *turn.Coordinator,
	relayBroadcaster *hotreload.RelayBroadcaster,
	authSvc *auth.Service,
	nodeHub *node.NodeHub,
) *hotReloadController {
	return &hotReloadController{
		drainStartCh:     make(chan drainStart, 1),
		execPath:         execPath,
		reloadDir:        reloadDir,
		cfg:              cfg,
		ln:               ln,
		machineLn:        machineLn,
		coordinator:      coordinator,
		relayBroadcaster: relayBroadcaster,
		authSvc:          authSvc,
		nodeHub:          nodeHub,
	}
}

func (hc *hotReloadController) trigger(_ context.Context) (hotreload.ReloadResult, error) {
	hc.reloadMu.Lock()
	defer hc.reloadMu.Unlock()
	if !hc.reloading.CompareAndSwap(false, true) {
		return hotreload.ReloadResult{}, errors.New("hot reload already in progress")
	}

	sockPath := hotreload.PeerSocketPath(hc.reloadDir, os.Getpid())
	drainSrv, err := hotreload.StartDrainServer(sockPath, hc.coordinator)
	if err != nil {
		hc.reloading.Store(false)
		return hotreload.ReloadResult{}, err
	}
	// Before the successor starts: a device may reconnect to it at any moment.
	drainSrv.SetNodes(hc.nodeHub)
	hc.activeDrain.Store(drainSrv)
	hc.relayBroadcaster.SetDrain(drainSrv)
	// Hand off crew-to-bot wakes to the new active server generation so a draining crew
	// turn never loses its wake during the 2s debounce window or tries to start a new turn
	// inside this dying process.
	hc.coordinator.SetCrewWakeForwarder(drainSrv.PublishCrewWake)

	drainSrv.SetTurnTokenLookup(func(hash string) (json.RawMessage, time.Time, bool) {
		p, expires, ok := hc.authSvc.LookupTurnTokenHash(hash)
		if !ok {
			return nil, time.Time{}, false
		}
		raw, err := json.Marshal(p)
		return raw, expires, err == nil
	})

	child, err := hotreload.SpawnChild(hc.execPath, os.Args[1:], hc.ln, hc.machineLn, hc.cfg.MachineAddr, nil, reloadReadyTimeout(os.Getenv))
	if err != nil {
		hc.coordinator.SetCrewWakeForwarder(nil)
		hc.relayBroadcaster.SetDrain(nil)
		hc.activeDrain.Store(nil)
		drainSrv.Close()
		hc.reloading.Store(false)
		return hotreload.ReloadResult{}, err
	}

	res := hotreload.ReloadResult{
		OldPID:        os.Getpid(),
		NewPID:        child.PID,
		DrainingTurns: hc.coordinator.ActiveCount(),
	}
	select {
	case hc.drainStartCh <- drainStart{srv: drainSrv, child: child}:
	default:
	}
	return res, nil
}

type serveLoopDeps struct {
	startTracking     func()
	cfg               config.Config
	execPath          string
	reloadDir         string
	serverBaseURL     string
	localSecret       string
	inherited         bool
	ln                net.Listener
	machineLn         net.Listener
	logger            *log.Logger
	reload            *hotReloadController
	apiServer         *api.Server
	authSvc           *auth.Service
	peerHub           *hotreload.PeerHub
	cancelWatch       context.CancelFunc
	connectorManager  *connectors.Manager
	gitWatcher        *gitwatch.Watcher
	envService        *envs.Service
	machineController *lifecycle.Controller
	cloudSvc          *sandbox.Service
	jobManager        *jobs.Manager
	nodeHub           *node.NodeHub
	browserHost       *browserhost.Hub
	realtimeHub       *realtime.Hub
	coordinator       *turn.Coordinator
	relayBroadcaster  *hotreload.RelayBroadcaster
	warmPool          *harness.WarmSessionPool
	telemetryRT       *telemetry.Runtime
}

func runServeLoop(d serveLoopDeps) {
	mainHandler := d.apiServer.Router()
	// W12: GET /?ls=<local secret> sets the browser's ton618_ls cookie (main listener only).
	mainEntry := d.authSvc.LocalLoginHandler(mainHandler)
	httpServer := newHandoverServer(&http.Server{
		Addr:              d.cfg.Addr,
		Handler:           mainEntry,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
	}, d.ln)
	// W11: machine-facing listener (TON618_MACHINE_ADDR, default port+10). Same router, but
	// only /ws/nodes, /gateway/* and /api/*, and every caller needs a token (no local owner).
	servers := []*handoverServer{httpServer}
	var machineServer *handoverServer
	if d.machineLn != nil {
		machineServer = newHandoverServer(&http.Server{
			Addr:              d.cfg.MachineAddr,
			Handler:           d.apiServer.MachineHandler(mainHandler),
			ReadHeaderTimeout: 15 * time.Second,
			IdleTimeout:       120 * time.Second,
		}, d.machineLn)
		servers = append(servers, machineServer)
	}

	sigTermCh := make(chan os.Signal, 2)
	signal.Notify(sigTermCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigTermCh)

	sigReloadCh := make(chan os.Signal, 2)
	signal.Notify(sigReloadCh, syscall.SIGUSR2)
	defer signal.Stop(sigReloadCh)

	errCh := make(chan error, 2)
	go func() {
		d.logger.Printf("listening on http://%s (pid=%d inherited=%v auth=%s localTrust=%s embeddedLocalNode=%v defaultHarness=%s webDist=%q)",
			d.cfg.Addr, os.Getpid(), d.inherited, d.cfg.AuthMode, d.cfg.LocalTrust, d.cfg.EmbeddedLocalNode, d.cfg.DefaultHarness, d.cfg.WebDist)
		if d.cfg.AuthMode == config.DefaultAuthMode && d.localSecret != "" {
			loginBase := strings.TrimSpace(os.Getenv("TON618_LOGIN_BASE_URL"))
			if loginBase == "" {
				loginBase = d.serverBaseURL
			}
			d.logger.Print(auth.LocalLoginHint(loginBase, d.cfg.LocalSecretFile))
		}
		if err := httpServer.serve(); err != nil {
			errCh <- err
		}
	}()
	if machineServer != nil {
		go func() {
			d.logger.Printf("machine listener on http://%s (tokens only; machines use %s)", d.cfg.MachineAddr, d.cfg.MachineBaseURL())
			if err := machineServer.serve(); err != nil {
				errCh <- fmt.Errorf("machine listener %s: %w", d.cfg.MachineAddr, err)
			}
		}()
	} else {
		d.logger.Printf("machine listener disabled; machines use %s (tokens only)", d.cfg.MachineBaseURL())
	}

	_ = hotreload.WriteActivePID(d.reloadDir, os.Getpid())
	// systemd first (TON-145): once the parent hears READY it drains and may exit, and systemd
	// must already know this process is the unit's main process by then.
	if err := sdnotify.Ready(fmt.Sprintf("serving on %s (pid %d)", d.cfg.Addr, os.Getpid())); err != nil {
		d.logger.Printf("warning: sd_notify: %v", err)
	}
	hotreload.SignalReady()
	go d.startTracking()

	for {
		select {
		case err := <-errCh:
			d.logger.Fatalf("http server failed: %v", err)

		case <-sigReloadCh:
			d.logger.Printf("received SIGUSR2; starting hot reload with binary %s...", d.execPath)
			go func() {
				res, err := d.reload.trigger(context.Background())
				if err != nil {
					d.logger.Printf("hot reload failed (continuing to serve): %v", err)
					return
				}
				d.logger.Printf("hot reload handoff complete: oldPid=%d newPid=%d drainingTurns=%d",
					res.OldPID, res.NewPID, res.DrainingTurns)
			}()

		case ds := <-d.reload.drainStartCh:
			drainSrv := ds.srv
			// New server generation is live on cfg.Addr. Hand off all serving responsibilities
			// and stay alive only until our in-flight turns finish naturally.
			// First of all stop accepting: what we accept from here on could end without an answer (TON-405).
			for _, s := range servers {
				s.leave()
			}
			quietUntil := time.Now().Add(quietConnWait)
			d.logger.Printf("entering drain mode (pid=%d, activeTurns=%d, successor=%d)...", os.Getpid(), d.coordinator.ActiveCount(), ds.child.PID)
			d.peerHub.Close()
			d.cancelWatch()
			watchStopCtx, cancelWatchStop := context.WithTimeout(context.Background(), 5*time.Second)
			// The new process runs its own connector runners; stop ours so Lark/GitHub events aren't delivered twice.
			d.connectorManager.Close(watchStopCtx)
			d.gitWatcher.Stop(watchStopCtx)
			d.envService.Stop(watchStopCtx)
			if d.machineController != nil {
				d.machineController.Stop(watchStopCtx)
			}
			// Stop background cloud loops/prebuilds so the successor takes them over without
			// contention, while keeping active turn lease heartbeats alive until drain finishes (TON-271).
			cloudLife := asCloudLifecycle(d.cloudSvc)
			beginCloudDrain(cloudLife)
			cancelWatchStop()
			d.jobManager.Close()

			// Our listener is closed, so every reconnect below lands on the new generation.
			// Devices are told to open a session there now; the ones our turns run on keep their
			// socket here too until those turns end (TON-145). Interactive local/device shells
			// close immediately so no embedded PTY survives the old generation (TON-246).
			d.apiServer.CloseInteractiveShells("server_reload")
			d.nodeHub.BeginDrain(d.coordinator.ActiveNodeIDs(), deviceGrace)
			d.browserHost.CloseAll()
			// Close old WebSocket connections so clients immediately reconnect to the new server.
			d.realtimeHub.Close()

			// Devices and browsers are on their way to the new server. Now answer what we have accepted.
			for _, s := range servers {
				s.answerAccepted(quietUntil)
			}
			httpShutCtx, cancelHTTPShut := context.WithTimeout(context.Background(), 10*time.Second)
			shutdownHTTPServers(httpShutCtx, servers, d.logger, "drain")
			cancelHTTPShut()

			drainTurnsThenStopCloud(d.coordinator, cloudLife, drainTimeout(), func(drainWaitCtx context.Context, cancelDrainWait context.CancelFunc) {
				replacements := 0
				for {
					select {
					case <-sigTermCh:
						d.logger.Printf("received termination signal while draining; ending remaining turns (resumable)...")
						cancelDrainWait()
						return
					case <-ds.child.Exited:
						// A clean exit means it was asked to stop (systemctl stop/restart, which
						// starts the next one itself). A crash (signal, non-zero exit) while we
						// drain: we are its parent, so systemd does not see it die and nobody
						// would serve until we exit; put a fresh generation on the port ourselves
						// (it reports itself as the unit's main process).
						if st := ds.child.State(); st != nil && st.Success() {
							d.logger.Printf("successor pid %d stopped; still draining", ds.child.PID)
							return
						}
						d.logger.Printf("successor pid %d crashed (%v) while draining", ds.child.PID, ds.child.State())
						if replacements >= 3 {
							d.logger.Printf("successor keeps exiting; not starting another")
							return
						}
						replacements++
						next, err := respawnSuccessor(d.cfg.Addr, d.execPath)
						if err != nil {
							d.logger.Printf("could not start a replacement: %v", err)
							return
						}
						d.logger.Printf("replacement successor pid %d is serving", next.PID)
						ds.child = next
					case <-drainWaitCtx.Done():
						return
					}
				}
			}, d.logger)

			// Flush any debounced crew-to-bot wakes to the active generation BEFORE closing
			// the drain server socket, and pause briefly so the framed NDJSON writes flush.
			d.coordinator.FlushPendingCrewWakes()
			time.Sleep(150 * time.Millisecond)

			d.coordinator.SetCrewWakeForwarder(nil)
			d.relayBroadcaster.SetDrain(nil)
			d.reload.activeDrain.Store(nil)
			drainSrv.Close()
			d.warmPool.CloseAll()
			drainCloseCtx, cancelDrainClose := context.WithTimeout(context.Background(), 5*time.Second)
			_ = d.telemetryRT.Close(drainCloseCtx)
			cancelDrainClose()
			d.logger.Printf("ton618-server (pid=%d) finished draining and exited cleanly", os.Getpid())
			return

		case <-sigTermCh:
			d.logger.Printf("shutting down gracefully...")
			shutCtx, cancelShut := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancelShut()

			d.peerHub.Close()
			d.cancelWatch()
			d.connectorManager.Close(shutCtx)
			d.gitWatcher.Stop(shutCtx)
			d.envService.Stop(shutCtx)
			d.coordinator.Shutdown(shutCtx)
			if d.machineController != nil {
				d.machineController.Stop(shutCtx)
			}
			if d.cloudSvc != nil {
				d.cloudSvc.Stop()
			}
			d.jobManager.Close()
			d.warmPool.CloseAll()
			d.apiServer.CloseInteractiveShells("server_shutdown")
			d.nodeHub.Shutdown()
			d.realtimeHub.Close()
			shutdownHTTPServers(shutCtx, servers, d.logger, "graceful")
			d.telemetryRT.Sink.Event(telemetry.Event{Type: telemetry.EventServerStopped, Source: "server", Severity: "info"})
			if err := d.telemetryRT.Close(shutCtx); err != nil {
				d.logger.Printf("telemetry shutdown error: %s", errkind.Of(err))
			}
			d.logger.Printf("ton618-server stopped cleanly")
			return
		}
	}
}
