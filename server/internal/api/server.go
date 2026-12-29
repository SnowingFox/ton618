package api

import (
	"context"
	"net"
	"reflect"
	"strings"
	"sync"
	"time"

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
	"github.com/SnowingFox/ton618/server/internal/githost"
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
	cfg             config.Config
	db              *db.DB
	blobs           blobstore.Store
	drive           *drive.Service
	storageMu       sync.Mutex
	storageLast     blobstore.HealthResult
	storageAt       time.Time
	storageInFlight chan struct{}
	nodeHub         *node.NodeHub
	keepAwakeMu     sync.Mutex // SendKeepAwake
	aggregator      *provider.Aggregator
	realtimeHub     *realtime.Hub
	coordinator     *turn.Coordinator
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
	priceRefreshes map[string]chan struct{} // by discoveryKey, closed at the end (usage_prices.go)

	disconnectedMu        sync.RWMutex
	disconnectedProviders map[string]bool

	ctxCacheMu sync.RWMutex
	ctxCache   map[string]contextCacheEntry

	previewLimitsOnce sync.Once
	previewLimits     *previewLimiter

	// W1: device pairing, node frames (metrics/events/credentials).
	auth      auth.Authenticator
	telemetry telemetry.Sink
	grants    grants.Broker
	pairing   *pairingState
	metrics   *metricsCache
	// setupKeyMu serializes legacy KV setup-key consumption when no ValueTaker is wired.
	setupKeyMu sync.Mutex
	// setupKeyClock and setupKeyBeforeClaim are optional test hooks for controlled expiry and concurrency tests.
	setupKeyClock       func() time.Time
	setupKeyBeforeClaim func(context.Context)
	// Machines round (W5): billing ledger and permission grants.
	ledger     *billing.Ledger
	grantStore *grants.Store
	// subscriptions: web-signed-in model subscriptions (nil = feature off).
	subscriptions *subscriptions.Service
	signIns       computerSignIns
	stripe        *billing.StripeClient
	// W6: admin query API over the telemetry database.
	telemetryQuery *telemetry.Query
	// W3: dev environments and prebuilds.
	envs *envs.Service
	// W2: cloud machine lifecycle controller (nil = machines disabled).
	machines *lifecycle.Controller
	// TON-203: cloud sandboxes (nil = Cloud off). SetCloud.
	cloud *sandbox.Service
	// TON-362: the files of checked copies of sandboxes' disks (nil = none).
	diskCopies DiskCopies
	// TON-224/225/246: active interactive Cloud & Device WS sessions (tracked for immediate revoke/removal disconnect).
	cloudWS       cloudWSRegistry
	sharedStates  sync.Map // sandbox id -> what the readers of its other threads were last told (sandbox_shared_threads.go)
	shellSessions shellSessionTracker
	// workstreamChat reports a workstream's bound chat group (TON-229); nil = no chat connectors.
	workstreamChat          WorkstreamChatFunc
	workstreamTrackingReady <-chan struct{}
	// wsRec is the single Workstream tracking issue status reconciler (TON-342).
	wsRecOnce sync.Once
	wsRec     *workstreamReconciler
	// flowRecState is the single flow freshness reconciler (TON-350).
	flowRecOnce  sync.Once
	flowRecState *flowReconciler
	// W4: auth service (API keys) behind auth, per-key rate limits, model gateway.
	authSvc      *auth.Service
	rateLimiter  *auth.RateLimiter
	modelGateway *gateway.ModelGateway
	// W14 & Productization: GitHub App, Google OAuth, Email OTP & Mailer; flow state lives in kv (or flowState).
	github         *githubapp.Platform
	gitHostsMu     sync.RWMutex
	gitHosts       *githost.Registry // TON-505: every Git host
	moreGitHosts   []githost.Host
	probeLimiterMu sync.Mutex
	probeLimiter   *gitProbeLimiter
	googleOAuth    *auth.GoogleOAuth
	ssoOAuth       *auth.SSOOAuth
	ssoExchSemOnce sync.Once
	ssoExchSem     chan struct{}
	mailer         auth.Mailer
	otpSvc         *auth.OTPService
	passwordSvc    *auth.PasswordService // TON618_PASSWORD_SIGNIN (TON-189); nil = off
	kv             kv.Store
	flowState      *kv.Memory

	prCacheMu sync.RWMutex
	prCache   map[string]prCacheEntry
	prReads   map[*pullRead]struct{} // lists that are being read from their hosts
	// credentialMints caps App push-credential mints per turn (TON-348).
	credentialMints credentialMintLimiter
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
	epoch uint64 // node.NodeHub.ConnectionEpoch when the discovery started
	disc  *provider.AggregatedDiscovery
	at    time.Time
	// outdated: something changed since (invalidateDiscoveryCache).
	outdated bool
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
	// Subscriptions holds users' web-signed-in model subscriptions (Codex).
	Subscriptions *subscriptions.Service
	// W14: the platform GitHub App and GitHub sign-in (nil = /api/github-app returns 503).
	GitHub     *githubapp.Platform
	Connectors *connectors.Manager
	// GitHosts are the Git hosts besides GitHub that TON618_CODE_PROVIDER can name (TON-505, TON-534).
	GitHosts []githost.Host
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
		prReads:               make(map[*pullRead]struct{}),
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
	if deps.KV != nil {
		if v := reflect.ValueOf(deps.KV); v.Kind() == reflect.Pointer && v.IsNil() {
			deps.KV = nil
		}
	}
	s.github, s.kv, s.flowState = deps.GitHub, deps.KV, kv.NewMemory()
	s.moreGitHosts = deps.GitHosts
	if s.db != nil {
		s.db.SetOnProvider(s.onProvider)
	}
	s.wireCloneTokenSources()
	if s.connectors != nil {
		s.connectors.SetGitHubMentions(gitHubMentions{s})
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
		s.passwordSvc = auth.NewPasswordService(deps.DB, s.kvValues(), s.kvCounters(), deps.Config.PasswordAllowlist, s.authSvc.Now)
	}
	if deps.Config.GoogleClientID != "" && deps.Config.GoogleClientSecret != "" {
		s.googleOAuth = &auth.GoogleOAuth{
			ClientID:     deps.Config.GoogleClientID,
			ClientSecret: deps.Config.GoogleClientSecret,
		}
	}
	if deps.Config.SSO.Enabled() {
		s.ssoOAuth = auth.NewSSOOAuth(deps.Config.SSO)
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
	if deps.DB != nil {
		// TON-350: writes only mark flows dirty in memory; the flow reconciler settles them.
		deps.DB.SetOnFlowDirty(s.markFlowDirty)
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
			PlanQuota:                  s.planDriveQuota,
			OnChanged:                  s.broadcastDriveUpdated,
		})
	}
	if s.coordinator != nil {
		s.coordinator.SetOnTurnFinished(s.InvalidateThreadContextCache)
		s.coordinator.SetOnThreadSnapshot(s.syncWorkstreamIssueFor)
		s.coordinator.SetUserRouteResolver(s.ResolveModelRouteForUser)
		s.coordinator.SetRouteAvailability(s.routeAvailabilityForTurn)
		s.coordinator.SetSenderDeviceCheck(s.turnSenderMayUseThreadDevice)
		s.coordinator.SetQueuedSenderCheck(s.checkQueuedSender)
		if s.ledger != nil {
			s.coordinator.SetWorkPause(s.workPause)
			s.ledger.SetOnChange(func(string) { s.coordinator.LookAtPausedAgain() })
		}
		s.coordinator.SetOnTurnHoldChanged(s.auditTurnHold)
		if s.drive != nil {
			s.coordinator.SetDriveSyncer(s.drive)
		}
		if deps.DB != nil {
			s.coordinator.SetSkillsStore(deps.DB)
		}
		s.wireBotPreambleProviders()
	}
	return s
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
