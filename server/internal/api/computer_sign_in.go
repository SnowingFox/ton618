package api

import (
	"context"
	"errors"
	"net/http"
	"runtime"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/subscriptions"
	"github.com/SnowingFox/ton618/server/internal/target"
)

type computerLogin struct {
	SessionID string `json:"sessionId"`
	Status    string `json:"status"`
	URL       string `json:"url,omitempty"`
	Code      string `json:"code,omitempty"`
	Message   string `json:"message,omitempty"`
}
type loginKey struct{ workspace, user, device, provider string }
type loginAttempt struct {
	key    loginKey
	cancel context.CancelFunc
	state  computerLogin
}
type computerSignIns struct {
	mu       sync.Mutex
	attempts map[string]*loginAttempt
}

func (s *Server) mountComputerSignIns(api chi.Router) {
	api.Get("/model-connections/computer", s.handleComputers)
	api.Post("/model-connections/computer", s.handleComputerAction)
	api.Get("/model-connections/computer/{sessionId}", s.handleComputerSession)
	api.Delete("/model-connections/computer/{sessionId}", s.handleComputerSession)
}
func (s *Server) handleComputers(w http.ResponseWriter, r *http.Request) {
	ws, user, ok := s.connectionsCaller(w, r)
	if !ok {
		return
	}
	type device struct {
		ID         string          `json:"id"`
		Name       string          `json:"name"`
		Online     bool            `json:"online"`
		Embedded   bool            `json:"embedded"`
		Local      bool            `json:"local"`
		Connected  map[string]bool `json:"connected"`
		Background bool            `json:"background"`
	}
	result := []device{}
	connections := s.computerConnections(r.Context(), ws, user, "")
	for _, n := range s.mergedNodesForRequest(r) {
		if !s.ownComputer(n, ws, user) {
			continue
		}
		d := device{ID: n.ID, Name: n.Name, Online: n.Status == protocol.NodeStatusOnline, Embedded: n.Embedded, Local: n.Embedded && auth.IsLoopback(r), Connected: map[string]bool{}}
		if (n.Embedded || d.Name == "") && n.Hostname != "" {
			d.Name = n.Hostname
		}
		for _, c := range connections {
			if c.NodeID == n.ID {
				d.Connected[c.Provider] = true
				d.Background = d.Background || c.Background
			}
		}
		result = append(result, d)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, result)
}

func (s *Server) handleComputerAction(w http.ResponseWriter, r *http.Request) {
	ws, user, ok := s.connectionsCaller(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	var in struct {
		NodeID     string `json:"nodeId"`
		Provider   string `json:"provider"`
		Action     string `json:"action"`
		Background bool   `json:"background"`
		Remote     bool   `json:"remote"`
		Scope      string `json:"scope"`
	}
	if decodeJSON(r, &in) != nil || protocol.ComputerHarness(in.Provider) == "" || in.NodeID == "" || (in.Scope != "" && in.Scope != "personal") || r.URL.Query().Get("scope") == "workspace" {
		writeError(w, 400, "invalid_request", "Choose a computer and a subscription.")
		return
	}
	key := loginKey{ws, user, in.NodeID, in.Provider}
	ctx := r.Context()
	rt, cli, err := s.computer(ctx, ws, user, key.device)
	if err != nil {
		writeError(w, 403, "device_unavailable", err.Error())
		return
	}
	var plan *subscriptions.ChatGPT
	if in.Provider == "chatgpt" {
		if !s.localPlan(ws, user, in.NodeID) || !rt.Info().Embedded {
			writeError(w, 403, "local_only", "Open TON 618 on your computer to connect ChatGPT.")
			return
		}
		plan, err = subscriptions.LocalChatGPT()
		if err != nil {
			writeError(w, 400, "unavailable", err.Error())
			return
		}
	}
	if in.Action != "start" {
		switch in.Action {
		case "background":
			if plan == nil {
				writeError(w, 400, "invalid_request", "Choose ChatGPT.")
				return
			}
			err = plan.AllowBackground(ctx, in.Background)
		case "disconnect":
			if plan != nil {
				err = plan.Disconnect(ctx)
			} else {
				err = s.disconnectCLI(ctx, key, cli)
			}
		default:
			writeError(w, 400, "invalid_request", "Unknown action.")
			return
		}
		// A failed provider revocation still removes the local session.
		if err == nil || errors.Is(err, subscriptions.ErrRevoke) {
			s.afterSubscriptionConnectChange(ws, user, key.provider)
		}
		if err != nil {
			writeError(w, 409, "computer_connection", err.Error())
			return
		}
		writeJSON(w, 200, computerLogin{Status: "done"})
		return
	}
	for _, row := range s.computerConnections(ctx, ws, user, key.device) {
		if row.Provider == key.provider {
			writeError(w, 409, "already_connected", "Disconnect this subscription before signing in again.")
			return
		}
	}
	a, loginCtx := s.signIns.start(key)
	if a == nil {
		writeError(w, 409, "pending", "A sign-in is already in progress on this computer.")
		return
	}
	writeJSON(w, 201, a.state)
	remote := in.Remote || !auth.IsLoopback(r)
	go func() {
		var err error
		if plan != nil {
			if res, e := cli.Target.ExecOnce(loginCtx, target.ExecRequest{Command: "codex", Args: []string{"app-server", "--help"}, Timeout: 10 * time.Second}); e != nil || res == nil || res.ExitCode != 0 {
				s.signIns.finish(a, errors.New("Install or update Codex with npm install -g @openai/codex."))
				return
			}
			err = plan.SignIn(loginCtx, in.Background, func(link string) {
				if !remote {
					s.signIns.show(a, link, "")
					return
				}
				// A loopback callback can only finish in a browser on the embedded computer.
				command, args := "xdg-open", []string{link}
				if runtime.GOOS == "darwin" {
					command = "open"
				}
				if runtime.GOOS == "windows" {
					command, args = "rundll32", []string{"url.dll,FileProtocolHandler", link}
				}
				if res, e := cli.Target.ExecOnce(loginCtx, target.ExecRequest{Command: command, Args: args, Timeout: 10 * time.Second}); e != nil || res == nil || res.ExitCode != 0 {
					s.signIns.finish(a, errors.New("Open TON 618 on this device and start ChatGPT sign-in there."))
				}
			})
		} else {
			var id string
			var models []string
			id, models, err = cli.SignInGrok(loginCtx, func(link, code string) { s.signIns.show(a, link, code) })
			if err == nil {
				err = s.connectCLI(loginCtx, key, id, models)
			}
		}
		if err == nil {
			s.afterSubscriptionConnectChange(ws, user, key.provider)
		}
		s.signIns.finish(a, err)
	}()
}

func (s *Server) connectCLI(ctx context.Context, k loginKey, id string, models []string) error {
	if err := s.db.ConnectComputer(ctx, k.workspace, k.user, db.ComputerSubscription{NodeID: k.device, Provider: k.provider, OpenCodeAccountID: id, Models: models}); err != nil {
		return errors.New("Couldn’t connect this computer. Try again.")
	}
	return nil
}
func (s *Server) disconnectCLI(ctx context.Context, k loginKey, c subscriptions.ComputerCLI) error {
	if k.provider == "grok" {
		rows, err := s.db.ComputerSubscriptions(ctx, k.workspace, k.user, k.device)
		if err != nil {
			return errors.New("Couldn’t check your OpenCode connection.")
		}
		for _, r := range rows {
			if r.Provider == "grok" {
				if err := c.DisconnectGrok(ctx, r.OpenCodeAccountID); err != nil {
					return err
				}
			}
		}
	}
	if err := s.db.DisconnectComputer(ctx, k.workspace, k.user, k.device, k.provider); err != nil {
		return errors.New("Couldn’t disconnect this computer. Try again.")
	}
	return nil
}

func (m *computerSignIns) start(k loginKey) (*loginAttempt, context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.attempts == nil {
		m.attempts = map[string]*loginAttempt{}
	}
	for _, a := range m.attempts {
		if a.key == k && a.state.Status == "pending" {
			return nil, nil
		}
	}
	id := uuid.NewString()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	a := &loginAttempt{key: k, cancel: cancel, state: computerLogin{SessionID: id, Status: "pending"}}
	m.attempts[id] = a
	go func() {
		<-ctx.Done()
		m.finish(a, errors.New("Sign-in ended. Start again to get a new link."))
		time.AfterFunc(time.Minute, func() { m.mu.Lock(); delete(m.attempts, id); m.mu.Unlock() })
	}()
	return a, ctx
}
func (m *computerSignIns) show(a *loginAttempt, link, code string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if a.state.Status == "pending" {
		a.state.URL, a.state.Code = link, code
	}
}
func (m *computerSignIns) finish(a *loginAttempt, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if a.state.Status != "pending" {
		return
	}
	a.state.Status, a.state.URL, a.state.Code = "connected", "", ""
	if err != nil {
		a.state.Status, a.state.Message = "failed", err.Error()
	}
	a.cancel()
}
func (m *computerSignIns) lookup(ws, user, id string) (*loginAttempt, computerLogin) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.attempts[id]
	if a == nil || a.key.workspace != ws || a.key.user != user {
		return nil, computerLogin{}
	}
	return a, a.state
}
func (s *Server) handleComputerSession(w http.ResponseWriter, r *http.Request) {
	ws, user, ok := s.connectionsCaller(w, r)
	if !ok {
		return
	}
	a, state := s.signIns.lookup(ws, user, chi.URLParam(r, "sessionId"))
	if a == nil {
		writeError(w, 404, "not_found", "Sign-in expired. Start again.")
		return
	}
	if r.Method == http.MethodDelete {
		s.signIns.finish(a, errors.New("Sign-in canceled."))
		w.WriteHeader(204)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, state)
}
