package hotreload

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

const (
	// peerDialTimeout bounds connecting to a draining peer's Unix socket.
	peerDialTimeout = 2 * time.Second
	// peerProbeTimeout bounds a full status probe: one dial budget to connect plus another
	// to answer GET /status. A probe shorter than its dial would expire while the dial that
	// decides the peer's liveness is still running.
	peerProbeTimeout = 2 * peerDialTimeout

	// Fallback deadlines applied ONLY when a caller's context has no deadline of its own.
	// Sized above Coordinator budgets: /btw (120s), launching steers (launchWait=30s), and
	// in-band control RPCs (15s get_context_usage / 10s cancel_async_message).
	peerBtwFallbackTimeout     = 130 * time.Second
	peerSteerFallbackTimeout   = 45 * time.Second
	peerControlFallbackTimeout = 20 * time.Second
)

type peerConn struct {
	workstreamIssueVisibility bool
	sockPath                  string
	pid                       int
	client                    *http.Client
	streamCl                  *http.Client
	cancel                    context.CancelFunc
	threads                   map[string]string // threadID -> turnID
	gone                      bool              // its turns are being recorded as cut
}

// PeerHub discovers draining older ton618-server generations in dir, streams their live
// ThreadEventRecords and WorkspaceEvents into the active server's Broadcaster, and implements
// turn.PeerProxy so steer/cancel/approval/question/context requests transparently reach them.
type PeerHub struct {
	dir           string
	selfPID       int
	broadcaster   turn.Broadcaster
	onTurnDone    func(threadID string)
	onCrewWake    func(botID, message string, source *protocol.MessageSource)
	onPeerDropped func(turns map[string]string) error

	mu         sync.RWMutex
	peers      map[string]*peerConn // sockPath -> peerConn
	threads    map[string]*peerConn // threadID -> owning peerConn
	tokenCache map[string]peerTokenEntry
	closed     bool

	// dialTimeout and probeTimeout bound a peer status probe; tests shrink them.
	dialTimeout  time.Duration
	probeTimeout time.Duration
}

// PeerHubConfig configures a PeerHub.
type PeerHubConfig struct {
	Dir         string
	Broadcaster turn.Broadcaster
	OnTurnDone  func(threadID string)
	OnCrewWake  func(botID, message string, source *protocol.MessageSource)
	// OnPeerDropped records that these turns of a lost peer are cut (thread id -> turn id, "" when only the
	// thread is known). Until it returns nil, nobody can start a turn in their threads.
	OnPeerDropped func(turns map[string]string) error
}

// NewPeerHub constructs a PeerHub.
func NewPeerHub(cfg PeerHubConfig) *PeerHub {
	return &PeerHub{
		dir:           cfg.Dir,
		selfPID:       os.Getpid(),
		broadcaster:   cfg.Broadcaster,
		onTurnDone:    cfg.OnTurnDone,
		onCrewWake:    cfg.OnCrewWake,
		onPeerDropped: cfg.OnPeerDropped,
		peers:         make(map[string]*peerConn),
		threads:       make(map[string]*peerConn),
		dialTimeout:   peerDialTimeout,
		probeTimeout:  peerProbeTimeout,
	}
}

// DiscoverAndAttach scans dir for live draining peer sockets, removes stale/dead sockets,
// attaches event-stream readers to each live peer, and returns the list of currently active
// thread IDs owned by draining peers (so boot reconciliation skips them).
func (h *PeerHub) DiscoverAndAttach(ctx context.Context) []string {
	entries, err := os.ReadDir(h.dir)
	if err != nil {
		return nil
	}

	selfSock := filepath.Base(PeerSocketPath(h.dir, h.selfPID))
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "p-") || !strings.HasSuffix(name, ".sock") || name == selfSock {
			continue
		}
		sockPath := filepath.Join(h.dir, name)
		h.attachSocket(ctx, sockPath)
	}

	return h.ActiveThreadIDs()
}

func (h *PeerHub) attachSocket(ctx context.Context, sockPath string) {
	dialTimeout := h.dialTimeout
	if dialTimeout <= 0 {
		dialTimeout = peerDialTimeout
	}
	// No fixed http.Client.Timeout: request contexts govern long peer RPCs (120s /btw, 30s
	// launching steers) instead of cutting them off at 10s.
	client := newUnixHTTPClient(sockPath, 0, dialTimeout)
	streamClient := newUnixHTTPClient(sockPath, 0, dialTimeout)

	st, err := h.readPeerStatus(ctx, client, dialTimeout)
	if err != nil {
		// A probe deadline means the peer was slow to answer, not dead.
		if peerSocketGone(err) {
			_ = os.Remove(sockPath)
		}
		return
	}

	streamCtx, cancelStream := context.WithCancel(context.Background())
	pc := &peerConn{
		workstreamIssueVisibility: st.WorkstreamIssueVisibility,
		sockPath:                  sockPath,
		pid:                       st.PID,
		client:                    client,
		streamCl:                  streamClient,
		cancel:                    cancelStream,
		threads:                   make(map[string]string, len(st.ActiveTurns)),
	}
	for tid, turnID := range st.ActiveTurns {
		pc.threads[tid] = turnID
	}

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		cancelStream()
		return
	}
	h.peers[sockPath] = pc
	for tid := range pc.threads {
		h.threads[tid] = pc
	}
	h.mu.Unlock()

	go h.streamLoop(streamCtx, pc)
}

func (h *PeerHub) streamLoop(ctx context.Context, pc *peerConn) {
	defer h.releaseTurns(ctx, pc)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://peer/events", nil)
	if err != nil {
		return
	}
	resp, err := pc.streamCl.Do(req)
	if err != nil {
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var frame peerStreamFrame
		if err := json.Unmarshal(line, &frame); err != nil {
			continue
		}
		h.handleFrame(pc, frame)
	}
}

func (h *PeerHub) handleFrame(pc *peerConn, frame peerStreamFrame) {
	switch frame.Kind {
	case "sync":
		h.mu.Lock()
		for tid := range pc.threads {
			if h.threads[tid] == pc {
				delete(h.threads, tid)
			}
		}
		pc.threads = make(map[string]string, len(frame.ActiveTurns))
		for tid, turnID := range frame.ActiveTurns {
			pc.threads[tid] = turnID
			h.threads[tid] = pc
		}
		h.mu.Unlock()

	case "turn_started":
		if frame.ThreadID != "" {
			h.mu.Lock()
			turnID := frame.TurnID
			if turnID == "" {
				turnID = "launching"
			}
			pc.threads[frame.ThreadID] = turnID
			h.threads[frame.ThreadID] = pc
			h.mu.Unlock()
		}

	case "turn_finished":
		if frame.ThreadID != "" {
			h.mu.Lock()
			delete(pc.threads, frame.ThreadID)
			if h.threads[frame.ThreadID] == pc {
				delete(h.threads, frame.ThreadID)
			}
			h.mu.Unlock()
			if h.onTurnDone != nil {
				h.onTurnDone(frame.ThreadID)
			}
		}

	case "thread_event":
		if frame.ThreadEvent != nil && h.broadcaster != nil {
			h.broadcaster.BroadcastThreadEvent(*frame.ThreadEvent)
		}

	case "workspace_event":
		if frame.WorkspaceEvent != nil && h.broadcaster != nil {
			h.broadcaster.BroadcastWorkspaceEvent(*frame.WorkspaceEvent)
		}

	case "crew_wake":
		if frame.BotID != "" && frame.Message != "" && h.onCrewWake != nil {
			go h.onCrewWake(frame.BotID, frame.Message, frame.Source)
		}
	}
}

// releaseTurns runs when a peer is lost. Its turns stay its own until they are recorded as cut.
func (h *PeerHub) releaseTurns(ctx context.Context, pc *peerConn) {
	h.mu.Lock()
	pc.gone = true
	turns := map[string]string{}
	for tid, turnID := range pc.threads {
		if h.threads[tid] == pc {
			turns[tid] = strings.TrimPrefix(turnID, "launching")
		}
	}
	h.mu.Unlock()

	for wait := time.Second; len(turns) > 0 && h.onPeerDropped != nil; wait = min(2*wait, 30*time.Second) {
		if h.onPeerDropped(turns) == nil {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.peers[pc.sockPath] == pc {
		delete(h.peers, pc.sockPath)
	}
	for tid := range turns {
		if h.threads[tid] == pc {
			delete(h.threads, tid)
		}
	}
	pc.threads = nil
}

// Close detaches all draining peer stream goroutines without disturbing the peers themselves.
func (h *PeerHub) Close() {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	peers := make([]*peerConn, 0, len(h.peers))
	for _, pc := range h.peers {
		peers = append(peers, pc)
	}
	h.peers = make(map[string]*peerConn)
	h.threads = make(map[string]*peerConn)
	h.mu.Unlock()

	for _, pc := range peers {
		pc.cancel()
	}
}

// ActiveThreadIDs returns all thread IDs currently owned by draining peers.
func (h *PeerHub) ActiveThreadIDs() []string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]string, 0, len(h.threads))
	for tid := range h.threads {
		out = append(out, tid)
	}
	return out
}

// PeerCount returns the number of live draining sibling servers currently attached.
func (h *PeerHub) PeerCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.peers)
}

// DrainingTurnCount returns the total number of active turns running across all draining peers.
func (h *PeerHub) DrainingTurnCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.threads)
}

// --- turn.PeerProxy implementation ---

func (h *PeerHub) ActiveTurnID(threadID string) string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	pc, ok := h.threads[threadID]
	if !ok || pc == nil {
		return ""
	}
	return pc.threads[threadID]
}

func (h *PeerHub) peerFor(threadID string) *peerConn {
	h.mu.RLock()
	defer h.mu.RUnlock()
	pc := h.threads[threadID]
	if pc != nil && pc.gone {
		return nil
	}
	return pc
}

func withPeerFallbackTimeout(ctx context.Context, fallback time.Duration) (context.Context, context.CancelFunc) {
	if _, hasDeadline := ctx.Deadline(); hasDeadline || fallback <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, fallback)
}

func (h *PeerHub) SteerTurn(ctx context.Context, threadID, text string, attachments []protocol.TurnAttachment) (protocol.SteerReceipt, error) {
	pc := h.peerFor(threadID)
	if pc == nil {
		return protocol.SteerReceipt{}, turn.ErrNoActiveTurn
	}
	reqCtx, cancel := withPeerFallbackTimeout(ctx, peerSteerFallbackTimeout)
	defer cancel()
	body := map[string]any{
		"text":        text,
		"attachments": attachments,
	}
	if intent := turn.SteerIntentFrom(ctx); intent != "" {
		body["intent"] = intent
	}
	// Who sent it (TON-332): without these the draining peer could not tell an agent's message
	// from a person's, and the transcript would guess from the text.
	if src := turn.SteerSourceFrom(ctx); src != nil {
		body["source"] = src
	}
	if turn.SteerFromPersonFrom(ctx) {
		body["fromPerson"] = true
	}
	var out protocol.SteerReceipt
	err := doPeerJSON(reqCtx, pc.client, http.MethodPost, "/threads/"+url.PathEscape(threadID)+"/steer", body, &out)
	if err != nil && reqCtx.Err() != nil {
		err = harness.ErrInputUnknown // the other process has it and did not answer in time
	}
	return out, err
}

func (h *PeerHub) CancelSteer(ctx context.Context, threadID, steerID string) error {
	pc := h.peerFor(threadID)
	if pc == nil {
		return turn.ErrNoActiveTurn
	}
	reqCtx, cancel := withPeerFallbackTimeout(ctx, peerControlFallbackTimeout)
	defer cancel()
	return doPeerJSON(reqCtx, pc.client, http.MethodDelete, "/threads/"+url.PathEscape(threadID)+"/steers/"+url.PathEscape(steerID), nil, nil)
}

// MarkTurnForOwner is turn.OwnerMarkPeer. A server too old to know it answers with an error.
func (h *PeerHub) MarkTurnForOwner(ctx context.Context, threadID, turnID, via string) error {
	pc := h.peerFor(threadID)
	if pc == nil {
		return turn.ErrNoActiveTurn
	}
	reqCtx, cancel := withPeerFallbackTimeout(ctx, peerControlFallbackTimeout)
	defer cancel()
	return doPeerJSON(reqCtx, pc.client, http.MethodPost, "/threads/"+url.PathEscape(threadID)+"/for-owner?"+url.Values{"turn": {turnID}, "via": {via}}.Encode(), nil, nil)
}

func (h *PeerHub) CancelTurn(ctx context.Context, threadID string) error {
	return h.cancel(ctx, threadID, "")
}

// StopAll is turn.FullStopPeer. A server too old to know it does what CancelTurn does.
func (h *PeerHub) StopAll(ctx context.Context, threadID string) error {
	return h.cancel(ctx, threadID, "?all=1")
}

func (h *PeerHub) cancel(ctx context.Context, threadID, query string) error {
	pc := h.peerFor(threadID)
	if pc == nil {
		return turn.ErrNoActiveTurn
	}
	reqCtx, cancel := withPeerFallbackTimeout(ctx, peerControlFallbackTimeout)
	defer cancel()
	return doPeerJSON(reqCtx, pc.client, http.MethodPost, "/threads/"+url.PathEscape(threadID)+"/cancel"+query, nil, nil)
}

func (h *PeerHub) DecideApproval(ctx context.Context, threadID, approvalID string, decision protocol.ApprovalDecision) error {
	pc := h.peerFor(threadID)
	if pc == nil {
		return turn.ErrNoActiveTurn
	}
	reqCtx, cancel := withPeerFallbackTimeout(ctx, peerControlFallbackTimeout)
	defer cancel()
	return doPeerJSON(reqCtx, pc.client, http.MethodPost, "/threads/"+url.PathEscape(threadID)+"/approvals/"+url.PathEscape(approvalID)+"/decide", map[string]any{
		"decision": decision,
	}, nil)
}

func (h *PeerHub) AnswerQuestion(ctx context.Context, threadID, questionID string, answers protocol.QuestionAnswers, skipped bool) error {
	pc := h.peerFor(threadID)
	if pc == nil {
		return turn.ErrNoActiveTurn
	}
	reqCtx, cancel := withPeerFallbackTimeout(ctx, peerControlFallbackTimeout)
	defer cancel()
	return doPeerJSON(reqCtx, pc.client, http.MethodPost, "/threads/"+url.PathEscape(threadID)+"/questions/"+url.PathEscape(questionID)+"/answer", map[string]any{
		"answers": answers,
		"skipped": skipped,
	}, nil)
}

func (h *PeerHub) StopTask(ctx context.Context, threadID, taskID string) error {
	pc := h.peerFor(threadID)
	if pc == nil {
		return turn.ErrNoActiveTurn
	}
	reqCtx, cancel := withPeerFallbackTimeout(ctx, peerControlFallbackTimeout)
	defer cancel()
	return doPeerJSON(reqCtx, pc.client, http.MethodPost, "/threads/"+url.PathEscape(threadID)+"/tasks/"+url.PathEscape(taskID)+"/stop", nil, nil)
}

func (h *PeerHub) AskBtw(ctx context.Context, threadID, question string, attachments []protocol.TurnAttachment) (protocol.BtwAnswer, error) {
	pc := h.peerFor(threadID)
	if pc == nil {
		return protocol.BtwAnswer{}, turn.ErrNoActiveTurn
	}
	reqCtx, cancel := withPeerFallbackTimeout(ctx, peerBtwFallbackTimeout)
	defer cancel()
	var out protocol.BtwAnswer
	body := map[string]any{"question": question}
	if len(attachments) > 0 {
		body["attachments"] = attachments
	}
	err := doPeerJSON(reqCtx, pc.client, http.MethodPost, "/threads/"+url.PathEscape(threadID)+"/btw", body, &out)
	return out, err
}

func (h *PeerHub) GetContextUsage(ctx context.Context, threadID string) (*protocol.ThreadContextUsage, error) {
	pc := h.peerFor(threadID)
	if pc == nil {
		return nil, turn.ErrNoActiveTurn
	}
	reqCtx, cancel := withPeerFallbackTimeout(ctx, peerControlFallbackTimeout)
	defer cancel()
	var out protocol.ThreadContextUsage
	if err := doPeerJSON(reqCtx, pc.client, http.MethodGet, "/threads/"+url.PathEscape(threadID)+"/context", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// LookupTurnToken asks the draining peers whether one of them minted the turn token with this
// sha256 hex hash (prod runs without a shared kv, so a draining turn's token lives only in the
// process that runs the turn). Positive answers are cached briefly; the turn's own process
// revokes the token when the turn ends, so the cache never outlives that by more than
// peerTokenCacheTTL.
func (h *PeerHub) LookupTurnToken(ctx context.Context, hash string) (json.RawMessage, time.Time, bool) {
	hash = strings.TrimSpace(hash)
	if hash == "" {
		return nil, time.Time{}, false
	}
	now := time.Now()
	h.mu.RLock()
	if c, ok := h.tokenCache[hash]; ok && now.Before(c.until) {
		h.mu.RUnlock()
		return c.principal, c.expires, true
	}
	peers := make([]*peerConn, 0, len(h.peers))
	for _, pc := range h.peers {
		peers = append(peers, pc)
	}
	h.mu.RUnlock()
	for _, pc := range peers {
		lctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		var out peerTurnToken
		err := doPeerJSON(lctx, pc.client, http.MethodGet, "/turn-tokens/"+url.PathEscape(hash), nil, &out)
		cancel()
		if err != nil || len(out.Principal) == 0 || !now.Before(out.ExpiresAt) {
			continue
		}
		h.mu.Lock()
		if h.tokenCache == nil {
			h.tokenCache = make(map[string]peerTokenEntry)
		}
		for k, c := range h.tokenCache {
			if !now.Before(c.until) {
				delete(h.tokenCache, k)
			}
		}
		h.tokenCache[hash] = peerTokenEntry{principal: out.Principal, expires: out.ExpiresAt, until: now.Add(peerTokenCacheTTL)}
		h.mu.Unlock()
		return out.Principal, out.ExpiresAt, true
	}
	return nil, time.Time{}, false
}

const peerTokenCacheTTL = 15 * time.Second

type peerTokenEntry struct {
	principal json.RawMessage
	expires   time.Time
	until     time.Time
}

// peerProbeBudget returns the deadline for one peer status probe. It always covers a full
// dial plus an equally long reply allowance, so a configured probe can never outrun the dial
// it arbitrates.
func peerProbeBudget(dial, probe time.Duration) time.Duration {
	if dial <= 0 {
		dial = peerDialTimeout
	}
	if floor := 2 * dial; probe < floor {
		probe = floor
	}
	return probe
}

// peerSocketGone reports whether err proves nothing is listening on a peer socket path.
// A refused or vanished socket, or a path that is not a socket at all (ENOTSOCK on macOS), is
// proof; a timeout only proves the peer was slow.
func peerSocketGone(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ENOTSOCK)
}

func newUnixHTTPClient(sockPath string, timeout, dialTimeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: dialTimeout}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", sockPath)
		},
	}
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
	}
}

func doPeerJSON(ctx context.Context, client *http.Client, method, path string, body any, dst any) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://peer"+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	// Header map key set directly so an empty sender (the system) is forwarded as such.
	req.Header[PeerSenderHeader] = []string{turn.SenderFrom(ctx)}
	cause := auth.CauseOf(ctx)
	req.Header[PeerCauseHeader] = []string{cause.By}
	how := string(cause.Via)
	if cause.Directly {
		how += peerCauseDirectly
	}
	if how != "" {
		req.Header.Set(PeerCauseHowHeader, how)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 400 {
		var errBody struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&errBody)
		switch errBody.Code {
		case "turn_owner_only":
			return turn.ErrTurnOwnerOnly
		case "no_active_turn":
			return turn.ErrNoActiveTurn
		case "input_unknown":
			return harness.ErrInputUnknown
		case "input_refused":
			return harness.ErrInputRefused
		case "steer_not_found":
			return harness.ErrSteerNotFound
		case "steer_already_delivered":
			return harness.ErrSteerAlreadyDelivered
		default:
			if errBody.Message != "" {
				return errors.New(errBody.Message)
			}
			return fmt.Errorf("draining peer returned HTTP %d", resp.StatusCode)
		}
	}
	if dst != nil {
		return json.NewDecoder(resp.Body).Decode(dst)
	}
	return nil
}
