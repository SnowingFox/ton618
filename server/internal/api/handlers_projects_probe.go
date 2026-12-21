package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/netguard"
)

const (
	gitURLProbeTimeout      = 10 * time.Second
	gitURLProbeMaxBodyBytes = 256 * 1024
)

// ProjectGitURLProbeResponse is returned by POST /api/projects/probe-git-url.
type ProjectGitURLProbeResponse struct {
	Status        string `json:"status"` // ok | auth_required | blocked_host | not_found | network_error | unsupported_ssh
	Host          string `json:"host"`
	HostKind      string `json:"hostKind"` // github | gitlab | generic
	RepoName      string `json:"repoName"`
	RepoPath      string `json:"repoPath,omitempty"`
	HTTPSURL      string `json:"httpsUrl,omitempty"`
	DefaultBranch string `json:"defaultBranch,omitempty"`
	HasSavedToken bool   `json:"hasSavedToken"`
	AccountLogin  string `json:"accountLogin,omitempty"`
	Message       string `json:"message"`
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

	var in struct {
		RepoURL string `json:"repoUrl"`
	}
	if err := decodeJSON(r, &in); err != nil {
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

	ctx, cancel := context.WithTimeout(r.Context(), gitURLProbeTimeout)
	defer cancel()

	wsID := s.callerWorkspaceID(r)
	uid := s.callerUserID(r)
	humanSession := p.Kind == auth.PrincipalLocalOwner || (p.Kind == auth.PrincipalUser && p.APIKeyID == "" && uid != "")

	resp := ProjectGitURLProbeResponse{
		Host:     ref.Host,
		HostKind: probeHostKindString(ref.HostKind),
		RepoName: ref.Name,
		RepoPath: ref.RepoPath,
		HTTPSURL: ref.HTTPSURL,
	}

	credUser, credSecret := s.lookupProbeCredential(ctx, wsID, uid, humanSession, &ref, &resp)

	if ref.Scheme == "ssh" || ref.Scheme == "scp" {
		resp.Status = "unsupported_ssh"
		resp.Message = "Server-side probing uses HTTPS. Switch to the HTTPS URL to verify access and enable Cloud sandboxes, or create the project with this SSH URL for devices with SSH keys."
		writeJSON(w, http.StatusOK, resp)
		return
	}

	reg := s.gitHostRegistry()
	probeURL, client := reg.ProbeTargetURL(ref, gitURLProbeTimeout)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, probeURL, nil)
	if err != nil {
		resp.Status = "network_error"
		resp.Message = "Couldn't build probe request for " + ref.Host + "."
		writeJSON(w, http.StatusOK, resp)
		return
	}
	httpReq.Header.Set("User-Agent", "git/2.40")
	httpReq.Header.Set("Accept", "application/x-git-upload-pack-advertisement, */*")
	if credSecret != "" {
		httpReq.SetBasicAuth(credUser, credSecret)
	}

	httpResp, err := client.Do(httpReq)
	if err != nil {
		resp.Status, resp.Message = classifyGitProbeError(ref.Host, err)
		writeJSON(w, http.StatusOK, resp)
		return
	}
	defer httpResp.Body.Close()

	if resp.HostKind == "generic" && looksLikeGitLabHeaders(httpResp.Header) {
		resp.HostKind = "gitlab"
	}

	switch httpResp.StatusCode {
	case http.StatusOK:
		body, _ := io.ReadAll(io.LimitReader(httpResp.Body, gitURLProbeMaxBodyBytes))
		okGit, branch := parseGitSmartHTTPProbe(httpResp.Header.Get("Content-Type"), body)
		if !okGit {
			s.maybeRefineGenericHostKind(ctx, &ref, &resp, credSecret)
			resp.Status = "auth_required"
			resp.Message = probeAuthRequiredMessage(ref.Host, resp.HostKind, resp.HasSavedToken)
			writeJSON(w, http.StatusOK, resp)
			return
		}
		if branch == "" {
			branch = s.fallbackProbeDefaultBranch(ctx, wsID, uid, humanSession, ref, resp.HostKind)
		}
		resp.Status = "ok"
		resp.DefaultBranch = branch
		if branch != "" {
			resp.Message = fmt.Sprintf("Repository reachable · default branch %s", branch)
		} else {
			resp.Message = "Repository reachable"
		}
		writeJSON(w, http.StatusOK, resp)
		return

	case http.StatusUnauthorized, http.StatusForbidden:
		s.maybeRefineGenericHostKind(ctx, &ref, &resp, credSecret)
		resp.Status = "auth_required"
		resp.Message = probeAuthRequiredMessage(ref.Host, resp.HostKind, resp.HasSavedToken)
		writeJSON(w, http.StatusOK, resp)
		return

	case http.StatusNotFound:
		s.maybeRefineGenericHostKind(ctx, &ref, &resp, credSecret)
		resp.Status = "not_found"
		if resp.HasSavedToken {
			resp.Message = fmt.Sprintf("Repository %s was not found on %s, or your saved credentials lack access.", ref.RepoPath, ref.Host)
		} else {
			resp.Message = fmt.Sprintf("Repository %s was not found on %s (or it is private and needs credentials).", ref.RepoPath, ref.Host)
		}
		writeJSON(w, http.StatusOK, resp)
		return

	default:
		resp.Status = "network_error"
		resp.Message = fmt.Sprintf("%s returned HTTP %d.", ref.Host, httpResp.StatusCode)
		writeJSON(w, http.StatusOK, resp)
		return
	}
}

func (s *Server) lookupProbeCredential(
	ctx context.Context,
	wsID, uid string,
	humanSession bool,
	ref *githost.RepoRef,
	resp *ProjectGitURLProbeResponse,
) (username, secret string) {
	if ref.HostKind == githost.HostGitHub {
		if s.github != nil && s.github.Configured(ctx) {
			if inst, err := s.github.InstallationForRepo(ctx, wsID, ref.RepoPath); err == nil {
				if tok, _, terr := s.github.RepoToken(ctx, wsID, ref.RepoPath, false); terr == nil && strings.TrimSpace(tok.Value) != "" {
					resp.HasSavedToken = true
					resp.AccountLogin = inst.AccountLogin
					return "x-access-token", tok.Value
				}
			}
		}
		return "", ""
	}
	if !humanSession || s.db == nil || uid == "" {
		return "", ""
	}
	row, err := s.db.GetUserGitHostToken(ctx, uid, ref.Host)
	if err != nil {
		return "", ""
	}
	if row.HostKind != "" {
		ref.HostKind = githost.HostKind(row.HostKind)
		resp.HostKind = probeHostKindString(ref.HostKind)
	}
	if row.ExpiresAt != nil && time.Now().UTC().After(*row.ExpiresAt) {
		return "", ""
	}
	if strings.TrimSpace(row.AccessToken) == "" {
		return "", ""
	}
	resp.HasSavedToken = true
	resp.AccountLogin = row.AccountLogin
	return githost.GitUsernameFor(githost.TokenKind(row.TokenKind), row.GitUsername), row.AccessToken
}

func (s *Server) maybeRefineGenericHostKind(ctx context.Context, ref *githost.RepoRef, resp *ProjectGitURLProbeResponse, token string) {
	if resp.HostKind != "generic" {
		return
	}
	pctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	pr, err := s.gitHostRegistry().GitLab().ProbeHost(pctx, ref.Host, token, githost.TokenPAT)
	if err == nil && pr.Detected && pr.HostKind == githost.HostGitLab {
		ref.HostKind = githost.HostGitLab
		resp.HostKind = "gitlab"
	}
}

func (s *Server) fallbackProbeDefaultBranch(ctx context.Context, wsID, uid string, humanSession bool, ref githost.RepoRef, hostKind string) string {
	if hostKind == "github" && s.github != nil && s.appRepoReady(ctx, wsID, ref.RepoPath) {
		if info, err := s.github.RepoInfo(ctx, wsID, ref.RepoPath); err == nil {
			return strings.TrimSpace(info.DefaultBranch)
		}
		return ""
	}
	if hostKind == "gitlab" && humanSession {
		authCtx := githost.AuthContext{
			WorkspaceID:    wsID,
			ActingUserID:   uid,
			AllowAnonymous: true,
		}
		if info, err := s.gitHostRegistry().GitLab().RepoInfo(ctx, ref, authCtx); err == nil {
			return strings.TrimSpace(info.DefaultBranch)
		}
	}
	return ""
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

func classifyGitProbeError(host string, err error) (status, message string) {
	switch {
	case errors.Is(err, githost.ErrBlockedHost), errors.Is(err, netguard.ErrBlockedAddress):
		return "blocked_host", fmt.Sprintf(
			"%s resolves to a private network address and is blocked by network policy. Ask your server operator to allow it via TON618_GIT_HOST_ALLOW_PRIVATE_HOSTS, or create the project anyway for local devices.",
			host,
		)
	case errors.Is(err, context.DeadlineExceeded):
		return "network_error", fmt.Sprintf("Timed out connecting to %s.", host)
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return "network_error", fmt.Sprintf("Couldn't resolve %s. Check the hostname or network connection.", host)
	}
	var certErr x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	var tlsErr *tls.RecordHeaderError
	if errors.As(err, &certErr) || errors.As(err, &hostErr) || errors.As(err, &tlsErr) {
		return "network_error", fmt.Sprintf("TLS certificate verification failed for %s.", host)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "network_error", fmt.Sprintf("Timed out connecting to %s.", host)
	}
	return "network_error", fmt.Sprintf("Couldn't reach %s. Check network connectivity or try again.", host)
}

// parseGitSmartHTTPProbe verifies a 200 OK /info/refs?service=git-upload-pack payload is a real
// Git ref advertisement (not an HTML SSO/login page) and extracts HEAD's symref branch when advertised.
func parseGitSmartHTTPProbe(contentType string, body []byte) (ok bool, defaultBranch string) {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	trimmed := bytes.TrimSpace(body)

	// Smart HTTP advertisement header: 4-hex pkt-line length + "# service=git-upload-pack".
	isSmartCT := strings.Contains(ct, "application/x-git-upload-pack-advertisement")
	isSmartBody := bytes.Contains(trimmed, []byte("# service=git-upload-pack"))
	if isSmartCT || isSmartBody {
		return true, extractDefaultBranchFromGitRefs(body)
	}

	// Reject HTML login pages returned with HTTP 200 by private/SSO git portals.
	if strings.Contains(ct, "text/html") ||
		bytes.HasPrefix(bytes.ToLower(trimmed), []byte("<!doctype html")) ||
		bytes.HasPrefix(bytes.ToLower(trimmed), []byte("<html")) {
		return false, ""
	}

	// Dumb HTTP info/refs: lines of "<40-or-64-hex>\trefs/..."
	if looksLikeDumbGitRefs(trimmed) {
		return true, extractDefaultBranchFromGitRefs(body)
	}
	return false, ""
}

func looksLikeDumbGitRefs(trimmed []byte) bool {
	if len(trimmed) == 0 {
		return false
	}
	firstLine := trimmed
	if idx := bytes.IndexByte(trimmed, '\n'); idx >= 0 {
		firstLine = trimmed[:idx]
	}
	tab := bytes.IndexByte(firstLine, '\t')
	if tab != 40 && tab != 64 {
		return false
	}
	for _, b := range firstLine[:tab] {
		if !((b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')) {
			return false
		}
	}
	return bytes.HasPrefix(firstLine[tab+1:], []byte("refs/")) || bytes.Equal(firstLine[tab+1:], []byte("HEAD"))
}

func extractDefaultBranchFromGitRefs(body []byte) string {
	// 1. Prefer explicit Git Smart HTTP capability: symref=HEAD:refs/heads/<branch>.
	const symrefPrefix = "symref=HEAD:refs/heads/"
	if idx := bytes.Index(body, []byte(symrefPrefix)); idx >= 0 {
		rest := body[idx+len(symrefPrefix):]
		end := bytes.IndexAny(rest, " \t\r\n\x00")
		if end > 0 {
			rest = rest[:end]
		}
		if branch := strings.TrimSpace(string(rest)); branch != "" {
			return branch
		}
	}
	// 2. Fallback: if HEAD wasn't advertised with symref, check for refs/heads/main or master.
	hasMain := bytes.Contains(body, []byte("refs/heads/main\n")) || bytes.HasSuffix(bytes.TrimSpace(body), []byte("refs/heads/main"))
	if hasMain {
		return "main"
	}
	hasMaster := bytes.Contains(body, []byte("refs/heads/master\n")) || bytes.HasSuffix(bytes.TrimSpace(body), []byte("refs/heads/master"))
	if hasMaster {
		return "master"
	}
	return ""
}
