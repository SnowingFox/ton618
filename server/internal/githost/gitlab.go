package githost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/netguard"
)

// GitLabOptions configures a GitLabProvider. Everything is optional except Store for
// authenticated per-user lookups.
type GitLabOptions struct {
	Store  TokenStore
	Policy DialPolicy
	// BaseURLOverride is a test-only hook mapping a normalized host ("gitlab.example.com") to an
	// httptest server base URL ("http://127.0.0.1:12345"). Production code leaves this nil so
	// every API call uses https://<host>/api/v4.
	BaseURLOverride func(host string) string
	// RequestTimeout bounds each REST call (default 15s).
	RequestTimeout time.Duration
}

// GitLabProvider supports gitlab.com and self-hosted GitLab-compatible hosts via GitLab REST
// API v4 and native git over HTTPS authenticated with a sealed per-user OAuth or Personal Access
// Token (project creator or acting user).
type GitLabProvider struct {
	store     TokenStore
	policy    DialPolicy
	baseOvr   func(host string) string
	timeout   time.Duration
	publicTr  *http.Transport
	privateTr *http.Transport
	testTr    *http.Transport
}

var _ Provider = (*GitLabProvider)(nil)

// NewGitLabProvider builds a GitLabProvider with shared long-lived HTTP transports.
func NewGitLabProvider(opts GitLabOptions) *GitLabProvider {
	t := opts.RequestTimeout
	if t <= 0 {
		t = 15 * time.Second
	}
	g := &GitLabProvider{
		store:   opts.Store,
		policy:  opts.Policy,
		baseOvr: opts.BaseURLOverride,
		timeout: t,
	}
	if opts.Policy.AllowAllForTests {
		g.testTr = http.DefaultTransport.(*http.Transport).Clone()
	} else {
		g.publicTr = netguard.NewTransport()
		if len(opts.Policy.AllowPrivateHosts) > 0 {
			g.privateTr = newPrivateAllowedTransport()
		}
	}
	return g
}

func (g *GitLabProvider) Kind() HostKind { return HostGitLab }

func (g *GitLabProvider) apiBase(host string) string {
	if g.baseOvr != nil {
		if b := strings.TrimRight(g.baseOvr(host), "/"); b != "" {
			return b + "/api/v4"
		}
	}
	return "https://" + host + "/api/v4"
}

func (g *GitLabProvider) httpClient(host string) *http.Client {
	targetHost := host
	if g.baseOvr != nil {
		if u, err := url.Parse(g.baseOvr(host)); err == nil && u.Host != "" {
			targetHost = u.Host
		}
	}
	var tr *http.Transport
	switch {
	case g.policy.AllowAllForTests:
		tr = g.testTr
	case g.policy.AllowsPrivateHost(targetHost) && g.privateTr != nil:
		tr = g.privateTr
	default:
		tr = g.publicTr
	}
	return g.policy.NewHTTPClientWithTransport(targetHost, g.timeout, tr)
}

// resolveToken resolves the acting person's usable sealed token for host.
// Returns (row, true, nil) when found; (zero, false, nil) when none exists; non-nil error only
// when stored secrets cannot be opened or another store failure happens.
func (g *GitLabProvider) resolveToken(ctx context.Context, host string, auth AuthContext) (db.GitHostTokenRow, bool, error) {
	if g.store == nil {
		return db.GitHostTokenRow{}, false, nil
	}
	if uid := auth.ActingUserID; uid != "" {
		row, err := g.store.GetUserGitHostToken(ctx, uid, host)
		if errors.Is(err, db.ErrNotFound) {
			return db.GitHostTokenRow{}, false, nil
		}
		if err != nil {
			return db.GitHostTokenRow{}, false, err
		}
		if strings.TrimSpace(row.AccessToken) == "" {
			return db.GitHostTokenRow{}, false, nil
		}
		// M2b: a credential explicitly saved for plain HTTPS Git transport must NEVER be sent to
		// GitLab REST API v4 endpoints.
		if HostKind(row.HostKind) == HostGeneric {
			return db.GitHostTokenRow{}, false, nil
		}
		// Skip a token known to be expired.
		if row.ExpiresAt != nil && time.Now().UTC().After(*row.ExpiresAt) {
			return db.GitHostTokenRow{}, false, nil
		}
		return row, true, nil
	}
	return db.GitHostTokenRow{}, false, nil
}

// GitUsernameFor picks the HTTPS Basic Auth username for a GitLab / GitLab-compatible token:
//   - OAuth2 access tokens MUST use "oauth2" on GitLab.
//   - Personal / Project / Group Access Tokens default to "oauth2" (accepted by GitLab.com and
//     GitLab CE/EE for all token types), or the explicit GitUsername if configured for a
//     self-hosted server that validates the HTTP username.
func GitUsernameFor(tokenKind TokenKind, gitUsername string) string {
	if tokenKind == TokenOAuth {
		return "oauth2"
	}
	if u := strings.TrimSpace(gitUsername); u != "" {
		return u
	}
	return "oauth2"
}

func (g *GitLabProvider) GitCredentials(ctx context.Context, ref RepoRef, auth AuthContext) (GitCredential, error) {
	row, ok, err := g.resolveToken(ctx, ref.Host, auth)
	if err != nil {
		return GitCredential{}, err
	}
	if !ok {
		return GitCredential{}, fmt.Errorf("%w: no saved git token for %s", ErrAuthRequired, ref.Host)
	}
	if auth.ForSandbox && !row.AllowSandbox {
		return GitCredential{}, fmt.Errorf("%w: token for %s", ErrSandboxTokenNotAllowed, ref.Host)
	}
	username := GitUsernameFor(TokenKind(row.TokenKind), row.GitUsername)
	src := fmt.Sprintf("user_git_token:%s:%s", row.UserID, row.TokenKind)
	return GitCredential{
		Username:     username,
		Secret:       row.AccessToken,
		ExpiresAt:    row.ExpiresAt,
		Source:       src,
		HostKind:     HostGitLab,
		UserID:       row.UserID,
		TokenVersion: fmt.Sprintf("%s:%d", row.ID, row.UpdatedAt.UnixNano()),
	}, nil
}

// ProbeHost checks whether host exposes a GitLab-compatible REST API v4 endpoint.
// It queries GET /api/v4/version (or /api/v4/user when token is supplied). Even without a token,
// GitLab returns 401 with {"message":"401 Unauthorized"} or 200 with {"version":"..."}.
func (g *GitLabProvider) ProbeHost(ctx context.Context, host, token string, tokenKind TokenKind) (ProbeResult, error) {
	normHost, err := NormalizeHost(host)
	if err != nil {
		return ProbeResult{}, err
	}
	res := ProbeResult{Host: normHost, HostKind: DetectHostKind(normHost)}
	endpoint := g.apiBase(normHost) + "/version"
	status, hdr, body, err := g.rawCall(ctx, normHost, http.MethodGet, endpoint, token, tokenKind, nil)
	if err != nil {
		return res, err
	}
	if status == http.StatusOK {
		var ver struct {
			Version  string `json:"version"`
			Revision string `json:"revision"`
		}
		if json.Unmarshal(body, &ver) == nil && ver.Version != "" {
			res.HostKind = HostGitLab
			res.Detected = true
			res.APIBaseURL = APIBaseURLFor(normHost, HostGitLab)
			res.Version = redactSecret(ver.Version, token)
			return res, nil
		}
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		if looksLikeGitLabResponse(hdr, body) {
			res.HostKind = HostGitLab
			res.Detected = true
			res.APIBaseURL = APIBaseURLFor(normHost, HostGitLab)
			res.AuthRequired = true
			return res, nil
		}
	}
	return res, nil
}

func looksLikeGitLabResponse(hdr http.Header, body []byte) bool {
	for k := range hdr {
		lk := strings.ToLower(k)
		if strings.HasPrefix(lk, "gitlab-") || strings.HasPrefix(lk, "x-gitlab-") {
			return true
		}
	}
	var msg struct {
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(body, &msg) == nil {
		low := strings.ToLower(msg.Message + " " + msg.Error)
		if strings.Contains(low, "401 unauthorized") || strings.Contains(low, "invalid_token") || strings.Contains(low, "insufficient_scope") {
			return true
		}
	}
	return false
}

// VerifyToken checks a user's OAuth or Personal Access Token against host's GitLab API v4
// (`GET /api/v4/user`, plus best-effort `GET /api/v4/personal_access_tokens/self` for PAT scopes
// and expiry and `GET /api/v4/version` for server version).
func (g *GitLabProvider) VerifyToken(ctx context.Context, host, token string, tokenKind TokenKind) (TokenVerifyResult, error) {
	normHost, err := NormalizeHost(host)
	if err != nil {
		return TokenVerifyResult{}, err
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return TokenVerifyResult{}, fmt.Errorf("%w: token is required", ErrAuthRequired)
	}
	if tokenKind == "" {
		tokenKind = TokenPAT
	}

	var user struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
		Name     string `json:"name"`
		Email    string `json:"email"`
		Bot      bool   `json:"bot"`
	}
	if err := g.callJSON(ctx, normHost, http.MethodGet, g.apiBase(normHost)+"/user", token, tokenKind, nil, &user); err != nil {
		return TokenVerifyResult{}, err
	}
	if user.Username == "" && user.ID == 0 {
		return TokenVerifyResult{}, fmt.Errorf("%s did not return a GitLab user profile", normHost)
	}

	out := TokenVerifyResult{
		Host:          normHost,
		HostKind:      HostGitLab,
		Login:         redactSecret(user.Username, token),
		Name:          redactSecret(user.Name, token),
		Email:         redactSecret(user.Email, token),
		UserID:        user.ID,
		ProjectScoped: user.Bot && strings.HasPrefix(strings.ToLower(user.Username), "project_"),
		Scopes:        []string{},
	}

	// Best effort: learn PAT scopes and expiry date when available (GitLab 15.7+).
	if tokenKind == TokenPAT {
		var self struct {
			Scopes    []string `json:"scopes"`
			ExpiresAt string   `json:"expires_at"`
		}
		if err := g.callJSON(ctx, normHost, http.MethodGet, g.apiBase(normHost)+"/personal_access_tokens/self", token, tokenKind, nil, &self); err == nil {
			if len(self.Scopes) > 0 {
				redacted := make([]string, 0, len(self.Scopes))
				for _, sc := range self.Scopes {
					redacted = append(redacted, redactSecret(sc, token))
				}
				out.Scopes = redacted
			}
			if self.ExpiresAt != "" {
				if t, terr := parseGitLabTime(self.ExpiresAt); terr == nil {
					out.ExpiresAt = &t
				}
			}
		}
	}

	// Best effort: learn server version (redacting the token in case of a hostile upstream).
	var ver struct {
		Version string `json:"version"`
	}
	if err := g.callJSON(ctx, normHost, http.MethodGet, g.apiBase(normHost)+"/version", token, tokenKind, nil, &ver); err == nil {
		out.Version = redactSecret(ver.Version, token)
	}
	return out, nil
}

func (g *GitLabProvider) RepoInfo(ctx context.Context, ref RepoRef, auth AuthContext) (RepoInfo, error) {
	tok, kind, err := g.tokenForCall(ctx, ref.Host, auth, false)
	if err != nil {
		return RepoInfo{}, err
	}
	var p struct {
		ID                int64  `json:"id"`
		PathWithNamespace string `json:"path_with_namespace"`
		DefaultBranch     string `json:"default_branch"`
		Description       string `json:"description"`
		Visibility        string `json:"visibility"`
		HTTPURLToRepo     string `json:"http_url_to_repo"`
		WebURL            string `json:"web_url"`
	}
	endpoint := g.projectEndpoint(ref)
	if err := g.callJSON(ctx, ref.Host, http.MethodGet, endpoint, tok, kind, nil, &p); err != nil {
		return RepoInfo{}, err
	}
	var credUser string
	if row, ok, _ := g.resolveToken(ctx, ref.Host, auth); ok {
		credUser = GitUsernameFor(TokenKind(row.TokenKind), row.GitUsername)
	}
	outRef := ref
	outRef.HostKind = HostGitLab
	outRef.APIBaseURL = APIBaseURLFor(ref.Host, HostGitLab)
	if p.PathWithNamespace != "" && !ContainsCredentialEncoding(p.PathWithNamespace, credUser, tok) {
		if parsed, perr := ParseURL("https://" + ref.Host + "/" + strings.TrimPrefix(p.PathWithNamespace, "/") + ".git"); perr == nil &&
			strings.EqualFold(parsed.Host, ref.Host) &&
			strings.EqualFold(parsed.RepoPath, ref.RepoPath) {
			outRef.RepoPath = parsed.RepoPath
			outRef.Owner = parsed.Owner
			outRef.Name = parsed.Name
			outRef.HTTPSURL = parsed.HTTPSURL
			outRef.WebURL = parsed.WebURL
		}
	}
	cloneURL := outRef.HTTPSURL
	if p.HTTPURLToRepo != "" && !ContainsCredentialEncoding(p.HTTPURLToRepo, credUser, tok) {
		// Only accept an upstream-advertised clone URL when it stays on the exact same host and repo.
		if parsed, perr := ParseURL(p.HTTPURLToRepo); perr == nil &&
			strings.EqualFold(parsed.Host, ref.Host) &&
			strings.EqualFold(parsed.RepoPath, outRef.RepoPath) {
			cloneURL = parsed.HTTPSURL
		}
	}
	webURL := outRef.WebURL
	if p.WebURL != "" && !ContainsCredentialEncoding(p.WebURL, credUser, tok) {
		if parsed, perr := ParseURL(p.WebURL); perr == nil &&
			strings.EqualFold(parsed.Host, ref.Host) &&
			strings.EqualFold(parsed.RepoPath, outRef.RepoPath) {
			webURL = parsed.WebURL
		}
	}
	return RepoInfo{
		Ref:           outRef,
		DefaultBranch: SanitizeBranchRef(p.DefaultBranch, credUser, tok),
		Private:       !strings.EqualFold(p.Visibility, "public"),
		Description:   RedactCredentialString(p.Description, credUser, tok),
		CloneURL:      cloneURL,
		WebURL:        webURL,
	}, nil
}

func (g *GitLabProvider) projectEndpoint(ref RepoRef) string {
	// url.PathEscape encodes "/" as "%2F", required by GitLab API v4 for namespace/subgroup/project.
	return g.apiBase(ref.Host) + "/projects/" + url.PathEscape(ref.RepoPath)
}

func (g *GitLabProvider) tokenForCall(ctx context.Context, host string, auth AuthContext, requireToken bool) (string, TokenKind, error) {
	row, ok, err := g.resolveToken(ctx, host, auth)
	if err != nil {
		return "", "", err
	}
	if ok {
		return row.AccessToken, TokenKind(row.TokenKind), nil
	}
	if requireToken || !auth.AllowAnonymous {
		return "", "", fmt.Errorf("%w: no saved git token for %s", ErrAuthRequired, host)
	}
	return "", "", nil
}

func (g *GitLabProvider) callJSON(ctx context.Context, host, method, endpoint, token string, tokenKind TokenKind, reqBody any, out any) error {
	status, _, raw, err := g.rawCall(ctx, host, method, endpoint, token, tokenKind, reqBody)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		// Security: never copy raw upstream response bodies into errors, HTTP replies, or audit
		// logs — a hostile or misconfigured self-hosted server could echo PRIVATE-TOKEN / Bearer.
		return &APIError{Host: host, StatusCode: status, Message: safeGitLabStatusMessage(status)}
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("%s returned invalid JSON", host)
		}
	}
	return nil
}

func (g *GitLabProvider) rawCall(ctx context.Context, host, method, endpoint, token string, tokenKind TokenKind, reqBody any) (int, http.Header, []byte, error) {
	var bodyReader io.Reader
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return 0, nil, nil, err
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bodyReader)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("build request to %s: %s", host, redactSecret(err.Error(), token))
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "ton618")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		if tokenKind == TokenOAuth {
			req.Header.Set("Authorization", "Bearer "+token)
		} else {
			req.Header.Set("PRIVATE-TOKEN", token)
		}
	}
	resp, err := g.httpClient(host).Do(req)
	if err != nil {
		safeMsg := RedactCredentialString(err.Error(), "", token)
		if errors.Is(err, netguard.ErrBlockedAddress) || errors.Is(err, ErrBlockedHost) {
			// L4: preserve the exact typed blocked sentinel so callers (including Settings) know
			// whether TON618_GIT_HOST_ALLOW_PRIVATE_HOSTS can permit this destination.
			reason, eligible := ClassifyBlockedError(err)
			switch {
			case eligible:
				return 0, nil, nil, fmt.Errorf("%w: %s", ErrBlockedPrivateAddress, safeMsg)
			case reason == "redirect":
				return 0, nil, nil, fmt.Errorf("%w: %s", ErrBlockedRedirect, safeMsg)
			case reason == "permanent":
				return 0, nil, nil, fmt.Errorf("%w: %s", ErrBlockedPermanentAddress, safeMsg)
			default:
				return 0, nil, nil, fmt.Errorf("%w: %s", ErrBlockedHost, safeMsg)
			}
		}
		return 0, nil, nil, noAnswer(err, fmt.Sprintf("request to %s failed: %s", host, safeMsg))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp.StatusCode, resp.Header, nil, noAnswer(err, fmt.Sprintf("read response from %s: %s", host, redactSecret(err.Error(), token)))
	}
	return resp.StatusCode, resp.Header, raw, nil
}

// safeGitLabStatusMessage maps HTTP status codes to fixed local descriptions so untrusted
// upstream error bodies can never echo secrets into API responses or audit logs.
func safeGitLabStatusMessage(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "bad request"
	case http.StatusUnauthorized:
		return "authentication failed"
	case http.StatusForbidden:
		return "access forbidden"
	case http.StatusNotFound:
		return "project or resource not found"
	case http.StatusConflict:
		return "resource already exists or conflicts"
	case http.StatusUnprocessableEntity:
		return "request rejected by host"
	case http.StatusTooManyRequests:
		return "rate limited by host"
	default:
		if status >= 500 {
			return "upstream server error"
		}
		return "request failed"
	}
}

func redactSecret(msg, secret string) string {
	if secret == "" {
		return msg
	}
	return strings.ReplaceAll(msg, secret, "[REDACTED]")
}

func parseGitLabTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized date %q", s)
}
