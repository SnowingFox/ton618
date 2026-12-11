package main

import (
	"context"
	"errors"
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
	"github.com/SnowingFox/ton618/server/internal/browserhost"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/gateway"
	"github.com/SnowingFox/ton618/server/internal/gitwatch"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/hotreload"
	"github.com/SnowingFox/ton618/server/internal/jobs"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

func main() {
	logger := log.New(os.Stderr, "[ton618-server] ", log.LstdFlags)
	execPath := hotreload.ResolveExecutable()
	cfg := config.Load()
	reloadDir := hotreload.DirFor(cfg.Addr, cfg.DatabaseURL)
	if err := hotreload.EnsureDir(reloadDir); err != nil {
		logger.Printf("warning: failed to prepare hot-reload dir %s: %v", reloadDir, err)
	}

	bootCtx, cancelBoot := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancelBoot()

	store, err := db.Open(bootCtx, cfg.DatabaseURL)
	if err != nil {
		logger.Fatalf("failed to connect to PostgreSQL: %v", err)
	}
	defer store.Close()

	if err := store.Migrate(bootCtx); err != nil {
		logger.Fatalf("failed to apply database migrations: %v", err)
	}
	if err := store.SeedLocalDefaults(bootCtx); err != nil {
		logger.Fatalf("failed to seed local defaults: %v", err)
	}

	realtimeHub := realtime.NewHub(store)
	defer realtimeHub.Close()
	relayBroadcaster := hotreload.NewRelayBroadcaster(realtimeHub)

	var apiServer *api.Server
	var gitWatcher *gitwatch.Watcher

	peerHub := hotreload.NewPeerHub(hotreload.PeerHubConfig{
		Dir:         reloadDir,
		Broadcaster: realtimeHub,
		OnTurnDone: func(threadID string) {
			if apiServer != nil {
				apiServer.InvalidateThreadContextCache(threadID)
			}
			if gitWatcher != nil {
				gitWatcher.CheckThread(threadID)
			}
		},
		OnPeerDropped: func(orphanedThreadIDs []string) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if stats, err := store.ReconcileOrphanedActiveStateForThreads(ctx, orphanedThreadIDs); err != nil {
				logger.Printf("warning: failed to reconcile dropped draining peer threads: %v", err)
			} else if stats.TurnsCancelled > 0 || stats.ThreadsReset > 0 {
				logger.Printf("reconciled dropped draining peer: turns=%d threads=%d", stats.TurnsCancelled, stats.ThreadsReset)
			}
		},
	})
	defer peerHub.Close()

	// Discover any draining older server generations BEFORE boot reconciliation so their
	// live turns remain active and continue streaming uninterrupted.
	alivePeerThreads := peerHub.DiscoverAndAttach(bootCtx)
	if len(alivePeerThreads) > 0 {
		logger.Printf("attached to %d draining peer(s) with %d active turn(s)", peerHub.PeerCount(), len(alivePeerThreads))
	}

	if stats, err := store.ReconcileOrphanedActiveStateExcluding(bootCtx, alivePeerThreads); err != nil {
		logger.Printf("warning: failed to reconcile orphaned active state: %v", err)
	} else if stats.TurnsCancelled > 0 || stats.ThreadsReset > 0 || stats.TasksStopped > 0 || stats.ToolCallsStopped > 0 {
		logger.Printf("reconciled orphaned state on boot: turns=%d threads=%d tasks=%d toolCalls=%d",
			stats.TurnsCancelled, stats.ThreadsReset, stats.TasksStopped, stats.ToolCallsStopped)
	}

	nodeHub := node.NewNodeHub(db.DefaultWorkspaceID, func(info protocol.NodeInfo) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		persisted, err := store.UpsertNode(ctx, info)
		if err == nil {
			info = persisted
		}
		cp := info
		relayBroadcaster.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			Type:   "node.status",
			NodeID: info.ID,
			Status: string(info.Status),
			Node:   &cp,
		})
	})

	if cfg.EmbeddedLocalNode {
		embedded := node.NewEmbeddedLocalNode(
			db.DefaultLocalNodeID,
			db.DefaultWorkspaceID,
			cfg.SSHControlDir,
			cfg.WorktreeRoot,
		)
		nodeHub.RegisterEmbedded(embedded)
	}

	aggregator := provider.NewAggregator(
		db.DefaultWorkspaceID,
		store,
		provider.NewMagpieSource(cfg.MagpieURL),
		provider.NewClaudeSource(),
		provider.NewCodexSource(),
		provider.NewOpenCodeSource(),
		provider.NewBYOKSource(store, db.DefaultWorkspaceID),
	)

	warmPool := harness.NewWarmSessionPool(harness.DefaultWarmIdleTTL)
	defer warmPool.CloseAll()

	registry := harness.NewRegistry(warmPool)
	registry.SetDefault(protocol.HarnessID(cfg.DefaultHarness))

	serverBaseURL := resolveServerBaseURL(cfg.Addr)

	gatewayRelay := gateway.NewRelay(gateway.Config{
		NodeHub:      nodeHub,
		Aggregator:   aggregator,
		MagpieURL:    cfg.MagpieURL,
		RelayBaseURL: serverBaseURL + "/gateway",
	})

	jobManager := jobs.NewManager(jobs.Dependencies{
		Store:       store,
		Nodes:       nodeHub,
		Broadcaster: relayBroadcaster,
		WorkspaceID: db.DefaultWorkspaceID,
	})
	defer jobManager.Close()

	routeResolver := func(ctx context.Context, workspaceID, routeID, modelKey string) turn.RouteInfo {
		if apiServer == nil {
			return turn.RouteInfo{RouteKind: protocol.RouteKindSubscription}
		}
		return apiServer.ResolveModelRoute(ctx, workspaceID, routeID, modelKey)
	}

	coordinator := turn.NewCoordinator(store, nodeHub, registry, relayBroadcaster, routeResolver)
	coordinator.SetGatewayRelay(gatewayRelay.RelayURLForTarget)
	coordinator.SetPeerProxy(peerHub)
	realtimeHub.SetActions(coordinator)

	ln, inherited, err := hotreload.AcquireListener(cfg.Addr)
	if err != nil {
		logger.Fatalf("failed to bind listener on %s: %v", cfg.Addr, err)
	}

	var (
		reloadMu     sync.Mutex
		reloading    atomic.Bool
		drainStartCh = make(chan *hotreload.DrainServer, 1)
		activeDrain  atomic.Pointer[hotreload.DrainServer]
	)

	triggerHotReload := func(_ context.Context) (hotreload.ReloadResult, error) {
		reloadMu.Lock()
		defer reloadMu.Unlock()
		if !reloading.CompareAndSwap(false, true) {
			return hotreload.ReloadResult{}, errors.New("hot reload already in progress")
		}

		sockPath := hotreload.PeerSocketPath(reloadDir, os.Getpid())
		drainSrv, err := hotreload.StartDrainServer(sockPath, coordinator)
		if err != nil {
			reloading.Store(false)
			return hotreload.ReloadResult{}, err
		}
		activeDrain.Store(drainSrv)
		relayBroadcaster.SetDrain(drainSrv)

		newPID, err := hotreload.SpawnAndHandoff(execPath, os.Args[1:], ln, nil, 25*time.Second)
		if err != nil {
			relayBroadcaster.SetDrain(nil)
			activeDrain.Store(nil)
			drainSrv.Close()
			reloading.Store(false)
			return hotreload.ReloadResult{}, err
		}

		res := hotreload.ReloadResult{
			OldPID:        os.Getpid(),
			NewPID:        newPID,
			DrainingTurns: coordinator.ActiveCount(),
		}
		select {
		case drainStartCh <- drainSrv:
		default:
		}
		return res, nil
	}

	// Connectors (Lark long connection, GitHub polling) deliver external messages into bot threads.
	connectorManager := connectors.NewManager(connectors.Deps{
		Store:       store,
		Sender:      coordinator,
		Broadcaster: realtimeHub,
		GH: &connectors.TargetGH{Resolve: func() (target.ExecutionTarget, error) {
			rt, err := node.ResolveNode(nodeHub, "")
			if err != nil {
				return nil, err
			}
			return rt.Target(protocol.ExecutionTarget{ID: rt.Info().ID, Kind: protocol.TargetKindLocal})
		}},
		Logger:      log.New(os.Stderr, "[connectors] ", log.LstdFlags),
		WorkspaceID: db.DefaultWorkspaceID,
	})

	apiServer = api.NewServer(api.Dependencies{
		Config:      cfg,
		DB:          store,
		NodeHub:     nodeHub,
		Aggregator:  aggregator,
		RealtimeHub: realtimeHub,
		Coordinator: coordinator,
		WarmPool:    warmPool,
		Jobs:        jobManager,
		Gateway:     gatewayRelay,
		Connectors:  connectorManager,
		BrowserHost: browserhost.NewHub(realtimeHub, browserhost.Options{}),
		ReloadFn:    triggerHotReload,
		HealthMetaFn: func() map[string]any {
			return map[string]any{
				"activeTurns":   coordinator.ActiveCount(),
				"drainingPeers": peerHub.PeerCount(),
				"drainingTurns": peerHub.DrainingTurnCount(),
			}
		},
	})
	coordinator.SetCaptainConfig(serverBaseURL, apiServer.BuildFleetSummary)

	// Reflect git changes made outside ton618 (agents running git, users in a terminal).
	gitWatcher = gitwatch.New(gitwatch.Config{WorkspaceID: db.DefaultWorkspaceID}, store, nodeHub, realtimeHub, coordinator)
	coordinator.SetOnTurnStarted(func(threadID, turnID string) {
		if d := activeDrain.Load(); d != nil {
			d.PublishTurnStarted(threadID, turnID)
		}
	})
	coordinator.SetOnTurnFinished(func(threadID string) {
		apiServer.InvalidateThreadContextCache(threadID)
		if d := activeDrain.Load(); d != nil {
			d.PublishTurnFinished(threadID)
		} else if gitWatcher != nil {
			gitWatcher.CheckThread(threadID)
		}
	})
	watchCtx, cancelWatch := context.WithCancel(context.Background())
	defer cancelWatch()
	gitWatcher.Start(watchCtx)
	go connectorManager.Start(watchCtx)

	httpServer := &http.Server{
		Addr:              cfg.Addr,
		Handler:           apiServer.Router(),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	sigTermCh := make(chan os.Signal, 2)
	signal.Notify(sigTermCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigTermCh)

	sigReloadCh := make(chan os.Signal, 2)
	signal.Notify(sigReloadCh, syscall.SIGUSR2)
	defer signal.Stop(sigReloadCh)

	errCh := make(chan error, 1)
	go func() {
		logger.Printf("listening on http://%s (pid=%d inherited=%v auth=%s embeddedLocalNode=%v defaultHarness=%s webDist=%q)",
			cfg.Addr, os.Getpid(), inherited, cfg.AuthMode, cfg.EmbeddedLocalNode, cfg.DefaultHarness, cfg.WebDist)
		if err := httpServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	_ = hotreload.WriteActivePID(reloadDir, os.Getpid())
	hotreload.SignalReady()

	for {
		select {
		case err := <-errCh:
			logger.Fatalf("http server failed: %v", err)

		case <-sigReloadCh:
			logger.Printf("received SIGUSR2; starting hot reload with binary %s...", execPath)
			go func() {
				res, err := triggerHotReload(context.Background())
				if err != nil {
					logger.Printf("hot reload failed (continuing to serve): %v", err)
					return
				}
				logger.Printf("hot reload handoff complete: oldPid=%d newPid=%d drainingTurns=%d",
					res.OldPID, res.NewPID, res.DrainingTurns)
			}()

		case drainSrv := <-drainStartCh:
			// New server generation is live on cfg.Addr. Hand off all serving responsibilities
			// and stay alive only until our in-flight turns finish naturally.
			logger.Printf("entering drain mode (pid=%d, activeTurns=%d)...", os.Getpid(), coordinator.ActiveCount())
			peerHub.Close()
			cancelWatch()
			watchStopCtx, cancelWatchStop := context.WithTimeout(context.Background(), 5*time.Second)
			// The new process runs its own connector runners; stop ours so Lark/GitHub events aren't delivered twice.
			connectorManager.Close(watchStopCtx)
			gitWatcher.Stop(watchStopCtx)
			cancelWatchStop()
			jobManager.Close()

			httpShutCtx, cancelHTTPShut := context.WithTimeout(context.Background(), 10*time.Second)
			if err := httpServer.Shutdown(httpShutCtx); err != nil {
				logger.Printf("http server drain shutdown error: %v", err)
			}
			cancelHTTPShut()
			// Close old WebSocket connections so clients immediately reconnect to the new server.
			realtimeHub.Close()

			if n := coordinator.ActiveCount(); n > 0 {
				logger.Printf("draining %d active turn(s) in background (pid=%d); send SIGTERM to force-stop", n, os.Getpid())
				drainWaitCtx, cancelDrainWait := context.WithCancel(context.Background())
				go func() {
					select {
					case <-sigTermCh:
						logger.Printf("received termination signal while draining; cancelling remaining turns...")
						cancelDrainWait()
					case <-drainWaitCtx.Done():
					}
				}()
				if err := coordinator.WaitAllIdle(drainWaitCtx); err != nil {
					forceCtx, cancelForce := context.WithTimeout(context.Background(), 15*time.Second)
					coordinator.Shutdown(forceCtx)
					cancelForce()
				}
				cancelDrainWait()
			}

			relayBroadcaster.SetDrain(nil)
			activeDrain.Store(nil)
			drainSrv.Close()
			warmPool.CloseAll()
			logger.Printf("ton618-server (pid=%d) finished draining and exited cleanly", os.Getpid())
			return

		case <-sigTermCh:
			logger.Printf("shutting down gracefully...")
			shutCtx, cancelShut := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancelShut()

			peerHub.Close()
			cancelWatch()
			connectorManager.Close(shutCtx)
			gitWatcher.Stop(shutCtx)
			coordinator.Shutdown(shutCtx)
			jobManager.Close()
			warmPool.CloseAll()
			realtimeHub.Close()
			if err := httpServer.Shutdown(shutCtx); err != nil {
				logger.Printf("http server shutdown error: %v", err)
			}
			logger.Printf("ton618-server stopped cleanly")
			return
		}
	}
}

func resolveServerBaseURL(addr string) string {
	if pub := strings.TrimRight(strings.TrimSpace(os.Getenv("TON618_PUBLIC_URL")), "/"); pub != "" {
		return pub
	}
	host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return "http://127.0.0.1:8618"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}
