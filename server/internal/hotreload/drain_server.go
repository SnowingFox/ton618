package hotreload

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TurnController is the subset of *turn.Coordinator exposed by a draining peer over Unix socket.
type TurnController interface {
	ActiveTurns() map[string]string
	ActiveHarnessTurn(threadID string) harness.ActiveTurn
	SteerTurnWithAttachments(ctx context.Context, threadID, text string, attachments []protocol.TurnAttachment) (protocol.SteerReceipt, error)
	CancelSteer(ctx context.Context, threadID, steerID string) error
	CancelTurn(ctx context.Context, threadID string) error
	StopAll(ctx context.Context, threadID string) error
	DecideApproval(ctx context.Context, threadID, approvalID string, decision protocol.ApprovalDecision) error
	AnswerQuestion(ctx context.Context, threadID, questionID string, answers protocol.QuestionAnswers, skipped bool) error
	StopTask(ctx context.Context, threadID, taskID string) error
	AskBtw(ctx context.Context, threadID, question string, attachments []protocol.TurnAttachment) (protocol.BtwAnswer, error)
	turn.OwnerMarkPeer
}

// peerStatusResponse is returned by GET /status on a draining peer socket.
type peerStatusResponse struct {
	WorkstreamIssueVisibility bool              `json:"workstreamIssueVisibility,omitempty"`
	PID                       int               `json:"pid"`
	ActiveTurns               map[string]string `json:"activeTurns"`
}

// peerStreamFrame is an NDJSON frame emitted by GET /events on a draining peer socket.
type peerStreamFrame struct {
	Kind           string                      `json:"kind"` // "sync" | "thread_event" | "workspace_event" | "turn_started" | "turn_finished" | "crew_wake"
	ActiveTurns    map[string]string           `json:"activeTurns,omitempty"`
	ThreadID       string                      `json:"threadId,omitempty"`
	TurnID         string                      `json:"turnId,omitempty"`
	BotID          string                      `json:"botId,omitempty"`
	Message        string                      `json:"message,omitempty"`
	Source         *protocol.MessageSource     `json:"source,omitempty"`
	ThreadEvent    *protocol.ThreadEventRecord `json:"threadEvent,omitempty"`
	WorkspaceEvent *protocol.WorkspaceEvent    `json:"workspaceEvent,omitempty"`
}

// RelayBroadcaster wraps a primary turn.Broadcaster (typically *realtime.Hub) and optionally
// mirrors events into a DrainServer once hot-reload drain starts.
type RelayBroadcaster struct {
	primary turn.Broadcaster

	mu    sync.RWMutex
	drain *DrainServer
}

// NewRelayBroadcaster constructs a RelayBroadcaster forwarding to primary.
func NewRelayBroadcaster(primary turn.Broadcaster) *RelayBroadcaster {
	return &RelayBroadcaster{primary: primary}
}

// SetDrain attaches or detaches a DrainServer to mirror live events to the new active server.
func (r *RelayBroadcaster) SetDrain(d *DrainServer) {
	r.mu.Lock()
	r.drain = d
	r.mu.Unlock()
}

func (r *RelayBroadcaster) BroadcastThreadEvent(rec protocol.ThreadEventRecord) {
	if r.primary != nil {
		r.primary.BroadcastThreadEvent(rec)
	}
	r.mu.RLock()
	d := r.drain
	r.mu.RUnlock()
	if d != nil {
		d.PublishThreadEvent(rec)
	}
}

func (r *RelayBroadcaster) BroadcastWorkspaceEvent(ev protocol.WorkspaceEvent) {
	if r.primary != nil {
		r.primary.BroadcastWorkspaceEvent(ev)
	}
	r.mu.RLock()
	d := r.drain
	r.mu.RUnlock()
	if d != nil {
		d.PublishWorkspaceEvent(ev)
	}
}

// DrainServer serves a Unix-domain HTTP API while an old server generation drains its in-flight turns,
// allowing the newly spawned server generation to stream events and proxy steer/cancel/approval/question controls.
type DrainServer struct {
	sockPath string
	pid      int
	ctrl     TurnController
	ln       net.Listener
	httpSrv  *http.Server

	mu     sync.RWMutex
	subs   map[chan []byte]struct{}
	closed bool

	// tokenLookup answers GET /turn-tokens/{hash} for turn tokens this process minted, so the
	// active generation accepts them while this one drains (TON-145).
	tokenLookup func(hash string) (json.RawMessage, time.Time, bool)
	nodes       DrainingNodes // see node_resume.go
}

// SetTurnTokenLookup installs the lookup for turn tokens this process minted (by sha256 hex).
func (d *DrainServer) SetTurnTokenLookup(fn func(hash string) (principal json.RawMessage, expires time.Time, ok bool)) {
	d.mu.Lock()
	d.tokenLookup = fn
	d.mu.Unlock()
}

// peerTurnToken is the GET /turn-tokens/{hash} reply.
type peerTurnToken struct {
	Principal json.RawMessage `json:"principal"`
	ExpiresAt time.Time       `json:"expiresAt"`
}

func (d *DrainServer) handleTurnToken(w http.ResponseWriter, r *http.Request) {
	d.mu.RLock()
	fn := d.tokenLookup
	d.mu.RUnlock()
	if fn == nil {
		writePeerErr(w, http.StatusNotFound, "not_found", "unknown turn token")
		return
	}
	p, expires, ok := fn(chi.URLParam(r, "hash"))
	if !ok {
		writePeerErr(w, http.StatusNotFound, "not_found", "unknown turn token")
		return
	}
	writePeerJSON(w, http.StatusOK, peerTurnToken{Principal: p, ExpiresAt: expires})
}

// StartDrainServer creates and starts a DrainServer listening on sockPath.
func StartDrainServer(sockPath string, ctrl TurnController) (*DrainServer, error) {
	if err := os.MkdirAll(filepathDir(sockPath), 0o700); err != nil {
		return nil, fmt.Errorf("create drain dir: %w", err)
	}
	_ = os.Remove(sockPath)

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return nil, fmt.Errorf("listen drain socket %s: %w", sockPath, err)
	}
	_ = os.Chmod(sockPath, 0o600)

	d := &DrainServer{
		sockPath: sockPath,
		pid:      os.Getpid(),
		ctrl:     ctrl,
		ln:       ln,
		subs:     make(map[chan []byte]struct{}),
	}

	r := chi.NewRouter()
	// The live server forwards who is sending (TON-107): a draining turn refuses input from
	// anyone but its own user, as it would on the live server.
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if sender, ok := req.Header[PeerSenderHeader]; ok && len(sender) > 0 {
				req = req.WithContext(turn.WithSender(req.Context(), sender[0]))
			}
			if cause := req.Header[PeerCauseHeader]; len(cause) > 0 {
				c := protocol.Cause{By: cause[0]}
				if how := req.Header.Get(PeerCauseHowHeader); how != "" { // an older server doesn't say
					via, direct := strings.CutSuffix(how, peerCauseDirectly)
					c.Via, c.Directly = protocol.SignIn(via), direct
				}
				req = req.WithContext(auth.WithCauseOf(req.Context(), c))
			}
			next.ServeHTTP(w, req)
		})
	})
	r.Get("/status", d.handleStatus)
	r.Get("/events", d.handleEvents)
	r.Post("/threads/{id}/steer", d.handleSteer)
	r.Delete("/threads/{id}/steers/{steerId}", d.handleCancelSteer)
	r.Post("/threads/{id}/cancel", d.handleCancel)
	r.Post("/threads/{id}/approvals/{approvalId}/decide", d.handleDecideApproval)
	r.Post("/threads/{id}/questions/{questionId}/answer", d.handleAnswerQuestion)
	r.Post("/threads/{id}/tasks/{taskId}/stop", d.handleStopTask)
	r.Post("/threads/{id}/btw", d.handleAskBtw)
	r.Get("/threads/{id}/context", d.handleGetContext)
	r.Post("/threads/{id}/for-owner", d.handleMarkForOwner)
	r.Get("/turn-tokens/{hash}", d.handleTurnToken)
	d.mountNodes(r)

	d.httpSrv = &http.Server{
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		_ = d.httpSrv.Serve(ln)
	}()

	return d, nil
}

// SocketPath returns the Unix socket path of this DrainServer.
func (d *DrainServer) SocketPath() string {
	return d.sockPath
}

// Close shuts down the DrainServer, disconnects event subscribers, and removes the Unix socket file.
func (d *DrainServer) Close() {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	d.closed = true
	for ch := range d.subs {
		close(ch)
		delete(d.subs, ch)
	}
	d.mu.Unlock()

	shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = d.httpSrv.Shutdown(shutCtx)
	_ = d.ln.Close()
	_ = os.Remove(d.sockPath)
}

// PublishThreadEvent pushes a live ThreadEventRecord to all attached active-server subscribers.
func (d *DrainServer) PublishThreadEvent(rec protocol.ThreadEventRecord) {
	cp := rec
	d.publishFrame(peerStreamFrame{Kind: "thread_event", ThreadEvent: &cp})
}

// PublishWorkspaceEvent pushes a live WorkspaceEvent to all attached active-server subscribers.
func (d *DrainServer) PublishWorkspaceEvent(ev protocol.WorkspaceEvent) {
	cp := ev
	d.publishFrame(peerStreamFrame{Kind: "workspace_event", WorkspaceEvent: &cp})
}

// PublishTurnStarted notifies attached active servers that a turn started during handoff.
func (d *DrainServer) PublishTurnStarted(threadID, turnID string) {
	d.publishFrame(peerStreamFrame{Kind: "turn_started", ThreadID: threadID, TurnID: turnID})
}

// PublishTurnFinished notifies attached active servers that a draining turn has completed.
func (d *DrainServer) PublishTurnFinished(threadID string) {
	d.publishFrame(peerStreamFrame{Kind: "turn_finished", ThreadID: threadID})
}

// PublishCrewWake hands a crew-to-bot auto-wake message off to the active server generation
// so the draining process can exit cleanly without starting a brand-new turn itself or dropping
// the wake during its 2s debounce window.
func (d *DrainServer) PublishCrewWake(botID, message string, source *protocol.MessageSource) {
	d.publishFrame(peerStreamFrame{Kind: "crew_wake", BotID: botID, Message: message, Source: source})
}

func (d *DrainServer) publishFrame(frame peerStreamFrame) {
	raw, err := json.Marshal(frame)
	if err != nil {
		return
	}
	raw = append(raw, '\n')

	d.mu.RLock()
	if d.closed || len(d.subs) == 0 {
		d.mu.RUnlock()
		return
	}
	for ch := range d.subs {
		select {
		case ch <- raw:
		default:
			// Subscriber slow: drop frame; DB replay catches up on WS reconnect.
		}
	}
	d.mu.RUnlock()
}

func (d *DrainServer) handleStatus(w http.ResponseWriter, _ *http.Request) {
	active := map[string]string{}
	if d.ctrl != nil {
		active = d.ctrl.ActiveTurns()
	}
	writePeerJSON(w, http.StatusOK, peerStatusResponse{
		WorkstreamIssueVisibility: true,
		PID:                       d.pid,
		ActiveTurns:               active,
	})
}

func (d *DrainServer) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writePeerErr(w, http.StatusInternalServerError, "internal", "streaming unsupported")
		return
	}

	ch := make(chan []byte, 512)
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		writePeerErr(w, http.StatusServiceUnavailable, "closed", "drain server closed")
		return
	}
	d.subs[ch] = struct{}{}
	d.mu.Unlock()

	defer func() {
		d.mu.Lock()
		if _, exists := d.subs[ch]; exists {
			delete(d.subs, ch)
			close(ch)
		}
		d.mu.Unlock()
	}()

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)

	active := map[string]string{}
	if d.ctrl != nil {
		active = d.ctrl.ActiveTurns()
	}
	if syncRaw, err := json.Marshal(peerStreamFrame{Kind: "sync", ActiveTurns: active}); err == nil {
		_, _ = w.Write(append(syncRaw, '\n'))
		flusher.Flush()
	}

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case line, ok := <-ch:
			if !ok {
				return
			}
			if _, err := w.Write(line); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (d *DrainServer) handleSteer(w http.ResponseWriter, r *http.Request) {
	threadID := chi.URLParam(r, "id")
	var req struct {
		Text        string                    `json:"text"`
		Attachments []protocol.TurnAttachment `json:"attachments,omitempty"`
		Intent      string                    `json:"intent,omitempty"`
		Source      *protocol.MessageSource   `json:"source,omitempty"`
		FromPerson  bool                      `json:"fromPerson,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writePeerErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	steerCtx := turn.WithSteerIntent(r.Context(), protocol.NormalizeTurnIntent(req.Intent))
	steerCtx = turn.WithSteerSource(steerCtx, req.Source, req.FromPerson)
	receipt, err := d.ctrl.SteerTurnWithAttachments(steerCtx, threadID, req.Text, req.Attachments)
	if err != nil {
		writePeerTurnErr(w, err)
		return
	}
	writePeerJSON(w, http.StatusOK, receipt)
}

func (d *DrainServer) handleCancelSteer(w http.ResponseWriter, r *http.Request) {
	threadID := chi.URLParam(r, "id")
	steerID := chi.URLParam(r, "steerId")
	if err := d.ctrl.CancelSteer(r.Context(), threadID, steerID); err != nil {
		writePeerTurnErr(w, err)
		return
	}
	writePeerJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (d *DrainServer) handleMarkForOwner(w http.ResponseWriter, r *http.Request) {
	if err := d.ctrl.MarkTurnForOwner(r.Context(), chi.URLParam(r, "id"), r.URL.Query().Get("turn"), r.URL.Query().Get("via")); err != nil {
		writePeerTurnErr(w, err)
		return
	}
	writePeerJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (d *DrainServer) handleCancel(w http.ResponseWriter, r *http.Request) {
	threadID := chi.URLParam(r, "id")
	stop := d.ctrl.CancelTurn
	if r.URL.Query().Get("all") == "1" {
		stop = d.ctrl.StopAll
	}
	if err := stop(r.Context(), threadID); err != nil {
		writePeerTurnErr(w, err)
		return
	}
	writePeerJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (d *DrainServer) handleDecideApproval(w http.ResponseWriter, r *http.Request) {
	threadID := chi.URLParam(r, "id")
	approvalID := chi.URLParam(r, "approvalId")
	var req struct {
		Decision protocol.ApprovalDecision `json:"decision"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writePeerErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := d.ctrl.DecideApproval(r.Context(), threadID, approvalID, req.Decision); err != nil {
		writePeerTurnErr(w, err)
		return
	}
	writePeerJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (d *DrainServer) handleAnswerQuestion(w http.ResponseWriter, r *http.Request) {
	threadID := chi.URLParam(r, "id")
	questionID := chi.URLParam(r, "questionId")
	var req struct {
		Answers protocol.QuestionAnswers `json:"answers"`
		Skipped bool                     `json:"skipped"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writePeerErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := d.ctrl.AnswerQuestion(r.Context(), threadID, questionID, req.Answers, req.Skipped); err != nil {
		writePeerTurnErr(w, err)
		return
	}
	writePeerJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (d *DrainServer) handleStopTask(w http.ResponseWriter, r *http.Request) {
	threadID := chi.URLParam(r, "id")
	taskID := chi.URLParam(r, "taskId")
	if err := d.ctrl.StopTask(r.Context(), threadID, taskID); err != nil {
		writePeerTurnErr(w, err)
		return
	}
	writePeerJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (d *DrainServer) handleAskBtw(w http.ResponseWriter, r *http.Request) {
	threadID := chi.URLParam(r, "id")
	var req struct {
		Question    string                    `json:"question"`
		Attachments []protocol.TurnAttachment `json:"attachments"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writePeerErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	ans, err := d.ctrl.AskBtw(r.Context(), threadID, req.Question, req.Attachments)
	if err != nil {
		writePeerTurnErr(w, err)
		return
	}
	writePeerJSON(w, http.StatusOK, ans)
}

func (d *DrainServer) handleGetContext(w http.ResponseWriter, r *http.Request) {
	threadID := chi.URLParam(r, "id")
	active := d.ctrl.ActiveHarnessTurn(threadID)
	if active == nil {
		writePeerErr(w, http.StatusNotFound, "no_active_turn", turn.ErrNoActiveTurn.Error())
		return
	}
	prov, ok := active.(harness.ContextUsageProvider)
	if !ok {
		writePeerErr(w, http.StatusNotImplemented, "unsupported", "active turn does not support context usage")
		return
	}
	usage, err := prov.GetContextUsage(r.Context())
	if err != nil || usage == nil {
		msg := "context usage unavailable"
		if err != nil {
			msg = err.Error()
		}
		writePeerErr(w, http.StatusBadGateway, "context_failed", msg)
		return
	}
	writePeerJSON(w, http.StatusOK, usage)
}

func writePeerJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writePeerErr(w http.ResponseWriter, status int, code, msg string) {
	writePeerJSON(w, status, map[string]string{
		"code":    code,
		"message": msg,
	})
}

// PeerSenderHeader carries the sending user's id (turn.SenderFrom) to a draining peer.
const PeerSenderHeader = "X-Ton618-Peer-Sender"

// PeerCauseHeader carries who is confirmed to have caused it (auth.CauseFrom, "" = not known).
const PeerCauseHeader = "X-Ton618-Peer-Cause"

// PeerCauseHowHeader carries the rest of auth.CauseOf: the sign-in, then peerCauseDirectly when it is the person's own.
const (
	PeerCauseHowHeader = "X-Ton618-Peer-Cause-How"
	peerCauseDirectly  = ";directly"
)

func writePeerTurnErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, turn.ErrTurnOwnerOnly):
		writePeerErr(w, http.StatusConflict, "turn_owner_only", err.Error())
	case errors.Is(err, turn.ErrNoActiveTurn):
		writePeerErr(w, http.StatusNotFound, "no_active_turn", err.Error())
	case errors.Is(err, harness.ErrInputUnknown):
		writePeerErr(w, http.StatusConflict, "input_unknown", err.Error())
	case errors.Is(err, harness.ErrInputRefused):
		writePeerErr(w, http.StatusConflict, "input_refused", err.Error())
	case errors.Is(err, harness.ErrSteerNotFound):
		writePeerErr(w, http.StatusNotFound, "steer_not_found", err.Error())
	case errors.Is(err, harness.ErrSteerAlreadyDelivered):
		writePeerErr(w, http.StatusConflict, "steer_already_delivered", err.Error())
	default:
		writePeerErr(w, http.StatusBadRequest, "peer_error", err.Error())
	}
}

func filepathDir(p string) string {
	idx := strings.LastIndex(p, "/")
	if idx <= 0 {
		return "/"
	}
	return p[:idx]
}
