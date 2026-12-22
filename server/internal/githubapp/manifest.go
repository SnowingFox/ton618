package githubapp

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/netguard"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// DefaultBaseURL is the browser-facing ton618 URL in local development (Vite on :5178, which
// proxies /api to the server).
const DefaultBaseURL = "http://localhost:5178"

// Paths on the browser-facing base URL that the manifest points at.
const (
	ManifestCallbackPath = "/settings/github-app/callback" // SPA page: completes the conversion
	OAuthCallbackPath    = "/api/auth/github/callback"     // server: OAuth sign-in
	// SetupPath is the app's setup URL: GitHub returns here after an install or a repository
	// change with installation_id, setup_action and our state. The server verifies the state
	// and links only installations the user's own token can see (Settings → Integrations).
	SetupPath = "/api/integrations/github/callback"
)

// DefaultPermissions are the repository and account permissions the platform app asks for:
// cloud agents clone, push, open PRs and issues, read CI; sign-in reads email and org
// membership (for org: allowlists).
var DefaultPermissions = map[string]string{
	"contents":        "write",
	"pull_requests":   "write",
	"issues":          "write",
	"metadata":        "read",
	"actions":         "read",
	"checks":          "read",
	"statuses":        "write",
	"workflows":       "write",
	"members":         "read",
	"email_addresses": "read",
}

// ManifestInput customizes the manifest. Zero values use the defaults.
type ManifestInput struct {
	Name    string `json:"name,omitempty"`
	Org     string `json:"org,omitempty"`
	BaseURL string `json:"baseUrl,omitempty"`
}

// Manifest is a GitHub App manifest (docs: registering-a-github-app-from-a-manifest).
type Manifest struct {
	Name                  string            `json:"name"`
	URL                   string            `json:"url"`
	Description           string            `json:"description,omitempty"`
	HookAttributes        *HookAttributes   `json:"hook_attributes,omitempty"`
	RedirectURL           string            `json:"redirect_url"`
	CallbackURLs          []string          `json:"callback_urls"`
	SetupURL              string            `json:"setup_url"`
	SetupOnUpdate         bool              `json:"setup_on_update"`
	RequestOAuthOnInstall bool              `json:"request_oauth_on_install"`
	Public                bool              `json:"public"`
	DefaultPermissions    map[string]string `json:"default_permissions"`
	DefaultEvents         []string          `json:"default_events"`
}

// HookAttributes configures the app's webhook. It starts inactive: installations are polled.
type HookAttributes struct {
	URL    string `json:"url"`
	Active bool   `json:"active"`
}

// ManifestForm is what a browser POSTs to GitHub to register the app.
type ManifestForm struct {
	PostURL  string   `json:"postUrl"`
	Manifest string   `json:"manifest"`
	State    string   `json:"state"`
	BaseURL  string   `json:"baseUrl"`
	Parsed   Manifest `json:"parsedManifest"`
}

var (
	orgRe     = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
	appNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,33}$`)
)

// NormalizeBaseURL validates the browser-facing base URL (http(s), no path/query).
func NormalizeBaseURL(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return DefaultBaseURL, nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.User != nil {
		return "", fmt.Errorf("baseUrl %q must be an http(s) origin like %s", raw, DefaultBaseURL)
	}
	return u.Scheme + "://" + u.Host, nil
}

// BuildManifest returns the manifest form for the platform app.
//
// Choices (GitHub docs, checked 2026-12):
//   - public: a private app can only be installed on the account that owns it; other users
//     and orgs need a public app to install it on their repositories.
//   - request_oauth_on_install is off: with it on, GitHub ignores setup_url and sends users
//     to the callback URL without our state, so the sign-in can't be verified. Instead the
//     setup page sends a user who isn't signed in through "Continue with GitHub", which
//     returns them to the same page.
//   - setup_on_update: adding or removing repositories also returns to ton618, which
//     re-syncs installations (no webhooks locally).
//   - Expiring user tokens are the default for new apps (the manifest has no field for it).
//   - hook_attributes is left out when GitHub can't reach this server: GitHub checks the address
//     even of an inactive hook, and would refuse the whole manifest.
func BuildManifest(in ManifestInput, webBase, suffix string) (ManifestForm, error) {
	base, err := NormalizeBaseURL(in.BaseURL)
	if err != nil {
		return ManifestForm{}, err
	}
	org := strings.TrimSpace(in.Org)
	if org != "" && !orgRe.MatchString(org) {
		return ManifestForm{}, fmt.Errorf("%q is not a GitHub organization name", org)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = "ton618-" + suffix
	}
	if !appNameRe.MatchString(name) {
		return ManifestForm{}, errors.New("app name must be 1-34 letters, digits, spaces, dots, dashes or underscores")
	}
	perms := make(map[string]string, len(DefaultPermissions))
	for k, v := range DefaultPermissions {
		perms[k] = v
	}
	m := Manifest{
		Name:                  name,
		URL:                   base,
		Description:           "ton618 cloud agents: sign in with GitHub and let agents clone, push and open pull requests on the repositories you choose.",
		HookAttributes:        manifestHook(base),
		RedirectURL:           base + ManifestCallbackPath,
		CallbackURLs:          []string{base + OAuthCallbackPath},
		SetupURL:              base + SetupPath,
		SetupOnUpdate:         true,
		RequestOAuthOnInstall: false,
		Public:                true,
		DefaultPermissions:    perms,
		DefaultEvents:         []string{},
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return ManifestForm{}, err
	}
	state := randomHex(16)
	post := strings.TrimRight(webBase, "/") + "/settings/apps/new"
	if org != "" {
		post = strings.TrimRight(webBase, "/") + "/organizations/" + url.PathEscape(org) + "/settings/apps/new"
	}
	return ManifestForm{PostURL: post + "?state=" + state, Manifest: string(raw), State: state, BaseURL: base, Parsed: m}, nil
}

// manifestHook is the app's webhook, or nil when base is an address GitHub can't reach: this
// computer, a private network, or a name that only a local network knows.
func manifestHook(base string) *HookAttributes {
	u, err := url.Parse(base)
	if err != nil {
		return nil
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if addr, err := netip.ParseAddr(host); err == nil {
		if !netguard.IsPublic(addr) {
			return nil
		}
	} else if !strings.Contains(host, ".") {
		return nil
	}
	for _, local := range []string{".localhost", ".local", ".internal", ".lan", ".home.arpa"} {
		if strings.HasSuffix(host, local) {
			return nil
		}
	}
	return &HookAttributes{URL: base + "/api/webhooks/github"}
}

// NewState returns a random state value for OAuth and manifest flows.
func NewState() string { return randomHex(16) }

// ShortSuffix is a short random suffix for unique app names.
func ShortSuffix() string { return randomHex(3) }

func auditEntry(now time.Time, workspaceID, actorKind, actorID, action, outcome string, detail map[string]any) telemetry.AuditEntry {
	return telemetry.AuditEntry{Time: now.UTC(), WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: action, Resource: "github", Outcome: outcome, Detail: detail}
}

// Audit records a github_app.* / auth.* entry (never with secrets).
func (p *Platform) Audit(workspaceID, actorKind, actorID, action, outcome string, detail map[string]any) {
	p.audit(workspaceID, actorKind, actorID, action, outcome, detail)
}
