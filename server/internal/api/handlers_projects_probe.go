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
	HostKind           string `json:"hostKind"` // githost.HostKind.Shown: github | gitlab | generic | another host's own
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

	// Explicit policy (M1): only interactive human sessions or local owner may use personal GitHub
	// access or attach personal saved git host credentials; full-scope user API keys probe
	// anonymously without touching personal secrets.
	humanSession := p.Kind == auth.PrincipalLocalOwner || (p.Kind == auth.PrincipalUser && p.APIKeyID == "" && uid != "")

	resp := ProjectGitURLProbeResponse{
		Host:     ref.Host,
		HostKind: ref.HostKind.Shown(),
		RepoName: ref.Name,
		RepoPath: ref.RepoPath,
		HTTPSURL: ref.HTTPSURL,
	}

	// Return SSH guidance BEFORE any credential lookup (M1).
	if ref.Scheme == "ssh" || ref.Scheme == "scp" {
		if humanSession && uid != "" {
			if login, ok, err := s.gitHostRegistry().Login(r.Context(), githost.AuthContext{WorkspaceID: wsID, ActingUserID: uid}, ref); ok && err == nil && login.Secret != "" {
				resp.HostKind = kindOfLogin(ref, login).Shown()
				resp.HasSavedToken, resp.AccountLogin, resp.TokenAllowsSandbox = true, login.Account, &login.ForShared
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

	who := s.hostAuth(r, wsID, uid, false)
	login, asksItself := githost.Login{}, false
	if humanSession && uid != "" {
		if login, asksItself, err = reg.Login(ctx, who, ref); err != nil {
			login = githost.Login{}
		}
		if !asksItself {
			s.probeWithAccess(w, r, ref, resp)
			return
		}
		ref.HostKind = kindOfLogin(ref, login)
		resp.HostKind, resp.HasSavedToken, resp.AccountLogin = ref.HostKind.Shown(), login.Secret != "", login.Account
	}
	shown := ref // with the kind that its answers show
	refine := func() {
		if shown.HostKind.Plain() {
			resp.HostKind = reg.Refine(ctx, ref).HostKind.Shown()
		}
	}

	httpResp, err := s.doSmartHTTPInfoRefs(ctx, reg, ref, login.Username, login.Secret)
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
	shown = githost.ByHeaders(ref, httpResp.Header)
	resp.HostKind = shown.HostKind.Shown()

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
			refine()
			resp.Status = "auth_required"
			resp.CloudReady = false
			resp.Message = probeAuthRequiredMessage(reg.About(ref), ref.Host, resp.HasSavedToken)
			writeJSON(w, http.StatusOK, resp)
			return
		}
		branch = sanitizeProbeDefaultBranch(branch, login.Username, login.Secret)
		if branch == "" && humanSession {
			branch = sanitizeProbeDefaultBranch(reg.DefaultBranch(ctx, who, shown, login), login.Username, login.Secret)
		}
		resp.Status = "ok"
		resp.DefaultBranch = branch
		// Fixed generic success message — never reflect upstream text (H1).
		resp.Message = "Repository reachable"
		if resp.HasSavedToken {
			resp.TokenAllowsSandbox, resp.CloudReady = &login.ForShared, login.ForShared
		} else {
			resp.CloudReady = true
		}
		writeJSON(w, http.StatusOK, resp)
		return

	case http.StatusUnauthorized, http.StatusForbidden:
		refine()
		resp.Status = "auth_required"
		resp.CloudReady = false
		resp.Message = probeAuthRequiredMessage(reg.About(ref), ref.Host, resp.HasSavedToken)
		writeJSON(w, http.StatusOK, resp)
		return

	case http.StatusNotFound:
		refine()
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

// kindOfLogin is the kind a host was saved as, else the one its name shows.
func kindOfLogin(ref githost.RepoRef, login githost.Login) githost.HostKind {
	if login.Kind != "" {
		return login.Kind
	}
	return ref.HostKind
}

// probeWithAccess checks an address of a host that has no login for git: its own answer about the person's access counts.
func (s *Server) probeWithAccess(w http.ResponseWriter, r *http.Request, ref githost.RepoRef, resp ProjectGitURLProbeResponse) {
	a, err := s.gitAccessFor(s.causeOf(r), gitAccessRequest{WorkspaceID: s.callerWorkspaceID(r), PersonID: s.callerUserID(r), RepoURL: ref.HTTPSURL, Shared: true, API: true})
	switch {
	case err != nil:
		resp.Status, resp.Message = "network_error", gitHostProblem(ref.Host, err)
	case !a.Usable():
		resp.Status, resp.AccountLogin = "auth_required", a.Login
		resp.Message, _ = s.gitAccessAnswer(r, a)
	default:
		resp.Status, resp.Message, resp.CloudReady, resp.AccountLogin = "ok", "Repository reachable", true, a.Login
		if a.State == gitAccessOK {
			allow := true
			resp.HasSavedToken, resp.TokenAllowsSandbox = true, &allow
		}
		if ref, host, err := s.gitHostRegistry().Resolve(r.Context(), ref.HTTPSURL, s.hostAuth(r, s.callerWorkspaceID(r), s.callerUserID(r), false)); err == nil {
			if info, err := host.RepoInfo(r.Context(), ref, s.hostAuth(r, s.callerWorkspaceID(r), s.callerUserID(r), false).As(a)); err == nil {
				resp.DefaultBranch = sanitizeProbeDefaultBranch(info.DefaultBranch, "", "")
			}
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// enrichProjectMetadata performs bounded, rate-limited, H1-sanitized optional
// RepoInfo lookup during POST /api/projects (H1, M2a, M2b).
func (s *Server) enrichProjectMetadata(
	ctx context.Context,
	r *http.Request,
	ref githost.RepoRef,
	prov githost.Provider,
	authCtx githost.AuthContext,
	allowCloneURLRewrite bool,
	repoURL *string,
	defaultBranch *string,
) {
	if prov == nil || ref.HostKind.Plain() {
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

	// The caller's own login (if any), so that nothing of it can come back in an answer (H1).
	var credUser, credSecret string
	if login, ok, err := reg.Login(ctx, authCtx, ref); ok && err == nil {
		credUser, credSecret = login.Username, login.Secret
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

func probeAuthRequiredMessage(about githost.Integration, host string, hasSavedToken bool) string {
	if hasSavedToken {
		return fmt.Sprintf("Saved credentials for %s were rejected. Update your token or check repository permissions.", host)
	}
	if !about.Tokens {
		return fmt.Sprintf("This %s repository requires authentication. Connect %s or grant repository access to verify and clone it.", about.Name, about.Name)
	}
	return fmt.Sprintf("Authentication is required for %s. Add an access token below to verify and clone this repository.", host)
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
