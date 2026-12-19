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
	"sync"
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

// resolveToken resolves the first usable sealed token for host from auth.CandidateUserIDs().
// Returns (row, true, nil) when found; (zero, false, nil) when none exists; non-nil error only
// when stored secrets cannot be opened or another store failure happens.
func (g *GitLabProvider) resolveToken(ctx context.Context, host string, auth AuthContext) (db.GitHostTokenRow, bool, error) {
	if g.store == nil {
		return db.GitHostTokenRow{}, false, nil
	}
	for _, uid := range auth.CandidateUserIDs() {
		row, err := g.store.GetUserGitHostToken(ctx, uid, host)
		if errors.Is(err, db.ErrNotFound) {
			continue
		}
		if err != nil {
			return db.GitHostTokenRow{}, false, err
		}
		if strings.TrimSpace(row.AccessToken) == "" {
			continue
		}
		// Skip a token known to be expired unless no other candidate exists.
		if row.ExpiresAt != nil && time.Now().UTC().After(*row.ExpiresAt) {
			continue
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
	username := GitUsernameFor(TokenKind(row.TokenKind), row.GitUsername)
	src := fmt.Sprintf("user_git_token:%s:%s", row.UserID, row.TokenKind)
	return GitCredential{
		Username:  username,
		Secret:    row.AccessToken,
		ExpiresAt: row.ExpiresAt,
		Source:    src,
		HostKind:  HostGitLab,
		UserID:    row.UserID,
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
			res.Version = ver.Version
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
	}
	if err := g.callJSON(ctx, normHost, http.MethodGet, g.apiBase(normHost)+"/user", token, tokenKind, nil, &user); err != nil {
		return TokenVerifyResult{}, err
	}
	if user.Username == "" && user.ID == 0 {
		return TokenVerifyResult{}, fmt.Errorf("%s did not return a GitLab user profile", normHost)
	}

	out := TokenVerifyResult{
		Host:     normHost,
		HostKind: HostGitLab,
		Login:    user.Username,
		Name:     user.Name,
		Email:    user.Email,
		UserID:   user.ID,
		Scopes:   []string{},
	}

	// Best effort: learn PAT scopes and expiry date when available (GitLab 15.7+).
	if tokenKind == TokenPAT {
		var self struct {
			Scopes    []string `json:"scopes"`
			ExpiresAt string   `json:"expires_at"`
		}
		if err := g.callJSON(ctx, normHost, http.MethodGet, g.apiBase(normHost)+"/personal_access_tokens/self", token, tokenKind, nil, &self); err == nil {
			if len(self.Scopes) > 0 {
				out.Scopes = self.Scopes
			}
			if self.ExpiresAt != "" {
				if t, terr := parseGitLabTime(self.ExpiresAt); terr == nil {
					out.ExpiresAt = &t
				}
			}
		}
	}

	// Best effort: learn server version.
	var ver struct {
		Version string `json:"version"`
	}
	if err := g.callJSON(ctx, normHost, http.MethodGet, g.apiBase(normHost)+"/version", token, tokenKind, nil, &ver); err == nil {
		out.Version = ver.Version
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
	outRef := ref
	outRef.HostKind = HostGitLab
	outRef.APIBaseURL = APIBaseURLFor(ref.Host, HostGitLab)
	if p.PathWithNamespace != "" {
		outRef.RepoPath = p.PathWithNamespace
		if idx := strings.LastIndex(p.PathWithNamespace, "/"); idx > 0 {
			outRef.Owner = p.PathWithNamespace[:idx]
			outRef.Name = p.PathWithNamespace[idx+1:]
		}
		outRef.HTTPSURL = "https://" + ref.Host + "/" + p.PathWithNamespace + ".git"
		outRef.WebURL = "https://" + ref.Host + "/" + p.PathWithNamespace
	}
	cloneURL := outRef.HTTPSURL
	if p.HTTPURLToRepo != "" {
		// Only accept an upstream-advertised clone URL when it stays on the exact same host and repo.
		if parsed, perr := ParseURL(p.HTTPURLToRepo); perr == nil &&
			strings.EqualFold(parsed.Host, ref.Host) &&
			strings.EqualFold(parsed.RepoPath, outRef.RepoPath) {
			cloneURL = parsed.HTTPSURL
		}
	}
	webURL := outRef.WebURL
	if p.WebURL != "" {
		if parsed, perr := ParseURL(p.WebURL); perr == nil && strings.EqualFold(parsed.Host, ref.Host) {
			webURL = parsed.WebURL
		}
	}
	return RepoInfo{
		Ref:           outRef,
		DefaultBranch: p.DefaultBranch,
		Private:       !strings.EqualFold(p.Visibility, "public"),
		Description:   p.Description,
		CloneURL:      cloneURL,
		WebURL:        webURL,
	}, nil
}

type glMergeRequest struct {
	IID            int    `json:"iid"`
	Title          string `json:"title"`
	WebURL         string `json:"web_url"`
	State          string `json:"state"` // opened | closed | merged | locked
	Draft          bool   `json:"draft"`
	WorkInProgress bool   `json:"work_in_progress"`
	SourceBranch   string `json:"source_branch"`
	TargetBranch   string `json:"target_branch"`
	SHA            string `json:"sha"`
	UpdatedAt      string `json:"updated_at"`
	MergedAt       string `json:"merged_at"`
	ClosedAt       string `json:"closed_at"`
	Author         struct {
		Username string `json:"username"`
	} `json:"author"`
	HeadPipeline *struct {
		Status string `json:"status"`
	} `json:"head_pipeline"`
}

func (m glMergeRequest) toChangeRequest(ref RepoRef) ChangeRequest {
	state := "open"
	merged := false
	switch strings.ToLower(strings.TrimSpace(m.State)) {
	case "merged":
		state = "merged"
		merged = true
	case "closed":
		state = "closed"
	case "opened":
		state = "open"
	}
	if m.MergedAt != "" {
		merged = true
		state = "merged"
	}
	draft := m.Draft || m.WorkInProgress || hasDraftTitlePrefix(m.Title)
	checks := "none"
	if m.HeadPipeline != nil {
		checks = mapGitLabPipelineStatus(m.HeadPipeline.Status)
	}
	return ChangeRequest{
		Number:      m.IID,
		HostKind:    HostGitLab,
		Host:        ref.Host,
		Kind:        "mr",
		RepoPath:    ref.RepoPath,
		RepoName:    ref.Name,
		Title:       strings.TrimSpace(m.Title),
		HTMLURL:     m.WebURL,
		State:       state,
		Draft:       draft,
		Merged:      merged,
		HeadRef:     m.SourceBranch,
		HeadSHA:     m.SHA,
		BaseRef:     m.TargetBranch,
		UpdatedAt:   m.UpdatedAt,
		ChecksState: checks,
		Author:      m.Author.Username,
		MergedAt:    m.MergedAt,
		ClosedAt:    m.ClosedAt,
	}
}

func mapGitLabPipelineStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "success":
		return "passing"
	case "failed", "canceled", "cancelled":
		return "failing"
	case "running", "pending", "created", "preparing", "waiting_for_resource", "scheduled":
		return "pending"
	default:
		return "none"
	}
}

func hasDraftTitlePrefix(title string) bool {
	t := strings.ToLower(strings.TrimSpace(title))
	return strings.HasPrefix(t, "draft:") || strings.HasPrefix(t, "[draft]") ||
		strings.HasPrefix(t, "wip:") || strings.HasPrefix(t, "[wip]")
}

func (g *GitLabProvider) ListChangeRequests(ctx context.Context, ref RepoRef, auth AuthContext, opts ListCROptions) ([]ChangeRequest, error) {
	tok, kind, err := g.tokenForCall(ctx, ref.Host, auth, false)
	if err != nil {
		return nil, err
	}
	state := mapStateToGitLab(opts.State)
	limit := opts.Limit
	if limit <= 0 || limit > 100 {
		limit = 40
	}
	q := url.Values{
		"state":    {state},
		"per_page": {fmt.Sprint(limit)},
		"order_by": {"updated_at"},
		"sort":     {"desc"},
	}
	endpoint := g.projectEndpoint(ref) + "/merge_requests?" + q.Encode()
	var list []glMergeRequest
	if err := g.callJSON(ctx, ref.Host, http.MethodGet, endpoint, tok, kind, nil, &list); err != nil {
		return nil, err
	}
	out := make([]ChangeRequest, 0, len(list))
	for _, m := range list {
		out = append(out, m.toChangeRequest(ref))
	}
	g.fillMRPipelines(ctx, ref, tok, kind, out, 10)
	return out, nil
}

// fillMRPipelines fetches the latest pipeline status for up to max open MRs in parallel (best
// effort), because GitLab's list endpoint omits head_pipeline on many versions.
func (g *GitLabProvider) fillMRPipelines(ctx context.Context, ref RepoRef, tok string, kind TokenKind, mrs []ChangeRequest, max int) {
	var wg sync.WaitGroup
	n := 0
	for i := range mrs {
		if mrs[i].State != "open" || mrs[i].ChecksState != "none" || n >= max {
			continue
		}
		n++
		wg.Add(1)
		go func(cr *ChangeRequest) {
			defer wg.Done()
			var pipes []struct {
				Status string `json:"status"`
			}
			ep := fmt.Sprintf("%s/merge_requests/%d/pipelines?per_page=1", g.projectEndpoint(ref), cr.Number)
			if err := g.callJSON(ctx, ref.Host, http.MethodGet, ep, tok, kind, nil, &pipes); err != nil || len(pipes) == 0 {
				return
			}
			cr.ChecksState = mapGitLabPipelineStatus(pipes[0].Status)
		}(&mrs[i])
	}
	wg.Wait()
}

func (g *GitLabProvider) CreateChangeRequest(ctx context.Context, ref RepoRef, auth AuthContext, in CreateCRInput) (ChangeRequest, error) {
	auth.Write = true
	tok, kind, err := g.tokenForCall(ctx, ref.Host, auth, true)
	if err != nil {
		return ChangeRequest{}, err
	}
	head := strings.TrimSpace(in.Head)
	base := strings.TrimSpace(in.Base)
	title := strings.TrimSpace(in.Title)
	if head == "" || base == "" || title == "" {
		return ChangeRequest{}, errors.New("head, base and title are required")
	}
	// GitLab marks draft MRs via a "Draft: " title prefix (there is no draft boolean on POST).
	if in.Draft && !hasDraftTitlePrefix(title) {
		title = "Draft: " + title
	}
	body := map[string]any{
		"source_branch": head,
		"target_branch": base,
		"title":         title,
		"description":   in.Body,
	}
	var created glMergeRequest
	ep := g.projectEndpoint(ref) + "/merge_requests"
	err = g.callJSON(ctx, ref.Host, http.MethodPost, ep, tok, kind, body, &created)
	if IsAPIStatus(err, http.StatusConflict) {
		// GitLab returns 409 Conflict when an open MR already exists for source_branch.
		q := url.Values{"state": {"opened"}, "source_branch": {head}, "per_page": {"5"}}
		var open []glMergeRequest
		if lerr := g.callJSON(ctx, ref.Host, http.MethodGet, ep+"?"+q.Encode(), tok, kind, nil, &open); lerr == nil && len(open) > 0 {
			return ChangeRequest{}, &ErrChangeRequestExists{Existing: open[0].toChangeRequest(ref)}
		}
	}
	if err != nil {
		return ChangeRequest{}, err
	}
	return created.toChangeRequest(ref), nil
}

func (g *GitLabProvider) MergeChangeRequest(ctx context.Context, ref RepoRef, auth AuthContext, number int, method string) (string, error) {
	auth.Write = true
	tok, kind, err := g.tokenForCall(ctx, ref.Host, auth, true)
	if err != nil {
		return "", err
	}
	payload := map[string]any{}
	switch strings.ToLower(strings.TrimSpace(method)) {
	case "", "squash":
		payload["squash"] = true
	case "merge":
		payload["squash"] = false
	case "rebase":
		// GitLab API v4 merges via fast-forward/merge; squash=false preserves linear commits when FF-only is configured.
		payload["squash"] = false
	default:
		return "", fmt.Errorf("unknown merge method %q", method)
	}
	var out struct {
		MergeCommitSHA  string `json:"merge_commit_sha"`
		SquashCommitSHA string `json:"squash_commit_sha"`
		SHA             string `json:"sha"`
	}
	ep := fmt.Sprintf("%s/merge_requests/%d/merge", g.projectEndpoint(ref), number)
	if err := g.callJSON(ctx, ref.Host, http.MethodPut, ep, tok, kind, payload, &out); err != nil {
		return "", err
	}
	if out.MergeCommitSHA != "" {
		return out.MergeCommitSHA, nil
	}
	if out.SquashCommitSHA != "" {
		return out.SquashCommitSHA, nil
	}
	return out.SHA, nil
}

func (g *GitLabProvider) UpdateChangeRequestBase(ctx context.Context, ref RepoRef, auth AuthContext, number int, baseRef string) (ChangeRequest, error) {
	auth.Write = true
	tok, kind, err := g.tokenForCall(ctx, ref.Host, auth, true)
	if err != nil {
		return ChangeRequest{}, err
	}
	var updated glMergeRequest
	ep := fmt.Sprintf("%s/merge_requests/%d", g.projectEndpoint(ref), number)
	if err := g.callJSON(ctx, ref.Host, http.MethodPut, ep, tok, kind, map[string]any{"target_branch": strings.TrimSpace(baseRef)}, &updated); err != nil {
		return ChangeRequest{}, err
	}
	return updated.toChangeRequest(ref), nil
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
		return &APIError{Host: host, StatusCode: status, Message: extractGitLabErrorMessage(raw)}
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("%s returned invalid JSON: %w", host, err)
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
		return 0, nil, nil, err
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
		if errors.Is(err, netguard.ErrBlockedAddress) || errors.Is(err, ErrBlockedHost) {
			return 0, nil, nil, fmt.Errorf("%w: %v", ErrBlockedHost, err)
		}
		return 0, nil, nil, fmt.Errorf("request to %s failed: %w", host, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp.StatusCode, resp.Header, nil, fmt.Errorf("read response from %s: %w", host, err)
	}
	return resp.StatusCode, resp.Header, raw, nil
}

func extractGitLabErrorMessage(body []byte) string {
	var obj map[string]any
	if json.Unmarshal(body, &obj) != nil {
		s := strings.TrimSpace(string(body))
		if len(s) > 200 {
			s = s[:200] + "…"
		}
		return s
	}
	for _, key := range []string{"message", "error_description", "error"} {
		v, ok := obj[key]
		if !ok || v == nil {
			continue
		}
		switch typed := v.(type) {
		case string:
			if strings.TrimSpace(typed) != "" {
				return strings.TrimSpace(typed)
			}
		case []any:
			parts := make([]string, 0, len(typed))
			for _, item := range typed {
				if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
					parts = append(parts, strings.TrimSpace(s))
				}
			}
			if len(parts) > 0 {
				return strings.Join(parts, "; ")
			}
		case map[string]any:
			if b, err := json.Marshal(typed); err == nil {
				return string(b)
			}
		}
	}
	return ""
}

func mapStateToGitLab(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "open", "opened":
		return "opened"
	case "closed":
		return "closed"
	case "merged":
		return "merged"
	default:
		return "all"
	}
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
