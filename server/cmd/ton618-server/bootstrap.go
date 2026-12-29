package main

import (
	"context"
	"log"
	"net"
	"os"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/api"
	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/hotreload"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

func prepareDevAuth(cfg *config.Config, logger *log.Logger) {
	// Developer mock sign-in (TON618_DEV_AUTH=1, `make dev-mock`): refuse to start rather than
	// run it anywhere but a loopback jwt server on a throwaway database.
	if !cfg.DevAuth {
		return
	}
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

// acquireMachineListener acquires the machine listener before anything hands its URL to a machine.
// Across a hot reload, it inherits the parent's listener FD so running and sleeping containers keep
// their exact port; on a cold start, it binds the remembered ephemeral port (or picks a new one).
func acquireMachineListener(cfg *config.Config, logger *log.Logger) net.Listener {
	var machineLn net.Listener
	if cfg.MachineAddr == "" {
		return nil
	}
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
	return machineLn
}

// loadLocalSecret loads or creates the local owner secret (~/.ton618/local-secret). With
// TON618_LOCAL_TRUST=secret (default when machines are enabled) it is the only tokenless-free way
// to be the local owner: containers reach loopback ports but cannot read host files.
func loadLocalSecret(cfg config.Config, logger *log.Logger) string {
	localSecret, createdSecret, err := auth.LoadOrCreateLocalSecret(cfg.LocalSecretFile)
	if err != nil {
		if cfg.AuthMode == config.DefaultAuthMode && cfg.LocalTrust == config.LocalTrustSecret {
			logger.Fatalf("local owner secret: %v (set TON618_LOCAL_SECRET_FILE to a writable path, or TON618_LOCAL_TRUST=loopback on a computer without machines)", err)
		}
		logger.Printf("warning: local owner secret unavailable: %v", err)
	} else if createdSecret {
		logger.Printf("created the local owner secret %s (0600)", cfg.LocalSecretFile)
	}
	return localSecret
}

// setupTelemetryRuntime initializes the W6 telemetry store (separate database, auto-created), async
// sink, tracer, and admin queries. Falls back to a stderr-only sink when unreachable.
func setupTelemetryRuntime(bootCtx context.Context, cfg config.Config, store *db.DB, logger *log.Logger) *telemetry.Runtime {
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
	return telemetryRT
}

// setupBillingLedger wires the W5 billing ledger (metering, admission, /api/billing) and logs the
// effective payment/enforcement posture.
func setupBillingLedger(
	bootCtx context.Context,
	cfg config.Config,
	store *db.DB,
	realtimeHub *realtime.Hub,
	sink telemetry.Sink,
	logger *log.Logger,
) *billing.Ledger {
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
	billingFloor := int64(config.BillingFloorUSD() * float64(billing.MicrosPerUSD))
	billingLedger := billing.NewLedger(store, billing.Options{
		FloorMicros:       &billingFloor,
		Sizes:             billingSizes,
		AwakeMemory:       billing.AwakeMemoryFromDB(store, billingSizes, awakeStates),
		Broadcast:         realtimeHub.BroadcastWorkspaceEvent,
		Telemetry:         sink,
		StripeConfigured:  cfg.Stripe.Enabled(),
		NotEnforced:       !cfg.BillingEnforced,
		DefaultPlan:       cfg.BillingDefaultPlan,
		OfficialRoutesOff: cfg.OfficialRoutesOff,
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
	return billingLedger
}

// setupSecretsAndGrants loads the secret key, runs startup migrations/sealing, and builds the
// grants store, credential broker, and platform GitHub App service.
func setupSecretsAndGrants(
	bootCtx context.Context,
	cfg config.Config,
	store *db.DB,
	nodeHub *node.NodeHub,
	sink telemetry.Sink,
	logger *log.Logger,
) (*grants.SecretBox, []byte, *grants.Store, *grants.CredentialBroker, *githubapp.Platform) {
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
		sealStartupSecrets(bootCtx, store, logger)
	}
	// TON-133 L6: the legacy "allowed without linking" list is gone; its people link like
	// everyone else (a one-time link on their next message).
	if nc, ne, err := store.DropLegacyLarkAllowedUsers(bootCtx); err != nil {
		logger.Printf("warning: dropping legacy Lark allowed users: %v", err)
	} else if nc > 0 {
		logger.Printf("lark: dropped %d legacy allowed-without-linking entr(ies) on %d connector(s); they link their account on their next message", ne, nc)
	}
	withGitHub := cfg.CodeProvider() == githost.ProviderGitHub
	var without []grants.ConnectorID
	if !withGitHub {
		without = []grants.ConnectorID{grants.ConnectorGitHub}
	}
	grantStore := grants.NewStore(store, grants.StoreOptions{Secrets: secretBox, Telemetry: sink, Without: without})
	credentialBroker := grants.NewBroker(grantStore, grants.BrokerOptions{Telemetry: sink})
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
		DB: store, Secrets: secretBoxOrNil(secretBox), Telemetry: sink,
		APIBaseURL: os.Getenv("TON618_GITHUB_API_URL"), WebBaseURL: os.Getenv("TON618_GITHUB_WEB_URL"),
		App: envGitHubApp, MultiTenant: cfg.AuthMode == "jwt",
	})
	hostGH := grants.HostNodeResolver(nodeHub, "")
	if cfg.AuthMode == "jwt" {
		hostGH = grants.NoHostGitHubResolver // TON-119: never another tenant's gh login/token
	}
	if withGitHub {
		credentialBroker.RegisterConnector(grants.NewGitHubConnector(hostGH))
	}
	return secretBox, csrfSecret, grantStore, credentialBroker, githubPlatform
}

// gitHostIDs are the ids of the hosts besides GitHub that this build gives the API server (api.Dependencies.GitHosts). They
// are known before the database is opened, so that a mistake in TON618_CODE_PROVIDER changes nothing there.
var gitHostIDs []string

// connectorGH is what GitHub connectors run gh with.
func connectorGH(cfg config.Config, nodes node.NodeLookup) connectors.GHRunner {
	if cfg.CodeProvider() != githost.ProviderGitHub {
		return connectors.NoGH{}
	}
	return connectors.HostGH(nodes, cfg.AuthMode == "jwt")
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
