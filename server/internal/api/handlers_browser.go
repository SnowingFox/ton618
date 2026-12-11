package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/browserhost"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const browserHostUnavailableMsg = "No ton618 desktop app is connected to this server, and the browser runs inside it. Open the ton618 desktop app (pointed at this server) and retry."

// browserExecCommands are the commands `POST /api/browser/tabs/{id}/exec` forwards to the
// desktop browser host (see apps/desktop/src/main/browser).
var browserExecCommands = map[string]bool{
	"goto": true, "back": true, "forward": true, "reload": true,
	"snapshot": true, "click": true, "fill": true, "type": true, "press": true,
	"scroll": true, "read": true, "eval": true, "wait": true, "console": true,
	"screenshot": true, "close": true, "focus": true,
}

// handleBrowserStatus reports whether a desktop browser host is connected and its tabs.
// Always 200, so UIs can render "open the desktop app" without treating it as an error.
func (s *Server) handleBrowserStatus(w http.ResponseWriter, r *http.Request) {
	if s.browserHost == nil {
		writeJSON(w, http.StatusOK, browserhost.Status{Tabs: []protocol.BrowserTab{}})
		return
	}
	st := s.browserHost.Status()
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

func (s *Server) callBrowser(r *http.Request, op, tabID string, args any, timeout time.Duration) (json.RawMessage, error) {
	if s.browserHost == nil {
		return nil, browserhost.ErrUnavailable
	}
	return s.browserHost.Call(r.Context(), op, tabID, args, timeout)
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
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if len(raw) == 0 {
		raw = json.RawMessage("null")
	}
	_, _ = w.Write(raw)
	_, _ = w.Write([]byte("\n"))
}
