package api

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/netguard"
)

const (
	gitURLProbeTimeout      = 10 * time.Second
	gitURLProbeMaxBodyBytes = 256 * 1024
	gitURLProbeMaxReqBytes  = 16 * 1024
)

// ProjectGitURLProbeResponse is returned by POST /api/projects/probe-git-url.
type ProjectGitURLProbeResponse struct {
	Status             string `json:"status"` // ok | auth_required | blocked_host | not_found | network_error | unsupported_ssh
	Host               string `json:"host"`
	HostKind           string `json:"hostKind"` // github | gitlab | generic
	RepoName           string `json:"repoName"`
	RepoPath           string `json:"repoPath,omitempty"`
	HTTPSURL           string `json:"httpsUrl,omitempty"`
	DefaultBranch      string `json:"defaultBranch,omitempty"`
	HasSavedToken      bool   `json:"hasSavedToken"`
	TokenAllowsSandbox *bool  `json:"tokenAllowsSandbox,omitempty"`
	CloudReady         bool   `json:"cloudReady"`
	AllowlistEligible  *bool  `json:"allowlistEligible,omitempty"`
	AccountLogin       string `json:"accountLogin,omitempty"`
	Message            string `json:"message"`
}

func (s *Server) getProbeLimiter() *gitProbeLimiter {
	s.probeLimiterMu.Lock()
	defer s.probeLimiterMu.Unlock()
	if s.probeLimiter == nil {
		s.probeLimiter = newGitProbeLimiter()
	}
	return s.probeLimiter
}

func probeHostKindString(k githost.HostKind) string {
	switch k {
	case githost.HostGitHub:
		return "github"
	case githost.HostGitLab:
		return "gitlab"
	default:
		return "generic"
	}
}

func (s *Server) handleProbeProjectGitURL(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if p.Kind != auth.PrincipalLocalOwner && (p.Kind != auth.PrincipalUser || p.UserID == "") {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in to probe a git repository URL")
		return
	}

	wsID := s.callerWorkspaceID(r)
	uid := s.callerUserID(r)
	if s.cfg.AuthMode == "jwt" {
		if wsID == "" || uid == "" || s.db == nil {
			writeError(w, http.StatusForbidden, "forbidden", "workspace membership is required to probe a git repository URL")
			return
		}
		if ok, err := s.db.IsWorkspaceMember(r.Context(), wsID, uid); err != nil || !ok {
			writeError(w, http.StatusForbidden, "forbidden", "workspace membership is required to probe a git repository URL")
			return
		}
	}

	// Cap JSON request body strictly to 16 KiB before decoding (M2).
	r.Body = http.MaxBytesReader(w, r.Body, gitURLProbeMaxReqBytes)
	var in struct {
		RepoURL string `json:"repoUrl"`
	}
	if err := decodeJSON(r, &in); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "request_too_large", "request body exceeds 16 KiB limit")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	rawURL := strings.TrimSpace(in.RepoURL)
	if rawURL == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "repoUrl is required")
		return
	}
	if err := validateProjectGitInput(rawURL, "", ""); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	ref, err := githost.ParseURL(rawURL)
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "invalid git repository URL")
		return
	}

	// Explicit policy (M1): only interactive human sessions or local owner may mint GitHub App
	// tokens or attach personal saved git host credentials; full-scope user API keys probe
	// anonymously without touching personal or App secrets.
	humanSession := p.Kind == auth.PrincipalLocalOwner || (p.Kind == auth.PrincipalUser && p.APIKeyID == "" && uid != "")

	resp := ProjectGitURLProbeResponse{
		Host:     ref.Host,
		HostKind: probeHostKindString(ref.HostKind),
		RepoName: ref.Name,
		RepoPath: ref.RepoPath,
		HTTPSURL: ref.HTTPSURL,
	}

	// Return SSH guidance BEFORE any credential lookup or GitHub App token mint (M1).
	if ref.Scheme == "ssh" || ref.Scheme == "scp" {
		if humanSession && ref.HostKind != githost.HostGitHub && s.db != nil && uid != "" {
			if row, gerr := s.db.GetUserGitHostToken(r.Context(), uid, ref.Host); gerr == nil &&
				(row.ExpiresAt == nil || !time.Now().UTC().After(*row.ExpiresAt)) &&
				strings.TrimSpace(row.AccessToken) != "" {
				if row.HostKind != "" {
					resp.HostKind = probeHostKindString(githost.HostKind(row.HostKind))
				}
				resp.HasSavedToken = true
				resp.AccountLogin = row.AccountLogin
				allow := row.AllowSandbox
				resp.TokenAllowsSandbox = &allow
			}
		}
		resp.Status = "unsupported_ssh"
		resp.CloudReady = false
		resp.Message = "Server-side probing uses HTTPS. Switch to the HTTPS URL to verify access and enable Cloud sandboxes, or create the project with this SSH URL for devices with SSH keys."
		writeJSON(w, http.StatusOK, resp)
		return
	}

	reg := s.gitHostRegistry()

	// Enforce destination port policy BEFORE any credential mint or outbound dial (M1, M2).
	if !reg.Policy().AllowsProbePort(ref.Host) {
		eligible := false
		resp.Status = "blocked_host"
		resp.CloudReady = false
		resp.AllowlistEligible = &eligible
		resp.Message = fmt.Sprintf("Non-standard port on %s is blocked by network policy.", ref.Host)
		writeJSON(w, http.StatusOK, resp)
		return
	}

	principalKey := "local-owner"
	if uid != "" {
		principalKey = "user:" + uid
	}
	release, retryAfter, limitReason, ok := s.getProbeLimiter().acquire(principalKey)
	if !ok {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		writeError(w, http.StatusTooManyRequests, "rate_limited", limitReason)
		return
	}
	defer release()

	ctx, cancel := context.WithTimeout(r.Context(), gitURLProbeTimeout)
	defer cancel()

	credUser, credSecret, tokenAllowsSandbox, savedTokenKind := s.lookupProbeCredential(ctx, wsID, uid, humanSession, &ref, &resp)

	httpResp, err := s.doSmartHTTPInfoRefs(ctx, reg, ref, credUser, credSecret)
	if err != nil {
		var eligible *bool
		resp.Status, resp.Message, eligible = classifyGitProbeError(ref.Host, err)
		resp.AllowlistEligible = eligible
		resp.CloudReady = false
		writeJSON(w, http.StatusOK, resp)
		return
	}
	defer httpResp.Body.Close()

	// Response headers are display hints only; never escalate a generic credential into GitLab API calls (M2b).
	if resp.HostKind == "generic" && looksLikeGitLabHeaders(httpResp.Header) {
		resp.HostKind = "gitlab"
	}

	switch httpResp.StatusCode {
	case http.StatusOK:
		body, readErr := io.ReadAll(io.LimitReader(httpResp.Body, gitURLProbeMaxBodyBytes+1))
		if readErr != nil {
			resp.Status = "network_error"
			resp.CloudReady = false
			resp.Message = fmt.Sprintf("Interrupted while reading repository advertisement from %s.", ref.Host)
			writeJSON(w, http.StatusOK, resp)
			return
		}
		truncated := len(body) > gitURLProbeMaxBodyBytes
		if truncated {
			body = body[:gitURLProbeMaxBodyBytes]
		}
		okGit, branch := parseGitSmartHTTPProbe(httpResp.Header.Get("Content-Type"), body, truncated)
		if !okGit {
			s.maybeRefineGenericHostKind(ctx, &ref, &resp)
			resp.Status = "auth_required"
			resp.CloudReady = false
			resp.Message = probeAuthRequiredMessage(ref.Host, resp.HostKind, resp.HasSavedToken)
			writeJSON(w, http.StatusOK, resp)
			return
		}
		branch = sanitizeProbeDefaultBranch(branch, credUser, credSecret)
		if branch == "" {
			fb := s.fallbackProbeDefaultBranch(ctx, wsID, uid, humanSession, ref, resp.HostKind, savedTokenKind)
			branch = sanitizeProbeDefaultBranch(fb, credUser, credSecret)
		}
		resp.Status = "ok"
		resp.DefaultBranch = branch
		// Fixed generic success message — never reflect upstream text (H1).
		resp.Message = "Repository reachable"
		if resp.HasSavedToken {
			allow := tokenAllowsSandbox
			resp.TokenAllowsSandbox = &allow
			resp.CloudReady = allow
		} else {
			resp.CloudReady = true
		}
		writeJSON(w, http.StatusOK, resp)
		return

	case http.StatusUnauthorized, http.StatusForbidden:
		s.maybeRefineGenericHostKind(ctx, &ref, &resp)
		resp.Status = "auth_required"
		resp.CloudReady = false
		resp.Message = probeAuthRequiredMessage(ref.Host, resp.HostKind, resp.HasSavedToken)
		writeJSON(w, http.StatusOK, resp)
		return

	case http.StatusNotFound:
		s.maybeRefineGenericHostKind(ctx, &ref, &resp)
		resp.Status = "not_found"
		resp.CloudReady = false
		if resp.HasSavedToken {
			resp.Message = fmt.Sprintf("Repository %s was not found on %s, or your saved credentials lack access.", ref.RepoPath, ref.Host)
		} else {
			resp.Message = fmt.Sprintf("Repository %s was not found on %s (or it is private and needs credentials).", ref.RepoPath, ref.Host)
		}
		writeJSON(w, http.StatusOK, resp)
		return

	default:
		resp.Status = "network_error"
		resp.CloudReady = false
		resp.Message = fmt.Sprintf("%s returned HTTP %d.", ref.Host, httpResp.StatusCode)
		writeJSON(w, http.StatusOK, resp)
		return
	}
}

func (s *Server) doSmartHTTPInfoRefs(
	ctx context.Context,
	reg *githost.Registry,
	ref githost.RepoRef,
	credUser, credSecret string,
) (*http.Response, error) {
	probeURL, client := reg.ProbeTargetURL(ref, gitURLProbeTimeout)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, probeURL, nil)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("User-Agent", "git/2.40")
	httpReq.Header.Set("Accept", "application/x-git-upload-pack-advertisement, */*")
	if credSecret != "" {
		httpReq.SetBasicAuth(credUser, credSecret)
	}
	return client.Do(httpReq)
}

// verifyGenericGitTokenAgainstRepo validates a candidate generic HTTPS Git token against a target
// repository's Smart HTTP info/refs endpoint BEFORE overwriting any saved token row (M3).
func (s *Server) verifyGenericGitTokenAgainstRepo(ctx context.Context, ref githost.RepoRef, username, secret string) error {
	reg := s.gitHostRegistry()
	if !reg.Policy().AllowsProbePort(ref.Host) {
		return fmt.Errorf("%w: non-standard port refused", githost.ErrBlockedHost)
	}
	httpResp, err := s.doSmartHTTPInfoRefs(ctx, reg, ref, username, secret)
	if err != nil {
		return err
	}
	defer httpResp.Body.Close()

	switch httpResp.StatusCode {
	case http.StatusOK:
		body, readErr := io.ReadAll(io.LimitReader(httpResp.Body, gitURLProbeMaxBodyBytes+1))
		if readErr != nil {
			return &githost.APIError{Host: ref.Host, StatusCode: http.StatusBadGateway, Message: "interrupted while reading git advertisement"}
		}
		truncated := len(body) > gitURLProbeMaxBodyBytes
		if truncated {
			body = body[:gitURLProbeMaxBodyBytes]
		}
		if okGit, _ := parseGitSmartHTTPProbe(httpResp.Header.Get("Content-Type"), body, truncated); !okGit {
			return &githost.APIError{Host: ref.Host, StatusCode: http.StatusUnauthorized, Message: "credentials rejected"}
		}
		return nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return &githost.APIError{Host: ref.Host, StatusCode: httpResp.StatusCode, Message: "credentials rejected"}
	case http.StatusNotFound:
		return &githost.APIError{Host: ref.Host, StatusCode: http.StatusNotFound, Message: "repository not found or inaccessible"}
	default:
		return &githost.APIError{Host: ref.Host, StatusCode: httpResp.StatusCode, Message: "unexpected response"}
	}
}

func (s *Server) lookupProbeCredential(
	ctx context.Context,
	wsID, uid string,
	humanSession bool,
	ref *githost.RepoRef,
	resp *ProjectGitURLProbeResponse,
) (username, secret string, allowsSandbox bool, savedKind githost.HostKind) {
	if !humanSession {
		return "", "", false, ""
	}
	// M1: mint/attach a GitHub App token ONLY for the exact canonical https://github.com origin
	// (default port 443; never nondefault ports like github.com:8443).
	if ref.HostKind == githost.HostGitHub {
		if ref.Scheme != "https" || ref.Host != "github.com" {
			return "", "", false, ""
		}
		if s.github != nil && s.github.Configured(ctx) {
			if inst, err := s.github.InstallationForRepo(ctx, wsID, ref.RepoPath); err == nil {
				if tok, _, terr := s.github.RepoToken(ctx, wsID, ref.RepoPath, false); terr == nil && strings.TrimSpace(tok.Value) != "" {
					resp.HasSavedToken = true
					resp.AccountLogin = inst.AccountLogin
					return "x-access-token", tok.Value, true, githost.HostGitHub
				}
			}
		}
		return "", "", false, ""
	}
	if s.db == nil || uid == "" {
		return "", "", false, ""
	}
	row, err := s.db.GetUserGitHostToken(ctx, uid, ref.Host)
	if err != nil {
		return "", "", false, ""
	}
	if row.HostKind != "" {
		ref.HostKind = githost.HostKind(row.HostKind)
		resp.HostKind = probeHostKindString(ref.HostKind)
	}
	if row.ExpiresAt != nil && time.Now().UTC().After(*row.ExpiresAt) {
		return "", "", false, ""
	}
	if strings.TrimSpace(row.AccessToken) == "" {
		return "", "", false, ""
	}
	resp.HasSavedToken = true
	resp.AccountLogin = row.AccountLogin
	return githost.GitUsernameFor(githost.TokenKind(row.TokenKind), row.GitUsername), row.AccessToken, row.AllowSandbox, githost.HostKind(row.HostKind)
}

// maybeRefineGenericHostKind performs strictly UNAUTHENTICATED GitLab API v4 detection so a
// generic HTTPS Git token is never sent as PRIVATE-TOKEN to an unrelated `/api/v4/version` path (M2).
func (s *Server) maybeRefineGenericHostKind(ctx context.Context, ref *githost.RepoRef, resp *ProjectGitURLProbeResponse) {
	if resp.HostKind != "generic" {
		return
	}
	pctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	pr, err := s.gitHostRegistry().GitLab().ProbeHost(pctx, ref.Host, "", githost.TokenPAT)
	if err == nil && pr.Detected && pr.HostKind == githost.HostGitLab {
		ref.HostKind = githost.HostGitLab
		resp.HostKind = "gitlab"
	}
}

// fallbackProbeDefaultBranch fetches defaultBranch from provider metadata ONLY when the saved
// credential explicitly matches that provider (or anonymously when no credential is saved), so a
// generic HTTPS Git token is never sent to GitLab project APIs (M2b).
func (s *Server) fallbackProbeDefaultBranch(ctx context.Context, wsID, uid string, humanSession bool, ref githost.RepoRef, hostKind string, savedKind githost.HostKind) string {
	if hostKind == "github" && humanSession && ref.Scheme == "https" && ref.Host == "github.com" &&
		s.github != nil && s.appRepoReady(ctx, wsID, ref.RepoPath) {
		if info, err := s.github.RepoInfo(ctx, wsID, ref.RepoPath); err == nil {
			return strings.TrimSpace(info.DefaultBranch)
		}
		return ""
	}
	if hostKind == "gitlab" && humanSession {
		// M2b: if the user explicitly saved a plain/generic Git token for this host, never send it
		// to GitLab REST APIs — only call GitLab RepoInfo for explicit GitLab credentials or anonymously.
		if savedKind == githost.HostGeneric {
			return ""
		}
		authCtx := githost.AuthContext{
			WorkspaceID:    wsID,
			AllowAnonymous: true,
		}
		if savedKind == githost.HostGitLab {
			authCtx.ActingUserID = uid
		}
		if info, err := s.gitHostRegistry().GitLab().RepoInfo(ctx, ref, authCtx); err == nil {
			return strings.TrimSpace(info.DefaultBranch)
		}
	}
	return ""
}

// enrichGitLabProjectMetadata performs bounded, rate-limited, H1-sanitized optional GitLab
// RepoInfo lookup during POST /api/projects (H1, M2a, M2b).
func (s *Server) enrichGitLabProjectMetadata(
	ctx context.Context,
	r *http.Request,
	ref githost.RepoRef,
	prov githost.Provider,
	authCtx githost.AuthContext,
	allowCloneURLRewrite bool,
	repoURL *string,
	defaultBranch *string,
) {
	if prov == nil || ref.HostKind != githost.HostGitLab {
		return
	}
	reg := s.gitHostRegistry()
	if !reg.Policy().AllowsProbePort(ref.Host) {
		return
	}
	uid := s.callerUserID(r)
	principalKey := "local-owner"
	if uid != "" {
		principalKey = "user:" + uid
	}
	release, _, _, ok := s.getProbeLimiter().acquire(principalKey)
	if !ok {
		return
	}
	defer release()

	// Look up the caller's saved GitLab credential (if any) for full H1 credential-encoding redaction.
	var credUser, credSecret string
	if s.db != nil && uid != "" {
		if row, err := s.db.GetUserGitHostToken(ctx, uid, ref.Host); err == nil &&
			githost.HostKind(row.HostKind) != githost.HostGeneric &&
			(row.ExpiresAt == nil || !time.Now().UTC().After(*row.ExpiresAt)) {
			credUser = githost.GitUsernameFor(githost.TokenKind(row.TokenKind), row.GitUsername)
			credSecret = row.AccessToken
		}
	}

	mctx, cancel := context.WithTimeout(ctx, gitURLProbeTimeout)
	defer cancel()
	info, err := prov.RepoInfo(mctx, ref, authCtx)
	if err != nil {
		return
	}
	if allowCloneURLRewrite && info.CloneURL != "" && !githost.ContainsCredentialEncoding(info.CloneURL, credUser, credSecret) {
		if parsed, perr := githost.ParseURL(info.CloneURL); perr == nil &&
			parsed.Scheme == "https" &&
			strings.EqualFold(parsed.Host, ref.Host) &&
			strings.EqualFold(parsed.RepoPath, ref.RepoPath) {
			*repoURL = parsed.HTTPSURL
		}
	}
	if *defaultBranch == "" && info.DefaultBranch != "" {
		if safe := githost.SanitizeBranchRef(info.DefaultBranch, credUser, credSecret); safe != "" {
			*defaultBranch = safe
		}
	}
}

func probeAuthRequiredMessage(host, hostKind string, hasSavedToken bool) string {
	if hasSavedToken {
		return fmt.Sprintf("Saved credentials for %s were rejected. Update your token or check repository permissions.", host)
	}
	if hostKind == "github" {
		return "This GitHub repository requires authentication. Connect GitHub or grant repository access to verify and clone it."
	}
	return fmt.Sprintf("Authentication is required for %s. Add an access token below to verify and clone this repository.", host)
}

func looksLikeGitLabHeaders(h http.Header) bool {
	if h.Get("X-Gitlab-Meta") != "" || h.Get("X-Gitlab-Feature-Category") != "" {
		return true
	}
	for _, c := range h.Values("Set-Cookie") {
		if strings.Contains(strings.ToLower(c), "_gitlab_session") {
			return true
		}
	}
	return false
}

func classifyGitProbeError(host string, err error) (status, message string, allowlistEligible *bool) {
	if errors.Is(err, githost.ErrBlockedHost) || errors.Is(err, netguard.ErrBlockedAddress) {
		reason, eligible := githost.ClassifyBlockedError(err)
		el := eligible
		switch reason {
		case "private":
			return "blocked_host", fmt.Sprintf(
				"%s resolves to a private network address and is blocked by network policy. Ask your server operator to allow it via TON618_GIT_HOST_ALLOW_PRIVATE_HOSTS, or create the project anyway for local devices.",
				host,
			), &el
		case "redirect":
			return "blocked_host", fmt.Sprintf(
				"%s redirected to a disallowed destination or downgraded from HTTPS and was refused by network policy.",
				host,
			), &el
		case "permanent":
			return "blocked_host", fmt.Sprintf(
				"%s resolves to a loopback, link-local, or metadata address that is permanently blocked by network policy.",
				host,
			), &el
		default:
			return "blocked_host", fmt.Sprintf(
				"%s is blocked by server network policy.",
				host,
			), &el
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "network_error", fmt.Sprintf("Timed out connecting to %s.", host), nil
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return "network_error", fmt.Sprintf("Couldn't resolve %s. Check the hostname or network connection.", host), nil
	}
	var certErr x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	var tlsErr *tls.RecordHeaderError
	if errors.As(err, &certErr) || errors.As(err, &hostErr) || errors.As(err, &tlsErr) {
		return "network_error", fmt.Sprintf("TLS certificate verification failed for %s.", host), nil
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "network_error", fmt.Sprintf("Timed out connecting to %s.", host), nil
	}
	return "network_error", fmt.Sprintf("Couldn't reach %s. Check network connectivity or try again.", host), nil
}
