package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/browserhost"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
)

// Browser tenancy (TON-135). The desktop browser carries its owner's signed-in cookies, so it
// is personal, like a personal device: a host belongs to the person who connected it
// (browserOwner: their workspace and user), and every /api/browser route reaches only the
// caller's own host. Someone else's host, its tabs and their contents are invisible: a caller
// without a host of their own gets the same "no desktop app" answer whether or not anyone else
// has one. In local mode the server owner's desktop is their own computer and stays usable from
// any of their workspaces (like the built-in Local Machine target, canAccessTarget).

const browserHostUnavailableMsg = "No ton618 desktop app is connected to this server, and the browser runs inside it. Open the ton618 desktop app (pointed at this server) and retry."

// browserExecCommands are the commands `POST /api/browser/tabs/{id}/exec` forwards to the
// desktop browser host (see apps/desktop/src/main/browser).
var browserExecCommands = map[string]bool{
	"goto": true, "back": true, "forward": true, "reload": true,
	"snapshot": true, "click": true, "fill": true, "type": true, "press": true,
	"scroll": true, "read": true, "eval": true, "wait": true, "console": true,
	"screenshot": true, "close": true, "focus": true,
}

// browserOwner is the browser host p may use (and the one p registers as a host): p's workspace
// and user. ok=false: p has no user or (jwt mode) no workspace, and so no browser.
func (s *Server) browserOwner(p auth.Principal) (browserhost.Owner, bool) {
	uid := strings.TrimSpace(p.UserID)
	local := s.cfg.AuthMode != "jwt"
	if uid == "" && local {
		uid = s.userID
	}
	if uid == "" {
		return browserhost.Owner{}, false
	}
	if local && uid == s.userID {
		// The server owner's desktop on their own computer, from any of their workspaces.
		return browserhost.Owner{UserID: uid}, true
	}
	ws := s.principalWorkspace(p)
	if ws == "" {
		return browserhost.Owner{}, false
	}
	return browserhost.Owner{WorkspaceID: ws, UserID: uid}, true
}

// authorizeBrowserHost is the browserhost.Authorizer of `/ws/browser-host`: the upgrade's
// credential (Authorization header or `?token=`, else the local owner's loopback trust) must be
// the local owner or a person on an interactive session. API keys, turn and node tokens never
// register a browser: a host answers every `ton browser` command of its owner's agents.
func (s *Server) authorizeBrowserHost(w http.ResponseWriter, r *http.Request) (browserhost.Owner, func(context.Context) error, bool) {
	ar := r
	if tok := wsToken(r); tok != "" && auth.BearerToken(r) == "" {
		ar = r.Clone(r.Context())
		ar.Header.Set("Authorization", "Bearer "+tok)
	}
	p, err := s.auth.Resolve(ar)
	if err != nil {
		if !errors.Is(err, auth.ErrUnauthorized) {
			writeError(w, http.StatusServiceUnavailable, "auth_unavailable", "could not verify the token")
			return browserhost.Owner{}, nil, false
		}
		s.auditDenied(r, p, "browser host: "+err.Error())
		writeError(w, http.StatusUnauthorized, auth.UnauthorizedCode(err), err.Error())
		return browserhost.Owner{}, nil, false
	}
	p = untrustedListenerPrincipal(r, p)
	switch {
	case p.Kind == auth.PrincipalLocalOwner:
	case p.Kind == auth.PrincipalUser && p.APIKeyID == "" && p.UserID != "" && (p.SessionID != "" || s.db == nil) && !p.SessionSuperseded:
		// A person on a sign-in session (requireInteractiveHuman's rule).
	case p.Kind == auth.PrincipalAnonymous:
		s.auditDenied(r, p, "browser host without credentials")
		writeError(w, http.StatusUnauthorized, "unauthorized", "the browser host needs a signed-in session or the local owner secret")
		return browserhost.Owner{}, nil, false
	default:
		s.auditDenied(r, p, "browser host with a non-session credential")
		writeError(w, http.StatusForbidden, "forbidden", "only a signed-in person's desktop app can be a browser host")
		return browserhost.Owner{}, nil, false
	}
	p, ok := s.resolveCallerWorkspace(w, ar, p)
	if !ok {
		return browserhost.Owner{}, nil, false
	}
	owner, ok := s.browserOwner(p)
	if !ok {
		s.auditDenied(r, p, "browser host without a workspace")
		writeError(w, http.StatusForbidden, "forbidden", "this session has no workspace")
		return browserhost.Owner{}, nil, false
	}
	if p.Kind != auth.PrincipalUser {
		return owner, nil, true // the local owner (local mode only) has nothing to revoke
	}
	// The same re-check as /ws/events (TON-124): a signed-out session or a lost membership
	// disconnects the host.
	base := ar.Clone(context.WithoutCancel(r.Context()))
	base.Header.Set(WorkspaceHeader, p.WorkspaceID)
	opened := p
	return owner, func(ctx context.Context) error {
		if err := s.revalidateWS(ctx, base, opened, true); errors.Is(err, realtime.ErrAccessRevoked) {
			return browserhost.ErrAccessRevoked
		} else {
			return err
		}
	}, true
}

// callerBrowserOwner is the browser host the request's caller may use.
func (s *Server) callerBrowserOwner(r *http.Request) (browserhost.Owner, bool) {
	return s.browserOwner(auth.FromContext(r.Context()))
}

// handleBrowserStatus reports whether the caller's desktop browser host is connected and its
// tabs. Always 200, so UIs can render "open the desktop app" without treating it as an error.
func (s *Server) handleBrowserStatus(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.callerBrowserOwner(r)
	if s.browserHost == nil || !ok {
		writeJSON(w, http.StatusOK, browserhost.Status{Tabs: []protocol.BrowserTab{}})
		return
	}
	st := s.browserHost.Status(owner)
	if tid := strings.TrimSpace(r.URL.Query().Get("threadId")); tid != "" {
		st.Tabs = filterBrowserTabs(st.Tabs, tid)
	}
	writeJSON(w, http.StatusOK, st)
}

// handleListBrowserTabs lists the desktop browser's tabs (newest last), optionally for one thread.
func (s *Server) handleListBrowserTabs(w http.ResponseWriter, r *http.Request) {
	raw, err := s.callBrowser(r, "tabs", "", nil, 0)
	if err != nil {
		writeBrowserError(w, err)
		return
	}
	var tabs []protocol.BrowserTab
	if err := json.Unmarshal(raw, &tabs); err != nil {
		writeError(w, http.StatusBadGateway, "browser_bad_response", "browser host returned an invalid tab list")
		return
	}
	tabs = filterBrowserTabs(tabs, strings.TrimSpace(r.URL.Query().Get("threadId")))
	sort.SliceStable(tabs, func(i, j int) bool { return tabs[i].CreatedAt < tabs[j].CreatedAt })
	writeJSON(w, http.StatusOK, tabs)
}

// handleOpenBrowserTab opens a new tab: {threadId?, url?, background?}.
func (s *Server) handleOpenBrowserTab(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ThreadID   string `json:"threadId"`
		URL        string `json:"url"`
		Background bool   `json:"background"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body")
		return
	}
	if s.db != nil && !s.threadRefAccessible(r, in.ThreadID) {
		// A tab is tagged only with a thread the caller may see (404, so ids can't be probed).
		writeError(w, http.StatusNotFound, "not_found", "thread not found")
		return
	}
	args := map[string]any{
		"threadId":   strings.TrimSpace(in.ThreadID),
		"url":        strings.TrimSpace(in.URL),
		"background": in.Background,
	}
	raw, err := s.callBrowser(r, "open", "", args, 0)
	if err != nil {
		writeBrowserError(w, err)
		return
	}
	writeRawJSON(w, http.StatusCreated, raw)
}

// handleExecBrowserTab runs one command on a tab: {command, args?, timeoutMs?}.
func (s *Server) handleExecBrowserTab(w http.ResponseWriter, r *http.Request) {
	tabID := strings.TrimSpace(chi.URLParam(r, "id"))
	var in struct {
		Command   string          `json:"command"`
		Args      json.RawMessage `json:"args"`
		TimeoutMs int64           `json:"timeoutMs"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body")
		return
	}
	command := strings.ToLower(strings.TrimSpace(in.Command))
	if !browserExecCommands[command] {
		writeError(w, http.StatusBadRequest, "unknown_command", "unknown browser command "+`"`+in.Command+`"`)
		return
	}
	var args any
	if len(in.Args) > 0 && string(in.Args) != "null" {
		args = in.Args
	}
	timeout := browserExecTimeout(command, in.Args, in.TimeoutMs)
	raw, err := s.callBrowser(r, command, tabID, args, timeout)
	if err != nil {
		writeBrowserError(w, err)
		return
	}
	writeRawJSON(w, http.StatusOK, raw)
}

// handleCloseBrowserTab closes a tab.
func (s *Server) handleCloseBrowserTab(w http.ResponseWriter, r *http.Request) {
	tabID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, err := s.callBrowser(r, "close", tabID, nil, 0); err != nil {
		writeBrowserError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// callBrowser runs op on the caller's own browser host (ErrUnavailable when they have none).
func (s *Server) callBrowser(r *http.Request, op, tabID string, args any, timeout time.Duration) (json.RawMessage, error) {
	owner, ok := s.callerBrowserOwner(r)
	if s.browserHost == nil || !ok {
		return nil, browserhost.ErrUnavailable
	}
	return s.browserHost.Call(r.Context(), owner, op, tabID, args, timeout)
}

// browserExecTimeout gives `wait` (and an explicit timeoutMs) room beyond the 30 s default.
func browserExecTimeout(command string, rawArgs json.RawMessage, timeoutMs int64) time.Duration {
	if timeoutMs <= 0 && command == "wait" && len(rawArgs) > 0 {
		var a struct {
			TimeoutMs int64 `json:"timeoutMs"`
		}
		if json.Unmarshal(rawArgs, &a) == nil {
			timeoutMs = a.TimeoutMs
		}
	}
	if timeoutMs <= 0 {
		return 0
	}
	// Leave the host time to report its own timeout before the server gives up.
	d := time.Duration(timeoutMs)*time.Millisecond + 5*time.Second
	if d < browserhost.DefaultTimeout {
		return browserhost.DefaultTimeout
	}
	return d
}

func filterBrowserTabs(tabs []protocol.BrowserTab, threadID string) []protocol.BrowserTab {
	out := make([]protocol.BrowserTab, 0, len(tabs))
	for _, t := range tabs {
		if threadID == "" || t.ThreadID == threadID {
			out = append(out, t)
		}
	}
	return out
}

func writeBrowserError(w http.ResponseWriter, err error) {
	var hostErr *browserhost.HostError
	switch {
	case errors.Is(err, browserhost.ErrUnavailable):
		writeError(w, http.StatusServiceUnavailable, "browser_host_unavailable", browserHostUnavailableMsg)
	case errors.Is(err, browserhost.ErrTimeout):
		writeError(w, http.StatusGatewayTimeout, "browser_timeout", "the desktop browser did not answer in time")
	case errors.As(err, &hostErr):
		code := hostErr.Code
		if code == "" {
			code = "browser_error"
		}
		status := http.StatusBadGateway
		switch code {
		case "tab_not_found":
			status = http.StatusNotFound
		case "invalid_args", "unknown_command", "ref_not_found", "eval_error", "wait_timeout", "navigation_failed":
			status = http.StatusUnprocessableEntity
		}
		writeError(w, status, code, hostErr.Message)
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
	}
}

func writeRawJSON(w http.ResponseWriter, status int, raw json.RawMessage) {
	noStoreByDefault(w.Header())
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if len(raw) == 0 {
		raw = json.RawMessage("null")
	}
	_, _ = w.Write(raw)
	_, _ = w.Write([]byte("\n"))
}
