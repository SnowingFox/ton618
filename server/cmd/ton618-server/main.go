package main

import (
	"context"
	"log"
	"os"
	"sync/atomic"
	"time"

	"github.com/SnowingFox/ton618/server/internal/api"
	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/browserhost"
	"github.com/SnowingFox/ton618/server/internal/checkpoint"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/envs"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/gitwatch"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/hotreload"
	"github.com/SnowingFox/ton618/server/internal/jobs"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/machineexec"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/machines/lifecycle"
	"github.com/SnowingFox/ton618/server/internal/machines/providers/cloudflare"
	"github.com/SnowingFox/ton618/server/internal/netguard"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/savestore"
	"github.com/SnowingFox/ton618/server/internal/subscriptions"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

func main() {
	logger := log.New(os.Stderr, "[ton618-server] ", log.LstdFlags)
	if exit, stop := checkStart(os.Args[1:], os.Getenv, os.Stdout, os.Stderr); stop {
		os.Exit(exit)
	}
	execPath := hotreload.ResolveExecutable()
	cfg := config.Load()
	if len(os.Args) > 1 && (os.Args[1] == "seal-secrets" || os.Args[1] == "unseal-secrets") {
		os.Exit(runSecretsCommand(os.Args[1], cfg, logger))
	}
	if len(os.Args) > 1 && os.Args[1] == "password-user" {
		os.Exit(runPasswordUserCommand(os.Args[2:], cfg, os.Stdin, os.Stdout, os.Stderr))
	}
	if len(os.Args) > 1 && os.Args[1] == "storage" {
		os.Exit(runStorageCommand(os.Args[2:], cfg, os.Stdout, os.Stderr))
	}
	if len(os.Args) > 1 && os.Args[1] == "codex-usage" {
		os.Exit(runCodexUsageCommand(os.Args[2:], cfg, os.Stdout, os.Stderr))
	}
	if len(os.Args) > 1 && os.Args[1] == "event-log" {
		os.Exit(runEventLogCommand(os.Args[2:], cfg, os.Stdout, os.Stderr))
	}
	// The address first, then the database, then files: a server that can't serve changes nothing.
	ln, inherited, err := hotreload.AcquireListener(cfg.Addr)
	if err != nil {
		logger.Fatalf("failed to bind listener on %s: %v", cfg.Addr, err)
	}
	prepareDevAuth(&cfg, logger)
	if on, why := cfg.EmailSignIn(); on {
		logger.Printf("email sign-in: on (%s)", why)
	} else {
		logger.Printf("email sign-in: off (%s)", why)
	}
	logger.Printf("github sign-in: %s (TON618_GITHUB_SIGNIN; off keeps the GitHub App for repositories and PRs)", cfg.GitHubSignIn)
	if err := prepareSSOAuth(cfg, logger); err != nil {
		logger.Fatalf("%v", err)
	}
	if err := cfg.DesktopProtocolError(); err != nil {
		logger.Fatalf("%v", err)
	}
	if err := githost.CheckProvider(cfg.CodeProvider(), gitHostIDs...); err != nil {
		logger.Fatalf("%v", err)
	}
	store, err := openAndMigrateDB(cfg.DatabaseURL, !inherited, logger)
	if err != nil {
		logger.Fatalf("%v", err)
	}
	defer store.Close()

	reloadDir := hotreload.DirFor(cfg.Addr, cfg.DatabaseURL)
	if err := hotreload.EnsureDir(reloadDir); err != nil {
		logger.Printf("warning: failed to prepare hot-reload dir %s: %v", reloadDir, err)
	}
	machineLn := acquireMachineListener(&cfg, logger)
	localSecret := loadLocalSecret(cfg, logger)

	bootCtx, cancelBoot := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancelBoot()

	if err := store.SeedLocalDefaults(bootCtx); err != nil {
		logger.Fatalf("failed to seed local defaults: %v", err)
	}

	realtimeHub := realtime.NewHub(store)
	realtimeHub.SetPublicURL(cfg.PublicURL) // W12: allowed browser origin for /ws/*
	defer realtimeHub.Close()
	relayBroadcaster := hotreload.NewRelayBroadcaster(realtimeHub)

	var apiServerRef atomic.Pointer[api.Server]
	var gitWatcherRef atomic.Pointer[gitwatch.Watcher]
	var coordinatorRef atomic.Pointer[turn.Coordinator]

	peerHub := newReloadPeerHub(reloadDir, realtimeHub, store, &coordinatorRef, &apiServerRef, &gitWatcherRef, logger)
	defer peerHub.Close()

	// Discover any draining older server generations BEFORE boot reconciliation so their
	// live turns remain active and continue streaming uninterrupted.
	alivePeerThreads := peerHub.DiscoverAndAttach(bootCtx)
	if len(alivePeerThreads) > 0 {
		logger.Printf("attached to %d draining peer(s) with %d active turn(s)", peerHub.PeerCount(), len(alivePeerThreads))
	}

	goesOn := continuesAfterRestart(os.Getenv)
	if stats, err := store.ReconcileAtStart(bootCtx, alivePeerThreads, db.ServerStart{BootID: computerBootID(), GoOn: goesOn}); err != nil {
		logger.Printf("warning: failed to reconcile orphaned active state: %v", err)
	} else if stats.TurnsCancelled > 0 || stats.ThreadsReset > 0 || stats.TasksStopped > 0 || stats.ToolCallsStopped > 0 {
		logger.Printf("reconciled orphaned state on boot: turns=%d threads=%d tasks=%d toolCalls=%d",
			stats.TurnsCancelled, stats.ThreadsReset, stats.TasksStopped, stats.ToolCallsStopped)
	}

	var cloudSvc *sandbox.Service
	nodeHub := node.NewNodeHub(db.DefaultWorkspaceID, func(info protocol.NodeInfo) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if info.Kind == "sandbox" {
			// A cloud sandbox's agent (TON-203): not a device, never persisted as a node.
			if info.Status == protocol.NodeStatusOffline && cloudSvc != nil {
				cloudSvc.AgentDisconnected(ctx, info.ID)
			}
			return
		}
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
		// TON-130 F5: a device that comes online gets its harnesses probed (paired or reconnected).
		if srv := apiServerRef.Load(); srv != nil {
			srv.ProbeDeviceOnConnect(info)
			if info.Status == protocol.NodeStatusOnline {
				go srv.SendKeepAwake(info)
			}
		}
	})

	nodeHub.SetPublicURL(cfg.PublicURL) // W12: allowed browser origin for /ws/nodes
	// TON-114 / TON-119: multi-tenant servers never pick a node for a request that names none.
	// Without this, "the default node" is the first connected daemon of ANY workspace (someone's
	// paired device): the grants gh_cli source, the GitHub bot connector, environment repo
	// inspection and /api/github/* would run `gh` (and hand out its token) on that device.
	nodeHub.SetNoDefaultNode(cfg.AuthMode == "jwt")
	// TON-160: SSH hosts are served by this server with their stored key. On a multi-tenant
	// server a typed host must be a public address (no reaching the server's own network).
	nodeHub.SetSSHHostStore(store)
	if cfg.AuthMode == "jwt" {
		target.SetSSHDialer(netguard.NewDialer().DialContext)
	}

	if cfg.EmbeddedLocalNode {
		embedded := node.NewEmbeddedLocalNode(
			db.DefaultLocalNodeID,
			db.DefaultWorkspaceID,
			cfg.SSHControlDir,
			cfg.WorktreeRoot,
		)
		nodeHub.RegisterEmbedded(embedded)
	}

	officialSource := provider.NewOfficialSource(cfg.OfficialUpstream())
	aggregator := provider.NewAggregator(db.DefaultWorkspaceID, store, modelSources(cfg, store, officialSource)...)

	warmPool := harness.NewWarmSessionPool(harness.DefaultWarmIdleTTL)
	defer warmPool.CloseAll()

	registry := harness.NewRegistry(warmPool)
	registry.SetDefault(protocol.HarnessID(cfg.DefaultHarness))

	serverBaseURL := resolveServerBaseURL(cfg.Addr)

	jobManager := jobs.NewManager(jobs.Dependencies{
		Store:       store,
		Nodes:       nodeHub,
		Broadcaster: relayBroadcaster,
		WorkspaceID: db.DefaultWorkspaceID,
	})
	defer jobManager.Close()

	telemetryRT := setupTelemetryRuntime(bootCtx, cfg, store, logger)
	w5Telemetry := telemetryRT.Sink
	billingLedger := setupBillingLedger(bootCtx, cfg, store, realtimeHub, w5Telemetry, logger)
	secretBox, csrfSecret, grantStore, credentialBroker, githubPlatform := setupSecretsAndGrants(bootCtx, cfg, store, nodeHub, w5Telemetry, logger)

	// W4: auth (API keys, node tokens, turn tokens; loopback = local owner in local mode),
	// daemon registration auth, and the metered model gateway (/gateway/official,
	// /gateway/r/{routeId}). kv backs rate limits and turn tokens (Redis when configured).
	kvStore, kvWarn := kv.Open(bootCtx, cfg.RedisURL)
	if kvWarn != "" {
		logger.Printf("warning: %s", kvWarn)
	}
	defer kvStore.Close()
	authSvc := auth.NewService(store, kvStore, cfg, auth.Options{Telemetry: telemetryRT.Sink, LocalSecret: localSecret, CSRFSecret: csrfSecret})
	// TON-145: a turn still draining in an older generation keeps calling the gateway and the
	// `ton` CLI here with the token that generation minted (prod has no shared kv).
	authSvc.SetTurnTokenPeers(peerTurnTokens{peerHub})
	nodeHub.SetAuthenticator(authSvc.NodeAuthenticator())

	gatewayRelay := setupGatewayRelay(cfg, store, nodeHub, aggregator, authSvc, serverBaseURL)
	modelGateway := setupModelGateway(cfg, store, authSvc, kvStore, billingLedger, telemetryRT.Sink, gatewayRelay, officialSource, &coordinatorRef, &apiServerRef, logger)
	// Web sign-in for subscriptions (Codex device code, Claude setup token), sealed with the
	// server secret key and injected into harness runs.
	subscriptionSvc := subscriptions.NewService(subscriptions.Options{Store: store, Box: secretBox})

	routeResolver := func(ctx context.Context, workspaceID, routeID, modelKey string) turn.RouteInfo {
		srv := apiServerRef.Load()
		if srv == nil {
			return turn.RouteInfo{RouteKind: protocol.RouteKindSubscription}
		}
		return srv.ResolveModelRoute(ctx, workspaceID, routeID, modelKey)
	}

	// W1: machine providers. The docker provider is retired (TON-207): machines are frozen and
	// operator-only, Cloud sandboxes replace them; only Cloudflare remains when configured.
	// Docker machines left from before are reaped once (containers, volumes, rows).
	machineProviders := machines.NewRegistry()
	go reapRetiredDockerMachines(cfg, store, nodeHub, logger)
	// W10: Cloudflare Containers provider, only when TON618_CF_WORKER_URL and TON618_CF_TOKEN are set.
	if err := cloudflare.RegisterIfEnabled(machineProviders, cfg); err != nil {
		logger.Fatalf("failed to configure the Cloudflare machine provider: %v", err)
	} else if cfg.Cloudflare.Enabled() {
		logger.Printf("machine provider cloudflare: worker %s (image %q)", cfg.Cloudflare.WorkerURL, cfg.Cloudflare.Image)
	}

	// W3 / TON-221: unified storage provider (local | s3 covering Cloudflare R2 & AWS S3) used by
	// attachments, portable checkpoints, and Captain Drive.
	blobStore, err := openStorageProvider(cfg.Storage)
	if err != nil {
		logger.Fatalf("failed to configure storage provider (%s): %v", cfg.Storage.Driver, err)
	}
	logStorageProvider(logger, blobStore)
	machineExec := machineexec.New(nodeHub)
	// Machine prebuilds are retired with the docker provider (TON-207): Cloud snapshots replace
	// them. Environments stay (they drive cloud setup).
	envService := envs.NewService(store, envs.Options{
		DefaultProvider: machines.ProviderID(cfg.Machines.DefaultProvider),
		Providers:       machineProviders,
		Exec:            machineExec,
		Nodes:           nodeHub,
		NoGitHub:        cfg.CodeProvider() != githost.ProviderGitHub,
		Telemetry:       telemetryRT.Sink,
		Tracer:          telemetryRT.Tracer,
		Broadcast:       realtimeHub.BroadcastWorkspaceEvent,
		CheckEvery:      envs.ParseCheckEvery(cfg.Machines.PrebuildCheckEvery),
	})
	envService.Start(logger.Printf)
	checkpointService := checkpoint.NewService(store, blobStore, machineExec, checkpoint.Options{
		Telemetry: telemetryRT.Sink,
		Tracer:    telemetryRT.Tracer,
	})

	// W2: cloud machine lifecycle controller (create/wake/sleep/hibernate/reclaim, leases,
	// reconciler, metering). The coordinator gates machine turns on it.
	var machineController *lifecycle.Controller
	if cfg.Machines.Enabled {
		machineController = lifecycle.NewController(lifecycle.Deps{
			Store:       store,
			Registry:    machineProviders,
			Nodes:       nodeHub,
			Tokens:      authSvc,
			Billing:     billingLedger,
			Telemetry:   telemetryRT.Sink,
			Checkpoints: checkpointService,
			Env:         envService,
			KV:          kvStore,
			Broadcast:   realtimeHub.BroadcastWorkspaceEvent,
			LatestMetrics: func(machineID string) *telemetry.MetricSample {
				srv := apiServerRef.Load()
				if srv == nil { // assigned below; the controller only asks after Start
					return nil
				}
				if m, ok := srv.LatestMetrics(machineID); ok {
					return &m
				}
				return nil
			},
			Config: cfg,
			Logger: logger,
		})
	}

	coordinator := turn.NewCoordinator(store, nodeHub, registry, relayBroadcaster, routeResolver)
	coordinator.SetMergeWindow(turn.MergeWindow(os.Getenv))
	coordinatorRef.Store(coordinator)
	coordinator.SetBlobStore(blobStore)
	if secretBox != nil {
		coordinator.SetSessionSealer(secretBox)
	}
	// TON-114: a thread only ever runs on a node of its own workspace (and a personal device
	// only for its owner's threads), whatever target row it points at.
	coordinator.SetStrictNodeTenancy(cfg.AuthMode == "jwt")
	coordinator.SetPeerProxy(peerHub)
	coordinator.SetGatewayRelay(gatewayRelay.RelayURLForTarget)
	coordinator.SetMagpieLocator(gatewayRelay.MagpieFor)
	coordinator.SetTurnTokenIssuer(authSvc) // W4
	coordinator.SetSubscriptionCredentials(subscriptionSvc)
	// W11: machines reach the server through the machine listener (TON618_MACHINE_ADDR) or
	// TON618_PUBLIC_URL, never the main listener where local callers are the owner.
	coordinator.SetMachineServerURL(cfg.MachineBaseURL())
	// Agents run the server's current `ton` CLI on every runtime: copied at turn start when it
	// changed. Say at boot which bundle that is, or that there is none (TON-347).
	cliBundle := turn.LocateCLIBundle(execPath)
	coordinator.SetCLIBundlePath(cliBundle)
	logger.Print(turn.DescribeCLIBundle(cliBundle))
	if machineController != nil {
		coordinator.SetMachineGate(machineController.Gate()) // W2
	}
	// TON-203: Cloud = sandboxes (off unless a provider is configured).
	var diskCopies *savestore.Keeper
	cloudSvc, diskCopies = newCloudService(cfg, store, authSvc, nodeHub, billingLedger, logger, serverBaseURL)
	if cloudSvc != nil {
		billingLedger.SetCloudEnabled(func(userID string) bool { return cloudSvc.Enabled() && cloudSvc.Allows(userID) })
	}
	realtimeHub.SetActions(coordinator)

	reloadCtrl := newHotReloadController(execPath, reloadDir, cfg, ln, machineLn, coordinator, relayBroadcaster, authSvc, nodeHub)

	// Connectors (Lark long connection, GitHub polling) deliver external messages into bot threads.
	connectorManager := connectors.NewManager(connectors.Deps{
		Store:       store,
		Sender:      coordinator,
		Broadcaster: realtimeHub,
		// TON-114 / TON-119: no host gh in jwt mode (it would be some tenant's device).
		GH:          connectorGH(cfg, nodeHub),
		Logger:      log.New(os.Stderr, "[connectors] ", log.LstdFlags),
		WorkspaceID: db.DefaultWorkspaceID,
		// Lark account binding, /issue from chat and the links they send.
		Identities:  api.NewLarkIdentityStore(store),
		Attachments: api.NewConnectorAttachmentSaver(store, blobStore),
		Issues: api.NewChatIssueCreator(store, cfg.PublicURL, func(evType, issueID string, iss *protocol.Issue) {
			ev := protocol.WorkspaceEvent{Type: evType, IssueID: issueID, Issue: iss}
			if iss != nil {
				ev.WorkspaceID = iss.WorkspaceID
			}
			realtimeHub.BroadcastWorkspaceEvent(ev)
		}),
		PublicURL: cfg.PublicURL,
	})

	browserHost := browserhost.NewHub(realtimeHub, browserhost.Options{})
	apiServer := api.NewServer(api.Dependencies{
		Config:      cfg,
		DB:          store,
		BlobStore:   blobStore,
		NodeHub:     nodeHub,
		Aggregator:  aggregator,
		RealtimeHub: realtimeHub,
		Coordinator: coordinator,
		WarmPool:    warmPool,
		Jobs:        jobManager,
		Gateway:     gatewayRelay,
		Billing:     billingLedger,
		Ledger:      billingLedger,
		Grants:      credentialBroker,
		GrantStore:  grantStore,
		// W6:
		Telemetry:      telemetryRT.Sink,
		TelemetryQuery: telemetryRT.Query,
		// W3:
		Envs: envService,
		// W4:
		Auth:          authSvc,
		KV:            kvStore,
		ModelGateway:  modelGateway,
		Subscriptions: subscriptionSvc,
		// W2:
		Machines: machineController,
		// W14:
		GitHub:      githubPlatform,
		Connectors:  connectorManager,
		BrowserHost: browserHost,
		ReloadFn:    reloadCtrl.trigger,
		HealthMetaFn: func() map[string]any {
			meta := map[string]any{
				"activeTurns":   coordinator.ActiveCount(),
				"drainingPeers": peerHub.PeerCount(),
				"drainingTurns": peerHub.DrainingTurnCount(),
			}
			if cloudSvc != nil {
				// More than 0: a monitor should tell the operator (Admin, Cloud providers, TON-362).
				hctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				meta["cloudNeedsOperator"] = cloudSvc.NeedsOperator(hctx)
				meta["cloudCopies"] = cloudSvc.KeepsCopies(hctx) // the site's privacy page says it then
			}
			return meta
		},
	})
	if err := apiServer.CheckCodeProvider(); err != nil {
		logger.Fatalf("%v", err)
	}
	apiServerRef.Store(apiServer)
	coordinator.SetCaptainConfig(serverBaseURL, apiServer.BuildFleetSummary)
	// What a turn has to say in a chat is stored with its end; this only makes sending it faster (TON-395).
	coordinator.SetOnChatAnswers(connectorManager.SendAnswers)
	coordinator.SetOnMessagesDropped(func(th protocol.Thread, sources []*protocol.MessageSource, notifyFailure bool, reason string) {
		go connectorManager.NotifyMessagesDropped(th, sources, notifyFailure, reason)
	})
	// W1: daemon → server frames (node.metrics → telemetry + LatestMetrics, node.event →
	// telemetry, node.credential → grants broker).
	nodeHub.SetFrameHandler(apiServer.HandleNodeFrame)
	// TON-374: running turns wait for a device that lost its connection.
	nodeHub.SetStreamsHeldHandler(coordinator.DeviceStreamsHeld)
	nodeHub.SetStreamsLostHandler(coordinator.DeviceStreamsLost)
	nodeHub.SetResumeForwarder(peerHub.ForwardNode)
	nodeHub.SetDisconnectHandler(peerHub.DisconnectNode)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		for _, p := range machineProviders.List() {
			if err := p.Available(ctx); err != nil {
				logger.Printf("machines: %s provider unavailable: %v", p.ID(), err)
			} else {
				logger.Printf("machines: %s provider available", p.ID())
			}
		}
	}()

	// Reflect git changes made outside ton618 (agents running git, users in a terminal).
	gitWatcher := gitwatch.New(gitwatch.Config{WorkspaceID: db.DefaultWorkspaceID}, store, nodeHub, realtimeHub, coordinator)
	gitWatcherRef.Store(gitWatcher)
	if machineController != nil {
		// W2: never poll (and never wake) a sleeping cloud machine.
		gitWatcher.SetAsleepChecker(machineController.IsAsleep)
	}
	coordinator.SetOnTurnStarted(func(threadID, turnID string) {
		if d := reloadCtrl.activeDrain.Load(); d != nil {
			d.PublishTurnStarted(threadID, turnID)
		}
	})
	coordinator.SetOnTurnFinished(func(threadID string) {
		apiServer.InvalidateThreadContextCache(threadID)
		apiServer.OnOutcomeTurnFinished(threadID)
		if d := reloadCtrl.activeDrain.Load(); d != nil {
			d.PublishTurnFinished(threadID)
		} else if gitWatcher != nil {
			gitWatcher.CheckThread(threadID)
		}
	})
	watchCtx, cancelWatch := context.WithCancel(context.Background())
	defer cancelWatch()
	if cfg.EmbeddedLocalNode {
		awakeCtx, sleepAgain := context.WithCancel(context.Background())
		defer sleepAgain()
		keepThisMacAwake(awakeCtx, store, coordinator, logger)
	}
	apiServer.StartAttachmentCleanup(watchCtx)
	apiServer.StartCloudSyncCleanup(watchCtx)
	apiServer.StartIdleThreadSweep(watchCtx)
	apiServer.StartOutcomeBudgetWatcher(watchCtx)
	startEventLogShortening(watchCtx, store, os.Getenv(eventLogDaysEnv), logger)
	gitWatcher.Start(watchCtx)
	if machineController != nil {
		machineController.Start(watchCtx) // W2: reconciler + metering loops
	}
	go connectorManager.Start(watchCtx)
	// Workstreams (TON-228): queued member messages survive restarts and hot reloads; this sweep
	// sends any whose turn ended while no one drained them (a missed drain, a restart).
	go coordinator.RunQueueSweeper(watchCtx)

	// TON-168: scheduled automations and durable wake-ups. One leader per database (a Postgres
	// advisory lock), so a draining peer never double-fires; cancelWatch() stops it on handover.
	automationSvc := automations.NewService(store, apiServer.AutomationHooks(), automations.Options{Logf: logger.Printf})
	apiServer.SetAutomations(automationSvc)
	automationSvc.Start(watchCtx)
	coordinator.SetContinueAfterRestart(goesOn)
	go apiServer.ContinueCutTurns(watchCtx, goesOn)
	// TON-205/TON-350: nudge captains about flow steps that sat idle (the scheduler leader only).
	store.SetFlowIdleWindows(db.FlowIdleWindowsFromEnv())
	apiServer.StartFlowIdleSweep(watchCtx)
	go apiServer.RunFlowReconciler(watchCtx) // TON-350: one flow freshness reconciler
	go apiServer.RunPullRequestReader(watchCtx) // TON-472: the state of our pull requests
	if cloudSvc != nil {
		cloudSvc.SetCallbacks(apiServer.BroadcastCloudSandbox, apiServer.BroadcastCloudSnapshot, apiServer.BroadcastCloudServiceChange)
		apiServer.SetCloud(cloudSvc)
		if diskCopies != nil {
			apiServer.SetDiskCopies(diskCopies)
		}
		coordinator.SetCloud(cloudSvc, apiServer.CloudRepoInfo)
		coordinator.SetSetupSync(apiServer.SyncSetupFile)
		cloudSvc.RecoverBuilds(context.Background())
		cloudSvc.Start() // reconciler (advisory-locked), health checks, snapshot expiry, event pruning
	} else {
		startCloudEventRetention(watchCtx, store, logger)
	}

	// W6: trace every turn (spans + runs row) and record the boot.
	coordinator.SetTurnTracer(telemetryRT.Tracer)
	telemetryRT.Sink.Event(telemetry.Event{
		Type:     telemetry.EventServerStarted,
		Source:   "server",
		Severity: "info",
		Data: map[string]any{
			"version":           api.ServerVersion,
			"addr":              cfg.Addr,
			"machineAddr":       cfg.MachineAddr,
			"authMode":          cfg.AuthMode,
			"telemetryDatabase": telemetryRT.Store != nil,
		},
	})

	runServeLoop(serveLoopDeps{
		startTracking:     apiServer.PrepareWorkstreamTracking(watchCtx, peerHub.WaitForWorkstreamIssueReaders),
		cfg:               cfg,
		execPath:          execPath,
		reloadDir:         reloadDir,
		serverBaseURL:     serverBaseURL,
		localSecret:       localSecret,
		inherited:         inherited,
		ln:                ln,
		machineLn:         machineLn,
		logger:            logger,
		reload:            reloadCtrl,
		apiServer:         apiServer,
		authSvc:           authSvc,
		peerHub:           peerHub,
		cancelWatch:       cancelWatch,
		connectorManager:  connectorManager,
		gitWatcher:        gitWatcher,
		envService:        envService,
		machineController: machineController,
		cloudSvc:          cloudSvc,
		jobManager:        jobManager,
		nodeHub:           nodeHub,
		browserHost:       browserHost,
		realtimeHub:       realtimeHub,
		coordinator:       coordinator,
		relayBroadcaster:  relayBroadcaster,
		warmPool:          warmPool,
		telemetryRT:       telemetryRT,
	})
}
