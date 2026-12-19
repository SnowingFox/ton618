package config

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultAddr        = "127.0.0.1:8618"
	DefaultDatabaseURL = "postgres://ton618:ton618@127.0.0.1:5438/ton618?sslmode=disable"
	DefaultAuthMode    = "local"
	DefaultHarness     = "claude-code"
	// DefaultDesktopRelease is the published GitHub release the public desktop download links
	// point at (TON-190: the one place to bump, after that release has its assets).
	DefaultDesktopRelease     = "0.2.1"
	DefaultDesktopReleaseRepo = "SnowingFox/ton618"
)

// Config holds runtime configuration for ton618-server and related components.
type Config struct {
	Addr              string
	DatabaseURL       string
	AuthMode          string // "local" | "jwt"
	EmbeddedLocalNode bool
	DefaultHarness    string // "claude-code" | "codex" | "opencode"
	WebDist           string
	MagpieURL         string
	SSHControlDir     string
	WorktreeRoot      string

	// Machines round (see docs/machines/PLAN.md).
	PublicURL string // TON618_PUBLIC_URL: base URL machines/daemons use to reach this server
	// CloudServerURL (TON618_CLOUD_SERVER_URL, default PublicURL): the base URL everything inside
	// a cloud sandbox uses to reach this server (daemon /ws/nodes, the turn's TON618_API_URL,
	// /gateway). Set it when sandboxes reach the server another way than browsers do (a relay on
	// the sandbox network). Plain http is accepted: node and turn tokens travel over that hop,
	// so http is only acceptable on a private bridge between the sandbox network and the server.
	CloudServerURL         string
	RedisURL               string // TON618_REDIS_URL: optional; in-memory kv when empty
	TelemetryDatabaseURL   string // TON618_TELEMETRY_DATABASE_URL: default <DatabaseURL db>_telemetry
	TelemetryOTLPEndpoint  string // TON618_OTLP_ENDPOINT: optional OTLP/HTTP export in addition to PG
	TelemetryRetentionDays int    // TON618_TELEMETRY_RETENTION_DAYS (default 30)
	BlobDriver             string // TON618_STORAGE_DRIVER (fallback TON618_BLOB_DRIVER): local (default) | s3
	BlobDir                string // TON618_STORAGE_LOCAL_DIR (fallback TON618_BLOB_DIR): local blob root (default ~/.ton618/blobs)
	DriveQuotaBytes        int64  // TON618_DRIVE_QUOTA_BYTES: default per-workspace Drive quota (default 10 GiB)
	R2                     R2Config
	Storage                StorageConfig
	Machines               MachinesConfig
	Cloudflare             CloudflareConfig
	OfficialGateway        OfficialGatewayConfig
	SecretKey              string // TON618_SECRET_KEY: AES key material for stored connector secrets (default derived + persisted)
	SecretKeyFile          string // TON618_SECRET_KEY_FILE: generated key used when SecretKey is empty (default ~/.ton618/secret.key, 0600)
	GitHubAllowed string // TON618_GITHUB_ALLOWED: GitHub logins and org:<name> allowed to sign in (empty: only the first user, who becomes the owner)
	// GitHostAllowPrivateHosts (TON618_GIT_HOST_ALLOW_PRIVATE_HOSTS): comma-separated hostnames or
	// leading-dot suffixes (e.g. git.corp.local,.internal.example) allowed to resolve to private
	// RFC1918/CGNAT addresses for self-hosted GitLab-compatible hosts. Empty = public internet only.
	GitHostAllowPrivateHosts string
	BillingDefaultPlan     string // TON618_BILLING_DEFAULT_PLAN: plan a never-changed free workspace starts on (default "lite" in local auth mode, none otherwise; "free" disables)
	// BillingInstantTopUp (TON618_BILLING_INSTANT_TOPUP=1) lets self-serve checkout grant credits
	// and plans without Stripe, for local development. Ignored unless BillingInstantTopUpError
	// is nil (a loopback, non-production server); without Stripe or this flag, checkout is 503.
	BillingInstantTopUp bool
	// BillingEnforced (TON618_BILLING) says whether this server charges credits: "on" (hosted
	// ton618: credits gate Official models and cloud machines) or "off" (self-hosted: metering
	// is still recorded, but nothing is ever gated and no workspace is "out of credits").
	// Default: on only for a hosted server (jwt auth with Stripe or ton618's own Official
	// gateway); off in local mode and on other self-hosted servers (TON-92).
	BillingEnforced bool
	// OfficialRoutesOff (TON618_OFFICIAL_ROUTES=off, default on) hides ton618's Official
	// provider entirely, for a server with no Official gateway whose users run only on their own
	// subscriptions, keys or Magpie: the Official catalog is never listed, /gateway/official is
	// 404, and Official is refused as a route (picks, defaults and turns). See OfficialRoutesOff.
	OfficialRoutesOff bool
	// AuthTrustedNetworks (TON618_AUTH_TRUSTED_NETWORKS): comma-separated CIDRs whose tokenless
	// callers count as the local owner in local auth mode, like loopback (docker-compose: the
	// bridge network the host's browser arrives from). Empty = loopback only.
	AuthTrustedNetworks string
	// MachineAddr (TON618_MACHINE_ADDR) is the listen address of the machine-facing listener:
	// /ws/nodes, /gateway/* and /api/* with no local-owner shortcut (every request needs a
	// token). Default: TON618_ADDR's host with port 0, an ephemeral port the server remembers
	// in MachineAddrFile and reuses on the next boot (sleeping machines keep the URL they were
	// created with). "off" disables it (empty here). main.go rewrites it to the bound address
	// before anything reads it. See docs/machines/PLAN.md "Machine listener".
	MachineAddr string
	// MachineAddrFile (TON618_MACHINE_ADDR_FILE, default ~/.ton618/machine-addr.json) remembers
	// the ephemeral machine listener address per main address.
	MachineAddrFile string
	// LocalTrust (TON618_LOCAL_TRUST) decides which tokenless callers are the local owner in
	// local auth mode: "secret" requires the local secret (LocalSecretFile) as a bearer token
	// or the ton618_ls cookie; "loopback" also trusts loopback peers with a local Host header
	// (the pre-machines behaviour). Default: secret when machines are enabled (docker machines
	// reach the host's loopback ports), else loopback.
	LocalTrust string
	// LocalSecretFile (TON618_LOCAL_SECRET_FILE, default ~/.ton618/local-secret, 0600) holds
	// the local owner secret (ton_ls_…). The server creates it on first boot; the ton CLI,
	// the desktop app, its daemon and the Vite dev proxy on this computer read it.
	LocalSecretFile string

	// Productization: multi-provider auth, email sending, Stripe billing, multi-origin CORS.
	AllowedOrigins     string // TON618_ALLOWED_ORIGINS: comma-separated extra browser origins (e.g. https://ton618.ai-skills.sh,http://localhost:5178)
	GoogleClientID     string // TON618_GOOGLE_CLIENT_ID
	GoogleClientSecret string // TON618_GOOGLE_CLIENT_SECRET
	GitHubClientID     string // TON618_GITHUB_CLIENT_ID (standalone OAuth App fallback when platform GitHub App is not created)
	GitHubClientSecret string // TON618_GITHUB_CLIENT_SECRET
	Email              EmailConfig
	Stripe             StripeConfig

	// DevAuth (TON618_DEV_AUTH=1) asks for developer mock sign-in (/api/dev/auth/*: preset
	// personas, mock users in @mock.ton618.test). ton618-server exits at startup when
	// DevAuthError reports a problem, and every consumer checks DevAuthEnabled. See
	// docs/auth-and-product-setup.md "Developer mock sign-in".
	DevAuth bool
	// Desktop downloads (TON-190): where this server's "Download TON 618 Desktop" and the
	// daemon installer point. DownloadsDir (TON618_DOWNLOADS_DIR) is served at /downloads/;
	// when it holds desktop/latest-mac.yml (an electron-builder output) the server offers those
	// files and the app's update feed from there. Otherwise the GitHub release DesktopRelease
	// (TON618_DESKTOP_RELEASE, default DefaultDesktopRelease) of DesktopReleaseRepo.
	DownloadsDir       string
	DesktopRelease     string
	DesktopReleaseRepo string
	// PasswordSignIn (TON618_PASSWORD_SIGNIN=1, default off) turns on username + password
	// sign-in (/api/auth/password/*). It is a testing convenience for self-hosted servers with
	// no other sign-in method, not a production sign-in: accounts are created on the server host
	// (`ton618-server password-user create`), there is no sign-up, and the hosted server never
	// sets it. See docs/auth-and-product-setup.md "Password sign-in (testing)".
	PasswordSignIn bool
	// PasswordAllowlist (TON618_PASSWORD_ALLOWLIST, comma-separated usernames): when set, only
	// these password accounts may sign in; empty = every enabled password account.
	PasswordAllowlist []string
	// Env (TON618_ENV) names the deployment: development (default) | production.
	Env string

	// GitHubApp is the deployment's own GitHub App (TON618_GITHUB_APP_*). When set it is the
	// platform app every workspace installs; the manifest-registered app is the self-host fallback.
	GitHubApp GitHubAppConfig
}

// GitHubAppConfig is the platform GitHub App owned by this deployment, read from the
// environment. Secrets stay in memory; nothing here is ever logged or returned by the API.
type GitHubAppConfig struct {
	AppID         int64  // TON618_GITHUB_APP_ID
	Slug          string // TON618_GITHUB_APP_SLUG (github.com/apps/<slug>)
	ClientID      string // TON618_GITHUB_APP_CLIENT_ID
	ClientSecret  string // TON618_GITHUB_APP_CLIENT_SECRET
	PrivateKey    string // TON618_GITHUB_APP_PRIVATE_KEY (PEM; literal \n allowed) or the contents of TON618_GITHUB_APP_PRIVATE_KEY_FILE
	WebhookSecret string // TON618_GITHUB_APP_WEBHOOK_SECRET (optional: enables POST /api/webhooks/github)
	// Problem says why a partially set app can't be used (missing variables, unreadable key
	// file). Never contains a secret.
	Problem string
}

// Configured reports whether every required TON618_GITHUB_APP_* variable is set.
func (g GitHubAppConfig) Configured() bool {
	return g.AppID > 0 && g.Slug != "" && g.ClientID != "" && g.ClientSecret != "" && g.PrivateKey != ""
}

// LoadGitHubAppConfig reads TON618_GITHUB_APP_* through getenv and readFile (os.Getenv and
// os.ReadFile in Load; tests pass their own).
func LoadGitHubAppConfig(getenv func(string) string, readFile func(string) ([]byte, error)) GitHubAppConfig {
	get := func(k string) string { return strings.TrimSpace(getenv(k)) }
	g := GitHubAppConfig{
		Slug:          get("TON618_GITHUB_APP_SLUG"),
		ClientID:      get("TON618_GITHUB_APP_CLIENT_ID"),
		ClientSecret:  get("TON618_GITHUB_APP_CLIENT_SECRET"),
		WebhookSecret: get("TON618_GITHUB_APP_WEBHOOK_SECRET"),
	}
	rawID := get("TON618_GITHUB_APP_ID")
	if rawID != "" {
		if id, err := strconv.ParseInt(rawID, 10, 64); err == nil && id > 0 {
			g.AppID = id
		} else {
			g.Problem = "TON618_GITHUB_APP_ID must be a number"
		}
	}
	if key := get("TON618_GITHUB_APP_PRIVATE_KEY"); key != "" {
		g.PrivateKey = strings.ReplaceAll(key, `\n`, "\n")
	} else if file := get("TON618_GITHUB_APP_PRIVATE_KEY_FILE"); file != "" {
		if raw, err := readFile(ExpandHome(file)); err == nil {
			g.PrivateKey = strings.TrimSpace(string(raw))
		} else {
			g.Problem = "TON618_GITHUB_APP_PRIVATE_KEY_FILE can't be read"
		}
	}
	if g.PrivateKey != "" && !strings.HasSuffix(g.PrivateKey, "\n") {
		g.PrivateKey += "\n"
	}
	anySet := rawID != "" || g.Slug != "" || g.ClientID != "" || g.ClientSecret != "" || g.PrivateKey != ""
	if anySet && !g.Configured() && g.Problem == "" {
		missing := []string{}
		for name, v := range map[string]bool{
			"TON618_GITHUB_APP_ID": g.AppID > 0, "TON618_GITHUB_APP_SLUG": g.Slug != "",
			"TON618_GITHUB_APP_CLIENT_ID": g.ClientID != "", "TON618_GITHUB_APP_CLIENT_SECRET": g.ClientSecret != "",
			"TON618_GITHUB_APP_PRIVATE_KEY": g.PrivateKey != "",
		} {
			if !v {
				missing = append(missing, name)
			}
		}
		sort.Strings(missing)
		g.Problem = "the GitHub App is partly configured; missing " + strings.Join(missing, ", ")
	}
	return g
}

// EmailConfig configures transactional email sending (login OTP codes & workspace invites).
type EmailConfig struct {
	Provider    string // TON618_EMAIL_PROVIDER: cf_email | resend | smtp | dev_log (default auto)
	From        string // TON618_EMAIL_FROM (default noreply@ton618.ai-skills.sh)
	FromName    string // TON618_EMAIL_FROM_NAME (default TON 618)
	CFAccountID string // TON618_CF_EMAIL_ACCOUNT_ID (or CLOUDFLARE_ACCOUNT_ID)
	CFAPIToken  string // TON618_CF_EMAIL_API_TOKEN (or CF_EMAIL_API_TOKEN)
	ResendKey   string // TON618_RESEND_API_KEY (or RESEND_API_KEY)
	SMTPHost    string // TON618_SMTP_HOST
	SMTPPort    int    // TON618_SMTP_PORT (default 587)
	SMTPUser    string // TON618_SMTP_USER
	SMTPPass    string // TON618_SMTP_PASS
	SMTPTLS     bool   // TON618_SMTP_TLS (default true)
	// SignIn (TON618_EMAIL_SIGNIN): on | off | auto (default auto). Whether people may sign in
	// with a 6-digit email code; see Config.EmailSignIn for how it resolves.
	SignIn string
	// LogContent lets the dev_log mailer print message bodies (and so sign-in codes) to the
	// server log. The server sets it only on a local development server (Config.LocalDevServer);
	// the zero value redacts.
	LogContent bool
}

// Email sign-in modes (TON618_EMAIL_SIGNIN).
const (
	EmailSignInOn   = "on"
	EmailSignInOff  = "off"
	EmailSignInAuto = "auto"
)

// normalizeEmailSignIn maps TON618_EMAIL_SIGNIN to on | off | auto (unknown values: auto).
func normalizeEmailSignIn(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "on", "1", "true", "yes", "enabled":
		return EmailSignInOn
	case "off", "0", "false", "no", "disabled", "none":
		return EmailSignInOff
	default:
		return EmailSignInAuto
	}
}

// RealProvider reports whether email goes out through a real mail service (cf_email, resend,
// smtp) rather than the dev_log fallback that prints messages to the server log.
func (e EmailConfig) RealProvider() bool {
	switch strings.ToLower(strings.TrimSpace(e.Provider)) {
	case "cf_email":
		return e.CFAccountID != "" && e.CFAPIToken != ""
	case "resend":
		return e.ResendKey != ""
	case "smtp":
		return e.SMTPHost != ""
	}
	return false
}

// StripeConfig configures optional Stripe Checkout / Billing Portal / Webhooks.
type StripeConfig struct {
	SecretKey        string // STRIPE_SECRET_KEY (or TON618_STRIPE_SECRET_KEY)
	WebhookSecret    string // STRIPE_WEBHOOK_SECRET (or TON618_STRIPE_WEBHOOK_SECRET)
	PriceLiteMonthly string // STRIPE_PRICE_LITE_MONTHLY
	PriceLiteAnnual  string // STRIPE_PRICE_LITE_ANNUAL
	PriceProMonthly  string // STRIPE_PRICE_PRO_MONTHLY
	PriceProAnnual   string // STRIPE_PRICE_PRO_ANNUAL
	PriceMaxMonthly  string // STRIPE_PRICE_MAX_MONTHLY
	PriceMaxAnnual   string // STRIPE_PRICE_MAX_ANNUAL
}

// Enabled reports whether live Stripe checkout is configured.
func (s StripeConfig) Enabled() bool { return s.SecretKey != "" }

// Local trust modes (Config.LocalTrust).
const (
	LocalTrustSecret   = "secret"
	LocalTrustLoopback = "loopback"
)

// R2Config configures the Cloudflare R2 (S3-compatible) blob driver (legacy view; prefer Storage.S3).
type R2Config struct {
	AccountID       string // TON618_R2_ACCOUNT_ID
	AccessKeyID     string // TON618_R2_ACCESS_KEY_ID
	SecretAccessKey string // TON618_R2_SECRET_ACCESS_KEY
	Bucket          string // TON618_R2_BUCKET
	Endpoint        string // TON618_R2_ENDPOINT (override, e.g. a local MinIO)
}

// StorageConfig configures the unified object storage provider used by attachments,
// portable checkpoints, and Captain Drive (TON-221).
type StorageConfig struct {
	Driver          string        // TON618_STORAGE_DRIVER (fallback: TON618_BLOB_DRIVER): local (default) | s3
	LocalDir        string        // TON618_STORAGE_LOCAL_DIR (fallback: TON618_BLOB_DIR, default ~/.ton618/blobs)
	S3              S3StorageConfig
	PresignTTL      time.Duration // TON618_STORAGE_PRESIGN_TTL (default 5m)
	PresignRedirect bool          // TON618_STORAGE_PRESIGN_REDIRECT (default false)
}

// S3StorageConfig configures the S3-compatible storage driver (Cloudflare R2, AWS S3, MinIO, etc.).
// Credentials are read exclusively from TON618_* env vars (stripped from spawned agent environments).
type S3StorageConfig struct {
	Endpoint        string // TON618_STORAGE_S3_ENDPOINT | TON618_S3_ENDPOINT | TON618_R2_ENDPOINT
	Region          string // TON618_STORAGE_S3_REGION | TON618_S3_REGION | TON618_R2_REGION
	Bucket          string // TON618_STORAGE_S3_BUCKET | TON618_S3_BUCKET | TON618_R2_BUCKET
	KeyPrefix       string // TON618_STORAGE_S3_PREFIX | TON618_S3_PREFIX | TON618_R2_PREFIX
	AccessKeyID     string // TON618_STORAGE_S3_ACCESS_KEY_ID | TON618_S3_ACCESS_KEY_ID | TON618_R2_ACCESS_KEY_ID
	SecretAccessKey string // TON618_STORAGE_S3_SECRET_ACCESS_KEY | TON618_S3_SECRET_ACCESS_KEY | TON618_R2_SECRET_ACCESS_KEY
	SessionToken    string // TON618_STORAGE_S3_SESSION_TOKEN | TON618_S3_SESSION_TOKEN | TON618_R2_SESSION_TOKEN
	ForcePathStyle  bool   // TON618_STORAGE_S3_FORCE_PATH_STYLE | TON618_S3_FORCE_PATH_STYLE (default true for R2/custom endpoint)
	PartSizeBytes   int64  // TON618_STORAGE_S3_PART_SIZE_MB (default 8 MiB, min 5 MiB)
	AccountID       string // TON618_R2_ACCOUNT_ID (derives https://<account>.r2.cloudflarestorage.com when Endpoint is empty)
}

// LoadStorageConfig reads TON618_STORAGE_* with TON618_BLOB_*, TON618_S3_*, and TON618_R2_*
// fallbacks through getenv (os.Getenv in Load; tests inject their own).
func LoadStorageConfig(getenv func(string) string) StorageConfig {
	first := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(getenv(k)); v != "" {
				return v
			}
		}
		return ""
	}

	driver := strings.ToLower(first("TON618_STORAGE_DRIVER", "TON618_BLOB_DRIVER"))
	if driver == "" {
		driver = "local"
	}
	localDir := first("TON618_STORAGE_LOCAL_DIR", "TON618_BLOB_DIR")
	if localDir == "" {
		localDir = "~/.ton618/blobs"
	}
	localDir = ExpandHome(localDir)

	accountID := first("TON618_R2_ACCOUNT_ID")
	endpoint := first("TON618_STORAGE_S3_ENDPOINT", "TON618_S3_ENDPOINT", "TON618_R2_ENDPOINT")
	region := first("TON618_STORAGE_S3_REGION", "TON618_S3_REGION", "TON618_R2_REGION")
	bucket := first("TON618_STORAGE_S3_BUCKET", "TON618_S3_BUCKET", "TON618_R2_BUCKET")
	keyPrefix := first("TON618_STORAGE_S3_PREFIX", "TON618_S3_PREFIX", "TON618_R2_PREFIX")
	accessKeyID := first("TON618_STORAGE_S3_ACCESS_KEY_ID", "TON618_S3_ACCESS_KEY_ID", "TON618_R2_ACCESS_KEY_ID")
	secretAccessKey := first("TON618_STORAGE_S3_SECRET_ACCESS_KEY", "TON618_S3_SECRET_ACCESS_KEY", "TON618_R2_SECRET_ACCESS_KEY")
	sessionToken := first("TON618_STORAGE_S3_SESSION_TOKEN", "TON618_S3_SESSION_TOKEN", "TON618_R2_SESSION_TOKEN")

	// Default ForcePathStyle: true for Cloudflare R2 and custom S3-compatible endpoints;
	// false for standard AWS S3 (virtual-host style). Explicit env overrides either way.
	defaultPathStyle := accountID != "" || (endpoint != "" && !strings.Contains(strings.ToLower(endpoint), ".amazonaws.com"))
	forcePathStyle := defaultPathStyle
	if raw := first("TON618_STORAGE_S3_FORCE_PATH_STYLE", "TON618_S3_FORCE_PATH_STYLE"); raw != "" {
		if b, err := strconv.ParseBool(raw); err == nil {
			forcePathStyle = b
		}
	}

	partSizeBytes := int64(8 * 1024 * 1024)
	if raw := first("TON618_STORAGE_S3_PART_SIZE_MB"); raw != "" {
		if mb, err := strconv.Atoi(raw); err == nil && mb > 0 {
			if mb < 5 {
				mb = 5
			}
			partSizeBytes = int64(mb) * 1024 * 1024
		}
	}

	presignTTL := 5 * time.Minute
	if raw := first("TON618_STORAGE_PRESIGN_TTL"); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			if d < time.Second {
				d = time.Second
			}
			if d > time.Hour {
				d = time.Hour
			}
			presignTTL = d
		}
	}

	presignRedirect := false
	if raw := first("TON618_STORAGE_PRESIGN_REDIRECT"); raw != "" {
		if b, err := strconv.ParseBool(raw); err == nil {
			presignRedirect = b
		}
	}

	return StorageConfig{
		Driver:          driver,
		LocalDir:        localDir,
		PresignTTL:      presignTTL,
		PresignRedirect: presignRedirect,
		S3: S3StorageConfig{
			Endpoint:        endpoint,
			Region:          region,
			Bucket:          bucket,
			KeyPrefix:       keyPrefix,
			AccessKeyID:     accessKeyID,
			SecretAccessKey: secretAccessKey,
			SessionToken:    sessionToken,
			ForcePathStyle:  forcePathStyle,
			PartSizeBytes:   partSizeBytes,
			AccountID:       accountID,
		},
	}
}

// MachinesConfig configures the machine control plane.
type MachinesConfig struct {
	Enabled            bool   // TON618_MACHINES_ENABLED (default true)
	DefaultProvider    string // TON618_MACHINE_DEFAULT_PROVIDER: "" (default) | cloudflare; the docker provider is retired (TON-207)
	Image              string // TON618_MACHINE_IMAGE: base image for providers that take one ("" = the provider's own)
	ServerWSURL        string // TON618_MACHINE_SERVER_WS: what daemons inside machines dial (default Config.MachineWSURL: PublicURL, else the machine listener)
	DaemonBinary       string // TON618_MACHINE_DAEMON_BIN: linux daemon binary baked into the image (build-time)
	IdleSleepAfter     string // TON618_MACHINE_IDLE_SLEEP (duration, default 2m)
	WindDown           string // TON618_MACHINE_WIND_DOWN (default 2m)
	HibernateAfter     string // TON618_MACHINE_HIBERNATE_AFTER (default 24h)
	ReclaimAfter       string // TON618_MACHINE_RECLAIM_AFTER (default 336h)
	ReconcileEvery     string // TON618_MACHINE_RECONCILE_EVERY (default 30s)
	PrebuildCheckEvery string // TON618_PREBUILD_CHECK_EVERY (default 1h)
}

// CloudflareConfig configures the Cloudflare Containers machine provider. Disabled unless
// WorkerURL and Token are both set.
type CloudflareConfig struct {
	WorkerURL string // TON618_CF_WORKER_URL: machines-worker base URL (cf dev: http://127.0.0.1:8787)
	Token     string // TON618_CF_TOKEN: bearer token the worker expects
	Image     string // TON618_CF_IMAGE: image name registered in the worker (default "machine")
}

// Enabled reports whether the Cloudflare provider is configured.
func (c CloudflareConfig) Enabled() bool { return c.WorkerURL != "" && c.Token != "" }

// OfficialGatewayConfig configures the official model API upstream.
type OfficialGatewayConfig struct {
	UpstreamURL string // TON618_OFFICIAL_UPSTREAM_URL: default = Magpie (TON618_MAGPIE_URL or http://127.0.0.1:3425; none in production)
	UpstreamKey string // TON618_OFFICIAL_UPSTREAM_KEY: bearer sent upstream (default "magpie")
	// Makers routes one maker's models to its own upstream (TON618_OFFICIAL_UPSTREAM_<MAKER>_URL
	// and _KEY, e.g. ANTHROPIC, OPENAI, XAI, MOONSHOTAI, ZAI, DEEPSEEK, GOOGLE, QWEN, MINIMAX).
	// Keyed by lower-case maker.
	Makers map[string]OfficialUpstream
	// Aliases maps a catalog model id to the id the upstream knows it by
	// (TON618_OFFICIAL_MODEL_ALIASES="anthropic/claude-opus-5-5=auto/claude-opus-5-5,…").
	Aliases map[string]string

	// GatewayURL: Official is served by the standalone ton618-gateway (TON-66) at this URL
	// (TON618_OFFICIAL_GATEWAY_URL); the in-process upstreams above are then unused.
	GatewayURL string
	// GatewayToken: service token between ton618-server and ton618-gateway
	// (TON618_OFFICIAL_GATEWAY_TOKEN). GatewayPrincipalKey signs the per-request principal
	// (TON618_OFFICIAL_GATEWAY_PRINCIPAL_KEY).
	GatewayToken        string
	GatewayPrincipalKey string
	// OwnerUserID / OwnerWorkspaceID: the operator. The owner may use every operator account
	// (owner tier); members of the owner's workspace may use accounts marked team; everyone else
	// uses the shared pool of operator API keys (TON618_OFFICIAL_OWNER_USER_ID,
	// TON618_OFFICIAL_OWNER_WORKSPACE_ID).
	OwnerUserID      string
	OwnerWorkspaceID string
}

// OfficialUpstream is one upstream of the official gateway.
type OfficialUpstream struct {
	URL string
	Key string
}

// officialMakerEnvNames are the makers that can have their own upstream.
var officialMakerEnvNames = []string{"ANTHROPIC", "OPENAI", "XAI", "MOONSHOTAI", "ZAI", "DEEPSEEK", "GOOGLE", "QWEN", "MINIMAX"}

// LoadOfficialGatewayConfig reads the TON618_OFFICIAL_* variables.
func LoadOfficialGatewayConfig(getenv func(string) string) OfficialGatewayConfig {
	cfg := OfficialGatewayConfig{
		UpstreamURL: strings.TrimRight(strings.TrimSpace(getenv("TON618_OFFICIAL_UPSTREAM_URL")), "/"),
		UpstreamKey: strings.TrimSpace(getenv("TON618_OFFICIAL_UPSTREAM_KEY")),
		Makers:      map[string]OfficialUpstream{},
		Aliases:     map[string]string{},
	}
	for _, m := range officialMakerEnvNames {
		u := strings.TrimRight(strings.TrimSpace(getenv("TON618_OFFICIAL_UPSTREAM_"+m+"_URL")), "/")
		if u == "" {
			continue
		}
		cfg.Makers[strings.ToLower(m)] = OfficialUpstream{URL: u, Key: strings.TrimSpace(getenv("TON618_OFFICIAL_UPSTREAM_" + m + "_KEY"))}
	}
	cfg.GatewayURL = strings.TrimRight(strings.TrimSpace(getenv("TON618_OFFICIAL_GATEWAY_URL")), "/")
	cfg.GatewayToken = strings.TrimSpace(getenv("TON618_OFFICIAL_GATEWAY_TOKEN"))
	cfg.GatewayPrincipalKey = strings.TrimSpace(getenv("TON618_OFFICIAL_GATEWAY_PRINCIPAL_KEY"))
	cfg.OwnerUserID = strings.TrimSpace(getenv("TON618_OFFICIAL_OWNER_USER_ID"))
	cfg.OwnerWorkspaceID = strings.TrimSpace(getenv("TON618_OFFICIAL_OWNER_WORKSPACE_ID"))
	for _, pair := range strings.Split(getenv("TON618_OFFICIAL_MODEL_ALIASES"), ",") {
		from, to, ok := strings.Cut(strings.TrimSpace(pair), "=")
		from, to = strings.TrimSpace(from), strings.TrimSpace(to)
		if ok && from != "" && to != "" {
			cfg.Aliases[from] = to
		}
	}
	return cfg
}

// Load reads Config from environment variables using local-first defaults.
func Load() Config {
	cfg := Config{
		Addr:              envOr("TON618_ADDR", DefaultAddr),
		DatabaseURL:       envOr("DATABASE_URL", DefaultDatabaseURL),
		AuthMode:          normalizeAuthMode(envOr("TON618_AUTH_MODE", DefaultAuthMode)),
		EmbeddedLocalNode: envBool("TON618_EMBEDDED_LOCAL_NODE", true),
		DefaultHarness:    normalizeHarness(envOr("TON618_DEFAULT_HARNESS", DefaultHarness)),
		WebDist:           strings.TrimSpace(os.Getenv("TON618_WEB_DIST")),
		MagpieURL:         strings.TrimSpace(os.Getenv("TON618_MAGPIE_URL")),
		SSHControlDir:     ExpandHome(envOr("TON618_SSH_CONTROL_DIR", DefaultSSHControlDir())),
		WorktreeRoot:      ExpandHome(envOr("TON618_WORKTREE_ROOT", "~/.ton618/worktrees")),
	}
	if cfg.WebDist != "" {
		cfg.WebDist = ExpandHome(cfg.WebDist)
	}
	cfg.PublicURL = strings.TrimRight(strings.TrimSpace(os.Getenv("TON618_PUBLIC_URL")), "/")
	cfg.CloudServerURL = strings.TrimRight(strings.TrimSpace(os.Getenv("TON618_CLOUD_SERVER_URL")), "/")
	cfg.RedisURL = strings.TrimSpace(os.Getenv("TON618_REDIS_URL"))
	cfg.TelemetryDatabaseURL = strings.TrimSpace(os.Getenv("TON618_TELEMETRY_DATABASE_URL"))
	cfg.TelemetryOTLPEndpoint = strings.TrimSpace(os.Getenv("TON618_OTLP_ENDPOINT"))
	cfg.TelemetryRetentionDays = envInt("TON618_TELEMETRY_RETENTION_DAYS", 30)
	cfg.Storage = LoadStorageConfig(os.Getenv)
	cfg.BlobDriver = cfg.Storage.Driver
	cfg.BlobDir = cfg.Storage.LocalDir
	cfg.DriveQuotaBytes = envInt64("TON618_DRIVE_QUOTA_BYTES", 10<<30)
	cfg.R2 = R2Config{
		AccountID:       strings.TrimSpace(os.Getenv("TON618_R2_ACCOUNT_ID")),
		AccessKeyID:     strings.TrimSpace(os.Getenv("TON618_R2_ACCESS_KEY_ID")),
		SecretAccessKey: strings.TrimSpace(os.Getenv("TON618_R2_SECRET_ACCESS_KEY")),
		Bucket:          strings.TrimSpace(os.Getenv("TON618_R2_BUCKET")),
		Endpoint:        strings.TrimSpace(os.Getenv("TON618_R2_ENDPOINT")),
	}
	cfg.Machines = MachinesConfig{
		// Off by default (TON-207): machines are frozen and operator-only; Cloud sandboxes replace them.
		Enabled:            envBool("TON618_MACHINES_ENABLED", false),
		DefaultProvider:    machineDefaultProvider(os.Getenv("TON618_MACHINE_DEFAULT_PROVIDER")),
		Image:              strings.TrimSpace(os.Getenv("TON618_MACHINE_IMAGE")),
		ServerWSURL:        strings.TrimSpace(os.Getenv("TON618_MACHINE_SERVER_WS")),
		DaemonBinary:       strings.TrimSpace(os.Getenv("TON618_MACHINE_DAEMON_BIN")),
		IdleSleepAfter:     strings.TrimSpace(os.Getenv("TON618_MACHINE_IDLE_SLEEP")),
		WindDown:           strings.TrimSpace(os.Getenv("TON618_MACHINE_WIND_DOWN")),
		HibernateAfter:     strings.TrimSpace(os.Getenv("TON618_MACHINE_HIBERNATE_AFTER")),
		ReclaimAfter:       strings.TrimSpace(os.Getenv("TON618_MACHINE_RECLAIM_AFTER")),
		ReconcileEvery:     strings.TrimSpace(os.Getenv("TON618_MACHINE_RECONCILE_EVERY")),
		PrebuildCheckEvery: strings.TrimSpace(os.Getenv("TON618_PREBUILD_CHECK_EVERY")),
	}
	cfg.Cloudflare = CloudflareConfig{
		WorkerURL: strings.TrimRight(strings.TrimSpace(os.Getenv("TON618_CF_WORKER_URL")), "/"),
		Token:     strings.TrimSpace(os.Getenv("TON618_CF_TOKEN")),
		Image:     envOr("TON618_CF_IMAGE", "machine"),
	}
	cfg.OfficialGateway = LoadOfficialGatewayConfig(os.Getenv)
	cfg.OfficialRoutesOff = OfficialRoutesOff(os.Getenv("TON618_OFFICIAL_ROUTES"))
	cfg.SecretKey = strings.TrimSpace(os.Getenv("TON618_SECRET_KEY"))
	cfg.SecretKeyFile = ExpandHome(envOr("TON618_SECRET_KEY_FILE", "~/.ton618/secret.key"))
	cfg.GitHubAllowed = strings.TrimSpace(os.Getenv("TON618_GITHUB_ALLOWED"))
	cfg.GitHostAllowPrivateHosts = strings.TrimSpace(os.Getenv("TON618_GIT_HOST_ALLOW_PRIVATE_HOSTS"))
	defaultPlan := ""
	if cfg.AuthMode == "local" {
		defaultPlan = "lite"
	}
	cfg.BillingDefaultPlan = strings.ToLower(envOr("TON618_BILLING_DEFAULT_PLAN", defaultPlan))
	cfg.BillingInstantTopUp = envBool("TON618_BILLING_INSTANT_TOPUP", false)
	cfg.AuthTrustedNetworks = strings.TrimSpace(os.Getenv("TON618_AUTH_TRUSTED_NETWORKS"))
	cfg.MachineAddr = ResolveMachineAddr(os.Getenv("TON618_MACHINE_ADDR"), cfg.Addr)
	cfg.MachineAddrFile = ExpandHome(envOr("TON618_MACHINE_ADDR_FILE", "~/.ton618/machine-addr.json"))
	cfg.LocalTrust = ResolveLocalTrust(os.Getenv("TON618_LOCAL_TRUST"))
	// A server that configured the Cloudflare machine provider keeps its machines on (TON-207
	// flipped the default for everyone else); TON618_MACHINES_ENABLED=false still turns them off.
	if !cfg.Machines.Enabled && cfg.Cloudflare.Enabled() && strings.TrimSpace(os.Getenv("TON618_MACHINES_ENABLED")) == "" {
		cfg.Machines.Enabled = true
	}
	cfg.LocalSecretFile = DefaultLocalSecretFile(os.Getenv)

	cfg.DevAuth = envBool("TON618_DEV_AUTH", false)
	cfg.PasswordSignIn = envBool("TON618_PASSWORD_SIGNIN", false)
	if d := strings.TrimSpace(os.Getenv("TON618_DOWNLOADS_DIR")); d != "" {
		cfg.DownloadsDir = ExpandHome(d)
	}
	cfg.DesktopRelease = strings.TrimPrefix(envOr("TON618_DESKTOP_RELEASE", DefaultDesktopRelease), "v")
	cfg.DesktopReleaseRepo = envOr("TON618_DESKTOP_RELEASE_REPO", DefaultDesktopReleaseRepo)
	cfg.PasswordAllowlist = SplitList(os.Getenv("TON618_PASSWORD_ALLOWLIST"))
	cfg.Env = strings.ToLower(strings.TrimSpace(os.Getenv("TON618_ENV")))

	cfg.AllowedOrigins = strings.TrimSpace(os.Getenv("TON618_ALLOWED_ORIGINS"))
	cfg.GoogleClientID = strings.TrimSpace(os.Getenv("TON618_GOOGLE_CLIENT_ID"))
	cfg.GoogleClientSecret = strings.TrimSpace(os.Getenv("TON618_GOOGLE_CLIENT_SECRET"))
	cfg.GitHubClientID = strings.TrimSpace(os.Getenv("TON618_GITHUB_CLIENT_ID"))
	cfg.GitHubClientSecret = strings.TrimSpace(os.Getenv("TON618_GITHUB_CLIENT_SECRET"))
	cfg.GitHubApp = LoadGitHubAppConfig(os.Getenv, os.ReadFile)
	cfg.Email = EmailConfig{
		Provider:    strings.ToLower(strings.TrimSpace(os.Getenv("TON618_EMAIL_PROVIDER"))),
		From:        envOr("TON618_EMAIL_FROM", "noreply@ton618.ai-skills.sh"),
		FromName:    envOr("TON618_EMAIL_FROM_NAME", "TON 618"),
		CFAccountID: firstEnv("TON618_CF_EMAIL_ACCOUNT_ID", "CLOUDFLARE_ACCOUNT_ID"),
		CFAPIToken:  firstEnv("TON618_CF_EMAIL_API_TOKEN", "CF_EMAIL_API_TOKEN"),
		ResendKey:   firstEnv("TON618_RESEND_API_KEY", "RESEND_API_KEY"),
		SMTPHost:    strings.TrimSpace(os.Getenv("TON618_SMTP_HOST")),
		SMTPPort:    envInt("TON618_SMTP_PORT", 587),
		SMTPUser:    strings.TrimSpace(os.Getenv("TON618_SMTP_USER")),
		SMTPPass:    strings.TrimSpace(os.Getenv("TON618_SMTP_PASS")),
		SMTPTLS:     envBool("TON618_SMTP_TLS", true),
		SignIn:      normalizeEmailSignIn(os.Getenv("TON618_EMAIL_SIGNIN")),
	}
	if cfg.Email.Provider == "" {
		switch {
		case cfg.Email.CFAccountID != "" && cfg.Email.CFAPIToken != "":
			cfg.Email.Provider = "cf_email"
		case cfg.Email.ResendKey != "":
			cfg.Email.Provider = "resend"
		case cfg.Email.SMTPHost != "":
			cfg.Email.Provider = "smtp"
		default:
			cfg.Email.Provider = "dev_log"
		}
	}
	// dev_log prints message bodies (sign-in codes) only on a developer's own server.
	cfg.Email.LogContent = cfg.LocalDevServer()
	cfg.Stripe = StripeConfig{
		SecretKey:        firstEnv("TON618_STRIPE_SECRET_KEY", "STRIPE_SECRET_KEY"),
		WebhookSecret:    firstEnv("TON618_STRIPE_WEBHOOK_SECRET", "STRIPE_WEBHOOK_SECRET"),
		PriceLiteMonthly: firstEnv("TON618_STRIPE_PRICE_LITE_MONTHLY", "STRIPE_PRICE_LITE_MONTHLY"),
		PriceLiteAnnual:  firstEnv("TON618_STRIPE_PRICE_LITE_ANNUAL", "STRIPE_PRICE_LITE_ANNUAL"),
		PriceProMonthly:  firstEnv("TON618_STRIPE_PRICE_PRO_MONTHLY", "STRIPE_PRICE_PRO_MONTHLY"),
		PriceProAnnual:   firstEnv("TON618_STRIPE_PRICE_PRO_ANNUAL", "STRIPE_PRICE_PRO_ANNUAL"),
		PriceMaxMonthly:  firstEnv("TON618_STRIPE_PRICE_MAX_MONTHLY", "STRIPE_PRICE_MAX_MONTHLY"),
		PriceMaxAnnual:   firstEnv("TON618_STRIPE_PRICE_MAX_ANNUAL", "STRIPE_PRICE_MAX_ANNUAL"),
	}
	cfg.BillingEnforced = ResolveBillingEnforced(os.Getenv("TON618_BILLING"), cfg.AuthMode,
		cfg.Stripe.Enabled() || cfg.OfficialGateway.GatewayURL != "")
	return cfg
}

func firstEnv(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

// ResolveLocalTrust returns the local trust mode: "loopback" only when raw asks for it, else
// "secret" (TON-207: secret by default whatever else is enabled; the desktop app, LAN access to
// the dev server and local sandbox agents all reach loopback). Unknown values are secret: a
// typo must not open the owner to other local processes.
func ResolveLocalTrust(raw string) string {
	if strings.ToLower(strings.TrimSpace(raw)) == LocalTrustLoopback {
		return LocalTrustLoopback
	}
	return LocalTrustSecret
}

// machineDefaultProvider is TON618_MACHINE_DEFAULT_PROVIDER without the retired docker provider.
func machineDefaultProvider(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "docker" {
		fmt.Fprintln(os.Stderr, "ton618: TON618_MACHINE_DEFAULT_PROVIDER=docker is ignored: the docker machine provider was retired (use Cloud sandboxes)")
		return ""
	}
	return v
}

// DefaultLocalSecretFile is TON618_LOCAL_SECRET_FILE, else ~/.ton618/local-secret (getenv is
// os.Getenv; the daemon and tests pass their own).
func DefaultLocalSecretFile(getenv func(string) string) string {
	if v := strings.TrimSpace(getenv("TON618_LOCAL_SECRET_FILE")); v != "" {
		return ExpandHome(v)
	}
	return ExpandHome("~/.ton618/local-secret")
}

// ResolveMachineAddr returns the machine listener address: raw (TON618_MACHINE_ADDR) when set,
// "" when raw disables it (off, none, false, 0, disabled), else mainAddr's host with port 0:
// an ephemeral port (see ListenMachine), never a port derived from the main one. An
// unparsable mainAddr uses 127.0.0.1.
func ResolveMachineAddr(raw, mainAddr string) string {
	raw = strings.TrimSpace(raw)
	switch strings.ToLower(raw) {
	case "off", "none", "false", "0", "disabled", "no":
		return ""
	case "":
	default:
		return raw
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(mainAddr))
	if err != nil {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, "0")
}

// MachineBaseURL is the http(s) base URL machines and local sandbox agents use to reach this
// server (daemon, `ton` CLI, model gateway): TON618_PUBLIC_URL when set (remote machines and
// sandboxes), else the machine listener (TON618_MACHINE_ADDR; with port 0, the address
// published at bind time by PublishMachineAddr), a wildcard bind as 127.0.0.1. With the
// listener off it falls back to the main listener (tokens still work there). The docker
// machine provider is retired (TON-207), so loopback is no longer rewritten for containers.
func (c Config) MachineBaseURL() string {
	if pub := strings.TrimRight(strings.TrimSpace(c.PublicURL), "/"); pub != "" {
		return pub
	}
	addr := strings.TrimSpace(c.MachineAddr)
	if _, p, err := net.SplitHostPort(addr); err == nil && p == "0" {
		// Ephemeral port: the address bound at listen time (PublishMachineAddr). Before that
		// there is no machine URL yet; fall back to the main listener (tokens only).
		addr = PublishedMachineAddr()
	}
	if addr == "" {
		addr = strings.TrimSpace(c.Addr)
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		host, port, _ = net.SplitHostPort(DefaultAddr)
	}
	h := strings.ToLower(strings.Trim(host, "[]"))
	if ip := net.ParseIP(h); h == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

// CloudBaseURL is the http(s) base URL cloud sandboxes use to reach this server:
// TON618_CLOUD_SERVER_URL, else TON618_PUBLIC_URL; "" when neither is set (sandboxes on a remote
// endpoint can't reach a server without one; the local fake provider gets the listen address).
func (c Config) CloudBaseURL() string {
	if v := strings.TrimRight(strings.TrimSpace(c.CloudServerURL), "/"); v != "" {
		return v
	}
	return strings.TrimRight(strings.TrimSpace(c.PublicURL), "/")
}

// CloudWSURL is the /ws/nodes URL a sandbox daemon dials (ws or wss to match CloudBaseURL).
func (c Config) CloudWSURL() string {
	return WSURLFor(c.CloudBaseURL())
}

// WSURLFor turns an http(s) base URL into its /ws/nodes URL ("" for "").
func WSURLFor(base string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	switch {
	case base == "":
		return ""
	case strings.HasPrefix(base, "https://"):
		base = "wss://" + strings.TrimPrefix(base, "https://")
	case strings.HasPrefix(base, "http://"):
		base = "ws://" + strings.TrimPrefix(base, "http://")
	}
	return base + "/ws/nodes"
}

// MachineWSURL is the /ws/nodes URL a daemon inside a machine dials: TON618_MACHINE_SERVER_WS
// when set, else MachineBaseURL with http(s) → ws(s).
func (c Config) MachineWSURL() string {
	if v := strings.TrimSpace(c.Machines.ServerWSURL); v != "" {
		return v
	}
	base := c.MachineBaseURL()
	switch {
	case strings.HasPrefix(base, "https://"):
		base = "wss://" + strings.TrimPrefix(base, "https://")
	case strings.HasPrefix(base, "http://"):
		base = "ws://" + strings.TrimPrefix(base, "http://")
	}
	return base + "/ws/nodes"
}

// ResolveBillingEnforced reads TON618_BILLING ("on"/"off", also true/false/1/0). Unset or
// unrecognized: credits are enforced only on a hosted ton618, a jwt server that takes payments
// (Stripe) or sells Official models through ton618's own gateway . A local-mode
// server or a friend's self-hosted one is someone's own install: its users run their own
// subscriptions and machines, so ton618 never gates or warns about credits there.
func ResolveBillingEnforced(raw, authMode string, hostedBilling bool) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "on", "true", "1", "yes", "enforce", "enforced", "hosted":
		return true
	case "off", "false", "0", "no", "disabled", "self-hosted":
		return false
	}
	return authMode == "jwt" && hostedBilling
}

// OfficialRoutesOff reads TON618_OFFICIAL_ROUTES: "off" (or false/0/no/disabled) turns the
// Official routes off; anything else, including unset, keeps them (the default).
func OfficialRoutesOff(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "off", "false", "0", "no", "disabled":
		return true
	}
	return false
}

// DefaultOfficialUpstreamURL is the official gateway upstream when neither
// TON618_OFFICIAL_UPSTREAM_URL nor TON618_MAGPIE_URL is set: the local Magpie gateway.
const DefaultOfficialUpstreamURL = "http://127.0.0.1:3425"

// OfficialUpstream returns the official model gateway's upstream base URL and bearer key:
// OfficialGateway.UpstreamURL, else MagpieURL, else local Magpie; key UpstreamKey or "magpie".
// Production (TON618_ENV=production) never falls back to a local Magpie: without an explicit
// upstream the base URL is empty and the gateway reports "not configured" (unless every model
// is routed per maker).
func (c Config) OfficialUpstream() (baseURL, key string) {
	baseURL = c.OfficialGateway.UpstreamURL
	if baseURL == "" {
		baseURL = strings.TrimRight(strings.TrimSpace(c.MagpieURL), "/")
	}
	if baseURL == "" && c.Env != "production" {
		baseURL = DefaultOfficialUpstreamURL
	}
	key = c.OfficialGateway.UpstreamKey
	if key == "" {
		key = "magpie"
	}
	return baseURL, key
}

// DefaultSSHControlDir returns a short /tmp path suitable for macOS's 104-byte Unix sun_path limit.
func DefaultSSHControlDir() string {
	return fmt.Sprintf("/tmp/ton618-ssh-%d", os.Getuid())
}

// ExpandHome replaces a leading "~" or "~/" with the current user's home directory.
func ExpandHome(path string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return ""
	}
	if trimmed == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
		return trimmed
	}
	if strings.HasPrefix(trimmed, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, trimmed[2:])
		}
	}
	return trimmed
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return b
}

func envInt(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

func envInt64(key string, fallback int64) int64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

func envFloat(key string, fallback float64) float64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return fallback
	}
	return f
}

// TelemetryDSN returns the telemetry database URL: explicit, or the main DSN with the database
// name suffixed "_telemetry".
func (c Config) TelemetryDSN() string {
	if c.TelemetryDatabaseURL != "" {
		return c.TelemetryDatabaseURL
	}
	return DeriveTelemetryDSN(c.DatabaseURL)
}

// DeriveTelemetryDSN appends "_telemetry" to the database name of a postgres URL.
func DeriveTelemetryDSN(dsn string) string {
	q := ""
	base := dsn
	if i := strings.Index(dsn, "?"); i >= 0 {
		base, q = dsn[:i], dsn[i:]
	}
	slash := strings.LastIndex(base, "/")
	if slash < 0 || slash < strings.Index(base, "://")+3 {
		return dsn
	}
	return base + "_telemetry" + q
}

func normalizeAuthMode(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "jwt":
		return "jwt"
	default:
		return "local"
	}
}

func normalizeHarness(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "codex":
		return "codex"
	case "opencode":
		return "opencode"
	default:
		return "claude-code"
	}
}

// SplitList splits a comma- or whitespace-separated env value, dropping empty items.
func SplitList(v string) []string {
	return strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' })
}
