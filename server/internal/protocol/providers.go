package protocol

// ModelRouteKind matches @ton618/core/protocol ModelRouteKind.
type ModelRouteKind string

const (
	RouteKindSubscription ModelRouteKind = "subscription"
	RouteKindMagpie       ModelRouteKind = "magpie"
	RouteKindBYOK         ModelRouteKind = "byok"
	RouteKindBuiltin      ModelRouteKind = "builtin"
	// RouteKindOfficial is the ton618 official gateway (/gateway/official/v1), billed with
	// workspace credits; upstream is Magpie locally, a managed provider pool in production.
	RouteKindOfficial ModelRouteKind = "official"
)

// ModelPricing matches @ton618/core/protocol ModelPricing (USD per 1M tokens).
type ModelPricing struct {
	InputPer1M      *float64 `json:"inputPer1M,omitempty"`
	OutputPer1M     *float64 `json:"outputPer1M,omitempty"`
	CacheReadPer1M  *float64 `json:"cacheReadPer1M,omitempty"`
	CacheWritePer1M *float64 `json:"cacheWritePer1M,omitempty"`
}

// ModelCatalogEntry matches @ton618/core/protocol ModelCatalogEntry.
type ModelCatalogEntry struct {
	ID              string         `json:"id"`
	Key             string         `json:"key"`
	Name            string         `json:"name"`
	Provider        string         `json:"provider"`
	RouteID         string         `json:"routeId"`
	RouteKind       ModelRouteKind `json:"routeKind"`
	RouteLabel      string         `json:"routeLabel"`
	RouteScope      string         `json:"routeScope,omitempty"`
	Harnesses       []HarnessID    `json:"harnesses"`
	ContextWindow   int            `json:"contextWindow"`
	MaxOutputTokens *int           `json:"maxOutputTokens,omitempty"`
	Efforts         []EffortLevel  `json:"efforts"`
	SupportsFast    bool           `json:"supportsFast,omitempty"`
	Pricing         *ModelPricing  `json:"pricing,omitempty"`
	Featured        bool           `json:"featured,omitempty"`
	Badge           string         `json:"badge,omitempty"`
	ProviderModelID string         `json:"providerModelId,omitempty"`
	Older           bool           `json:"older,omitempty"`
	// Maker is the company that makes the model (anthropic, openai, xai, moonshotai, zai,
	// deepseek, google, qwen, minimax); the picker groups Official models by it.
	Maker string `json:"maker,omitempty"`
	// BYOK: the model can also run on the user's own key from its maker.
	BYOK bool `json:"byok,omitempty"`
	// Unavailable is a hint that the route can't run right now (no connection, gateway not
	// configured). Pickers never show it: every model stays selectable, the turn fails at run
	// time with an actionable error (turn.RoutePreflight). It only steers the default pick.
	// UnavailableReason says why and Connect names what fixes it ("official" | "codex" | "claude").
	Unavailable       bool   `json:"unavailable,omitempty"`
	UnavailableReason string `json:"unavailableReason,omitempty"`
	// UnavailableCode is the machine form of UnavailableReason (TON-144): "not_connected" (a CLI
	// subscription found on a device that the user hasn't connected), "signed_out",
	// "official_unavailable". Pickers list these entries muted with the reason, not selectable.
	UnavailableCode string `json:"unavailableCode,omitempty"`
	Connect         string `json:"connect,omitempty"`
	// SignedOut: a subscription whose CLI is installed but signed out on the caller's computer,
	// with no web sign-in. Pickers don't offer it (it stays resolvable for a thread already on it).
	SignedOut bool `json:"signedOut,omitempty"`
	// PriceNote describes long-context pricing ("Above 272K context: $16.00 in / $60.00 out").
	PriceNote string `json:"priceNote,omitempty"`
}

// ModelConnection matches @ton618/core/protocol ModelConnection: a subscription the user signed
// in to on the web (never carries a token).
type ModelConnection struct {
	ID           string `json:"id"`
	Provider     string `json:"provider"` // "codex" | "claude"
	Label        string `json:"label"`
	AccountLabel string `json:"accountLabel,omitempty"`
	PlanType     string `json:"planType,omitempty"`
	Status       string `json:"status"` // "connected" | "needs_reconnect"
	LastError    string `json:"lastError,omitempty"`
	ExpiresAt    string `json:"expiresAt,omitempty"`
	CreatedAt    string `json:"createdAt"`
	UpdatedAt    string `json:"updatedAt"`
}

// CodexDeviceSession matches @ton618/core/protocol CodexDeviceSession.
type CodexDeviceSession struct {
	SessionID       string           `json:"sessionId"`
	Status          string           `json:"status"` // pending | connected | expired | denied | error
	UserCode        string           `json:"userCode"`
	VerificationURL string           `json:"verificationUrl"`
	Interval        int              `json:"interval"`
	ExpiresAt       string           `json:"expiresAt"`
	Message         string           `json:"message,omitempty"`
	Connection      *ModelConnection `json:"connection,omitempty"`
}

// QuotaWindow matches @ton618/core/protocol QuotaWindow.
type QuotaWindow struct {
	ID            string  `json:"id"`
	Label         string  `json:"label"`
	WindowMinutes *int    `json:"windowMinutes,omitempty"`
	UsedPercent   float64 `json:"usedPercent"`
	LeftPercent   float64 `json:"leftPercent"`
	ResetsAt      string  `json:"resetsAt,omitempty"`
	Status        string  `json:"status,omitempty"`
	LimitedModel  string  `json:"limitedModel,omitempty"`
}

// QuotaSource matches @ton618/core/protocol QuotaSource.
type QuotaSource string

const (
	QuotaSourceMagpie QuotaSource = "magpie"
	QuotaSourceCLI    QuotaSource = "cli"
	QuotaSourceLive   QuotaSource = "live"
)

// QuotaAuthState matches @ton618/core/protocol QuotaAuthState.
type QuotaAuthState string

const (
	AuthStateSubscription QuotaAuthState = "subscription"
	AuthStateAPIKey       QuotaAuthState = "api_key"
	AuthStateSignedOut    QuotaAuthState = "signed_out"
	AuthStateMissing      QuotaAuthState = "missing"
	AuthStateUnknown      QuotaAuthState = "unknown"
)

// QuotaStatus matches @ton618/core/protocol QuotaStatus.
type QuotaStatus struct {
	ID           string         `json:"-"` // internal DB key
	WorkspaceID  string         `json:"-"` // internal DB scope
	TargetID     string         `json:"targetId"`
	NodeID       string         `json:"nodeId"`
	Provider     string         `json:"provider"`
	Source       QuotaSource    `json:"source"`
	AuthState    QuotaAuthState `json:"authState"`
	PlanTier     string         `json:"planTier,omitempty"`
	AccountLabel string         `json:"accountLabel,omitempty"`
	Balance      string         `json:"balance,omitempty"`
	Windows      []QuotaWindow  `json:"windows"`
	ProbedAt     string         `json:"probedAt,omitempty"`
	UpdatedAt    string         `json:"updatedAt"`
	// Connected is set per caller on CLI subscription quotas (claude, codex, opencode) (TON-144):
	// true when the caller clicked Connect for that provider or signed in to it on the web.
	// Detection alone never connects a subscription; unset on other quotas.
	Connected *bool `json:"connected,omitempty"`
}

// FavoriteModelSlot matches @ton618/core/protocol FavoriteModelSlot.
type FavoriteModelSlot struct {
	ModelKey string      `json:"modelKey"`
	RouteID  string      `json:"routeId"`
	Effort   EffortLevel `json:"effort,omitempty"`
	FastMode bool        `json:"fastMode,omitempty"`
}

// ProviderConfig matches @ton618/core/protocol ProviderConfig.
// Raw APIKey is never serialized to JSON.
type ProviderConfig struct {
	ID          string            `json:"id"`
	WorkspaceID string            `json:"workspaceId,omitempty"`
	OwnerUserID string            `json:"ownerUserId,omitempty"`
	Scope       string            `json:"scope,omitempty"` // "workspace" | "personal"
	Name        string            `json:"name"`
	Kind        string            `json:"kind"`
	RouteKind   ModelRouteKind    `json:"routeKind"`
	BaseURL     string            `json:"baseUrl,omitempty"`
	WireAPI     string            `json:"wireApi,omitempty"`
	HasAPIKey   bool              `json:"hasApiKey,omitempty"`
	APIKeyHint  string            `json:"apiKeyHint,omitempty"`
	APIKey      string            `json:"-"` // never serialized to clients
	Headers     map[string]string `json:"headers,omitempty"`
	Models      []string          `json:"models,omitempty"`
	Enabled     bool              `json:"enabled"`
	Discovered  bool              `json:"discovered,omitempty"`
	CreatedAt   string            `json:"createdAt"`
	UpdatedAt   string            `json:"updatedAt"`
}

// DiscoveredProvider matches @ton618/core/protocol DiscoveredProvider.
type DiscoveredProvider struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Kind         string         `json:"kind"`
	RouteKind    ModelRouteKind `json:"routeKind"`
	Source       string         `json:"source"`
	BaseURL      string         `json:"baseUrl,omitempty"`
	Available    bool           `json:"available"`
	Configured   bool           `json:"configured,omitempty"`
	AccountLabel string         `json:"accountLabel,omitempty"`
	PlanTier     string         `json:"planTier,omitempty"`
	Balance      string         `json:"balance,omitempty"`
	Models       []string       `json:"models,omitempty"`
	Details      map[string]any `json:"details,omitempty"`
}

// MCPServer matches @ton618/core/protocol MCPServer.
type MCPServer struct {
	ID          string            `json:"id"`
	WorkspaceID string            `json:"workspaceId,omitempty"`
	OwnerUserID string            `json:"ownerUserId,omitempty"`
	ProjectID   string            `json:"projectId,omitempty"`
	Name        string            `json:"name"`
	Transport   string            `json:"transport"` // "stdio" | "http" | "sse" | "streamable_http"
	Scope       string            `json:"scope"`     // "workspace" | "project" | "user" | "personal"
	Command     string            `json:"command,omitempty"`
	Args        []string          `json:"args,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	URL         string            `json:"url,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	Enabled     bool              `json:"enabled"`
	Status      string            `json:"status,omitempty"`
	LastError   string            `json:"lastError,omitempty"`
	CreatedAt   string            `json:"createdAt"`
	UpdatedAt   string            `json:"updatedAt"`
}

// WorkspaceSkill is a reusable SKILL.md imported from local CLIs (~/.claude, ~/.codex, ~/.agents)
// or created manually, shared at workspace or personal scope and automatically synced to cloud machines.
type WorkspaceSkill struct {
	ID          string            `json:"id"`
	WorkspaceID string            `json:"workspaceId,omitempty"`
	OwnerUserID string            `json:"ownerUserId,omitempty"`
	Scope       string            `json:"scope"` // "workspace" | "personal"
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Source      string            `json:"source,omitempty"` // "claude-code" | "codex" | "agents" | "manual"
	Content     string            `json:"content"`
	Files       map[string]string `json:"files,omitempty"`
	Enabled     bool              `json:"enabled"`
	CreatedAt   string            `json:"createdAt"`
	UpdatedAt   string            `json:"updatedAt"`
}

// GatewayRelayStatus reports the live status of the Magpie local/daemon gateway relay.
type GatewayRelayStatus struct {
	Mode              string `json:"mode"` // "relay"
	DaemonOnline      bool   `json:"daemonOnline"`
	ActiveNodeID      string `json:"activeNodeId,omitempty"`
	ActiveNodeName    string `json:"activeNodeName,omitempty"`
	MagpieReachable   bool   `json:"magpieReachable"`
	MagpieURL         string `json:"magpieUrl,omitempty"`
	RelayBaseURL      string `json:"relayBaseUrl"`
	OfficialAvailable bool   `json:"officialAvailable"`
	// OfficialConfigured: the server has an upstream for the official gateway; OfficialReason
	// says why the official models can't run when they can't.
	OfficialConfigured bool   `json:"officialConfigured"`
	OfficialReason     string `json:"officialReason,omitempty"`
	// OfficialOff: this server has no Official provider at all (TON618_OFFICIAL_ROUTES=off);
	// clients hide every Official surface instead of showing it unavailable (TON-200).
	OfficialOff bool `json:"officialOff,omitempty"`
}
