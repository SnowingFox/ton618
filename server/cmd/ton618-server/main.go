package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/SnowingFox/ton618/server/internal/api"
	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/browserhost"
	"github.com/SnowingFox/ton618/server/internal/checkpoint"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/envs"
	"github.com/SnowingFox/ton618/server/internal/gateway"
	"github.com/SnowingFox/ton618/server/internal/gatewayapi"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/gitwatch"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/hotreload"
	"github.com/SnowingFox/ton618/server/internal/jobs"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/machineexec"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/machines/lifecycle"
	"github.com/SnowingFox/ton618/server/internal/machines/providers/cloudflare"
	dockerprovider "github.com/SnowingFox/ton618/server/internal/machines/providers/docker"
	"github.com/SnowingFox/ton618/server/internal/netguard"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sdnotify"
	"github.com/SnowingFox/ton618/server/internal/subscriptions"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

func main() {
	logger := log.New(os.Stderr, "[ton618-server] ", log.LstdFlags)
	execPath := hotreload.ResolveExecutable()
	cfg := config.Load()
	if len(os.Args) > 1 && (os.Args[1] == "seal-secrets" || os.Args[1] == "unseal-secrets") {
		os.Exit(runSecretsCommand(os.Args[1], cfg, logger))
	}
	if len(os.Args) > 1 && os.Args[1] == "password-user" {
		os.Exit(runPasswordUserCommand(os.Args[2:], cfg, os.Stdin, os.Stdout, os.Stderr))
	}
	// Developer mock sign-in (TON618_DEV_AUTH=1, `make dev-mock`): refuse to start rather than
	// run it anywhere but a loopback jwt server on a throwaway database.
	if cfg.DevAuth {
		if err := cfg.DevAuthError(); err != nil {
			logger.Printf("TON618_DEV_AUTH refused: %v", err)
			logger.Printf("developer mock sign-in only runs on this computer: TON618_AUTH_MODE=jwt, a loopback TON618_ADDR and TON618_PUBLIC_URL, TON618_ENV other than production, and a database other than %q (make dev-mock)", config.LiveDatabaseName)
			os.Exit(2)
		}
		// The machine reconciler destroys every ton618 Docker container its own database does
		// not know; a dev server sharing the Docker daemon would reap the live server's machines.
		cfg.Machines.Enabled = false
		cfg.MachineAddr = ""
		logger.Printf("DEVELOPER MOCK SIGN-IN ENABLED (TON618_DEV_AUTH): /api/dev/auth/* hands out @%s sessions without credentials; machines are off on this server", config.MockEmailDomain)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if created, err := db.CreateDatabaseIfMissing(ctx, cfg.DatabaseURL); err != nil {
			logger.Printf("warning: could not create the dev database %q: %v", config.DatabaseName(cfg.DatabaseURL), err)
		} else if created {
			logger.Printf("created the dev database %q", config.DatabaseName(cfg.DatabaseURL))
		}
		cancel()
	}
	if on, why := cfg.EmailSignIn(); on {
		logger.Printf("email sign-in: on (%s)", why)
	} else {
		logger.Printf("email sign-in: off (%s)", why)
	}
	reloadDir := hotreload.DirFor(cfg.Addr, cfg.DatabaseURL)
	if err := hotreload.EnsureDir(reloadDir); err != nil {
		logger.Printf("warning: failed to prepare hot-reload dir %s: %v", reloadDir, err)
	}

	// W11/W12: acquire the machine listener before anything hands its URL to a machine. Across
	// a hot reload, inherit the parent's listener FD so running and sleeping containers keep
	// their exact port; on a cold start, bind the remembered ephemeral port (or pick a new one).
	var machineLn net.Listener
	if cfg.MachineAddr != "" {
		if inhLn, inhAddr, ok, inhErr := hotreload.AcquireMachineListener(); inhErr != nil {
			logger.Printf("warning: inherited machine listener unavailable (%v); binding fresh", inhErr)
		} else if ok {
			machineLn, cfg.MachineAddr = inhLn, inhAddr
			config.PublishMachineAddr(inhAddr)
		}
		if machineLn == nil {
			ln, bound, err := config.ListenMachine(cfg.MachineAddr, cfg.Addr, cfg.MachineAddrFile)
			if err != nil {
				logger.Printf("warning: machine listener %s unavailable (%v); machines will use the main listener with tokens (set TON618_MACHINE_ADDR to a free address, or off)", cfg.MachineAddr, err)
				cfg.MachineAddr = ""
			} else {
				machineLn, cfg.MachineAddr = ln, bound
				config.PublishMachineAddr(bound)
			}
		}
	}

	// W12: the local owner secret (~/.ton618/local-secret). With TON618_LOCAL_TRUST=secret
	// (default when machines are enabled) it is the only tokenless-free way to be the local
	// owner: containers reach loopback ports but cannot read host files.
	var store *db.DB
	localSecret, createdSecret, err := auth.LoadOrCreateLocalSecret(cfg.LocalSecretFile)
	if err != nil {
		if cfg.AuthMode == config.DefaultAuthMode && cfg.LocalTrust == config.LocalTrustSecret {
			logger.Fatalf("local owner secret: %v (set TON618_LOCAL_SECRET_FILE to a writable path, or TON618_LOCAL_TRUST=loopback on a computer without machines)", err)
		}
		logger.Printf("warning: local owner secret unavailable: %v", err)
	} else if createdSecret {
		logger.Printf("created the local owner secret %s (0600)", cfg.LocalSecretFile)
	}

	bootCtx, cancelBoot := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancelBoot()

	store, err = db.Open(bootCtx, cfg.DatabaseURL)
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
	realtimeHub.SetPublicURL(cfg.PublicURL) // W12: allowed browser origin for /ws/*
	defer realtimeHub.Close()
	relayBroadcaster := hotreload.NewRelayBroadcaster(realtimeHub)

	var apiServer *api.Server
	var gitWatcher *gitwatch.Watcher
	var coordinatorRef atomic.Pointer[turn.Coordinator]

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
		if apiServer != nil {
			apiServer.ProbeDeviceOnConnect(info)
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

	// W6: telemetry store (separate database, auto-created) + async sink + tracer + admin
	// queries. Falls back to a stderr-only sink when the telemetry database is unreachable.
	telemetryRT := telemetry.Setup(bootCtx, telemetry.SetupOptions{
		DSN:            cfg.TelemetryDSN(),
		OTLPEndpoint:   cfg.TelemetryOTLPEndpoint,
		RetentionDays:  cfg.TelemetryRetentionDays,
		ServiceVersion: api.ServerVersion,
		Logger:         logger,
	})
	telemetryRT.StartRetention(24 * time.Hour)
	telemetryRT.Tracer.MachineForTarget = func(ctx context.Context, targetID string) string {
		id, _ := store.MachineIDForTarget(ctx, targetID)
		return id
	}
	telemetryRT.Tracer.TargetKind = func(ctx context.Context, targetID string) string {
		kind, _ := store.TargetKind(ctx, targetID)
		return kind
	}
	telemetryRT.Tracer.TurnCost = func(ctx context.Context, turnID string) (int64, bool) {
		micros, ok, err := store.TurnCostMicros(ctx, turnID)
		return micros, ok && err == nil
	}
	telemetryRT.Tracer.TurnErrorCode = func(ctx context.Context, turnID string) string {
		t, err := store.GetTurn(ctx, turnID)
		if err != nil {
			return ""
		}
		return t.ErrorCode
	}
	// W5: billing ledger (metering, admission, /api/billing) and the credential broker
	// (connector accounts, grants, GitHub via the host's gh login). Both audit to the
	// telemetry sink (W6).
	w5Telemetry := telemetryRT.Sink
	billingSizes := make([]billing.Size, 0, len(machines.Sizes))
	for _, sz := range machines.Sizes {
		billingSizes = append(billingSizes, billing.Size{
			ID: sz.ID, Label: sz.Label, MemoryGB: sz.MemoryGB,
			MachineMinutesPerMinute: sz.MachineMinutesPerMinute, MinPlan: sz.MinPlan,
		})
	}
	// The memory cap counts every state that holds an instance's memory: the billable awake
	// states plus provisioning and stopping.
	awakeStates := []string{string(machines.StateProvisioning), string(machines.StateBooting), string(machines.StateReady),
		string(machines.StateCheckpointing), string(machines.StateStopping), string(machines.StateWaking)}
	billingLedger := billing.NewLedger(store, billing.Options{
		Sizes:            billingSizes,
		AwakeMemory:      billing.AwakeMemoryFromDB(store, billingSizes, awakeStates),
		Broadcast:        realtimeHub.BroadcastWorkspaceEvent,
		Telemetry:        w5Telemetry,
		StripeConfigured: cfg.Stripe.Enabled(),
		NotEnforced:      !cfg.BillingEnforced,
	})
	if !cfg.BillingEnforced {
		logger.Printf("billing: credits not enforced (self-hosted; TON618_BILLING=on to enforce)")
	}
	if err := billingLedger.SeedDefaultPlan(bootCtx, db.DefaultWorkspaceID, cfg.BillingDefaultPlan); err != nil {
		logger.Printf("warning: billing default plan %q: %v", cfg.BillingDefaultPlan, err)
	}
	// Self-serve checkout never grants credits or plans without a payment, except on a
	// developer's own loopback server with TON618_BILLING_INSTANT_TOPUP=1 (fail closed).
	switch {
	case cfg.Stripe.Enabled():
		logger.Printf("billing: Stripe Checkout enabled; credits and plans land via the signed webhook")
	case cfg.BillingInstantTopUp && cfg.BillingInstantTopUpError() != nil:
		logger.Printf("WARNING: TON618_BILLING_INSTANT_TOPUP ignored (%v); it only runs on a loopback development server. Billing checkout is unavailable (503) until Stripe is configured", cfg.BillingInstantTopUpError())
	case cfg.BillingInstantTopUpEnabled():
		logger.Printf("DEVELOPMENT BILLING (TON618_BILLING_INSTANT_TOPUP): checkout grants credits and plans without payment on this loopback server")
	default:
		logger.Printf("billing: no payment provider (Stripe) configured; self-serve checkout returns 503 billing_unavailable")
	}
	if cfg.AuthMode == "jwt" && cfg.BillingOperatorUserID() == "" {
		logger.Printf("billing: TON618_OFFICIAL_OWNER_USER_ID is unset, so nobody can grant credits or plans by hand (/api/admin/billing/*)")
	}
	var secretBox *grants.SecretBox
	// csrfSecret keys the session-bound CSRF tokens. It is derived from the persistent secret
	// key (TON618_SECRET_KEY or the generated key file), so a deploy or restart does not
	// invalidate the CSRF token of every open browser tab (TON-118, review A5).
	var csrfSecret []byte
	if key, err := grants.LoadOrCreateSecretKey(cfg.SecretKey, cfg.SecretKeyFile); err != nil {
		logger.Printf("warning: connector secret storage disabled: %v", err)
	} else {
		if strings.TrimSpace(cfg.SecretKey) == "" {
			csrfSecret = auth.DeriveCSRFSecret(key)
		}
		if secretBox, err = grants.NewSecretBox(key); err != nil {
			logger.Printf("warning: connector secret storage disabled: %v", err)
		}
	}
	// TON-160: SSH hosts still on some computer's node (an older binary added them) become
	// devices of their own, with no key until one is added.
	if n, err := store.MigrateSSHHostsToDevices(bootCtx); err != nil {
		logger.Printf("warning: moving ssh hosts to their own devices: %v", err)
	} else if n > 0 {
		logger.Printf("moved %d ssh host(s) to their own devices; they need a key", n)
	}
	if secretBox != nil {
		store.SetSecretSealer(secretBox)
		// TON-108: move provider keys/headers and MCP env/headers written as plaintext (older
		// rows, or rows an older binary wrote after a rollback) into sealed storage.
		if np, nm, err := store.SealSecretsAtRest(bootCtx); err != nil {
			logger.Printf("warning: sealing stored provider/MCP secrets: %v", err)
		} else if np+nm > 0 {
			logger.Printf("sealed stored secrets at rest: %d provider config(s), %d MCP server(s)", np, nm)
		}
		// TON-21: Lark AppSecrets in connectors.config, the same way.
		if nc, err := store.SealConnectorSecrets(bootCtx); err != nil {
			logger.Printf("warning: sealing stored connector secrets: %v", err)
		} else if nc > 0 {
			logger.Printf("sealed stored secrets at rest: %d Lark connector(s)", nc)
		}
	}
	// TON-133 L6: the legacy "allowed without linking" list is gone; its people link like
	// everyone else (a one-time link on their next message).
	if nc, ne, err := store.DropLegacyLarkAllowedUsers(bootCtx); err != nil {
		logger.Printf("warning: dropping legacy Lark allowed users: %v", err)
	} else if nc > 0 {
		logger.Printf("lark: dropped %d legacy allowed-without-linking entr(ies) on %d connector(s); they link their account on their next message", ne, nc)
	}
	grantStore := grants.NewStore(store, grants.StoreOptions{Secrets: secretBox, Telemetry: w5Telemetry})
	credentialBroker := grants.NewBroker(grantStore, grants.BrokerOptions{Telemetry: w5Telemetry})
	// W14: the platform GitHub App (installation + signed-in user tokens) ahead of the host's
	// gh login. Base URLs are overridable for tests (TON618_GITHUB_API_URL/_WEB_URL). The
	// deployment's own app (TON618_GITHUB_APP_*) wins over a manifest-registered one.
	var envGitHubApp *githubapp.StaticApp
	if gh := cfg.GitHubApp; gh.Configured() {
		envGitHubApp = &githubapp.StaticApp{AppID: gh.AppID, Slug: gh.Slug, ClientID: gh.ClientID, ClientSecret: gh.ClientSecret,
			PrivateKeyPEM: gh.PrivateKey, WebhookSecret: gh.WebhookSecret, BaseURL: cfg.PublicURL}
	} else if gh.Problem != "" {
		logger.Printf("warning: TON618_GITHUB_APP_* ignored: %s", gh.Problem)
	}
	githubPlatform := githubapp.New(githubapp.Options{
		DB: store, Secrets: secretBoxOrNil(secretBox), Telemetry: w5Telemetry,
		APIBaseURL: os.Getenv("TON618_GITHUB_API_URL"), WebBaseURL: os.Getenv("TON618_GITHUB_WEB_URL"),
		App: envGitHubApp, MultiTenant: cfg.AuthMode == "jwt",
	})
	hostGH := grants.HostNodeResolver(nodeHub, "")
	if cfg.AuthMode == "jwt" {
		hostGH = grants.NoHostGitHubResolver // TON-119: never another tenant's gh login/token
	}
	githubConnector := grants.NewGitHubConnector(hostGH)
	githubConnector.SetGitHubApp(githubapp.BrokerSource{P: githubPlatform})
	credentialBroker.RegisterConnector(githubConnector)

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

	gatewayRelay := gateway.NewRelay(gateway.Config{
		NodeHub:      nodeHub,
		Aggregator:   aggregator,
		MagpieURL:    cfg.MagpieURL,
		RelayBaseURL: serverBaseURL + "/gateway",
		Auth:         authSvc,
		LocalMode:    cfg.AuthMode != "jwt",
		NodeOwnerLookup: func(nodeID string) (gateway.NodeOwnerInfo, bool) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			n, err := store.GetNode(ctx, nodeID)
			if err != nil {
				return gateway.NodeOwnerInfo{}, false
			}
			return gateway.NodeOwnerInfo{
				WorkspaceID: n.WorkspaceID,
				OwnerUserID: n.OwnerUserID,
				Access:      n.Access,
				Embedded:    n.Embedded,
			}, true
		},
	})

	officialUpstreamURL, officialUpstreamKey := cfg.OfficialUpstream()
	officialRouting := gateway.OfficialRouting{
		Default: gateway.OfficialUpstream{URL: officialUpstreamURL, Key: officialUpstreamKey},
		Makers:  map[string]gateway.OfficialUpstream{},
		Aliases: cfg.OfficialGateway.Aliases,
	}
	for maker, u := range cfg.OfficialGateway.Makers {
		officialRouting.Makers[maker] = gateway.OfficialUpstream{URL: u.URL, Key: u.Key}
	}
	modelGateway := gateway.NewModelGateway(gateway.ModelGatewayConfig{
		UpstreamURL: officialUpstreamURL,
		UpstreamKey: officialUpstreamKey,
		Official:    officialRouting,
		OfficialOff: cfg.OfficialRoutesOff,
		Auth:        authSvc,
		Limiter:     auth.NewRateLimiter(kvStore),
		Billing:     billingLedger,
		Telemetry:   telemetryRT.Sink,
		Relay:       gatewayRelay,
		LocalMode:   cfg.AuthMode != "jwt",
		OnTurnAdmissionDenied: func(threadID, turnID, code, message string) {
			if c := coordinatorRef.Load(); c != nil {
				c.RecordGatewayError(threadID, turnID, code, message)
			}
		},
		RouteResolverForUser: func(ctx context.Context, workspaceID, userID, routeID, modelKey string) (gateway.RouteTarget, error) {
			if apiServer == nil {
				return gateway.RouteTarget{}, errors.New("server is starting")
			}
			info := apiServer.ResolveModelRouteForUser(ctx, workspaceID, userID, routeID, modelKey)
			tgt := gateway.RouteTarget{
				Kind: info.RouteKind, BaseURL: info.Meta.BaseURL, APIKey: info.Meta.APIKey,
				Headers: info.Meta.Headers, Provider: info.Meta.Provider, WireAPI: info.Meta.WireAPI,
			}
			if info.RouteKind == protocol.RouteKindBYOK && info.Meta.RouteID != "" {
				if pcfg, err := store.GetProviderConfig(ctx, info.Meta.RouteID); err == nil {
					tgt.OwnerUserID = pcfg.OwnerUserID
					tgt.Scope = pcfg.Scope
				}
			}
			return tgt, nil
		},
		Routes: func(ctx context.Context, workspaceID, routeID, modelKey string) (gateway.RouteTarget, error) {
			if apiServer == nil {
				return gateway.RouteTarget{}, errors.New("server is starting")
			}
			info := apiServer.ResolveModelRoute(ctx, workspaceID, routeID, modelKey)
			return gateway.RouteTarget{Kind: info.RouteKind, BaseURL: info.Meta.BaseURL, APIKey: info.Meta.APIKey,
				Headers: info.Meta.Headers, Provider: info.Meta.Provider, WireAPI: info.Meta.WireAPI}, nil
		},
	})
	if og := cfg.OfficialGateway; og.GatewayURL != "" && !cfg.OfficialRoutesOff {
		ownerUser, ownerWS := og.OwnerUserID, og.OwnerWorkspaceID
		modelGateway.SetRemoteOfficial(&gateway.RemoteOfficial{
			URL: og.GatewayURL, Token: og.GatewayToken, PrincipalKey: []byte(og.GatewayPrincipalKey),
			Ledger: billingLedger,
			Tier: func(ctx context.Context, workspaceID, userID string) gatewayapi.Tier {
				return gatewayapi.TierFor(ctx, ownerUser, ownerWS, workspaceID, userID, func(ctx context.Context, ws, u string) bool {
					_, err := store.GetWorkspaceMemberRole(ctx, ws, u)
					return err == nil
				})
			},
		})
		if modelGateway.RemoteOfficialConfigured() {
			logger.Printf("official gateway: served by ton618-gateway at %s (operator supply only)", og.GatewayURL)
		} else {
			logger.Printf("official gateway: TON618_OFFICIAL_GATEWAY_URL set but the token or principal key is missing; Official is unavailable")
		}
	}
	go modelGateway.Warm(context.Background())
	officialSource.SetStatus(modelGateway.OfficialStatus)
	if cfg.OfficialRoutesOff {
		logger.Printf("official gateway: off (TON618_OFFICIAL_ROUTES=off); no Official models, routes or /gateway/official on this server")
	} else if !modelGateway.OfficialConfigured() {
		logger.Printf("official gateway: not configured (set TON618_OFFICIAL_UPSTREAM_URL); Official models are listed disabled")
	}
	// Web sign-in for subscriptions (Codex device code, Claude setup token), sealed with the
	// server secret key and injected into harness runs.
	subscriptionSvc := subscriptions.NewService(subscriptions.Options{Store: store, Box: secretBox})

	routeResolver := func(ctx context.Context, workspaceID, routeID, modelKey string) turn.RouteInfo {
		if apiServer == nil {
			return turn.RouteInfo{RouteKind: protocol.RouteKindSubscription}
		}
		return apiServer.ResolveModelRoute(ctx, workspaceID, routeID, modelKey)
	}

	// W1: machine providers. Docker runs on the pool nodes (embedded node by default); the
	// controller (W2) takes machineProviders. Always scope by database identity so co-located
	// dev/test servers sharing one Docker daemon never orphan-destroy another server's machines.
	machineProviders := machines.NewRegistry()
	if cfg.Machines.Enabled {
		machineProviders.Register(dockerprovider.New(
			nodeHub,
			cfg.Machines,
			dockerprovider.WithScope(dockerProviderScope(cfg)),
		))
	}
	// W10: Cloudflare Containers provider, only when TON618_CF_WORKER_URL and TON618_CF_TOKEN are set.
	if err := cloudflare.RegisterIfEnabled(machineProviders, cfg); err != nil {
		logger.Fatalf("failed to configure the Cloudflare machine provider: %v", err)
	} else if cfg.Cloudflare.Enabled() {
		logger.Printf("machine provider cloudflare: worker %s (image %q)", cfg.Cloudflare.WorkerURL, cfg.Cloudflare.Image)
	}

	// W3: blob store (portable checkpoints, local FS at TON618_BLOB_DIR), dev environments +
	// prebuild builder (docker provider snapshots, hourly input check) and the checkpoint
	// service. W2's controller consumes both through its deps:
	//   machines.Deps{Checkpoints: checkpointService, Env: envService}
	// (checkpointService implements machines.CheckpointService, envService
	// machines.EnvironmentService).
	blobStore, err := blobstore.NewLocalFS(cfg.BlobDir)
	if err != nil {
		logger.Fatalf("failed to open blob store %s: %v", cfg.BlobDir, err)
	}
	machineExec := machineexec.New(nodeHub)
	var prebuildRunner envs.BuildRunner
	if cfg.Machines.Enabled {
		prebuildRunner = &envs.ProviderBuildRunner{
			Providers:   machineProviders,
			Exec:        machineExec,
			WorkspaceID: db.DefaultWorkspaceID,
			BaseImage:   cfg.Machines.Image,
			ServerWS:    envs.MachineServerWS(cfg), // W11: machine listener, never the main port
			Tokens:      authSvc,
		}
	}
	envService := envs.NewService(store, envs.Options{
		BaseImage:       cfg.Machines.Image,
		DefaultProvider: machines.ProviderID(cfg.Machines.DefaultProvider),
		Providers:       machineProviders,
		Exec:            machineExec,
		Nodes:           nodeHub,
		Builder:         prebuildRunner,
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
				if apiServer == nil { // assigned below; the controller only asks after Start
					return nil
				}
				if m, ok := apiServer.LatestMetrics(machineID); ok {
					return &m
				}
				return nil
			},
			Config: cfg,
			Logger: logger,
		})
	}

	coordinator := turn.NewCoordinator(store, nodeHub, registry, relayBroadcaster, routeResolver)
	coordinatorRef.Store(coordinator)
	coordinator.SetBlobStore(blobStore)
	// TON-114: a thread only ever runs on a node of its own workspace (and a personal device
	// only for its owner's threads), whatever target row it points at.
	coordinator.SetStrictNodeTenancy(cfg.AuthMode == "jwt")
	coordinator.SetPeerProxy(peerHub)
	coordinator.SetGatewayRelay(gatewayRelay.RelayURLForTarget)
	coordinator.SetTurnTokenIssuer(authSvc) // W4
	coordinator.SetSubscriptionCredentials(subscriptionSvc)
	// W11: machines reach the server through the machine listener (TON618_MACHINE_ADDR) or
	// TON618_PUBLIC_URL, never the main listener where local callers are the owner.
	coordinator.SetMachineServerURL(cfg.MachineBaseURL())
	// Cloud machines run the server's current `ton` CLI: synced at turn start when it changed.
	if bundle := turn.LocateCLIBundle(execPath); bundle != "" {
		coordinator.SetCLIBundlePath(bundle)
		if _, err := os.Stat(bundle); err != nil {
			logger.Printf("ton CLI bundle %s not built yet (make build-cli); machines keep their image CLI until it is", bundle)
		}
	} else {
		logger.Printf("ton CLI bundle not found (set %s); cloud machines keep the CLI baked into their image", turn.CLIBundleEnv)
	}
	if machineController != nil {
		coordinator.SetMachineGate(machineController.Gate()) // W2
	}
	// TON-203: Cloud = sandboxes (off unless a provider is configured).
	cloudSvc = newCloudService(cfg, store, authSvc, nodeHub, billingLedger, logger, serverBaseURL)
	if cloudSvc != nil {
		billingLedger.SetCloudEnabled(cloudSvc.Enabled)
	}
	realtimeHub.SetActions(coordinator)

	ln, inherited, err := hotreload.AcquireListener(cfg.Addr)
	if err != nil {
		logger.Fatalf("failed to bind listener on %s: %v", cfg.Addr, err)
	}

	var (
		reloadMu     sync.Mutex
		reloading    atomic.Bool
		drainStartCh = make(chan drainStart, 1)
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
		// Hand off crew-to-bot wakes to the new active server generation so a draining crew
		// turn never loses its wake during the 2s debounce window or tries to start a new turn
		// inside this dying process.
		coordinator.SetCrewWakeForwarder(drainSrv.PublishCrewWake)

		drainSrv.SetTurnTokenLookup(func(hash string) (json.RawMessage, time.Time, bool) {
			p, expires, ok := authSvc.LookupTurnTokenHash(hash)
			if !ok {
				return nil, time.Time{}, false
			}
			raw, err := json.Marshal(p)
			return raw, expires, err == nil
		})

		child, err := hotreload.SpawnChild(execPath, os.Args[1:], ln, machineLn, cfg.MachineAddr, nil, 25*time.Second)
		if err != nil {
			coordinator.SetCrewWakeForwarder(nil)
			relayBroadcaster.SetDrain(nil)
			activeDrain.Store(nil)
			drainSrv.Close()
			reloading.Store(false)
			return hotreload.ReloadResult{}, err
		}

		res := hotreload.ReloadResult{
			OldPID:        os.Getpid(),
			NewPID:        child.PID,
			DrainingTurns: coordinator.ActiveCount(),
		}
		select {
		case drainStartCh <- drainStart{srv: drainSrv, child: child}:
		default:
		}
		return res, nil
	}

	// Connectors (Lark long connection, GitHub polling) deliver external messages into bot threads.
	connectorManager := connectors.NewManager(connectors.Deps{
		Store:       store,
		Sender:      coordinator,
		Broadcaster: realtimeHub,
		// TON-114 / TON-119: no host gh in jwt mode (it would be some tenant's device).
		GH:          connectors.HostGH(nodeHub, cfg.AuthMode == "jwt"),
		Logger:      log.New(os.Stderr, "[connectors] ", log.LstdFlags),
		WorkspaceID: db.DefaultWorkspaceID,
		// Lark account binding, /issue from chat and the links they send.
		Identities: api.NewLarkIdentityStore(store),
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
	apiServer = api.NewServer(api.Dependencies{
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
	// A chat-started turn that can't run (a model the sender can't use, an offline machine)
	// gets a short reply in the chat; the reason goes to the connector notice (TON-133 L10).
	coordinator.SetOnLaunchFailed(func(th protocol.Thread, tr protocol.TurnRecord, code string, err error) {
		go connectorManager.NotifyTurnLaunchFailed(th, tr, code, err)
	})
	// W1: daemon → server frames (node.metrics → telemetry + LatestMetrics, node.event →
	// telemetry, node.credential → grants broker).
	nodeHub.SetFrameHandler(apiServer.HandleNodeFrame)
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
	gitWatcher = gitwatch.New(gitwatch.Config{WorkspaceID: db.DefaultWorkspaceID}, store, nodeHub, realtimeHub, coordinator)
	if machineController != nil {
		// W2: never poll (and never wake) a sleeping cloud machine.
		gitWatcher.SetAsleepChecker(machineController.IsAsleep)
	}
	coordinator.SetOnTurnStarted(func(threadID, turnID string) {
		if d := activeDrain.Load(); d != nil {
			d.PublishTurnStarted(threadID, turnID)
		}
	})
	coordinator.SetOnTurnFinished(func(threadID string) {
		apiServer.InvalidateThreadContextCache(threadID)
		apiServer.OnOutcomeTurnFinished(threadID)
		if d := activeDrain.Load(); d != nil {
			d.PublishTurnFinished(threadID)
		} else if gitWatcher != nil {
			gitWatcher.CheckThread(threadID)
		}
	})
	watchCtx, cancelWatch := context.WithCancel(context.Background())
	defer cancelWatch()
	apiServer.StartAttachmentCleanup(watchCtx)
	apiServer.StartOutcomeBudgetWatcher(watchCtx)
	gitWatcher.Start(watchCtx)
	if machineController != nil {
		machineController.Start(watchCtx) // W2: reconciler + metering loops
	}
	go connectorManager.Start(watchCtx)

	// TON-168: scheduled automations and durable wake-ups. One leader per database (a Postgres
	// advisory lock), so a draining peer never double-fires; cancelWatch() stops it on handover.
	automationSvc := automations.NewService(store, apiServer.AutomationHooks(), automations.Options{Logf: logger.Printf})
	apiServer.SetAutomations(automationSvc)
	automationSvc.Start(watchCtx)
	// TON-205: nudge captains about flow steps that sat idle (the scheduler leader only).
	store.SetFlowIdleAfter(db.ParseFlowIdleAfter(os.Getenv("TON618_FLOW_STALE_AFTER")))
	apiServer.StartFlowIdleSweep(watchCtx)
	if cloudSvc != nil {
		cloudSvc.SetCallbacks(apiServer.BroadcastCloudSandbox, apiServer.BroadcastCloudSnapshot, apiServer.BroadcastCloudServiceChange)
		apiServer.SetCloud(cloudSvc)
		coordinator.SetCloud(cloudSvc, apiServer.CloudRepoInfo)
		cloudSvc.RecoverBuilds(context.Background())
		cloudSvc.Start() // reconciler (advisory-locked), health checks, snapshot expiry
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

	mainHandler := apiServer.Router()
	// W12: GET /?ls=<local secret> sets the browser's ton618_ls cookie (main listener only).
	mainEntry := authSvc.LocalLoginHandler(mainHandler)
	httpServer := &http.Server{
		Addr:              cfg.Addr,
		Handler:           mainEntry,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	// W11: machine-facing listener (TON618_MACHINE_ADDR, default port+10). Same router, but
	// only /ws/nodes, /gateway/* and /api/*, and every caller needs a token (no local owner).
	var machineServer *http.Server
	if machineLn != nil {
		machineServer = &http.Server{
			Addr:              cfg.MachineAddr,
			Handler:           apiServer.MachineHandler(mainHandler),
			ReadHeaderTimeout: 15 * time.Second,
			IdleTimeout:       120 * time.Second,
		}
	}

	sigTermCh := make(chan os.Signal, 2)
	signal.Notify(sigTermCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigTermCh)

	sigReloadCh := make(chan os.Signal, 2)
	signal.Notify(sigReloadCh, syscall.SIGUSR2)
	defer signal.Stop(sigReloadCh)

	errCh := make(chan error, 2)
	go func() {
		logger.Printf("listening on http://%s (pid=%d inherited=%v auth=%s localTrust=%s embeddedLocalNode=%v defaultHarness=%s webDist=%q)",
			cfg.Addr, os.Getpid(), inherited, cfg.AuthMode, cfg.LocalTrust, cfg.EmbeddedLocalNode, cfg.DefaultHarness, cfg.WebDist)
		if cfg.AuthMode == config.DefaultAuthMode && localSecret != "" {
			loginBase := strings.TrimSpace(os.Getenv("TON618_LOGIN_BASE_URL"))
			if loginBase == "" {
				loginBase = serverBaseURL
			}
			logger.Print(auth.LocalLoginHint(loginBase, cfg.LocalSecretFile))
		}
		if err := httpServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	if machineServer != nil {
		go func() {
			logger.Printf("machine listener on http://%s (tokens only; machines use %s)", cfg.MachineAddr, cfg.MachineBaseURL())
			if err := machineServer.Serve(machineLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- fmt.Errorf("machine listener %s: %w", cfg.MachineAddr, err)
			}
		}()
	} else {
		logger.Printf("machine listener disabled; machines use %s (tokens only)", cfg.MachineBaseURL())
	}

	_ = hotreload.WriteActivePID(reloadDir, os.Getpid())
	// systemd first (TON-145): once the parent hears READY it drains and may exit, and systemd
	// must already know this process is the unit's main process by then.
	if err := sdnotify.Ready(fmt.Sprintf("serving on %s (pid %d)", cfg.Addr, os.Getpid())); err != nil {
		logger.Printf("warning: sd_notify: %v", err)
	}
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

		case ds := <-drainStartCh:
			drainSrv := ds.srv
			// New server generation is live on cfg.Addr. Hand off all serving responsibilities
			// and stay alive only until our in-flight turns finish naturally.
			logger.Printf("entering drain mode (pid=%d, activeTurns=%d, successor=%d)...", os.Getpid(), coordinator.ActiveCount(), ds.child.PID)
			peerHub.Close()
			cancelWatch()
			watchStopCtx, cancelWatchStop := context.WithTimeout(context.Background(), 5*time.Second)
			// The new process runs its own connector runners; stop ours so Lark/GitHub events aren't delivered twice.
			connectorManager.Close(watchStopCtx)
			gitWatcher.Stop(watchStopCtx)
			envService.Stop(watchStopCtx)
			if machineController != nil {
				machineController.Stop(watchStopCtx)
			}
			if cloudSvc != nil {
				cloudSvc.Stop() // sandboxes keep their provider TTLs; the successor reconciles
			}
			cancelWatchStop()
			jobManager.Close()

			httpShutCtx, cancelHTTPShut := context.WithTimeout(context.Background(), 10*time.Second)
			if err := httpServer.Shutdown(httpShutCtx); err != nil {
				logger.Printf("http server drain shutdown error: %v", err)
			}
			if machineServer != nil {
				if err := machineServer.Shutdown(httpShutCtx); err != nil {
					logger.Printf("machine listener drain shutdown error: %v", err)
				}
			}
			cancelHTTPShut()
			// Our listener is closed, so every reconnect below lands on the new generation.
			// Devices are told to open a session there now; the ones our turns run on keep their
			// socket here too until those turns end (TON-145).
			nodeHub.BeginDrain(coordinator.ActiveNodeIDs(), 5*time.Second)
			browserHost.CloseAll()
			// Close old WebSocket connections so clients immediately reconnect to the new server.
			realtimeHub.Close()

			if n := coordinator.ActiveCount(); n > 0 {
				maxDrain := drainTimeout()
				logger.Printf("draining %d active turn(s) in background (pid=%d, cap %s); send SIGTERM to force-stop", n, os.Getpid(), maxDrain)
				drainWaitCtx, cancelDrainWait := context.WithTimeout(context.Background(), maxDrain)
				replacements := 0
				go func() {
					for {
						select {
						case <-sigTermCh:
							logger.Printf("received termination signal while draining; ending remaining turns (resumable)...")
							cancelDrainWait()
							return
						case <-ds.child.Exited:
							// A clean exit means it was asked to stop (systemctl stop/restart, which
							// starts the next one itself). A crash (signal, non-zero exit) while we
							// drain: we are its parent, so systemd does not see it die and nobody
							// would serve until we exit; put a fresh generation on the port ourselves
							// (it reports itself as the unit's main process).
							if st := ds.child.State(); st != nil && st.Success() {
								logger.Printf("successor pid %d stopped; still draining", ds.child.PID)
								return
							}
							logger.Printf("successor pid %d crashed (%v) while draining", ds.child.PID, ds.child.State())
							if replacements >= 3 {
								logger.Printf("successor keeps exiting; not starting another")
								return
							}
							replacements++
							next, err := respawnSuccessor(cfg.Addr, execPath)
							if err != nil {
								logger.Printf("could not start a replacement: %v", err)
								return
							}
							logger.Printf("replacement successor pid %d is serving", next.PID)
							ds.child = next
						case <-drainWaitCtx.Done():
							return
						}
					}
				}()
				if err := coordinator.WaitAllIdle(drainWaitCtx); err != nil {
					if errors.Is(err, context.DeadlineExceeded) {
						logger.Printf("drain cap %s reached with %d turn(s) still running; ending them (resumable)", maxDrain, coordinator.ActiveCount())
					}
					forceCtx, cancelForce := context.WithTimeout(context.Background(), 15*time.Second)
					coordinator.Shutdown(forceCtx)
					cancelForce()
				}
				cancelDrainWait()
			}

			// Flush any debounced crew-to-bot wakes to the active generation BEFORE closing
			// the drain server socket, and pause briefly so the framed NDJSON writes flush.
			coordinator.FlushPendingCrewWakes()
			time.Sleep(150 * time.Millisecond)

			coordinator.SetCrewWakeForwarder(nil)
			relayBroadcaster.SetDrain(nil)
			activeDrain.Store(nil)
			drainSrv.Close()
			warmPool.CloseAll()
			drainCloseCtx, cancelDrainClose := context.WithTimeout(context.Background(), 5*time.Second)
			_ = telemetryRT.Close(drainCloseCtx)
			cancelDrainClose()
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
			envService.Stop(shutCtx)
			coordinator.Shutdown(shutCtx)
			if machineController != nil {
				machineController.Stop(shutCtx)
			}
			if cloudSvc != nil {
				cloudSvc.Stop()
			}
			jobManager.Close()
			warmPool.CloseAll()
			realtimeHub.Close()
			if err := httpServer.Shutdown(shutCtx); err != nil {
				logger.Printf("http server shutdown error: %v", err)
			}
			if machineServer != nil {
				if err := machineServer.Shutdown(shutCtx); err != nil {
					logger.Printf("machine listener shutdown error: %v", err)
				}
			}
			telemetryRT.Sink.Event(telemetry.Event{Type: telemetry.EventServerStopped, Source: "server", Severity: "info"})
			if err := telemetryRT.Close(shutCtx); err != nil {
				logger.Printf("telemetry shutdown error: %v", err)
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

// secretBoxOrNil keeps a nil *SecretBox from becoming a non-nil githubapp.Sealer.
func secretBoxOrNil(b *grants.SecretBox) githubapp.Sealer {
	if b == nil {
		return nil
	}
	return b
}

// dockerProviderScope derives a deterministic per-database Docker label scope so co-located
// dev/test servers sharing one Docker daemon never see or orphan-destroy each other's machines.
func dockerProviderScope(cfg config.Config) string {
	if explicit := strings.TrimSpace(os.Getenv("TON618_DOCKER_SCOPE")); explicit != "" {
		return explicit
	}
	key := strings.TrimSpace(cfg.DatabaseURL)
	if u, err := url.Parse(key); err == nil && u.Host != "" {
		// Normalize away credentials and query params so host + db name uniquely identify the DB.
		key = strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host) + u.Path
	} else if key == "" {
		key = strings.TrimSpace(cfg.BlobDir)
	}
	sum := sha256.Sum256([]byte(key))
	return "srv-" + hex.EncodeToString(sum[:6])
}

// runSecretsCommand runs `ton618-server seal-secrets` or `unseal-secrets` (TON-108) against
// DATABASE_URL with the server's secret key, without starting the server. seal-secrets applies
// pending migrations and seals plaintext provider/MCP secrets (what a normal start does);
// unseal-secrets writes sealed values back as plaintext before a rollback to a binary that
// predates sealing. Both are idempotent.
func runSecretsCommand(cmd string, cfg config.Config, logger *log.Logger) int {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	key, err := grants.LoadOrCreateSecretKey(cfg.SecretKey, cfg.SecretKeyFile)
	if err != nil {
		logger.Printf("%s: secret key: %v", cmd, err)
		return 1
	}
	box, err := grants.NewSecretBox(key)
	if err != nil {
		logger.Printf("%s: %v", cmd, err)
		return 1
	}
	store, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Printf("%s: %v", cmd, err)
		return 1
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		logger.Printf("%s: migrate: %v", cmd, err)
		return 1
	}
	store.SetSecretSealer(box)
	var np, nm, nc int
	if cmd == "seal-secrets" {
		np, nm, err = store.SealSecretsAtRest(ctx)
		if err == nil {
			nc, err = store.SealConnectorSecrets(ctx)
		}
	} else {
		np, nm, err = store.UnsealSecretsAtRest(ctx)
		if err == nil {
			nc, err = store.UnsealConnectorSecrets(ctx)
		}
	}
	if err != nil {
		logger.Printf("%s: %v (%d provider config(s), %d MCP server(s), %d Lark connector(s) done before the error)", cmd, err, np, nm, nc)
		return 1
	}
	logger.Printf("%s: %d provider config(s), %d MCP server(s), %d Lark connector(s)", cmd, np, nm, nc)
	return 0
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
	return hotreload.SpawnChild(execPath, os.Args[1:], ln, nil, "", nil, 25*time.Second)
}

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

// modelSources lists the model catalog sources. The built-in Official catalog
// (official/<maker>/<model>, billed to workspace credits) is left out on a server with
// TON618_OFFICIAL_ROUTES=off, so no client ever sees an Official provider there (TON-200).
func modelSources(cfg config.Config, byok provider.ProviderConfigLister, official provider.Source) []provider.Source {
	sources := []provider.Source{
		provider.NewMagpieSource(cfg.MagpieURL),
		provider.NewClaudeSource(),
		provider.NewCodexSource(),
		provider.NewOpenCodeSource(),
		provider.NewBYOKSource(byok, db.DefaultWorkspaceID),
	}
	if !cfg.OfficialRoutesOff {
		sources = append(sources, official)
	}
	return sources
}
