package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/browserhost"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/envs"
	"github.com/SnowingFox/ton618/server/internal/gateway"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/hotreload"
	"github.com/SnowingFox/ton618/server/internal/jobs"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/machines/lifecycle"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/subscriptions"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

var ServerVersion = "0.2.1"

// ServerRevision is the git revision the binary was built from (deploy.sh sets it with
// -ldflags -X); /api/health reports it so a deploy can tell the new binary is serving.
var ServerRevision = ""

// Server groups all HTTP & WebSocket handlers for ton618-server.
type Server struct {
	cfg              config.Config
	db               *db.DB
	blobs            blobstore.Store
	drive            *drive.Service
	storageMu        sync.Mutex
	storageLast      blobstore.HealthResult
	storageAt        time.Time
	storageInFlight  chan struct{}
	nodeHub     *node.NodeHub
	aggregator  *provider.Aggregator
	realtimeHub *realtime.Hub
	coordinator *turn.Coordinator
	// outcomeScheduler runs outcome checks (TON-168 automations); nil until wired.
	outcomeScheduler OutcomeScheduler
	warmPool         *harness.WarmSessionPool
	jobs             *jobs.Manager
	gateway          *gateway.Relay
	updates          *updateChecker
	browserHost      *browserhost.Hub
	reloadFn         func(ctx context.Context) (hotreload.ReloadResult, error)
	healthMetaFn     func() map[string]any
	workspaceID      string
	userID           string

	// flowIdleWaker replaces the coordinator in the idle-step sweep (tests); nil = coordinator.
	flowIdleWaker flowIdleWaker

	discoveryMu    sync.RWMutex
	discoveryCache map[string]cachedDiscoveryEntry

	disconnectedMu        sync.RWMutex
	disconnectedProviders map[string]bool

	ctxCacheMu sync.RWMutex
	ctxCache   map[string]contextCacheEntry

	// W1: device pairing, node frames (metrics/events/credentials).
	auth      auth.Authenticator
	telemetry telemetry.Sink
	grants    grants.Broker
	pairing   *pairingState
	metrics   *metricsCache
	// setupKeyMu serializes setup-key consumption when no shared kv store is wired.
	setupKeyMu sync.Mutex
	// Machines round (W5): billing ledger and permission grants.
	ledger     *billing.Ledger
	grantStore *grants.Store
	// subscriptions: web-signed-in model subscriptions (nil = feature off).
	subscriptions *subscriptions.Service
	stripe        *billing.StripeClient
	// W6: admin query API over the telemetry database.
	telemetryQuery *telemetry.Query
	// W3: dev environments and prebuilds.
	envs *envs.Service
	// W2: cloud machine lifecycle controller (nil = machines disabled).
	machines *lifecycle.Controller
	// TON-203: cloud sandboxes (nil = Cloud off). SetCloud.
	cloud *sandbox.Service
	// TON-224/225: active interactive cloud WS sessions (tracked for immediate revoke/removal disconnect).
	cloudWS       cloudWSRegistry
	shellSessions shellSessionTracker
	// workstreamChat reports a workstream's bound chat group (TON-229); nil = no chat connectors.
	workstreamChat WorkstreamChatFunc
	// W4: auth service (API keys) behind auth, per-key rate limits, model gateway.
	authSvc      *auth.Service
	rateLimiter  *auth.RateLimiter
	modelGateway *gateway.ModelGateway
	// W14 & Productization: GitHub App, Google OAuth, Email OTP & Mailer; flow state lives in kv (or flowState).
	github      *githubapp.Platform
	googleOAuth *auth.GoogleOAuth
	mailer      auth.Mailer
	otpSvc      *auth.OTPService
	passwordSvc *auth.PasswordService // TON618_PASSWORD_SIGNIN (TON-189); nil = off
	kv          kv.Store
	flowState   *kv.Memory

	prCacheMu sync.RWMutex
	prCache   map[string]prCacheEntry
	// nodeRenewed throttles renewConnectedNodeToken per node (TON-123).
	nodeRenewMu sync.Mutex
	nodeRenewed map[string]time.Time
	connectors  *connectors.Manager
	// Daemon self-update (TON-198): the cached latest release and each device's last report.
	daemonReleases *daemonReleases
	deviceUpdates  deviceUpdates
	// Feishu/Lark bot QR setup sessions (built on first use; tests may preset larkRegistrar).
	larkRegistrar *connectors.LarkRegistrar
	larkRegOnce   sync.Once
	// larkUserAuth confirms the Lark account behind a binding link (TON-131); nil = the real
	// Feishu/Lark hosts. Tests preset a fake.
	larkUserAuth connectors.LarkUserAuth

	// devAuth is config.DevAuthEnabled: /api/dev/auth/* (developer mock sign-in) is mounted.
	devAuth bool

	// automations runs scheduled automations and wake-ups (TON-168); nil = 503 on their routes.
	automations *automations.Service
	// automationEventSink, when set, receives automation and wake-up events instead of the hub
	// (tests observe the scoping without a socket).
	automationEventSink func(protocol.WorkspaceEvent)
}

type cachedDiscoveryEntry struct {
	disc *provider.AggregatedDiscovery
	at   time.Time
}

// Dependencies holds the collaborators required to construct the API Server.
type Dependencies struct {
	Config      config.Config
	DB          *db.DB
	BlobStore   blobstore.Store
	NodeHub     *node.NodeHub
	Aggregator  *provider.Aggregator
	RealtimeHub *realtime.Hub
	Coordinator *turn.Coordinator
	WarmPool    *harness.WarmSessionPool
	Jobs        *jobs.Manager
	Gateway     *gateway.Relay
	// W1: Auth issues/revokes node tokens for paired devices (default auth.NoopAuthenticator);
	// Telemetry receives node.metrics / node.event frames (default telemetry.NoopSink); Grants
	// brokers git credentials for node.credential frames (default grants.NoopBroker).
	Auth      auth.Authenticator
	Telemetry telemetry.Sink
	Grants    grants.Broker

	// Machines round (W5). Billing meters and admits (gateway, machine gate); Ledger is the
	// same service with the admin operations behind /api/billing. Grants brokers credentials;
	// GrantStore backs /api/permissions/connectors and /api/grants.
	Billing    billing.Service
	Ledger     *billing.Ledger
	GrantStore *grants.Store

	// W6: admin query API over the telemetry database (nil = empty admin views). Main-database
	// hooks left nil on TelemetryQuery are filled from DB.
	TelemetryQuery *telemetry.Query

	// W3: dev environments, versions, .ton618/setup.json sync and prebuilds (nil = 503).
	Envs *envs.Service
	// W2: cloud machine lifecycle controller (nil = machines disabled).
	Machines *lifecycle.Controller
	// W4: KV backs per-API-key rate limits (nil = no limits). ModelGateway serves
	// /gateway/official and /gateway/r/{routeId}. Pass the *auth.Service as Auth: it also backs
	// /api/api-keys.
	KV           kv.Store
	ModelGateway *gateway.ModelGateway
	// Subscriptions holds users' web-signed-in model subscriptions (Codex, Claude).
	Subscriptions *subscriptions.Service
	// W14: the platform GitHub App and GitHub sign-in (nil = /api/github-app returns 503).
	GitHub     *githubapp.Platform
	Connectors *connectors.Manager
	// BrowserHost bridges the desktop app's built-in browser (`/ws/browser-host`, `/api/browser/*`).
	BrowserHost  *browserhost.Hub
	ReloadFn     func(ctx context.Context) (hotreload.ReloadResult, error)
	HealthMetaFn func() map[string]any
	// Automations runs scheduled automations and wake-ups (TON-168).
	Automations *automations.Service
}

// NewServer constructs an API Server ready to be mounted onto a chi router.
func NewServer(deps Dependencies) *Server {
	s := &Server{
		cfg:                   deps.Config,
		db:                    deps.DB,
		blobs:                 deps.BlobStore,
		nodeHub:               deps.NodeHub,
		aggregator:            deps.Aggregator,
		realtimeHub:           deps.RealtimeHub,
		coordinator:           deps.Coordinator,
		warmPool:              deps.WarmPool,
		jobs:                  deps.Jobs,
		gateway:               deps.Gateway,
		updates:               newUpdateChecker(),
		daemonReleases:        newDaemonReleases(),
		browserHost:           deps.BrowserHost,
		reloadFn:              deps.ReloadFn,
		healthMetaFn:          deps.HealthMetaFn,
		workspaceID:           db.DefaultWorkspaceID,
		userID:                db.DefaultUserID,
		discoveryCache:        make(map[string]cachedDiscoveryEntry),
		disconnectedProviders: make(map[string]bool),
		ctxCache:              make(map[string]contextCacheEntry),
		prCache:               make(map[string]prCacheEntry),
		connectors:            deps.Connectors,
		auth:                  deps.Auth,
		telemetry:             deps.Telemetry,
		grants:                deps.Grants,
		pairing:               newPairingState(),
		metrics:               newMetricsCache(),
		ledger:                deps.Ledger,
		grantStore:            deps.GrantStore,
		subscriptions:         deps.Subscriptions,
		envs:                  deps.Envs,
		machines:              deps.Machines,
		devAuth:               deps.Config.DevAuthEnabled(),
		automations:           deps.Automations,
	}
	if s.auth == nil {
		if deps.Config.AuthMode == "jwt" {
			// No authenticator outside local mode: nobody is trusted (tokenless → 401).
			s.auth = auth.NewService(nil, nil, deps.Config, auth.Options{})
		} else {
			s.auth = auth.NoopAuthenticator{WorkspaceID: db.DefaultWorkspaceID, UserID: db.DefaultUserID}
		}
	}
	if s.telemetry == nil {
		s.telemetry = telemetry.NoopSink{}
	}
	if s.grants == nil {
		s.grants = grants.NoopBroker{}
	}
	// W6: admin query API over the telemetry database.
	s.telemetryQuery = deps.TelemetryQuery
	s.wireAdminQuery(s.telemetryQuery)
	// W4: API keys, rate limits and the model gateway.
	s.authSvc, _ = deps.Auth.(*auth.Service)
	s.rateLimiter = auth.NewRateLimiter(deps.KV)
	s.modelGateway = deps.ModelGateway
	// W14 & Productization: GitHub App, Google OAuth, Email OTP, Mailer, Stripe & WS thread isolation.
	s.github, s.kv, s.flowState = deps.GitHub, deps.KV, kv.NewMemory()
	if s.coordinator != nil {
		// TON-77: device and machine clones of GitHub repos use the App's one-shot tokens, and a
		// failed clone's fix action knows whether GitHub is connected / covers the repository.
		s.coordinator.SetCloneTokenSource(s.cloneAuthFor)
	}
	if s.authSvc != nil && deps.DB != nil {
		s.authSvc.SetSessionStore(deps.DB)
	}
	s.mailer = auth.NewMailer(deps.Config.Email)
	// Email-code sign-in (TON618_EMAIL_SIGNIN): without the OTP service no code is generated,
	// stored, mailed or logged, and /api/auth/email/* are not mounted (404).
	if on, _ := deps.Config.EmailSignIn(); on && deps.DB != nil && s.authSvc != nil {
		s.otpSvc = auth.NewOTPService(deps.DB, s.authSvc, s.mailer, s.kvValues())
	}
	// Password sign-in (TON618_PASSWORD_SIGNIN, testing only): without the service the
	// /api/auth/password/* routes are not mounted (404) and providers reports password:false.
	if deps.Config.PasswordSignIn && deps.DB != nil && s.authSvc != nil {
		s.passwordSvc = auth.NewPasswordService(deps.DB, s.kvValues(), s.kvCounters(), deps.Config.PasswordAllowlist)
	}
	if deps.Config.GoogleClientID != "" && deps.Config.GoogleClientSecret != "" {
		s.googleOAuth = &auth.GoogleOAuth{
			ClientID:     deps.Config.GoogleClientID,
			ClientSecret: deps.Config.GoogleClientSecret,
		}
	}
	if deps.Config.Stripe.Enabled() {
		s.stripe = billing.NewStripeClient(deps.Config.Stripe, deps.DB)
	}
	if s.connectors != nil && s.db != nil {
		s.SetWorkstreamChat(s.workstreamChatBinding)
	}
	if s.browserHost != nil {
		// TON-135: a browser host belongs to the person who connected it.
		s.browserHost.SetAuthorizer(s.authorizeBrowserHost)
	}
	if s.realtimeHub != nil {
		s.realtimeHub.SetThreadAuthorizer(s.authorizeThreadWS)
		s.realtimeHub.SetThreadDeviceAuthorizer(s.authorizeThreadDeviceWS)
		// TON-124: events about a personal device reach only its owner.
		s.realtimeHub.SetEventScoper(s.scopeWorkspaceEvent)
		s.realtimeHub.SetThreadWriteAuthorizer(s.authorizeThreadWriteWS)
	}
	if deps.DB != nil && deps.BlobStore != nil {
		s.drive = drive.NewService(deps.DB, deps.BlobStore, drive.Options{
			DefaultWorkspaceQuotaBytes: deps.Config.DriveQuotaBytes,
			OnChanged:                  s.broadcastDriveUpdated,
		})
	}
	if s.coordinator != nil {
		s.coordinator.SetOnTurnFinished(s.InvalidateThreadContextCache)
		s.coordinator.SetUserRouteResolver(s.ResolveModelRouteForUser)
		s.coordinator.SetRouteAvailability(s.routeAvailabilityForTurn)
		s.coordinator.SetSenderDeviceCheck(s.turnSenderMayUseThreadDevice)
		if s.drive != nil {
			s.coordinator.SetDriveSyncer(s.drive)
		}
		if deps.DB != nil {
			s.coordinator.SetSkillsStore(deps.DB)
		}
		if s.db != nil {
			s.coordinator.SetOpenIssuesProvider(s.listOpenIssuesForBot)
			s.coordinator.SetOutcomesProvider(s.listOutcomesForBot)
			s.coordinator.SetActiveFlowsProvider(s.listActiveFlowsForBot)
			s.coordinator.SetCaptainMemoryProvider(s.loadCaptainMemoryForPreamble)
			s.coordinator.SetRelatedThreadsProvider(s.RelatedThreadsForTurn)
			s.coordinator.SetWorkstreamPeopleProvider(s.workstreamPeople)
		}
	}
	return s
}

func (s *Server) listOpenIssuesForBot(ctx context.Context, workspaceID, projectID, captainID string) ([]protocol.Issue, error) {
	if s.db == nil {
		return nil, nil
	}
	if workspaceID == "" {
		workspaceID = s.workspaceID
	}
	const maxBotOpenIssues = 25
	seen := make(map[string]bool)
	out := make([]protocol.Issue, 0, maxBotOpenIssues)
	appendUnique := func(items []protocol.Issue) {
		for _, iss := range items {
			if seen[iss.ID] || len(out) >= maxBotOpenIssues {
				continue
			}
			seen[iss.ID] = true
			out = append(out, iss)
		}
	}
	if strings.TrimSpace(captainID) != "" {
		if items, err := s.db.ListIssues(ctx, db.IssueFilter{
			WorkspaceID: workspaceID,
			CaptainID:   captainID,
			Status:      "open",
			Limit:       maxBotOpenIssues,
		}); err == nil {
			appendUnique(items)
		}
	}
	if strings.TrimSpace(projectID) != "" && len(out) < maxBotOpenIssues {
		if items, err := s.db.ListIssues(ctx, db.IssueFilter{
			WorkspaceID: workspaceID,
			ProjectID:   projectID,
			Status:      "open",
			Limit:       maxBotOpenIssues,
		}); err == nil {
			appendUnique(items)
		}
	}
	return out, nil
}

// ResolveModelRoute inspects cached/live provider discovery and DB provider_configs
// so the turn Coordinator receives clean per-turn Magpie/BYOK routing metadata.
func (s *Server) ResolveModelRoute(ctx context.Context, workspaceID, routeID, modelKey string) turn.RouteInfo {
	return s.ResolveModelRouteForUser(ctx, workspaceID, "", routeID, modelKey)
}

// ResolveModelRouteForUser resolves a model route strictly scoped to (workspaceID, userID)
// so personal BYOK keys and personal Desktop Magpie are never exposed across users.
func (s *Server) ResolveModelRouteForUser(ctx context.Context, workspaceID, userID, routeID, modelKey string) turn.RouteInfo {
	if workspaceID == "" {
		workspaceID = s.workspaceID
	}
	if userID == "" && s.cfg.AuthMode != "jwt" {
		userID = s.userID
	}

	// Another user's personal provider (BYOK key, personal gateway) serves only that user: say
	// so instead of resolving it, so the turn fails with a clear error and never runs on their
	// key nor silently falls back to another route (TON-107).
	if foreign, ok := s.foreignPersonalRoute(ctx, workspaceID, userID, routeID); ok {
		return foreign
	}

	disabled := s.disconnectedProviderKeys(ctx, workspaceID, userID)
	if isDiscoveredRouteID(routeID) && disabled[provider.NormalizeProviderKey(routeID)] {
		if provider.NormalizeProviderKey(routeID) == "magpie" {
			// Magpie is off for this user: an unreachable Magpie route, so preflight says so
			// instead of launching the Magpie model id on the harness's own login (TON-144).
			return turn.RouteInfo{RouteKind: protocol.RouteKindMagpie, Meta: harness.RouteMeta{RouteID: "magpie", ProviderModelID: modelKey}}
		}
		return turn.RouteInfo{}
	}

	// 1. Check cached or fresh discovery for Magpie / official / BYOK routes.
	disc := s.getOrDiscoverForCaller(ctx, workspaceID, userID, "", "", false)
	if disc != nil {
		var magpieBaseURL string
		if !disabled["magpie"] {
			for _, p := range disc.Providers {
				if p.ID == "magpie" && p.Available && p.BaseURL != "" {
					magpieBaseURL = p.BaseURL
					break
				}
			}
		}

		for _, m := range disc.Models {
			matchRoute := routeID == "" || m.RouteID == routeID
			if m.Key == modelKey && matchRoute {
				pricing := m.Pricing
				if pricing == nil {
					pricing = provider.PricingForModelKey(modelKey)
				}
				meta := harness.RouteMeta{
					RouteID:         m.RouteID,
					Provider:        m.Provider,
					ProviderModelID: m.ProviderModelID,
					ContextWindow:   m.ContextWindow,
					Pricing:         pricing,
				}
				if meta.ProviderModelID == "" {
					meta.ProviderModelID = m.Key
				}
				if m.RouteKind == protocol.RouteKindMagpie {
					meta.BaseURL = magpieBaseURL
					return turn.RouteInfo{RouteKind: protocol.RouteKindMagpie, Meta: meta}
				}
				if m.RouteKind == protocol.RouteKindOfficial {
					meta.BaseURL = s.officialGatewayBaseURL()
					return turn.RouteInfo{RouteKind: protocol.RouteKindOfficial, Meta: meta}
				}
				if provider.SubscriptionRouteProvider(m.RouteID) != "" {
					// The CLI's own login on the device (OAuth or an API key it holds): never a
					// saved provider, so never "missing API key" (TON-144).
					return turn.RouteInfo{RouteKind: protocol.RouteKindSubscription, Meta: meta}
				}
				if m.RouteKind == protocol.RouteKindBYOK {
					if s.db != nil {
						if cfg, err := s.db.GetProviderConfig(ctx, m.RouteID); err == nil && cfg.Enabled && !cfg.Discovered && cfg.WorkspaceID == workspaceID &&
							!personalOfOther(cfg, userID) {
							meta.BaseURL = cfg.BaseURL
							meta.APIKey = cfg.APIKey
							meta.WireAPI = cfg.WireAPI
							meta.Headers = cfg.Headers
						}
					}
					return turn.RouteInfo{RouteKind: protocol.RouteKindBYOK, Meta: meta}
				}
				return turn.RouteInfo{RouteKind: m.RouteKind, Meta: meta}
			}
		}

		if routeID == "magpie" && !disabled["magpie"] && magpieBaseURL != "" {
			return turn.RouteInfo{
				RouteKind: protocol.RouteKindMagpie,
				Meta: harness.RouteMeta{
					RouteID:         "magpie",
					BaseURL:         magpieBaseURL,
					ProviderModelID: modelKey,
					Pricing:         provider.PricingForModelKey(modelKey),
				},
			}
		}
	}
	if routeID == "magpie" {
		// No reachable Magpie for this user (device offline, gateway stopped): an empty Magpie
		// route, which preflight turns into magpie_unavailable. Never a subscription (TON-144).
		return turn.RouteInfo{RouteKind: protocol.RouteKindMagpie, Meta: harness.RouteMeta{RouteID: "magpie", ProviderModelID: modelKey}}
	}

	if routeID == provider.OfficialRouteID {
		return turn.RouteInfo{
			RouteKind: protocol.RouteKindOfficial,
			Meta: harness.RouteMeta{
				RouteID:         provider.OfficialRouteID,
				BaseURL:         s.officialGatewayBaseURL(),
				ProviderModelID: strings.TrimPrefix(modelKey, provider.OfficialRouteID+"/"),
			},
		}
	}

	// 2. Check persisted BYOK provider_configs directly (strictly scoped to workspace & owner).
	if routeID != "" && s.db != nil {
		if cfg, err := s.db.GetProviderConfig(ctx, routeID); err == nil && cfg.Enabled && !cfg.Discovered && cfg.WorkspaceID == workspaceID &&
			!personalOfOther(cfg, userID) {
			rk := cfg.RouteKind
			if rk == "" {
				rk = protocol.RouteKindBYOK
			}
			return turn.RouteInfo{
				RouteKind: rk,
				Meta: harness.RouteMeta{
					RouteID:         cfg.ID,
					BaseURL:         cfg.BaseURL,
					APIKey:          cfg.APIKey,
					Provider:        cfg.Kind,
					ProviderModelID: modelKey,
					WireAPI:         cfg.WireAPI,
					Headers:         cfg.Headers,
				},
			}
		}
	}

	return turn.RouteInfo{
		RouteKind: protocol.RouteKindSubscription,
		Meta: harness.RouteMeta{
			RouteID:         routeID,
			ProviderModelID: modelKey,
			Pricing:         provider.PricingForModelKey(modelKey),
		},
	}
}

// foreignPersonalRoute reports routeID as withheld when it is a personal provider of this
// workspace owned by someone other than userID (or by anyone, for a caller with no user).
func (s *Server) foreignPersonalRoute(ctx context.Context, workspaceID, userID, routeID string) (turn.RouteInfo, bool) {
	routeID = strings.TrimSpace(routeID)
	if routeID == "" || s.db == nil || isDiscoveredRouteID(routeID) || routeID == provider.OfficialRouteID {
		return turn.RouteInfo{}, false
	}
	cfg, err := s.db.GetProviderConfig(ctx, routeID)
	if err != nil || cfg.WorkspaceID != workspaceID || !personalOfOther(cfg, userID) {
		return turn.RouteInfo{}, false
	}
	return turn.ForeignPersonalRoute(routeID), true
}

// personalOfOther: cfg is a personal provider that userID does not own.
func personalOfOther(cfg protocol.ProviderConfig, userID string) bool {
	owner := strings.TrimSpace(cfg.OwnerUserID)
	return cfg.Scope == "personal" && owner != "" && owner != strings.TrimSpace(userID)
}

// routeAvailabilityForTurn fails a turn fast when its model's route can't run for the owner:
// the catalog marks such entries Unavailable (a hint pickers never show), so the turn gets a
// classified error with a fix action instead of a hung or raw harness failure.
func (s *Server) routeAvailabilityForTurn(ctx context.Context, in turn.RoutePreflightInput) *turn.RouteError {
	routeID := strings.TrimSpace(in.RouteID)
	if routeID == "" {
		routeID = strings.TrimSpace(in.Route.Meta.RouteID)
	}
	isSubscription := strings.HasPrefix(routeID, "subscription:")
	if in.Route.RouteKind == protocol.RouteKindOfficial || routeID == provider.OfficialRouteID {
		if s.officialOff() {
			return officialOffRouteError()
		}
		if s.modelGateway != nil {
			m, known := provider.LookupOfficialModel(strings.TrimPrefix(in.ModelKey, provider.OfficialRouteID+"/"))
			if s.modelGateway.RemoteOfficialConfigured() {
				// Official runs only on operator supply the caller's tier may use.
				allowed, ok := s.modelGateway.RemoteModelsFor(ctx, in.WorkspaceID, in.UserID)
				if !ok || !known || !allowed[m.ID] {
					return turn.OfficialUnavailable("")
				}
				return nil
			}
			maker := ""
			if known {
				maker = m.Maker
			}
			if ok, reason := s.modelGateway.OfficialStatus(maker); !ok {
				return turn.OfficialUnavailable(reason)
			}
		}
		return nil
	}
	if !isSubscription {
		return nil
	}
	// A subscription runs on the owner's web sign-in, or on a CLI login on their own computer.
	provKey := provider.NormalizeProviderKey(routeID)
	if s.subscriptions != nil && in.UserID != "" && s.subscriptions.HasConnection(ctx, in.UserID, provKey) {
		return nil
	}
	// Discovery below probes the caller's own computer. A turn on a cloud machine, docker or SSH
	// target may be logged in there even when that computer is offline or not logged in, so only
	// gate turns that run on the caller's computer; elsewhere the harness reports a missing login.
	if !in.TargetIsLocal {
		return nil
	}
	// Probe the computer the turn runs on (its CLI login), not just any of the caller's devices.
	disc := s.getOrDiscoverForCaller(ctx, in.WorkspaceID, in.UserID, in.NodeID, "", false)
	if disc == nil {
		return nil
	}
	for _, m := range disc.Models {
		if m.RouteID == routeID && m.Key == in.ModelKey {
			label := turn.SubscriptionLabel(in.Harness, routeID)
			switch {
			case m.SignedOut:
				return turn.SubscriptionSignedOut(label, in.TargetName)
			case m.Unavailable:
				return turn.SubscriptionNotConnected(label)
			}
			return nil
		}
	}
	return nil
}

// officialGatewayBaseURL is the official gateway as reached from this server's host
// (TON618_PUBLIC_URL, else the listen address); the coordinator rewrites it per target.
func (s *Server) officialGatewayBaseURL() string {
	return ServerBaseURL(s.cfg) + "/gateway/official"
}

// ServerBaseURL is the base URL clients on this host use to reach the server:
// TON618_PUBLIC_URL, else the listen address with wildcard hosts as 127.0.0.1.
func ServerBaseURL(cfg config.Config) string {
	if pub := strings.TrimRight(strings.TrimSpace(cfg.PublicURL), "/"); pub != "" {
		return pub
	}
	host, port, err := net.SplitHostPort(strings.TrimSpace(cfg.Addr))
	if err != nil {
		return "http://127.0.0.1:8618"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

// Router builds the complete chi.Router for REST API, WebSockets, and optional SPA static serving.
func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	// W4: remember the TCP peer before RealIP trusts forwarding headers (loopback checks).
	r.Use(auth.CapturePeer)
	r.Use(middleware.RealIP)
	// INF-5: HSTS, nosniff, Referrer-Policy, no framing; report-only CSP on HTML. Outside the
	// recoverer, so a panic's 500 carries them too.
	r.Use(securityHeaders(strings.HasPrefix(strings.ToLower(s.cfg.PublicURL), "https://")))
	r.Use(middleware.Recoverer)
	r.Use(config.CORSHandler(s.cfg.PublicURL, s.cfg.AllowedOrigins))

	// WebSocket endpoints. /ws/nodes authenticates daemons on their register frame
	// (NodeAuthenticator); the client sockets need a principal like /api (W11).
	if s.nodeHub != nil {
		s.nodeHub.Mount(r)
	}
	if s.realtimeHub != nil {
		r.Group(func(ws chi.Router) {
			ws.Use(s.wsAuthMiddleware)
			s.realtimeHub.Mount(ws)
		})
	}
	// Interactive cloud sandbox WebSockets (TON-224 Shell, TON-225 Desktop), authenticated
	// through wsAuthMiddleware with Origin checks and periodic credential revalidation.
	r.Group(func(ws chi.Router) {
		ws.Use(s.wsAuthMiddleware)
		s.mountCloudWSRoutes(ws)
	})

	// W4: metered model gateway (`/gateway/official/*`, `/gateway/r/{routeId}/*`), next to
	// the relay (more specific routes win in chi).
	if s.modelGateway != nil {
		s.modelGateway.Mount(r)
	}
	if s.browserHost != nil {
		s.browserHost.Mount(r)
	}

	// Gateway Relay endpoints (`/gateway/v1/*`)
	if s.gateway != nil {
		r.Mount("/gateway", s.gateway)
	} else {
		r.HandleFunc("/gateway/*", func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error":   "daemon_offline",
				"message": "Local daemon is disconnected; relay unavailable",
			})
		})
	}

	// REST API routes matching packages/core/api/client.ts 1:1
	r.Route("/api", func(api chi.Router) {
		// W4: resolve the caller of every request; scopes, roles, rate limits.
		api.Use(s.authMiddleware)
		api.Get("/health", s.handleHealth)
		api.Post("/server/reload", s.handleReload)
		api.Get("/bootstrap", s.handleBootstrap)
		api.Get("/desktop/download", s.handleDesktopDownload)
		api.Get("/daemon/release", s.handleDaemonRelease)
		api.Get("/updates", s.handleGetUpdates)
		api.Post("/updates/check", s.handleCheckUpdates)

		// Nodes & Gateway Relay
		api.Get("/nodes", s.handleListNodes)
		api.Get("/gateway/status", s.handleGatewayStatus)

		// Background Jobs
		api.Get("/jobs", s.handleListJobs)

		// Providers
		api.Get("/providers", s.handleListProviders)
		api.Post("/providers", s.handleCreateProvider)
		api.Patch("/providers/{id}", s.handleUpdateProvider)
		api.Delete("/providers/{id}", s.handleDeleteProvider)
		api.Post("/providers/probe", s.handleProbeProvider)
		api.Post("/providers/discover", s.handleDiscoverProviders)
		api.Post("/providers/{id}/refresh", s.handleRefreshProvider)
		api.Post("/providers/{id}/disconnect", s.handleDisconnectProvider)
		api.Post("/providers/{id}/reconnect", s.handleReconnectProvider)

		// Models, Quotas & Usage Analytics
		api.Get("/models", s.handleListModels)
		api.Get("/model-connections", s.handleListModelConnections)
		api.Post("/model-connections/claude", s.handleConnectClaude)
		api.Post("/model-connections/codex/device", s.handleStartCodexDevice)
		api.Get("/model-connections/codex/device/{sessionId}", s.handleGetCodexDevice)
		api.Delete("/model-connections/codex/device/{sessionId}", s.handleCancelCodexDevice)
		api.Delete("/model-connections/{id}", s.handleDeleteModelConnection)
		api.Get("/quotas", s.handleListQuotas)
		api.Post("/quotas/probe", s.handleProbeQuotas)
		api.Get("/usage", s.handleGetUsage)
		api.Get("/usage/summary", s.handleGetUsageSummary)

		// Execution Targets
		api.Get("/targets", s.handleListTargets)
		api.Post("/targets", s.handleCreateTarget)
		api.Get("/targets/discover/docker", s.handleDiscoverDocker)
		// Someone else's personal device target is 404 on every /targets/{id} route (TON-89).
		api.Group(func(ta chi.Router) {
			ta.Use(s.requireUsableTarget)
			ta.Patch("/targets/{id}", s.handleUpdateTarget)
			ta.Delete("/targets/{id}", s.handleDeleteTarget)
			ta.Post("/targets/{id}/probe", s.handleProbeTarget)
			ta.Post("/targets/{id}/enable-bypass-permissions", s.handleEnableTargetBypassPermissions)
			ta.Post("/targets/{id}/harnesses/{harness}/install", s.handleInstallTargetHarness)
			ta.Post("/targets/{id}/docker", s.handleDockerAction)
			ta.Get("/targets/{id}/files", s.handleListTargetFiles)
			ta.Get("/targets/{id}/file", s.handleGetTargetFile)
			ta.Get("/targets/{id}/skills", s.handleListTargetSkills)
			ta.Get("/targets/{id}/dirs", s.handleListTargetDirs)
			ta.Get("/targets/{id}/branches", s.handleListTargetBranches)
			ta.Post("/targets/{id}/branches", s.handleCreateTargetBranch)
			ta.Delete("/targets/{id}/branches", s.handleDeleteTargetBranch)
			ta.Get("/targets/{id}/git", s.handleGetTargetGit)
			ta.Get("/targets/{id}/head", s.handleGetTargetHead)
			ta.Get("/targets/{id}/worktrees", s.handleListTargetWorktrees)
			ta.Post("/targets/{id}/worktrees", s.handleCreateTargetWorktree)
			ta.Delete("/targets/{id}/worktrees", s.handleRemoveTargetWorktree)
		})

		// Devices & pairing (W1): paired computers and docker pool hosts.
		api.Post("/devices/pair/start", s.handlePairStart)
		api.Post("/devices/pair/poll", s.handlePairPoll)
		api.Post("/devices/setup-keys", s.handleCreateSetupKey)
		api.Get("/devices/pairings", s.handleListPairings)
		api.Post("/devices/pairings/{id}/approve", s.handleApprovePairing)
		api.Post("/devices/pairings/{id}/reject", s.handleRejectPairing)
		api.Get("/devices", s.handleListDevices)
		api.Get("/devices/{nodeId}/facts", s.handleDeviceFacts)
		api.Patch("/devices/{nodeId}", s.handleUpdateDevice)
		api.Post("/devices/{nodeId}/update", s.handleDeviceUpdate)
		api.Delete("/devices/{nodeId}", s.handleRevokeDevice)
		s.mountSSHHostRoutes(api)

		// GitHub: the platform App first (server-side installation tokens), the `gh` CLI on a
		// device only as a fallback.
		api.Post("/github/pulls", s.handleCreateGitHubPull)
		api.Post("/github/pulls/{number}/merge", s.handleMergeGitHubPull)
		api.Patch("/github/pulls/{number}", s.handleUpdateGitHubPull)
		api.Get("/github/status", s.handleGitHubStatus)
		api.Get("/github/repos", s.handleListGitHubRepos)
		api.Get("/github/repos/{owner}/{repo}/branches", s.handleListGitHubRepoBranches)

		// Projects
		api.Get("/projects", s.handleListProjects)
		api.Post("/projects", s.handleCreateProject)
		api.Get("/projects/{id}", s.handleGetProject)
		api.Get("/projects/{id}/overview", s.handleGetProjectOverview)
		api.Get("/projects/{id}/file", s.handleGetProjectFile)
		api.Get("/projects/{id}/files", s.handleListProjectFiles)
		api.Get("/projects/{id}/prs", s.handleListProjectPRs)
		api.Get("/projects/{id}/github-issues", s.handleListProjectGitHubIssues)
		api.Patch("/projects/{id}", s.handleUpdateProject)
		api.Delete("/projects/{id}", s.handleDeleteProject)
		api.Post("/projects/{id}/locations", s.handleAddProjectLocation)
		api.Delete("/projects/{id}/locations/{targetId}", s.handleRemoveProjectLocation)
		api.Get("/projects/{id}/folders", s.handleListProjectFolders)
		api.Post("/projects/{id}/folders", s.handleAddProjectFolders)
		api.Delete("/projects/{id}/folders/{folderId}", s.handleRemoveProjectFolder)
		api.Post("/projects/{id}/folders/{folderId}/primary", s.handleSetPrimaryProjectFolder)
		api.Put("/projects/{id}/folders/{folderId}/paths/{targetId}", s.handlePutProjectFolderPath)
		api.Delete("/projects/{id}/folders/{folderId}/paths/{targetId}", s.handleDeleteProjectFolderPath)

		// Issues (native issue tracker, sub-issues, links, comments, asks & GitHub import)
		s.mountIssueRoutes(api)

		// Automations (scheduled runs) and durable wake-ups (TON-168)
		s.mountAutomationRoutes(api)

		// Flows (a captain's drawn plan per request: steps linked to issues and crew)
		api.Get("/flows", s.handleListFlows)
		api.Post("/flows", s.handleCreateFlow)
		api.Get("/flows/{id}", s.handleGetFlow)
		api.Get("/flows/{id}/events", s.handleListFlowEvents)
		api.Patch("/flows/{id}", s.handleUpdateFlow)
		api.Delete("/flows/{id}", s.handleDeleteFlow)
		api.Put("/flows/{id}/spec", s.handleApplyFlowSpec)
		api.Post("/flows/{id}/steps", s.handleAddFlowStep)
		api.Patch("/flows/{id}/steps/{key}", s.handleUpdateFlowStep)
		api.Delete("/flows/{id}/steps/{key}", s.handleRemoveFlowStep)
		api.Post("/flows/{id}/proposals", s.handleCreateFlowProposal)
		api.Post("/flows/{id}/proposals/{pid}/accept", s.handleDecideFlowProposal(true))
		api.Post("/flows/{id}/proposals/{pid}/decline", s.handleDecideFlowProposal(false))

		// Outcomes (a captain's measurable goal: readings, budget, task plan, decisions)
		api.Get("/outcomes", s.handleListOutcomes)
		api.Post("/outcomes", s.handleCreateOutcome)
		api.Get("/outcomes/{id}", s.handleGetOutcome)
		api.Patch("/outcomes/{id}", s.handleUpdateOutcome)
		api.Delete("/outcomes/{id}", s.handleDeleteOutcome)
		api.Post("/outcomes/{id}/approve", s.handleApproveOutcome)
		api.Post("/outcomes/{id}/track", s.handleOutcomeAction("track"))
		api.Post("/outcomes/{id}/dismiss", s.handleOutcomeAction("dismiss"))
		api.Post("/outcomes/{id}/pause", s.handleOutcomeAction("pause"))
		api.Post("/outcomes/{id}/resume", s.handleOutcomeAction("resume"))
		api.Post("/outcomes/{id}/stop", s.handleOutcomeAction("stop"))
		api.Post("/outcomes/{id}/complete", s.handleCompleteOutcome)
		api.Put("/outcomes/{id}/tasks", s.handleSetOutcomeTasks)
		api.Post("/outcomes/{id}/readings", s.handleRecordOutcomeReading)
		api.Patch("/outcomes/{id}/readings/{rid}", s.handleEditOutcomeReading(false))
		api.Delete("/outcomes/{id}/readings/{rid}", s.handleEditOutcomeReading(true))
		api.Post("/outcomes/{id}/budget/request", s.handleRequestOutcomeBudget)
		api.Post("/outcomes/{id}/budget/decide", s.handleDecideOutcomeBudget)
		api.Post("/outcomes/{id}/links", s.handleLinkOutcome)
		api.Get("/outcomes/{id}/requests/{rid}", s.handleGetOutcomeRequest)
		// Captains & Fleet Supervision
		// Workstreams (TON-228): team captains.
		api.Get("/workstreams", s.handleListWorkstreams)
		api.Post("/workstreams", s.handleCreateWorkstream)
		api.Get("/workstreams/{id}", s.handleGetWorkstream)
		api.Patch("/workstreams/{id}", s.handleUpdateWorkstream)
		api.Put("/workstreams/{id}/members", s.handleSetWorkstreamMembers)
		api.Delete("/workstreams/{id}/members/me", s.handleLeaveWorkstream)
		api.Get("/workstreams/{id}/chat-binding", s.handleGetWorkstreamChatBinding)
		api.Put("/workstreams/{id}/chat-binding", s.handlePutWorkstreamChatBinding)
		api.Delete("/workstreams/{id}/chat-binding", s.handleDeleteWorkstreamChatBinding)
		api.Delete("/threads/{id}/queue/{queuedId}", s.handleWithdrawQueued)
		api.Get("/captains", s.handleListCaptains)
		api.Post("/captains", s.handleCreateCaptain)
		api.Patch("/captains/{id}", s.handleUpdateCaptain)
		api.Get("/captains/{id}/crew", s.handleListCaptainCrew)
		api.Post("/captains/{id}/crew", s.handleRecruitCaptainCrew)
		api.Delete("/captains/{id}/crew/{threadId}", s.handleReleaseCaptainCrew)
		api.Get("/captains/{id}/prs", s.handleGetBotPRs)
		api.Get("/fleet/summary", s.handleFleetSummary)

		// Bots (Captains with a home folder; /api/captains stays as an alias)
		api.Get("/bots", s.handleListCaptains)
		api.Post("/bots", s.handleCreateCaptain)
		api.Get("/bots/{id}", s.handleGetBot)
		api.Get("/captains/{id}", s.handleGetBot)
		api.Patch("/bots/{id}", s.handleUpdateCaptain)
		api.Delete("/bots/{id}", s.handleDeleteBot)
		api.Get("/bots/{id}/crew", s.handleListCaptainCrew)
		api.Post("/bots/{id}/crew", s.handleRecruitCaptainCrew)
		api.Delete("/bots/{id}/crew/{threadId}", s.handleReleaseCaptainCrew)
		api.Get("/bots/{id}/soul", s.handleGetBotSoul)
		api.Put("/bots/{id}/soul", s.handlePutBotSoul)
		api.Get("/bots/{id}/memory", s.handleGetBotMemory)
		api.Post("/bots/{id}/memory", s.handleAddBotMemory)
		// Captain & Workstream structured Memory (TON-245)
		api.Get("/captains/{id}/memory", s.handleListCaptainMemory)
		api.Post("/captains/{id}/memory", s.handleCreateCaptainMemory)
		api.Get("/captains/{id}/memory/{entryId}", s.handleGetCaptainMemoryEntry)
		api.Patch("/captains/{id}/memory/{entryId}", s.handleUpdateCaptainMemory)
		api.Delete("/captains/{id}/memory/{entryId}", s.handleDeleteCaptainMemory)
		api.Get("/bots/{id}/memory/{entryId}", s.handleGetCaptainMemoryEntry)
		api.Patch("/bots/{id}/memory/{entryId}", s.handleUpdateCaptainMemory)
		api.Delete("/bots/{id}/memory/{entryId}", s.handleDeleteCaptainMemory)
		api.Get("/bots/{id}/files", s.handleListBotFiles)
		api.Get("/bots/{id}/file", s.handleGetBotFile)
		api.Put("/bots/{id}/file", s.handlePutBotFile)
		api.Get("/bots/{id}/prs", s.handleGetBotPRs)
		api.Get("/bots/{id}/integrations", s.handleGetBotIntegrations)
		api.Get("/bots/{id}/stack", s.handleGetBotStack)

		// Composer Attachment Uploads (blobstore-backed streaming uploads up to 100 MB)
		api.Post("/attachments/upload", s.handleUploadAttachment)
		api.Get("/attachments/{id}", s.handleGetUploadedAttachment)
		api.Head("/attachments/{id}", s.handleGetUploadedAttachment)
		api.Delete("/attachments/{id}", s.handleDeleteUploadedAttachment)

		// Captain Drive (TON-222): workspace-scoped, captain-owned shared artifact storage
		api.Get("/drive/{captainId}/summary", s.handleGetDriveSummary)
		api.Get("/drive/{captainId}/entries", s.handleListDriveEntries)
		api.Get("/drive/{captainId}/stat", s.handleStatDriveEntry)
		api.Get("/drive/{captainId}/versions", s.handleListDriveVersions)
		api.Get("/drive/{captainId}/files/*", s.handleGetDriveFile)
		api.Head("/drive/{captainId}/files/*", s.handleGetDriveFile)
		api.Put("/drive/{captainId}/files/*", s.handlePutDriveFile)
		api.Delete("/drive/{captainId}/files/*", s.handleDeleteDriveEntry)
		api.Delete("/drive/{captainId}/files", s.handleDeleteDriveEntry)
		api.Post("/drive/{captainId}/upload", s.handleUploadDriveFile)
		api.Post("/drive/{captainId}/folders", s.handleCreateDriveFolder)
		api.Post("/drive/{captainId}/move", s.handleMoveDriveEntry)
		api.Post("/drive/{captainId}/restore", s.handleRestoreDriveVersion)

		// Threads & Turns
		api.Get("/threads", s.handleListThreads)
		api.Post("/threads", s.handleCreateThread)
		api.Get("/threads/{id}", s.handleGetThread)
		api.Get("/threads/{id}/history", s.handleGetThreadHistory)
		api.Get("/threads/{id}/attachments/{attachmentId}", s.handleGetThreadAttachment)
		api.Head("/threads/{id}/attachments/{attachmentId}", s.handleGetThreadAttachment)
		api.Get("/threads/{id}/context", s.handleGetThreadContext)
		api.Get("/threads/{id}/activity", s.handleGetThreadActivity)
		api.Get("/threads/{id}/related", s.handleGetRelatedThreads)
		api.Get("/threads/{id}/image", s.handleGetThreadImage)
		api.Get("/threads/{id}/git", s.handleGetThreadGit)
		api.Get("/threads/{id}/prs", s.handleGetThreadPRs)
		api.Post("/threads/{id}/worktree", s.handleSetThreadWorktree)
		api.Patch("/threads/{id}", s.handleUpdateThread)
		api.Post("/threads/{id}/read", s.handleMarkThreadRead)
		api.Post("/threads/{id}/unread", s.handleMarkThreadUnread)
		api.Delete("/threads/{id}", s.handleDeleteThread)
		api.Post("/threads/{id}/turns", s.handleSendTurn)
		api.Post("/threads/{id}/messages", s.handleSendThreadMessage)
		api.Get("/threads/{id}/turns/{turnId}/reactions", s.handleListTurnReactions)
		api.Put("/threads/{id}/turns/{turnId}/reactions", s.handleSetTurnReaction)
		api.Post("/threads/{id}/turns/{turnId}/edit", s.handleEditTurn)
		api.Post("/threads/{id}/turns/{turnId}/rewind", s.handleRewindTurn)
		api.Post("/threads/{id}/cancel", s.handleCancelTurn)
		api.Post("/threads/{id}/checkout/retry", s.handleRetryCheckout)
		api.Post("/threads/{id}/steer", s.handleSteerTurn)
		api.Delete("/threads/{id}/steers/{steerId}", s.handleCancelSteer)
		api.Get("/threads/{id}/side-threads", s.handleListSideThreads)
		api.Post("/threads/{id}/side-threads", s.handleCreateSideThread)
		api.Post("/threads/{id}/btw", s.handleAskBtw)
		api.Delete("/threads/{id}/btw", s.handleClearBtw)
		api.Delete("/threads/{id}/btw/{btwId}", s.handleDeleteBtw)
		api.Post("/threads/{id}/compact", s.handleCompactThread)
		api.Post("/threads/{id}/plans/{planId}/decide", s.handleDecidePlan)
		api.Post("/threads/{id}/approvals/{approvalId}/decide", s.handleDecideApproval)
		api.Post("/threads/{id}/questions/{questionId}/answer", s.handleAnswerQuestion)
		api.Post("/threads/{id}/tasks/{taskId}/stop", s.handleStopTask)
		api.Post("/threads/{id}/tasks/{taskId}/resume", s.handleResumeTask)

		// Preferences & MCP Servers
		api.Get("/preferences", s.handleGetPreferences)
		api.Patch("/preferences", s.handleUpdatePreferences)
		api.Get("/mcp-servers", s.handleListMCPServers)
		api.Post("/mcp-servers", s.handleCreateMCPServer)
		api.Delete("/mcp-servers/{id}", s.handleDeleteMCPServer)

		// Billing (W5)
		api.Get("/billing/plans", s.handleListBillingPlans)
		api.Get("/billing/account", s.handleGetBillingAccount)
		api.Get("/billing/ledger", s.handleListBillingLedger)
		api.Get("/billing/usage", s.handleGetBillingUsage)
		// Manual credit/plan grants (no payment) are operator-only: /api/admin/billing/* in
		// mountAdminRoutes. Workspace admins fund through /api/billing/checkout/* (Stripe).

		// Permission connectors & grants (W5)
		api.Get("/permissions/connectors", s.handleListPermissionConnectors)
		api.Post("/permissions/connectors/{id}/discover", s.handleDiscoverPermissionConnector)
		api.Get("/grants", s.handleListGrants)
		api.Post("/grants", s.handleCreateGrant)
		api.Post("/grants/check", s.handleCheckGrant)
		api.Delete("/grants/{id}", s.handleDeleteGrant)
		// W6: Admin observability (/api/admin/*)
		s.mountAdminRoutes(api)
		// W14: GitHub App, GitHub sign-in, users
		s.mountGitHubAppRoutes(api)
		// Settings → Integrations: GitHub connect/install, repos, webhooks
		s.mountIntegrationRoutes(api)
		// Productization: Email OTP, Google OAuth, Desktop/CLI auth, workspaces, invitations, skills, Stripe
		s.mountProductAuthRoutes(api)
		// W3: Environments & prebuilds
		s.mountEnvironmentRoutes(api)
		// W2: Cloud machines
		s.mountMachineRoutes(api)
		// TON-203: Cloud sandboxes
		s.mountCloudRoutes(api)
		// Developer mock sign-in (TON618_DEV_AUTH=1 only; see handlers_dev_auth.go)
		if s.devAuth {
			s.mountDevAuthRoutes(api)
		}

		// Auth & API keys (W4)
		api.Get("/auth/whoami", s.handleWhoAmI)
		api.Get("/api-keys", s.handleListAPIKeys)
		api.Post("/api-keys", s.handleCreateAPIKey)
		api.Delete("/api-keys/{id}", s.handleRevokeAPIKey)
		// Connectors (Lark, GitHub) routing external conversations into bots
		api.Get("/connectors", s.handleListConnectors)
		api.Post("/connectors", s.handleCreateConnector)
		api.Get("/connectors/conversations", s.handleListExternalConversations)
		api.Post("/connectors/conversations/{id}/reply", s.handleReplyExternalConversation)
		api.Get("/connectors/conversations/{id}/detail", s.handleGetConversationDetail)
		api.Patch("/connectors/conversations/{id}", s.handleUpdateConversation)
		api.Post("/connectors/lark/register", s.handleBeginLarkRegistration)
		api.Get("/connectors/lark/register/{sessionId}", s.handleGetLarkRegistration)
		api.Delete("/connectors/lark/register/{sessionId}", s.handleCancelLarkRegistration)
		api.Get("/connectors/lark/bind/{token}", s.handleGetLarkBind)
		api.Post("/connectors/lark/bind/{token}", s.handleConfirmLarkBind)
		api.Post("/connectors/lark/bind/{token}/verify", s.handleStartLarkBindVerify)
		api.Post("/connectors/lark/bind/{token}/verify/{id}", s.handlePollLarkBindVerify)
		api.Post("/connectors/lark/bind/{token}/verify/{id}/confirm", s.handleConfirmLarkBindVerify)
		api.Get("/connectors/lark/linked-accounts", s.handleListMyLinkedAccounts)
		api.Delete("/connectors/lark/linked-accounts/{id}", s.handleUnlinkMyLinkedAccount)
		api.Get("/connectors/conversations/{id}/files/{key}", s.handleGetConversationFile)
		api.Get("/connectors/{id}/identities", s.handleListConnectorIdentities)
		api.Delete("/connectors/{id}/identities/{identityId}", s.handleDeleteConnectorIdentity)
		api.Get("/connectors/{id}/groups", s.handleListConnectorGroups)
		api.Get("/connectors/{id}", s.handleGetConnector)
		api.Patch("/connectors/{id}", s.handleUpdateConnector)
		api.Delete("/connectors/{id}", s.handleDeleteConnector)
		api.Post("/connectors/{id}/test", s.handleTestConnector)
		// Desktop browser (runs in the ton618 desktop app; driven by `ton browser ...`)
		api.Get("/browser/status", s.handleBrowserStatus)
		api.Get("/browser/tabs", s.handleListBrowserTabs)
		api.Post("/browser/tabs", s.handleOpenBrowserTab)
		api.Post("/browser/tabs/{id}/exec", s.handleExecBrowserTab)
		api.Delete("/browser/tabs/{id}", s.handleCloseBrowserTab)
	})

	// Desktop and daemon downloads of this server (TON-190).
	r.Get("/install.sh", s.handleInstallScript)
	if strings.TrimSpace(s.cfg.DownloadsDir) != "" {
		r.Handle("/downloads", s.downloadsHandler())
		r.Handle("/downloads/*", s.downloadsHandler())
	}

	// Optional static SPA bundle serving (single-port production/Docker mode).
	if webDist := strings.TrimSpace(s.cfg.WebDist); webDist != "" {
		r.NotFound(spaHandler(webDist).ServeHTTP)
	}

	return r
}

func spaHandler(distDir string) http.Handler {
	absDist, err := filepath.Abs(distDir)
	if err != nil {
		absDist = distDir
	}
	fileServer := http.FileServer(http.Dir(absDist))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/ws/") || strings.HasPrefix(r.URL.Path, "/gateway/") || r.URL.Path == "/gateway" {
			writeError(w, http.StatusNotFound, "not_found", "endpoint not found")
			return
		}
		cleanPath := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if cleanPath != "" {
			fullPath := filepath.Join(absDist, filepath.FromSlash(cleanPath))
			if info, err := os.Stat(fullPath); err == nil && !info.IsDir() {
				// Vite writes content-hashed bundles under assets/: a new build means new
				// names, so the browser keeps them for a year. Everything else (favicon,
				// index.html) keeps its name across builds and is revalidated.
				if strings.HasPrefix(cleanPath, "assets/") {
					w.Header().Set("Cache-Control", cacheImmutablePublic)
				} else {
					w.Header().Set("Cache-Control", cacheRevalidate)
				}
				fileServer.ServeHTTP(w, r)
				return
			}
		}
		indexPath := filepath.Join(absDist, "index.html")
		if _, err := os.Stat(indexPath); errors.Is(err, fs.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		// The app shell names the current hashed bundles; it must never outlive a deploy.
		w.Header().Set("Cache-Control", cacheRevalidate)
		http.ServeFile(w, r, indexPath)
	})
}

// --- JSON response & decoding helpers ---

func writeJSON(w http.ResponseWriter, status int, v any) {
	h := w.Header()
	// An error body (4xx/5xx, including auth failures) is never stored, and a handler that
	// failed after setting cache validators (attachments, images) must not leave them behind.
	if status >= http.StatusBadRequest {
		forbidCaching(h)
		h.Del("Content-Disposition")
		h.Del("Content-Length")
	}
	h.Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"code":    code,
		"error":   msg,
		"message": msg,
	})
}

func decodeJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return nil
	}
	// Allow up to 150 MiB JSON bodies to accommodate up to 10 base64-encoded 10 MB image attachments.
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 150<<20))
	if err := dec.Decode(dst); err != nil {
		// Only a genuinely empty body means "no input". A truncated payload fails with
		// io.ErrUnexpectedEOF and must be a 400, not silently decode to a half-filled struct.
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	return nil
}

func handleDBError(w http.ResponseWriter, err error, notFoundMsg string) {
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", notFoundMsg)
		return
	}
	if errors.Is(err, db.ErrConflict) {
		writeError(w, http.StatusConflict, "conflict", "this changed at the same time somewhere else; reload and try again")
		return
	}
	logInternalError(nil, "internal_error", err)
	writeError(w, http.StatusInternalServerError, "internal_error", "something went wrong on our side; try again")
}

// resolveNodeRuntime returns the node for an explicit nodeID (query params such as
// ?nodeId=): empty means the default node, an unknown id is unavailable (never a fallback).
// It does no access check: request handlers use resolveCallerNode.
func (s *Server) resolveNodeRuntime(nodeID string) (node.NodeRuntime, bool) {
	rt, err := node.ResolveNode(s.nodeLookup(), nodeID)
	return rt, err == nil
}

// callerMayUseNode reports whether the request's caller may point a target at (or otherwise
// run on) node nodeID. Local mode: the embedded node and any unpersisted node pass, as before.
func (s *Server) callerMayUseNode(r *http.Request, nodeID string) bool {
	return s.nodeUsableBy(r.Context(), auth.FromContext(r.Context()), nodeID)
}

// resolveCallerNode is resolveNodeRuntime for a user request (TON-114): the node must be one
// the caller may use (nodeVisibleTo: its workspace, and a personal device only its owner's).
// An empty id is the server's default node in local mode only; in jwt mode it is no node
// (the hub's default would be the first connected daemon of any tenant).
func (s *Server) resolveCallerNode(r *http.Request, nodeID string) (node.NodeRuntime, bool) {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		if s.cfg.AuthMode == "jwt" {
			return nil, false
		}
		return s.resolveNodeRuntime("")
	}
	if !s.callerMayUseNode(r, nodeID) {
		return nil, false
	}
	return s.resolveNodeRuntime(nodeID)
}

// nodeVisibleTo reports whether node nodeID is one the caller (workspaceID, userID) may probe:
// canAccessNode on its persisted row. Without a database (unit tests) every node passes; in
// local mode an unpersisted node (the embedded one) passes too.
func (s *Server) nodeVisibleTo(ctx context.Context, workspaceID, userID, nodeID string) bool {
	if s.db == nil {
		return true
	}
	n, err := s.db.GetNode(ctx, nodeID)
	if err != nil {
		return s.cfg.AuthMode != "jwt"
	}
	return s.canAccessNode(auth.Principal{WorkspaceID: workspaceID, UserID: userID}, n)
}

// resolveTargetNode returns the node hosting a persisted target. See node.ResolveTargetNode.
func (s *Server) resolveTargetNode(tgt protocol.ExecutionTarget) (node.NodeRuntime, bool) {
	rt, err := node.ResolveTargetNode(s.nodeLookup(), tgt)
	return rt, err == nil
}

func (s *Server) nodeLookup() node.NodeLookup {
	if s.nodeHub == nil {
		return nil
	}
	return s.nodeHub
}

func (s *Server) getOrDiscover(ctx context.Context, nodeID, targetID string, force bool) *provider.AggregatedDiscovery {
	return s.getOrDiscoverForCaller(ctx, s.workspaceID, "", nodeID, targetID, force)
}

func (s *Server) getOrDiscoverForCaller(ctx context.Context, workspaceID, userID, nodeID, targetID string, force bool) *provider.AggregatedDiscovery {
	const cacheTTL = 30 * time.Second
	if workspaceID == "" {
		workspaceID = s.workspaceID
	}
	if userID == "" && s.cfg.AuthMode != "jwt" {
		userID = s.userID
	}
	cacheKey := workspaceID + "|" + userID + "|" + nodeID + "|" + targetID
	if !force {
		s.discoveryMu.RLock()
		if entry, ok := s.discoveryCache[cacheKey]; ok && entry.disc != nil && time.Since(entry.at) < cacheTTL {
			s.discoveryMu.RUnlock()
			return entry.disc
		}
		s.discoveryMu.RUnlock()
	}

	if s.aggregator == nil {
		return nil
	}
	if force {
		s.aggregator.InvalidateCaches()
	}
	disabled := s.disconnectedProviderKeys(ctx, workspaceID, userID)
	// Resolve an eligible node for (workspaceID, userID):
	//   - In jwt multi-tenant mode, only probe the caller's own online personal desktop node
	//     (never another user's node or an unrelated embedded node).
	var rt node.NodeRuntime
	var ok bool
	if nodeID != "" {
		// TON-104: only probe a node the caller may see (its workspace; personal devices only
		// their owner's). Unknown or foreign nodes fall back to the server-side catalog.
		if s.nodeVisibleTo(ctx, workspaceID, userID, nodeID) {
			rt, ok = s.resolveNodeRuntime(nodeID)
		}
	} else if s.cfg.AuthMode == "jwt" && s.nodeHub != nil && s.db != nil {
		if dbNodes, err := s.db.ListNodes(ctx, workspaceID); err == nil {
			for _, n := range dbNodes {
				if n.Kind == "device" && n.OwnerUserID == userID {
					if candidate, online := s.nodeHub.GetNode(n.ID); online {
						rt, ok = candidate, true
						break
					}
				}
			}
		}
	} else {
		rt, ok = s.resolveNodeRuntime("")
	}
	if targetID == "" {
		targetID = db.DefaultLocalTargetID
	}

	// Discover from the eligible node (if any), plus workspace/personal BYOK & Official sources.
	var disc *provider.AggregatedDiscovery
	if ok && rt != nil {
		disc = s.aggregator.DiscoverAllFiltered(ctx, rt, targetID, disabled)
	} else if s.aggregator != nil {
		// No node: still list what the server itself serves (the Official catalog).
		disc = s.aggregator.DiscoverServerSide(ctx, targetID, disabled)
	} else {
		disc = &provider.AggregatedDiscovery{
			Providers: []protocol.DiscoveredProvider{},
			Models:    []protocol.ModelCatalogEntry{},
			Quotas:    []protocol.QuotaStatus{},
		}
	}
	// Filter any BYOK models/providers to only those belonging to (workspaceID, userID) so
	// Aggregator's workspace-default BYOK source never leaks across tenants or users.
	if s.db != nil && disc != nil {
		allowed := make(map[string]protocol.ProviderConfig)
		if cfgs, err := s.db.ListProviderConfigsForUser(ctx, workspaceID, userID); err == nil {
			for _, cfg := range cfgs {
				allowed[cfg.ID] = cfg
			}
		}
		filteredModels := make([]protocol.ModelCatalogEntry, 0, len(disc.Models))
		seenBYOK := make(map[string]bool)
		for _, m := range disc.Models {
			if m.RouteKind == protocol.RouteKindMagpie && disabled["magpie"] {
				continue
			}
			if strings.HasPrefix(m.RouteID, "subscription:") && disabled[provider.NormalizeProviderKey(m.RouteID)] {
				continue
			}
			if m.RouteKind == protocol.RouteKindBYOK {
				cfg, ok := allowed[m.RouteID]
				if !ok || !cfg.Enabled || cfg.Discovered {
					continue
				}
				seenBYOK[m.RouteID] = true
			}
			filteredModels = append(filteredModels, m)
		}
		// Append enabled workspace/personal BYOK models that Aggregator didn't include (multi-tenant workspace).
		for _, cfg := range allowed {
			if !cfg.Enabled || cfg.Discovered || seenBYOK[cfg.ID] {
				continue
			}
			for _, mid := range cfg.Models {
				if strings.TrimSpace(mid) == "" {
					continue
				}
				// One row builder for both paths (TON-148): efforts, context, harnesses by kind.
				filteredModels = append(filteredModels, provider.BYOKModelEntry(cfg, strings.TrimSpace(mid)))
			}
		}
		disc.Models = filteredModels
	}
	if disc != nil && !(ok && rt != nil) {
		// No paired computer ran discovery (a fresh hosted server, or the user's device is offline).
		disc.Models = s.withSubscriptionCatalog(ctx, userID, disc.Models, disabled)
	}
	if disc != nil {
		disc = s.officialForCaller(ctx, disc, workspaceID, userID)
		disc = s.webSignInForCaller(ctx, disc, userID)
		// Only Magpie is automatic: a CLI subscription found on a device runs only once this
		// user connected it (TON-144).
		cp := *disc
		cp.Models = markFoundSubscriptions(disc.Models, s.connectedSubscriptionKeys(ctx, workspaceID, userID))
		disc = &cp
	}

	s.discoveryMu.Lock()
	if s.discoveryCache == nil {
		s.discoveryCache = make(map[string]cachedDiscoveryEntry)
	}
	s.discoveryCache[cacheKey] = cachedDiscoveryEntry{disc: disc, at: time.Now()}
	s.discoveryMu.Unlock()
	return disc
}

// officialForCaller keeps only the Official models the caller has operator supply for when
// ton618-gateway serves Official: makers with no supply for the caller's tier are hidden (not
// listed disabled). The aggregated discovery is shared across callers, so this copies it.
func (s *Server) officialForCaller(ctx context.Context, disc *provider.AggregatedDiscovery, workspaceID, userID string) *provider.AggregatedDiscovery {
	if s.modelGateway == nil || !s.modelGateway.RemoteOfficialConfigured() {
		return disc
	}
	allowed, ok := s.modelGateway.RemoteModelsFor(ctx, workspaceID, userID)
	out := *disc
	out.Models = make([]protocol.ModelCatalogEntry, 0, len(disc.Models))
	for _, m := range disc.Models {
		if m.RouteKind == protocol.RouteKindOfficial {
			if !ok {
				// The gateway can't say right now: keep the entries, disabled, so a picked
				// thread still shows its model.
				m.Unavailable, m.UnavailableReason, m.Connect = true, "Official models are temporarily unavailable", ""
			} else if !allowed[strings.TrimPrefix(m.Key, provider.OfficialRouteID+"/")] {
				continue
			} else {
				m.Unavailable, m.UnavailableReason, m.Connect = false, "", ""
			}
		}
		out.Models = append(out.Models, m)
	}
	return &out
}

// webSignInForCaller clears the signed-out mark on subscription models the caller signed in to on
// the web: those turns carry the web sign-in, whatever the computer's CLI says. The aggregated
// discovery may be shared, so this copies it when it changes anything.
func (s *Server) webSignInForCaller(ctx context.Context, disc *provider.AggregatedDiscovery, userID string) *provider.AggregatedDiscovery {
	if disc == nil || s.subscriptions == nil || userID == "" {
		return disc
	}
	connected := map[string]bool{}
	var out *provider.AggregatedDiscovery
	for i, m := range disc.Models {
		if !m.SignedOut {
			continue
		}
		key := provider.NormalizeProviderKey(m.RouteID)
		ok, seen := connected[key]
		if !seen {
			ok = s.subscriptions.HasConnection(ctx, userID, key)
			connected[key] = ok
		}
		if !ok {
			continue
		}
		if out == nil {
			cp := *disc
			cp.Models = append([]protocol.ModelCatalogEntry(nil), disc.Models...)
			out = &cp
		}
		out.Models[i].SignedOut, out.Models[i].Unavailable = false, false
		out.Models[i].UnavailableReason, out.Models[i].Connect = "", ""
	}
	if out == nil {
		return disc
	}
	return out
}

func (s *Server) invalidateDiscoveryCache() {
	s.discoveryMu.Lock()
	s.discoveryCache = make(map[string]cachedDiscoveryEntry)
	s.discoveryMu.Unlock()
}

// withSubscriptionCatalog lists the Claude and Codex subscription models when no paired computer
// reported its CLIs (a fresh hosted server): they run on the user's web
// sign-in when there is one, and otherwise come back disabled with a Connect action, so the
// picker is never empty.
func (s *Server) withSubscriptionCatalog(ctx context.Context, userID string, models []protocol.ModelCatalogEntry, disabled map[string]bool) []protocol.ModelCatalogEntry {
	const notConnectedCode = provider.UnavailableNotConnected
	present := map[string]bool{}
	for _, m := range models {
		if strings.HasPrefix(m.RouteID, "subscription:") {
			present[m.RouteID] = true
		}
	}
	add := func(routeID, provider, reason string, entries []protocol.ModelCatalogEntry) {
		if present[routeID] || disabled[provider] {
			return
		}
		connected := s.subscriptions != nil && s.subscriptions.HasConnection(ctx, userID, provider)
		for _, e := range entries {
			if !connected {
				e.Unavailable, e.UnavailableReason, e.Connect = true, reason, provider
				e.UnavailableCode = notConnectedCode
			}
			models = append(models, e)
		}
	}
	add("subscription:claude", "claude", "Connect your Claude subscription", provider.BuiltinClaudeModels(protocol.RouteKindSubscription, "Claude Subscription"))
	add("subscription:codex", "codex", "Connect your Codex subscription", provider.BuiltinCodexModels(protocol.RouteKindSubscription, "Codex Subscription"))
	return models
}

// refuseForeignPersonalRoute writes 403 and returns false when routeID is another member's
// personal provider: a thread or turn may only pick the caller's own personal routes, and
// shared ones (TON-107).
func (s *Server) refuseForeignPersonalRoute(w http.ResponseWriter, r *http.Request, workspaceID, routeID string) bool {
	if st, code, msg := s.foreignPersonalRouteError(r.Context(), r, workspaceID, routeID); st != 0 {
		writeError(w, st, code, msg)
		return false
	}
	return true
}

// foreignPersonalRouteError is refuseForeignPersonalRoute as a value: status 0 when routeID is
// the caller's own or shared.
func (s *Server) foreignPersonalRouteError(ctx context.Context, r *http.Request, workspaceID, routeID string) (int, string, string) {
	if _, foreign := s.foreignPersonalRoute(ctx, workspaceID, s.callerUserID(r), routeID); foreign {
		return http.StatusForbidden, turn.ErrorCodePersonalRouteNotYours, "That model uses another member's personal API key. Pick one of your own models."
	}
	return 0, "", ""
}

// writeTurnBusy writes the 409 for a send or steer the live turn refused: turn_owner_only when
// it runs as another member (the client holds the message until the thread is idle), else
// turn_already_active.
func writeTurnBusy(w http.ResponseWriter, err error) {
	if errors.Is(err, turn.ErrTurnOwnerOnly) {
		writeError(w, http.StatusConflict, "turn_owner_only", "Another member's turn is running here. Your message will send when it ends.")
		return
	}
	writeError(w, http.StatusConflict, "turn_already_active", err.Error())
}
