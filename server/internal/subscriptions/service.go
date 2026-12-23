package subscriptions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Providers with a web sign-in.
const (
	ProviderCodex  = "codex"
	ProviderClaude = "claude"
)

// Connection statuses.
const (
	StatusConnected      = "connected"
	StatusNeedsReconnect = "needs_reconnect"
)

// Store persists connections (satisfied by *db.DB).
type Store interface {
	ListModelConnections(ctx context.Context, userID, provider string) ([]db.ModelConnectionRow, error)
	GetModelConnection(ctx context.Context, id string) (db.ModelConnectionRow, error)
	UpsertModelConnection(ctx context.Context, r db.ModelConnectionRow) error
	SetModelConnectionStatus(ctx context.Context, id, status, lastError string) error
	DeleteModelConnection(ctx context.Context, id, userID string) error
}

// ErrUnavailable means the server has no secret key, so it can't store tokens.
var ErrUnavailable = errors.New("subscription sign-in is unavailable: the server has no secret key")

// Service manages users' web-signed-in subscriptions.
type Service struct {
	store Store
	box   *grants.SecretBox
	codex *CodexClient
	now   func() time.Time

	refreshMu sync.Mutex // one refresh at a time (OpenAI rotates refresh tokens)

	devMu    sync.Mutex
	sessions map[string]*deviceSession
}

// Options configures NewService.
type Options struct {
	Store Store
	Box   *grants.SecretBox
	Codex *CodexClient // default NewCodexClient()
	Now   func() time.Time
}

// NewService builds the service.
func NewService(o Options) *Service {
	s := &Service{store: o.Store, box: o.Box, codex: o.Codex, now: o.Now, sessions: map[string]*deviceSession{}}
	if s.codex == nil {
		s.codex = NewCodexClient()
	}
	if s.now == nil {
		s.now = time.Now
	}
	return s
}

// Available reports whether connections can be stored.
func (s *Service) Available() bool { return s != nil && s.store != nil && s.box != nil }

// secret is the sealed payload of a connection.
type secret struct {
	Codex       *CodexTokens `json:"codex,omitempty"`
	ClaudeToken string       `json:"claudeToken,omitempty"`
}

func (s *Service) seal(id string, sec secret) ([]byte, error) {
	raw, err := json.Marshal(sec)
	if err != nil {
		return nil, err
	}
	return s.box.Seal(raw, []byte("model_connection:"+id))
}

func (s *Service) open(r db.ModelConnectionRow) (secret, error) {
	var sec secret
	raw, err := s.box.Open(r.SecretEnc, []byte("model_connection:"+r.ID))
	if err != nil {
		return sec, err
	}
	return sec, json.Unmarshal(raw, &sec)
}

// View is the API shape of a connection (never carries a token).
func View(r db.ModelConnectionRow) protocol.ModelConnection {
	out := protocol.ModelConnection{
		ID: r.ID, Provider: r.Provider, Label: r.Label, AccountLabel: r.AccountLabel, PlanType: r.PlanType,
		Status: r.Status, LastError: r.LastError,
		CreatedAt: r.CreatedAt.UTC().Format(time.RFC3339), UpdatedAt: r.UpdatedAt.UTC().Format(time.RFC3339),
	}
	if r.ExpiresAt != nil {
		out.ExpiresAt = r.ExpiresAt.UTC().Format(time.RFC3339)
	}
	return out
}

// List returns a user's connections.
func (s *Service) List(ctx context.Context, userID string) ([]protocol.ModelConnection, error) {
	if s == nil || s.store == nil || userID == "" {
		return []protocol.ModelConnection{}, nil
	}
	rows, err := s.store.ListModelConnections(ctx, userID, "")
	if err != nil {
		return nil, err
	}
	out := make([]protocol.ModelConnection, 0, len(rows))
	for _, r := range rows {
		out = append(out, View(r))
	}
	return out, nil
}

// HasConnection reports whether the user has a usable connection for provider.
func (s *Service) HasConnection(ctx context.Context, userID, provider string) bool {
	if s == nil || s.store == nil || userID == "" {
		return false
	}
	rows, err := s.store.ListModelConnections(ctx, userID, provider)
	if err != nil {
		return false
	}
	for _, r := range rows {
		if r.Status == StatusConnected {
			return true
		}
	}
	return false
}

// Delete removes a user's connection.
func (s *Service) Delete(ctx context.Context, id, userID string) error {
	if s == nil || s.store == nil {
		return db.ErrNotFound
	}
	return s.store.DeleteModelConnection(ctx, id, userID)
}

// --- Claude: setup token ---

// claudeTokenRe matches what `claude setup-token` prints: a long-lived OAuth token
// (sk-ant-oat01-…) for the user's Claude subscription.
var claudeTokenRe = regexp.MustCompile(`^sk-ant-oat\d{2}-[A-Za-z0-9_\-]{20,}$`)

// ErrInvalidClaudeToken is returned for anything that isn't a setup token.
var ErrInvalidClaudeToken = errors.New("paste the token `claude setup-token` prints (it starts with sk-ant-oat01-)")

// claudeSetupTokenTTL is how long a `claude setup-token` token lasts (one year).
const claudeSetupTokenTTL = 365 * 24 * time.Hour

// ConnectClaude stores a Claude setup token for the user.
func (s *Service) ConnectClaude(ctx context.Context, workspaceID, userID, token, label string) (protocol.ModelConnection, error) {
	if !s.Available() {
		return protocol.ModelConnection{}, ErrUnavailable
	}
	token = strings.TrimSpace(token)
	if !claudeTokenRe.MatchString(token) {
		return protocol.ModelConnection{}, ErrInvalidClaudeToken
	}
	id := "mc_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	enc, err := s.seal(id, secret{ClaudeToken: token})
	if err != nil {
		return protocol.ModelConnection{}, err
	}
	if strings.TrimSpace(label) == "" {
		label = "Claude subscription"
	}
	exp := s.now().Add(claudeSetupTokenTTL)
	row := db.ModelConnectionRow{
		ID: id, WorkspaceID: workspaceID, UserID: userID, Provider: ProviderClaude, Label: strings.TrimSpace(label),
		AccountLabel: "…" + token[len(token)-4:], Status: StatusConnected, SecretEnc: enc, ExpiresAt: &exp,
	}
	if err := s.store.UpsertModelConnection(ctx, row); err != nil {
		return protocol.ModelConnection{}, err
	}
	saved, err := s.store.GetModelConnection(ctx, id)
	if err != nil {
		return View(row), nil
	}
	return View(saved), nil
}

// --- Codex: device code ---

// Device session states.
const (
	DevicePending   = "pending"
	DeviceConnected = "connected"
	DeviceExpired   = "expired"
	DeviceDenied    = "denied"
	DeviceError     = "error"
)

type deviceSession struct {
	id, workspaceID, userID string
	code                    CodexDeviceCode
	status, message         string
	connection              *protocol.ModelConnection
	cancel                  context.CancelFunc
	finishedAt              time.Time
}

func (d *deviceSession) view() protocol.CodexDeviceSession {
	return protocol.CodexDeviceSession{
		SessionID: d.id, Status: d.status, UserCode: d.code.UserCode, VerificationURL: d.code.VerificationURL,
		Interval: int((d.code.Interval + time.Second - 1) / time.Second), ExpiresAt: d.code.ExpiresAt.UTC().Format(time.RFC3339),
		Message: d.message, Connection: d.connection,
	}
}

// StartCodexDevice opens a device-code session and polls OpenAI in the background until the
// user approves, the code expires or the session is cancelled.
func (s *Service) StartCodexDevice(ctx context.Context, workspaceID, userID string) (protocol.CodexDeviceSession, error) {
	if !s.Available() {
		return protocol.CodexDeviceSession{}, ErrUnavailable
	}
	code, err := s.codex.StartDevice(ctx)
	if err != nil {
		return protocol.CodexDeviceSession{}, err
	}
	pollCtx, cancel := context.WithDeadline(context.Background(), code.ExpiresAt)
	sess := &deviceSession{
		id: "cdx_" + strings.ReplaceAll(uuid.NewString(), "-", ""), workspaceID: workspaceID, userID: userID,
		code: code, status: DevicePending, cancel: cancel,
	}
	s.devMu.Lock()
	s.gcLocked()
	s.sessions[sess.id] = sess
	view := sess.view()
	s.devMu.Unlock()
	go s.pollDevice(pollCtx, sess)
	return view, nil
}

// GetCodexDevice returns a session the user opened.
func (s *Service) GetCodexDevice(id, userID string) (protocol.CodexDeviceSession, bool) {
	s.devMu.Lock()
	defer s.devMu.Unlock()
	sess, ok := s.sessions[id]
	if !ok || sess.userID != userID {
		return protocol.CodexDeviceSession{}, false
	}
	return sess.view(), true
}

// CancelCodexDevice stops a session.
func (s *Service) CancelCodexDevice(id, userID string) bool {
	s.devMu.Lock()
	defer s.devMu.Unlock()
	sess, ok := s.sessions[id]
	if !ok || sess.userID != userID {
		return false
	}
	sess.cancel()
	delete(s.sessions, id)
	return true
}

// gcLocked forgets finished sessions after ten minutes.
func (s *Service) gcLocked() {
	for id, sess := range s.sessions {
		if !sess.finishedAt.IsZero() && s.now().Sub(sess.finishedAt) > 10*time.Minute {
			delete(s.sessions, id)
		}
	}
}

func (s *Service) finish(sess *deviceSession, status, message string, conn *protocol.ModelConnection) {
	s.devMu.Lock()
	defer s.devMu.Unlock()
	if sess.status != DevicePending {
		return
	}
	sess.status, sess.message, sess.connection, sess.finishedAt = status, message, conn, s.now()
}

func (s *Service) pollDevice(ctx context.Context, sess *deviceSession) {
	defer sess.cancel()
	interval := sess.code.Interval
	if interval <= 0 {
		interval = codexDefaultPoll
	}
	transient := 0
	for {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				s.finish(sess, DeviceExpired, "The code expired. Start again.", nil)
			}
			return
		case <-time.After(interval):
		}
		callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		tokens, err := s.codex.PollDevice(callCtx, sess.code)
		cancel()
		if errors.Is(err, ErrCodexPending) {
			continue
		}
		if err != nil {
			var apiErr *CodexAPIError
			if errors.As(err, &apiErr) && apiErr.Denied() {
				s.finish(sess, DeviceDenied, "OpenAI refused the sign-in. Start again.", nil)
				return
			}
			if transient++; transient < 5 {
				interval += time.Second
				continue
			}
			s.finish(sess, DeviceError, "Couldn't reach OpenAI to finish the sign-in. Start again.", nil)
			return
		}
		conn, err := s.saveCodex(context.WithoutCancel(ctx), sess.workspaceID, sess.userID, tokens)
		if err != nil {
			log.Printf("subscriptions: save codex connection: %s", errkind.Of(err))
			s.finish(sess, DeviceError, "Signed in, but the connection couldn't be saved.", nil)
			return
		}
		s.finish(sess, DeviceConnected, "", &conn)
		return
	}
}

// saveCodex stores a sign-in, replacing the user's existing connection to the same ChatGPT account.
func (s *Service) saveCodex(ctx context.Context, workspaceID, userID string, t CodexTokens) (protocol.ModelConnection, error) {
	email, plan := CodexIdentity(t)
	id := ""
	if rows, err := s.store.ListModelConnections(ctx, userID, ProviderCodex); err == nil {
		for _, r := range rows {
			if (t.AccountID != "" && strings.HasSuffix(r.ID, "_"+shortID(t.AccountID))) || (email != "" && r.AccountLabel == email) {
				id = r.ID
				break
			}
		}
	}
	if id == "" {
		id = "mc_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:20]
		if t.AccountID != "" {
			id += "_" + shortID(t.AccountID)
		}
	}
	enc, err := s.seal(id, secret{Codex: &t})
	if err != nil {
		return protocol.ModelConnection{}, err
	}
	var exp *time.Time
	if e := CodexAccessExpiry(t); !e.IsZero() {
		exp = &e
	}
	row := db.ModelConnectionRow{
		ID: id, WorkspaceID: workspaceID, UserID: userID, Provider: ProviderCodex, Label: "ChatGPT (Codex)",
		AccountLabel: email, PlanType: plan, Status: StatusConnected, SecretEnc: enc, ExpiresAt: exp,
	}
	if err := s.store.UpsertModelConnection(ctx, row); err != nil {
		return protocol.ModelConnection{}, err
	}
	if saved, err := s.store.GetModelConnection(ctx, id); err == nil {
		return View(saved), nil
	}
	return View(row), nil
}

func shortID(accountID string) string {
	clean := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, accountID)
	if len(clean) > 12 {
		clean = clean[:12]
	}
	return clean
}

// --- credentials for harness runs ---

// codexRefreshWindow: refresh when the access token expires within this window, so a turn never
// starts with a token about to lapse (and the harness never needs to refresh it itself).
const codexRefreshWindow = 48 * time.Hour

// Credential is what a harness run needs for a connection: environment variables and files to
// place in the run's home before it starts.
type Credential struct {
	ConnectionID string
	Provider     string
	Env          map[string]string
	// CodexAuth, when set, is written as auth.json in a per-connection CODEX_HOME on the target.
	CodexAuth []byte
}

// CredentialFor returns the user's credential for a harness on a subscription route, or nil
// when the user has no connection that covers it. Codex tokens are refreshed first when needed.
func (s *Service) CredentialFor(ctx context.Context, userID string, harness protocol.HarnessID, routeID string) (*Credential, error) {
	if !s.Available() || userID == "" {
		return nil, nil
	}
	var provider string
	switch {
	case harness == protocol.HarnessCodex && routeID == "subscription:codex":
		provider = ProviderCodex
	case harness == protocol.HarnessClaudeCode && routeID == "subscription:claude":
		provider = ProviderClaude
	default:
		return nil, nil
	}
	rows, err := s.store.ListModelConnections(ctx, userID, provider)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.Status != StatusConnected {
			continue
		}
		cred, err := s.credential(ctx, r)
		if err != nil {
			log.Printf("subscriptions: connection %s unusable: %s", r.ID, errkind.Of(err))
			continue
		}
		return cred, nil
	}
	return nil, nil
}

func (s *Service) credential(ctx context.Context, r db.ModelConnectionRow) (*Credential, error) {
	sec, err := s.open(r)
	if err != nil {
		_ = s.store.SetModelConnectionStatus(ctx, r.ID, StatusNeedsReconnect, "The stored sign-in can't be read. Connect again.")
		return nil, err
	}
	switch r.Provider {
	case ProviderClaude:
		if sec.ClaudeToken == "" {
			return nil, errors.New("connection has no token")
		}
		return &Credential{ConnectionID: r.ID, Provider: r.Provider, Env: map[string]string{
			// Claude Code reads a subscription OAuth token from CLAUDE_CODE_OAUTH_TOKEN. Clear any
			// API key so the CLI doesn't prefer it over the subscription.
			"CLAUDE_CODE_OAUTH_TOKEN": sec.ClaudeToken,
			"ANTHROPIC_API_KEY":       "",
		}}, nil
	case ProviderCodex:
		if sec.Codex == nil {
			return nil, errors.New("connection has no tokens")
		}
		tokens, err := s.freshCodex(ctx, r, *sec.Codex)
		if err != nil {
			return nil, err
		}
		auth, err := CodexAuthJSON(tokens, s.now())
		if err != nil {
			return nil, err
		}
		return &Credential{ConnectionID: r.ID, Provider: r.Provider, Env: map[string]string{"OPENAI_API_KEY": ""}, CodexAuth: auth}, nil
	}
	return nil, fmt.Errorf("unknown provider %q", r.Provider)
}

// freshCodex refreshes the tokens when the access token is close to expiry, and saves them.
func (s *Service) freshCodex(ctx context.Context, r db.ModelConnectionRow, t CodexTokens) (CodexTokens, error) {
	exp := CodexAccessExpiry(t)
	if !exp.IsZero() && exp.Sub(s.now()) > codexRefreshWindow {
		return t, nil
	}
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	// Another turn may have refreshed while we waited.
	if latest, err := s.store.GetModelConnection(ctx, r.ID); err == nil {
		if sec, err := s.open(latest); err == nil && sec.Codex != nil {
			t = *sec.Codex
			if e := CodexAccessExpiry(t); !e.IsZero() && e.Sub(s.now()) > codexRefreshWindow {
				return t, nil
			}
		}
	}
	refreshCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	next, err := s.codex.Refresh(refreshCtx, t)
	if err != nil {
		var apiErr *CodexAPIError
		if errors.As(err, &apiErr) && apiErr.Denied() {
			_ = s.store.SetModelConnectionStatus(ctx, r.ID, StatusNeedsReconnect, "OpenAI ended this sign-in. Connect Codex again.")
			return CodexTokens{}, err
		}
		if !exp.IsZero() && exp.After(s.now()) {
			return t, nil // still valid; try again next turn
		}
		return CodexTokens{}, err
	}
	enc, err := s.seal(r.ID, secret{Codex: &next})
	if err != nil {
		return CodexTokens{}, err
	}
	r.SecretEnc, r.Status, r.LastError = enc, StatusConnected, ""
	if e := CodexAccessExpiry(next); !e.IsZero() {
		r.ExpiresAt = &e
	}
	if err := s.store.UpsertModelConnection(ctx, r); err != nil {
		return CodexTokens{}, err
	}
	return next, nil
}

// Materialize prepares a credential on the run's target and returns the env to add to the run.
// Codex gets a private CODEX_HOME per connection (~/.ton618/codex-subscriptions/<id>, mode 700)
// holding auth.json, with the user's own config.toml, AGENTS.md and skills linked in when they
// exist; session files stay there, so resuming a thread on the same connection keeps working.
func Materialize(ctx context.Context, tgt target.ExecutionTarget, cred *Credential) (map[string]string, error) {
	if cred == nil {
		return nil, nil
	}
	env := make(map[string]string, len(cred.Env)+1)
	for k, v := range cred.Env {
		env[k] = v
	}
	if len(cred.CodexAuth) == 0 {
		return env, nil
	}
	if tgt == nil {
		return nil, errors.New("no target to place the Codex sign-in on")
	}
	dir := `"$HOME/.ton618/codex-subscriptions/` + shellSafe(cred.ConnectionID) + `"`
	script := strings.Join([]string{
		"set -e",
		"umask 077",
		"d=" + dir,
		`mkdir -p "$d"`,
		`chmod 700 "$d"`,
		`cat > "$d/auth.json.tmp"`,
		`mv -f "$d/auth.json.tmp" "$d/auth.json"`,
		`src="${CODEX_HOME:-$HOME/.codex}"`,
		`for f in config.toml AGENTS.md skills prompts; do if [ -e "$src/$f" ] && [ ! -e "$d/$f" ]; then ln -s "$src/$f" "$d/$f"; fi; done`,
		`printf '%s' "$d"`,
	}, "\n")
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: script, Shell: true, Stdin: cred.CodexAuth, Timeout: 15 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("place codex sign-in: %w", err)
	}
	if res.ExitCode != 0 || strings.TrimSpace(res.Stdout) == "" {
		return nil, fmt.Errorf("place codex sign-in: exit %d", res.ExitCode)
	}
	env["CODEX_HOME"] = strings.TrimSpace(res.Stdout)
	return env, nil
}

// Unplace removes a Codex connection's auth.json from the target once the turn is over, so the
// sign-in (with its refresh token) doesn't stay on disk where later runs of other users on a
// shared target could read it. Session files stay, so resuming the thread still works; the next
// turn places a fresh auth.json.
func Unplace(ctx context.Context, tgt target.ExecutionTarget, cred *Credential) error {
	if tgt == nil || cred == nil || len(cred.CodexAuth) == 0 {
		return nil
	}
	dir := `"$HOME/.ton618/codex-subscriptions/` + shellSafe(cred.ConnectionID) + `"`
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: "rm -f " + dir + "/auth.json " + dir + "/auth.json.tmp", Shell: true, Timeout: 15 * time.Second})
	if err != nil {
		return fmt.Errorf("remove codex sign-in: %w", err)
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("remove codex sign-in: exit %d", res.ExitCode)
	}
	return nil
}

func shellSafe(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			return r
		}
		return -1
	}, s)
}
