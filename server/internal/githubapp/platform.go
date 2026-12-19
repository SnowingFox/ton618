package githubapp

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// Sealer seals secrets at rest (grants.SecretBox).
type Sealer interface {
	Seal(plaintext, aad []byte) ([]byte, error)
	Open(sealed, aad []byte) ([]byte, error)
}

// TokenRefreshMargin: cached tokens are replaced this long before they expire.
const TokenRefreshMargin = 5 * time.Minute

// Options configures a Platform. Everything but DB and Secrets is optional.
type Options struct {
	DB         *db.DB
	Secrets    Sealer
	APIBaseURL string // default https://api.github.com
	WebBaseURL string // default https://github.com
	HTTPClient *http.Client
	Telemetry  telemetry.Sink
	Now        func() time.Time
	// InstallSyncInterval bounds how often a repo lookup that finds no installation re-lists
	// the app's installations (no webhooks locally). Default 30 s.
	InstallSyncInterval time.Duration
	// App is the deployment's own GitHub App (GALAXIA_GITHUB_APP_*). When set it wins over the
	// manifest-registered app in the database, which stays the self-host fallback.
	App *StaticApp
	// MultiTenant: workspaces belong to different people (jwt auth mode). The app's own list
	// of installations is then never copied into a workspace; installations are linked only
	// through a user's token, like with App (TON-117).
	MultiTenant bool
}

// StaticApp is a GitHub App configured by the deployment (environment variables) instead of
// registered through the manifest flow. One app serves every workspace, so an installation is
// only linked to a workspace through a user who can see it on GitHub.
type StaticApp struct {
	AppID         int64
	Slug          string
	ClientID      string
	ClientSecret  string
	PrivateKeyPEM string
	WebhookSecret string
	// BaseURL is the browser-facing galaxia URL (GALAXIA_PUBLIC_URL) the app's callback URL
	// points at; empty = the request's origin.
	BaseURL string
}

// Where the platform app comes from (AppInfo.Source).
const (
	SourceEnv      = "env"      // GALAXIA_GITHUB_APP_*
	SourceManifest = "manifest" // registered from galaxia (self-host)
)

// ErrEnvManaged refuses manifest registration and deletion while the deployment configures
// its own app.
var ErrEnvManaged = errors.New("the GitHub App is configured by the server environment (GALAXIA_GITHUB_APP_*)")

// Platform is the server's GitHub App.
type Platform struct {
	db       *db.DB
	box      Sealer
	http     *http.Client
	api, web string
	sink     telemetry.Sink
	now      func() time.Time
	syncGap  time.Duration
	static   *StaticApp
	// multiTenant: never copy the app's installation list into a workspace (Options.MultiTenant).
	multiTenant bool

	mu         sync.Mutex
	app        *loadedApp
	instTokens map[string]Token
	lastSync   map[string]time.Time
	userLocks  map[string]*sync.Mutex
	repos      repoCache
}

type loadedApp struct {
	row           db.GitHubAppRow
	key           *rsa.PrivateKey
	clientSecret  string
	webhookSecret string
	source        string
}

// Token is a short-lived GitHub token. Value is the secret; never log it.
type Token struct {
	Value     string
	ExpiresAt time.Time
}

// New builds the platform.
func New(opts Options) *Platform {
	p := &Platform{
		db: opts.DB, box: opts.Secrets, http: opts.HTTPClient, sink: opts.Telemetry, now: opts.Now,
		api: strings.TrimRight(opts.APIBaseURL, "/"), web: strings.TrimRight(opts.WebBaseURL, "/"),
		syncGap: opts.InstallSyncInterval, static: opts.App, multiTenant: opts.MultiTenant,
		instTokens: map[string]Token{}, lastSync: map[string]time.Time{}, userLocks: map[string]*sync.Mutex{},
	}
	if p.http == nil {
		p.http = &http.Client{Timeout: 30 * time.Second}
	}
	if p.api == "" {
		p.api = DefaultAPIBaseURL
	}
	if p.web == "" {
		p.web = DefaultWebBaseURL
	}
	if p.sink == nil {
		p.sink = telemetry.NoopSink{}
	}
	if p.now == nil {
		p.now = func() time.Time { return time.Now().UTC() }
	}
	if p.syncGap == 0 {
		p.syncGap = 30 * time.Second
	}
	return p
}

// WebBaseURL is where the manifest form and OAuth pages live.
func (p *Platform) WebBaseURL() string { return p.web }

// --- app registration ---

// AppInfo is the platform app without secrets.
type AppInfo struct {
	AppID       int64             `json:"appId"`
	Slug        string            `json:"slug"`
	Name        string            `json:"name"`
	Owner       string            `json:"owner"`
	OwnerType   string            `json:"ownerType,omitempty"`
	HTMLURL     string            `json:"htmlUrl"`
	ClientID    string            `json:"clientId"`
	InstallURL  string            `json:"installUrl"`
	SettingsURL string            `json:"settingsUrl"`
	Permissions map[string]string `json:"permissions"`
	// BaseURL is the browser-facing galaxia URL the app's callbacks point at (OAuth
	// redirect_uri = BaseURL + OAuthCallbackPath).
	BaseURL   string    `json:"baseUrl,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	// Source is env (GALAXIA_GITHUB_APP_*) or manifest (registered from galaxia, self-host).
	Source string `json:"source"`
}

func (p *Platform) infoFrom(row db.GitHubAppRow) AppInfo {
	info := p.rowInfo(row)
	info.Source = SourceManifest
	return info
}

func (p *Platform) infoFor(a *loadedApp) AppInfo {
	info := p.rowInfo(a.row)
	info.Source = a.source
	return info
}

func (p *Platform) rowInfo(row db.GitHubAppRow) AppInfo {
	settings := p.web + "/settings/apps/" + row.Slug
	if strings.EqualFold(row.OwnerType, "Organization") {
		settings = p.web + "/organizations/" + row.OwnerLogin + "/settings/apps/" + row.Slug
	}
	perms := row.Permissions
	if perms == nil {
		perms = map[string]string{}
	}
	return AppInfo{
		AppID: row.AppID, Slug: row.Slug, Name: row.Name, Owner: row.OwnerLogin, OwnerType: row.OwnerType,
		HTMLURL: row.HTMLURL, ClientID: row.ClientID, InstallURL: p.InstallURL(row.Slug), SettingsURL: settings,
		Permissions: perms, BaseURL: row.BaseURL, CreatedAt: row.CreatedAt,
	}
}

// InstallURL is where a user installs the app on more accounts or repositories.
func (p *Platform) InstallURL(slug string) string {
	return p.web + "/apps/" + url.PathEscape(slug) + "/installations/new"
}

// App returns the registered app (ErrNotConfigured when none).
func (p *Platform) App(ctx context.Context) (AppInfo, error) {
	a, err := p.loadApp(ctx)
	if err != nil {
		return AppInfo{}, err
	}
	return p.infoFor(a), nil
}

// EnvManaged reports whether the deployment configures the app (GALAXIA_GITHUB_APP_*).
func (p *Platform) EnvManaged() bool { return p.static != nil }

// WebhookSecret returns the app's webhook secret ("" when none is configured).
func (p *Platform) WebhookSecret(ctx context.Context) (string, error) {
	a, err := p.loadApp(ctx)
	if err != nil {
		return "", err
	}
	return a.webhookSecret, nil
}

// Configured reports whether an app is registered.
func (p *Platform) Configured(ctx context.Context) bool {
	_, err := p.loadApp(ctx)
	return err == nil
}

func appAAD(field string) []byte { return []byte("github_app/" + db.PlatformGitHubAppID + "/" + field) }

func (p *Platform) loadApp(ctx context.Context) (*loadedApp, error) {
	p.mu.Lock()
	cached := p.app
	p.mu.Unlock()
	if cached != nil {
		return cached, nil
	}
	if p.static != nil {
		return p.loadStatic()
	}
	if p.db == nil {
		return nil, ErrNotConfigured
	}
	row, err := p.db.GetGitHubApp(ctx)
	if errors.Is(err, db.ErrNotFound) {
		return nil, ErrNotConfigured
	}
	if err != nil {
		return nil, err
	}
	if p.box == nil {
		return nil, errors.New("no secret key configured: the GitHub App's keys can't be opened")
	}
	pemBytes, err := p.box.Open(row.PrivateKeyEnc, appAAD("private_key"))
	if err != nil {
		return nil, fmt.Errorf("open github app private key: %w", err)
	}
	key, err := ParsePrivateKey(pemBytes)
	if err != nil {
		return nil, err
	}
	secret, err := p.box.Open(row.ClientSecretEnc, appAAD("client_secret"))
	if err != nil {
		return nil, fmt.Errorf("open github app client secret: %w", err)
	}
	a := &loadedApp{row: row, key: key, clientSecret: string(secret), source: SourceManifest}
	if len(row.WebhookSecretEnc) > 0 {
		if hook, err := p.box.Open(row.WebhookSecretEnc, appAAD("webhook_secret")); err == nil {
			a.webhookSecret = string(hook)
		}
	}
	p.mu.Lock()
	p.app = a
	p.mu.Unlock()
	return a, nil
}

// loadStatic builds the environment-configured app. Its permissions are read from GitHub on
// first use (appPermissions).
func (p *Platform) loadStatic() (*loadedApp, error) {
	st := p.static
	key, err := ParsePrivateKey([]byte(st.PrivateKeyPEM))
	if err != nil {
		return nil, fmt.Errorf("GALAXIA_GITHUB_APP_PRIVATE_KEY: %w", err)
	}
	a := &loadedApp{
		row: db.GitHubAppRow{AppID: st.AppID, Slug: st.Slug, Name: st.Slug, ClientID: st.ClientID,
			HTMLURL: p.web + "/apps/" + url.PathEscape(st.Slug), BaseURL: strings.TrimRight(st.BaseURL, "/")},
		key: key, clientSecret: st.ClientSecret, webhookSecret: st.WebhookSecret, source: SourceEnv,
	}
	p.mu.Lock()
	p.app = a
	p.mu.Unlock()
	return a, nil
}

// appPermissions returns the app's permissions. The environment-configured app learns them
// from GET /app once; when GitHub can't be asked, read access to contents is assumed.
func (p *Platform) appPermissions(ctx context.Context, a *loadedApp) map[string]string {
	p.mu.Lock()
	perms := a.row.Permissions
	p.mu.Unlock()
	if len(perms) > 0 || a.source != SourceEnv {
		return perms
	}
	var app struct {
		Permissions map[string]string `json:"permissions"`
	}
	jwt, err := SignAppJWT(a.key, a.row.ClientID, p.now())
	if err == nil {
		err = p.call(ctx, http.MethodGet, p.api+"/app", bearer(jwt), nil, &app)
	}
	if err != nil || len(app.Permissions) == 0 {
		return map[string]string{"contents": "read", "metadata": "read"}
	}
	p.mu.Lock()
	a.row.Permissions = app.Permissions
	p.mu.Unlock()
	return app.Permissions
}

func (p *Platform) forgetApp() {
	p.mu.Lock()
	if p.static == nil {
		p.app = nil
	}
	p.instTokens = map[string]Token{}
	p.lastSync = map[string]time.Time{}
	p.mu.Unlock()
}

// Conversion is GitHub's answer to POST /app-manifests/{code}/conversions.
type Conversion struct {
	ID    int64  `json:"id"`
	Slug  string `json:"slug"`
	Name  string `json:"name"`
	Owner struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"owner"`
	HTMLURL       string            `json:"html_url"`
	ClientID      string            `json:"client_id"`
	ClientSecret  string            `json:"client_secret"`
	WebhookSecret string            `json:"webhook_secret"`
	PEM           string            `json:"pem"`
	Permissions   map[string]string `json:"permissions"`
}

// CompleteManifest exchanges a manifest code for the new app's credentials and stores them
// sealed. The code is single-use and valid for one hour.
//
// baseURL is the browser-facing galaxia URL the manifest pointed at (kept for the OAuth
// redirect_uri, which must match the registered callback URL exactly).
func (p *Platform) CompleteManifest(ctx context.Context, code, createdBy, baseURL string) (AppInfo, error) {
	if p.static != nil {
		return AppInfo{}, ErrEnvManaged
	}
	code = strings.TrimSpace(code)
	if code == "" || strings.ContainsAny(code, "/?#% ") {
		return AppInfo{}, errors.New("invalid manifest code")
	}
	if p.box == nil {
		return AppInfo{}, errors.New("no secret key configured: can't store the GitHub App's keys")
	}
	var conv Conversion
	if err := p.call(ctx, http.MethodPost, p.api+"/app-manifests/"+url.PathEscape(code)+"/conversions", "", nil, &conv); err != nil {
		return AppInfo{}, err
	}
	if conv.ID == 0 || conv.Slug == "" || conv.PEM == "" || conv.ClientID == "" {
		return AppInfo{}, errors.New("github returned an incomplete app registration")
	}
	if _, err := ParsePrivateKey([]byte(conv.PEM)); err != nil {
		return AppInfo{}, err
	}
	pk, err := p.box.Seal([]byte(conv.PEM), appAAD("private_key"))
	if err != nil {
		return AppInfo{}, err
	}
	cs, err := p.box.Seal([]byte(conv.ClientSecret), appAAD("client_secret"))
	if err != nil {
		return AppInfo{}, err
	}
	var ws []byte
	if conv.WebhookSecret != "" {
		if ws, err = p.box.Seal([]byte(conv.WebhookSecret), appAAD("webhook_secret")); err != nil {
			return AppInfo{}, err
		}
	}
	row, err := p.db.SaveGitHubApp(ctx, db.GitHubAppRow{
		AppID: conv.ID, Slug: conv.Slug, Name: conv.Name, OwnerLogin: conv.Owner.Login, OwnerType: conv.Owner.Type,
		HTMLURL: conv.HTMLURL, ClientID: conv.ClientID, ClientSecretEnc: cs, WebhookSecretEnc: ws, PrivateKeyEnc: pk,
		Permissions: conv.Permissions, BaseURL: strings.TrimRight(baseURL, "/"), CreatedBy: createdBy, CreatedAt: p.now(),
	})
	if err != nil {
		return AppInfo{}, err
	}
	p.forgetApp()
	return p.infoFrom(row), nil
}

// Delete forgets the app locally (it stays registered on GitHub until deleted there).
func (p *Platform) Delete(ctx context.Context) (AppInfo, error) {
	if p.static != nil {
		return AppInfo{}, ErrEnvManaged
	}
	info, err := p.App(ctx)
	if err != nil {
		return AppInfo{}, err
	}
	if err := p.db.DeleteGitHubApp(ctx); err != nil {
		return AppInfo{}, err
	}
	p.forgetApp()
	return info, nil
}

// AppJWT signs a fresh app JWT.
func (p *Platform) AppJWT(ctx context.Context) (string, error) {
	a, err := p.loadApp(ctx)
	if err != nil {
		return "", err
	}
	iss := a.row.ClientID
	if iss == "" {
		iss = strconv.FormatInt(a.row.AppID, 10)
	}
	return SignAppJWT(a.key, iss, p.now())
}

// --- installations ---

// Installation is an installation of the app on a user or organization account.
type Installation struct {
	ID                  int64      `json:"id"`
	Account             string     `json:"account"`
	AccountID           int64      `json:"accountId"`
	AccountType         string     `json:"accountType"`
	RepositorySelection string     `json:"repositorySelection"`
	Repositories        []string   `json:"repositories"`
	SuspendedAt         *time.Time `json:"suspendedAt,omitempty"`
	HTMLURL             string     `json:"htmlUrl,omitempty"`
}

type ghInstallation struct {
	ID      int64 `json:"id"`
	Account struct {
		Login string `json:"login"`
		ID    int64  `json:"id"`
		Type  string `json:"type"`
	} `json:"account"`
	RepositorySelection string     `json:"repository_selection"`
	SuspendedAt         *time.Time `json:"suspended_at"`
	HTMLURL             string     `json:"html_url"`
	AppID               int64      `json:"app_id"`
}

func (g ghInstallation) toInstallation() Installation {
	return Installation{ID: g.ID, Account: g.Account.Login, AccountID: g.Account.ID, AccountType: g.Account.Type,
		RepositorySelection: g.RepositorySelection, SuspendedAt: g.SuspendedAt, HTMLURL: g.HTMLURL, Repositories: []string{}}
}

type ghRepoList struct {
	TotalCount   int `json:"total_count"`
	Repositories []struct {
		FullName string `json:"full_name"`
	} `json:"repositories"`
}

// listRepos pages through a repositories list endpoint (max 1000 repos).
func (p *Platform) listRepos(ctx context.Context, endpoint, auth string) ([]string, error) {
	out := []string{}
	for page := 1; page <= 10; page++ {
		var list ghRepoList
		if err := p.call(ctx, http.MethodGet, fmt.Sprintf("%s?per_page=100&page=%d", endpoint, page), auth, nil, &list); err != nil {
			return nil, err
		}
		for _, r := range list.Repositories {
			out = append(out, r.FullName)
		}
		if len(list.Repositories) < 100 || len(out) >= list.TotalCount {
			break
		}
	}
	sort.Strings(out)
	return out, nil
}

// AppInstallations lists every installation of the app (app JWT) with the repositories of
// selected-repository installations (through an installation token).
func (p *Platform) AppInstallations(ctx context.Context) ([]Installation, error) {
	jwt, err := p.AppJWT(ctx)
	if err != nil {
		return nil, err
	}
	var raw []ghInstallation
	if err := p.call(ctx, http.MethodGet, p.api+"/app/installations?per_page=100", bearer(jwt), nil, &raw); err != nil {
		return nil, err
	}
	out := make([]Installation, 0, len(raw))
	for _, g := range raw {
		in := g.toInstallation()
		if in.RepositorySelection == "selected" && in.SuspendedAt == nil {
			tok, err := p.InstallationToken(ctx, in.ID, nil, nil)
			if err != nil {
				return nil, err
			}
			if in.Repositories, err = p.listRepos(ctx, p.api+"/installation/repositories", bearer(tok.Value)); err != nil {
				return nil, err
			}
		}
		out = append(out, in)
	}
	return out, nil
}

// SyncInstallations re-lists the app's installations into the workspace's table, removing
// installations GitHub no longer reports. installedBy maps installation id → user id
// (optional).
func (p *Platform) SyncInstallations(ctx context.Context, workspaceID string) ([]Installation, error) {
	if p.static != nil || p.multiTenant {
		// One app serves every workspace: never link another tenant's installations here. Only
		// the installations this workspace already linked (through a user) are refreshed.
		list, err := p.RefreshLinkedInstallations(ctx, workspaceID)
		if err == nil {
			p.mu.Lock()
			p.lastSync[workspaceID] = p.now()
			p.mu.Unlock()
		}
		return list, err
	}
	list, err := p.AppInstallations(ctx)
	if err != nil {
		return nil, err
	}
	if err := p.storeInstallations(ctx, workspaceID, list, "", true); err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.lastSync[workspaceID] = p.now()
	p.mu.Unlock()
	return list, nil
}

func (p *Platform) storeInstallations(ctx context.Context, workspaceID string, list []Installation, userID string, prune bool) error {
	seen := map[int64]bool{}
	for _, in := range list {
		seen[in.ID] = true
		if err := p.db.UpsertGitHubInstallation(ctx, db.GitHubInstallationRow{
			InstallationID: in.ID, WorkspaceID: workspaceID, AccountLogin: in.Account, AccountID: in.AccountID,
			AccountType: in.AccountType, RepositorySelection: in.RepositorySelection, Repositories: in.Repositories,
			InstalledByUserID: userID, SuspendedAt: in.SuspendedAt,
		}); err != nil {
			return err
		}
		if err := p.upsertAppAccount(ctx, workspaceID, in); err != nil {
			return err
		}
	}
	if !prune {
		return nil
	}
	rows, err := p.db.ListGitHubInstallations(ctx, workspaceID)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if !seen[r.InstallationID] {
			if _, err := p.db.DeleteGitHubInstallationForWorkspace(ctx, workspaceID, r.InstallationID); err != nil {
				return err
			}
			if err := p.markAppAccount(ctx, workspaceID, r.AccountLogin, "needs_reconnect"); err != nil {
				return err
			}
		}
	}
	return nil
}

// Installations returns the installations stored for the workspace.
func (p *Platform) Installations(ctx context.Context, workspaceID string) ([]Installation, error) {
	rows, err := p.db.ListGitHubInstallations(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	out := make([]Installation, 0, len(rows))
	for _, r := range rows {
		out = append(out, Installation{ID: r.InstallationID, Account: r.AccountLogin, AccountID: r.AccountID,
			AccountType: r.AccountType, RepositorySelection: r.RepositorySelection, Repositories: r.Repositories,
			SuspendedAt: r.SuspendedAt})
	}
	return out, nil
}

// InstallationForRepo returns the installation covering ownerRepo ("owner/name"). When the
// table has none it re-syncs from GitHub at most every InstallSyncInterval, so a fresh install
// is picked up without webhooks. db.ErrNotFound when no installation covers the repo.
func (p *Platform) InstallationForRepo(ctx context.Context, workspaceID, ownerRepo string) (db.GitHubInstallationRow, error) {
	if !p.Configured(ctx) {
		return db.GitHubInstallationRow{}, ErrNotConfigured
	}
	in, err := p.db.FindGitHubInstallationForRepo(ctx, workspaceID, ownerRepo)
	if err == nil || !errors.Is(err, db.ErrNotFound) {
		return in, err
	}
	p.mu.Lock()
	last := p.lastSync[workspaceID]
	p.mu.Unlock()
	if !last.IsZero() && p.now().Sub(last) < p.syncGap {
		return db.GitHubInstallationRow{}, db.ErrNotFound
	}
	if _, err := p.SyncInstallations(ctx, workspaceID); err != nil {
		return db.GitHubInstallationRow{}, err
	}
	return p.db.FindGitHubInstallationForRepo(ctx, workspaceID, ownerRepo)
}

// InstallationToken mints (or reuses) an installation access token, optionally limited to
// repository names (without owner) and permissions. Tokens are cached in memory until
// TokenRefreshMargin before they expire.
func (p *Platform) InstallationToken(ctx context.Context, installationID int64, repos []string, perms map[string]string) (Token, error) {
	key := installationCacheKey(installationID, repos, perms)
	now := p.now()
	p.mu.Lock()
	if t, ok := p.instTokens[key]; ok && now.Add(TokenRefreshMargin).Before(t.ExpiresAt) {
		p.mu.Unlock()
		return t, nil
	}
	p.mu.Unlock()

	jwt, err := p.AppJWT(ctx)
	if err != nil {
		return Token{}, err
	}
	body := map[string]any{}
	if len(repos) > 0 {
		body["repositories"] = repos
	}
	if len(perms) > 0 {
		body["permissions"] = perms
	}
	var resp struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := p.call(ctx, http.MethodPost, fmt.Sprintf("%s/app/installations/%d/access_tokens", p.api, installationID), bearer(jwt), body, &resp); err != nil {
		return Token{}, err
	}
	if resp.Token == "" {
		return Token{}, errors.New("github returned no installation token")
	}
	t := Token{Value: resp.Token, ExpiresAt: resp.ExpiresAt.UTC()}
	if t.ExpiresAt.IsZero() {
		t.ExpiresAt = now.Add(time.Hour)
	}
	p.mu.Lock()
	for k, old := range p.instTokens {
		if !now.Before(old.ExpiresAt) {
			delete(p.instTokens, k)
		}
	}
	p.instTokens[key] = t
	p.mu.Unlock()
	return t, nil
}

func installationCacheKey(id int64, repos []string, perms map[string]string) string {
	r := append([]string(nil), repos...)
	sort.Strings(r)
	ps := make([]string, 0, len(perms))
	for k, v := range perms {
		ps = append(ps, k+"="+v)
	}
	sort.Strings(ps)
	return fmt.Sprintf("%d|%s|%s", id, strings.Join(r, ","), strings.Join(ps, ","))
}

// ReadPermissions downgrades the app's permissions to read for a read-only token: write
// becomes read, and permissions that have no read level (workflows) are dropped.
func ReadPermissions(app map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range app {
		if k == "workflows" || v == "" {
			continue
		}
		out[k] = "read"
	}
	return out
}

// WritePermissions narrows the app's permissions for a write token to what pushing code and
// opening pull requests need (TON-123: least privilege): contents and pull_requests at the
// app's level (write when granted), issues for PR comments and labels, metadata read.
// workflows (which can read Actions secrets through a pushed workflow), administration,
// members and everything else are left out; read-only permissions the app has are kept read.
func WritePermissions(app map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range app {
		if v == "" {
			continue
		}
		switch k {
		case "contents", "pull_requests", "issues":
			out[k] = v
		case "metadata", "checks", "statuses":
			out[k] = "read"
		}
	}
	if len(out) == 0 {
		out["contents"] = "read"
	}
	return out
}

// RepoToken mints an installation token limited to one repository ("owner/name"): read-only
// permissions unless write, and a write token only with WritePermissions. db.ErrNotFound when
// no installation covers the repository.
func (p *Platform) RepoToken(ctx context.Context, workspaceID, ownerRepo string, write bool) (Token, int64, error) {
	in, err := p.InstallationForRepo(ctx, workspaceID, ownerRepo)
	if err != nil {
		return Token{}, 0, err
	}
	_, name, _ := strings.Cut(ownerRepo, "/")
	a, err := p.loadApp(ctx)
	if err != nil {
		return Token{}, 0, err
	}
	perms := ReadPermissions(p.appPermissions(ctx, a))
	if write {
		perms = WritePermissions(p.appPermissions(ctx, a))
	}
	t, err := p.InstallationToken(ctx, in.InstallationID, []string{name}, perms)
	return t, in.InstallationID, err
}

// --- connector accounts (grants) ---

// AccountSource names connector_accounts rows the platform manages.
const (
	SourceApp  = "github_app"
	SourceUser = "github_user"
)

// AppAccountLabel / UserAccountLabel keep app and user accounts apart from gh_cli logins in
// connector_accounts (unique per workspace, connector and label).
func AppAccountLabel(login string) string  { return "app:" + login }
func UserAccountLabel(login string) string { return "user:" + login }

func (p *Platform) upsertAppAccount(ctx context.Context, workspaceID string, in Installation) error {
	status := "connected"
	if in.SuspendedAt != nil {
		status = "needs_reconnect"
	}
	scopes := []string{}
	if a, err := p.loadApp(ctx); err == nil {
		p.mu.Lock()
		perms := a.row.Permissions
		p.mu.Unlock()
		for k, v := range perms {
			scopes = append(scopes, k+":"+v)
		}
		sort.Strings(scopes)
	}
	now := p.now()
	_, err := p.db.UpsertConnectorAccount(ctx, db.ConnectorAccountRow{
		WorkspaceID: workspaceID, Connector: "github", AccountLabel: AppAccountLabel(in.Account), Source: SourceApp,
		Status: status, Scopes: scopes, LastCheckedAt: &now,
		Metadata: map[string]any{"installationId": in.ID, "account": in.Account, "accountType": in.AccountType,
			"repositorySelection": in.RepositorySelection},
	})
	return err
}

func (p *Platform) markAppAccount(ctx context.Context, workspaceID, login, status string) error {
	accts, err := p.db.ListConnectorAccounts(ctx, workspaceID, "github")
	if err != nil {
		return err
	}
	for _, a := range accts {
		if a.Source == SourceApp && strings.EqualFold(a.AccountLabel, AppAccountLabel(login)) {
			a.Status = status
			if _, err := p.db.UpsertConnectorAccount(ctx, a); err != nil {
				return err
			}
		}
	}
	return nil
}

// randomHex returns n random bytes as hex.
func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
