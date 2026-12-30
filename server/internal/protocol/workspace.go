package protocol

// UserPreferences matches @ton618/core/protocol UserPreferences.
type UserPreferences struct {
	UserID          string              `json:"-"`
	WorkspaceID     string              `json:"-"`
	ThemeMode       string              `json:"themeMode"`  // "light" | "dark" | "system"
	ColorTheme      string              `json:"colorTheme"` // "default" | ...
	CodeFontSize    int                 `json:"codeFontSize"`
	DiffView        string              `json:"diffView"`   // "unified" | "split"
	DiffColors      string              `json:"diffColors"` // "red-green" | "blue-orange"
	BgEffect        string              `json:"bgEffect"`   // "none" | "grain"
	EnterToSend     bool                `json:"enterToSend"`
	DefaultHarness  HarnessID           `json:"defaultHarness"`
	DefaultModelKey string              `json:"defaultModelKey,omitempty"`
	DefaultRouteID  string              `json:"defaultRouteId,omitempty"`
	DefaultEffort   EffortLevel         `json:"defaultEffort"`
	DefaultFastMode bool                `json:"defaultFastMode"`
	ModelGrouping   string              `json:"modelGrouping"` // "route" | "provider"
	Favorites       []FavoriteModelSlot `json:"favorites"`
	// DismissedCards: sidebar cards the person closed ("finish-setup", "magpie-guide", "connect-github"; TON-196).
	DismissedCards []string `json:"dismissedCards"`
	// AnswerAds: ads may stand under this person's answers, where the site has ads (TON-409).
	AnswerAds bool   `json:"answerAds"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

// Workspace matches @ton618/core/protocol Workspace.
type Workspace struct {
	ID                      string `json:"id"`
	Name                    string `json:"name"`
	Slug                    string `json:"slug"`
	Kind                    string `json:"kind,omitempty"`                    // "personal" | "team"
	DefaultThreadVisibility string `json:"defaultThreadVisibility,omitempty"` // "workspace" | "private"
	AllowPrivateThreads     bool   `json:"allowPrivateThreads"`
	// PRIdentity is who agents push and open pull requests as (TON-348): "app" (the workspace
	// GitHub App's bot), "device" (the computer's own git/gh login) or "" (auto: the App when an
	// installation covers the repository, else the device).
	PRIdentity string `json:"prIdentity"`
	// LogoURL is a path on this server (/api/pictures/…) or "" (TON-622).
	LogoURL string `json:"logoUrl,omitempty"`
	// IssuePrefix stands before the numbers of issues without a project; "" is the default.
	IssuePrefix string `json:"issuePrefix,omitempty"`
	Role        string `json:"role,omitempty"` // caller's role when returned per-user
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
}

// User matches @ton618/core/protocol User.
type User struct {
	ID                 string `json:"id"`
	WorkspaceID        string `json:"-"`
	DefaultWorkspaceID string `json:"defaultWorkspaceId,omitempty"`
	Name               string `json:"name"`
	Email              string `json:"email,omitempty"`
	AvatarURL          string `json:"avatarUrl,omitempty"`
	Role               string `json:"role,omitempty"`
	OnboardedAt        string `json:"onboardedAt,omitempty"`
	EmailVerifiedAt    string `json:"emailVerifiedAt,omitempty"`
	CreatedAt          string `json:"createdAt,omitempty"`
}

// BootstrapResponse matches @ton618/core/protocol BootstrapResponse.
type BootstrapResponse struct {
	Version       string              `json:"version,omitempty"`
	AuthMode      string              `json:"authMode"`
	User          User                `json:"user"`
	Workspace     Workspace           `json:"workspace"`
	Nodes         []NodeInfo          `json:"nodes"`
	Targets       []ExecutionTarget   `json:"targets"`
	Projects      []Project           `json:"projects"`
	Providers     []ProviderConfig    `json:"providers"`
	Models        []ModelCatalogEntry `json:"models"`
	Quotas        []QuotaStatus       `json:"quotas"`
	Preferences   UserPreferences     `json:"preferences"`
	Captains      []CaptainCard       `json:"captains"`
	Jobs          []BackgroundJob     `json:"jobs"`
	GatewayStatus *GatewayRelayStatus `json:"gatewayStatus,omitempty"`
	// CodeProvider is null on a server without one: projects are folders on people's own computers there.
	CodeProvider *CodeProvider `json:"codeProvider"`
	// Billing is BillingLimits, BillingUse or BillingNone.
	Billing string `json:"billing,omitempty"`
}

// What Settings > Billing shows (TON-630).
const (
	BillingLimits = "limits" // plans, credits and limits hold
	BillingUse    = "use"    // no limit holds: only what was used
	BillingNone   = "none"   // no limit holds and nothing was used: no such page
)

// CodeProvider is the one Git host a server works with (TON-534). Whether the person is connected says the entry with the same
// id in GET /api/integrations.
type CodeProvider struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Connect is the button that connects the person's account.
	Connect FixButton `json:"connect"`
}
