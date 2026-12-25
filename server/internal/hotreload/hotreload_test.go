package hotreload

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

type fakeTurnController struct {
	mu             sync.Mutex
	activeTurns    map[string]string
	steeredText    string
	steeredIntent  protocol.TurnIntent
	steeredSource  *protocol.MessageSource
	steeredPerson  bool
	steerDelay     time.Duration
	btwDelay       time.Duration
	cancelledID    string
	stoppedAll     bool
	markedForOwner string
	approvedID     string
	approvedDec    protocol.ApprovalDecision
	answeredID     string
	stoppedTask    string
	btwQuestion    string
	btwAttachments []protocol.TurnAttachment
	ctxUsageResp   *protocol.ThreadContextUsage
}

func (f *fakeTurnController) ActiveTurns() map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := make(map[string]string, len(f.activeTurns))
	for k, v := range f.activeTurns {
		cp[k] = v
	}
	return cp
}

func (f *fakeTurnController) ActiveHarnessTurn(threadID string) harness.ActiveTurn {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ctxUsageResp != nil && f.activeTurns[threadID] != "" {
		return &fakeCtxActiveTurn{usage: f.ctxUsageResp}
	}
	return nil
}

func (f *fakeTurnController) SteerTurnWithAttachments(ctx context.Context, threadID, text string, _ []protocol.TurnAttachment) (protocol.SteerReceipt, error) {
	f.mu.Lock()
	delay := f.steerDelay
	f.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return protocol.SteerReceipt{}, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	turnID := f.activeTurns[threadID]
	if turnID == "" {
		return protocol.SteerReceipt{}, turn.ErrNoActiveTurn
	}
	f.steeredText = text
	f.steeredIntent = turn.SteerIntentFrom(ctx)
	f.steeredSource = turn.SteerSourceFrom(ctx)
	f.steeredPerson = turn.SteerFromPersonFrom(ctx)
	return protocol.SteerReceipt{SteerID: "steer-1", TurnID: turnID, Status: "queued"}, nil
}

func (f *fakeTurnController) CancelSteer(_ context.Context, threadID, steerID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.activeTurns[threadID] == "" {
		return turn.ErrNoActiveTurn
	}
	if steerID == "missing" {
		return harness.ErrSteerNotFound
	}
	return nil
}

func (f *fakeTurnController) StopAll(ctx context.Context, threadID string) error {
	f.mu.Lock()
	f.stoppedAll = true
	f.mu.Unlock()
	return f.CancelTurn(ctx, threadID)
}

func (f *fakeTurnController) CancelTurn(_ context.Context, threadID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.activeTurns[threadID] == "" {
		return turn.ErrNoActiveTurn
	}
	f.cancelledID = threadID
	return nil
}

func (f *fakeTurnController) MarkTurnForOwner(_ context.Context, threadID, turnID, via string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.activeTurns[threadID] != turnID {
		return turn.ErrNoActiveTurn
	}
	f.markedForOwner = threadID + " " + via
	return nil
}

func (f *fakeTurnController) DecideApproval(_ context.Context, threadID, approvalID string, decision protocol.ApprovalDecision) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.activeTurns[threadID] == "" {
		return turn.ErrNoActiveTurn
	}
	f.approvedID = approvalID
	f.approvedDec = decision
	return nil
}

func (f *fakeTurnController) AnswerQuestion(_ context.Context, threadID, questionID string, _ protocol.QuestionAnswers, _ bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.activeTurns[threadID] == "" {
		return turn.ErrNoActiveTurn
	}
	f.answeredID = questionID
	return nil
}

func (f *fakeTurnController) StopTask(_ context.Context, threadID, taskID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.activeTurns[threadID] == "" {
		return turn.ErrNoActiveTurn
	}
	f.stoppedTask = taskID
	return nil
}

func (f *fakeTurnController) AskBtw(ctx context.Context, threadID, question string, attachments []protocol.TurnAttachment) (protocol.BtwAnswer, error) {
	f.mu.Lock()
	delay := f.btwDelay
	f.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return protocol.BtwAnswer{}, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.activeTurns[threadID] == "" {
		return protocol.BtwAnswer{}, turn.ErrNoActiveTurn
	}
	f.btwQuestion = question
	f.btwAttachments = attachments
	return protocol.BtwAnswer{Question: question, Answer: "peer-answer"}, nil
}

type fakeCtxActiveTurn struct {
	usage *protocol.ThreadContextUsage
}

func (f *fakeCtxActiveTurn) Steer(context.Context, string) error { return nil }
func (f *fakeCtxActiveTurn) Cancel(context.Context) error        { return nil }
func (f *fakeCtxActiveTurn) Wait() (*harness.TurnOutcome, error) { return &harness.TurnOutcome{}, nil }
func (f *fakeCtxActiveTurn) GetContextUsage(context.Context) (*protocol.ThreadContextUsage, error) {
	return f.usage, nil
}

type recordingBroadcaster struct {
	mu          sync.Mutex
	threadEvs   []protocol.ThreadEventRecord
	workspaceEv []protocol.WorkspaceEvent
	threadCh    chan protocol.ThreadEventRecord
	workspaceCh chan protocol.WorkspaceEvent
}

func newRecordingBroadcaster() *recordingBroadcaster {
	return &recordingBroadcaster{
		threadCh:    make(chan protocol.ThreadEventRecord, 16),
		workspaceCh: make(chan protocol.WorkspaceEvent, 16),
	}
}

func (b *recordingBroadcaster) BroadcastThreadEvent(rec protocol.ThreadEventRecord) {
	b.mu.Lock()
	b.threadEvs = append(b.threadEvs, rec)
	b.mu.Unlock()
	select {
	case b.threadCh <- rec:
	default:
	}
}

func (b *recordingBroadcaster) BroadcastWorkspaceEvent(ev protocol.WorkspaceEvent) {
	b.mu.Lock()
	b.workspaceEv = append(b.workspaceEv, ev)
	b.mu.Unlock()
	select {
	case b.workspaceCh <- ev:
	default:
	}
}

func TestDrainServerAndPeerHubRelayAndProxy(t *testing.T) {
	// Use /tmp short dir so Unix socket path stays below macOS 104-byte sun_path limit.
	dir, err := os.MkdirTemp("", "t618hr-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	// Plant a stale socket to ensure PeerHub cleans it up cleanly.
	staleSock := filepath.Join(dir, "p-999999.sock")
	if err := os.WriteFile(staleSock, []byte("stale"), 0o600); err != nil {
		t.Fatalf("write stale sock: %v", err)
	}

	ctrl := &fakeTurnController{
		activeTurns: map[string]string{
			"thread-1": "turn-1",
		},
		ctxUsageResp: &protocol.ThreadContextUsage{
			ThreadID:   "thread-1",
			MaxTokens:  1000000,
			UsedTokens: 12000,
			Model:      "claude-opus-5-5",
		},
	}

	sockPath := filepath.Join(dir, "p-4242.sock")
	drainSrv, err := StartDrainServer(sockPath, ctrl)
	if err != nil {
		t.Fatalf("StartDrainServer: %v", err)
	}
	defer drainSrv.Close()

	bc := newRecordingBroadcaster()
	turnDoneCh := make(chan string, 4)
	crewWakeCh := make(chan [2]string, 4)
	hub := NewPeerHub(PeerHubConfig{
		Dir:         dir,
		Broadcaster: bc,
		OnTurnDone: func(threadID string) {
			turnDoneCh <- threadID
		},
		OnCrewWake: func(botID, message string, _ *protocol.MessageSource) {
			crewWakeCh <- [2]string{botID, message}
		},
	})
	defer hub.Close()

	alive := hub.DiscoverAndAttach(context.Background())
	if len(alive) != 1 || alive[0] != "thread-1" {
		t.Fatalf("expected alive=[thread-1], got %v", alive)
	}
	if _, err := os.Stat(staleSock); !os.IsNotExist(err) {
		t.Fatalf("expected stale socket %s to be removed", staleSock)
	}
	if hub.ActiveTurnID("thread-1") != "turn-1" {
		t.Fatalf("expected ActiveTurnID=turn-1, got %q", hub.ActiveTurnID("thread-1"))
	}

	// Verify event streaming from draining peer -> new server broadcaster.
	// Wait briefly for the /events stream to attach.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		drainSrv.mu.RLock()
		n := len(drainSrv.subs)
		drainSrv.mu.RUnlock()
		if n > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	relay := NewRelayBroadcaster(nil)
	relay.SetDrain(drainSrv)
	relay.BroadcastThreadEvent(protocol.ThreadEventRecord{
		ThreadID: "thread-1",
		Seq:      7,
		Event:    protocol.StreamEvent{Type: "text_delta", Text: "hello from draining peer"},
	})
	relay.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
		Type:     "thread.updated",
		ThreadID: "thread-1",
	})

	select {
	case ev := <-bc.threadCh:
		if ev.ThreadID != "thread-1" || ev.Seq != 7 || ev.Event.Text != "hello from draining peer" {
			t.Fatalf("unexpected relayed thread event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for relayed thread event")
	}

	select {
	case ev := <-bc.workspaceCh:
		if ev.Type != "thread.updated" || ev.ThreadID != "thread-1" {
			t.Fatalf("unexpected relayed workspace event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for relayed workspace event")
	}

	// Verify crew-to-bot wake handoff from draining peer -> active server.
	drainSrv.PublishCrewWake("bot-1", "[crew update]\n- TH-76 [completed] — done", &protocol.MessageSource{Kind: protocol.MessageSourceCrewUpdate})
	select {
	case wake := <-crewWakeCh:
		if wake[0] != "bot-1" || !strings.Contains(wake[1], "TH-76") {
			t.Fatalf("unexpected relayed crew wake: %+v", wake)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for relayed crew wake")
	}

	// Verify control proxying (steer, approval, question, stop task, btw, context, cancel).
	ctx := context.Background()
	receipt, err := hub.SteerTurn(ctx, "thread-1", "keep going", nil)
	if err != nil || receipt.SteerID != "steer-1" || ctrl.steeredText != "keep going" {
		t.Fatalf("SteerTurn failed: receipt=%+v err=%v steered=%q", receipt, err, ctrl.steeredText)
	}
	if err := hub.CancelSteer(ctx, "thread-1", "missing"); err != harness.ErrSteerNotFound {
		t.Fatalf("expected ErrSteerNotFound, got %v", err)
	}
	if err := hub.MarkTurnForOwner(ctx, "thread-1", "turn-1", "mark"); err != nil || ctrl.markedForOwner != "thread-1 mark" {
		t.Fatalf("MarkTurnForOwner failed: err=%v marked=%q", err, ctrl.markedForOwner)
	}
	if err := hub.MarkTurnForOwner(ctx, "thread-1", "turn-0", "mark"); err != turn.ErrNoActiveTurn {
		t.Fatalf("a mark from an earlier turn: %v", err)
	}
	if err := hub.DecideApproval(ctx, "thread-1", "apr-1", protocol.ApprovalDecisionApprove); err != nil || ctrl.approvedID != "apr-1" {
		t.Fatalf("DecideApproval failed: err=%v approvedID=%q", err, ctrl.approvedID)
	}
	if err := hub.AnswerQuestion(ctx, "thread-1", "q-1", protocol.QuestionAnswers{"q": []string{"yes"}}, false); err != nil || ctrl.answeredID != "q-1" {
		t.Fatalf("AnswerQuestion failed: err=%v answeredID=%q", err, ctrl.answeredID)
	}
	if err := hub.StopTask(ctx, "thread-1", "task-9"); err != nil || ctrl.stoppedTask != "task-9" {
		t.Fatalf("StopTask failed: err=%v stoppedTask=%q", err, ctrl.stoppedTask)
	}
	btwImg := protocol.TurnAttachment{ID: "att-1", Kind: "image", Name: "shot.png", MimeType: "image/png", DataURL: "data:image/png;base64,iVBORw0KGgo="}
	btw, err := hub.AskBtw(ctx, "thread-1", "status?", []protocol.TurnAttachment{btwImg})
	if err != nil || btw.Answer != "peer-answer" {
		t.Fatalf("AskBtw failed: btw=%+v err=%v", btw, err)
	}
	if len(ctrl.btwAttachments) != 1 || ctrl.btwAttachments[0].DataURL != btwImg.DataURL {
		t.Fatalf("AskBtw attachments not forwarded to peer: %+v", ctrl.btwAttachments)
	}
	cu, err := hub.GetContextUsage(ctx, "thread-1")
	if err != nil || cu == nil || cu.MaxTokens != 1000000 {
		t.Fatalf("GetContextUsage failed: cu=%+v err=%v", cu, err)
	}
	if err := hub.CancelTurn(ctx, "thread-1"); err != nil || ctrl.cancelledID != "thread-1" {
		t.Fatalf("CancelTurn failed: err=%v cancelledID=%q", err, ctrl.cancelledID)
	}
	if ctrl.stoppedAll {
		t.Fatal("Stop ended the background work of the turn too")
	}
	if err := hub.StopAll(ctx, "thread-1"); err != nil || !ctrl.stoppedAll {
		t.Fatalf("StopAll failed: err=%v stoppedAll=%v", err, ctrl.stoppedAll)
	}

	// Verify turn_finished clears ownership and fires OnTurnDone.
	drainSrv.PublishTurnFinished("thread-1")
	select {
	case doneID := <-turnDoneCh:
		if doneID != "thread-1" {
			t.Fatalf("expected turnDone=thread-1, got %q", doneID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for turn_finished")
	}
	if hub.ActiveTurnID("thread-1") != "" {
		t.Fatalf("expected ActiveTurnID to be cleared after turn_finished, got %q", hub.ActiveTurnID("thread-1"))
	}
}

func TestListenerHandoffHelperChild(t *testing.T) {
	if os.Getenv("TON618_TEST_HANDOFF_CHILD") != "1" {
		return
	}
	ln, inherited, err := AcquireListener("127.0.0.1:0")
	if err != nil || !inherited {
		os.Exit(2)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/ping", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("pong-from-child"))
	})
	srv := &http.Server{Handler: mux}
	go func() {
		_ = srv.Serve(ln)
	}()
	SignalReady()
	time.Sleep(3 * time.Second)
	_ = srv.Close()
	os.Exit(0)
}

func TestSpawnAndHandoffTransfersListenerFD(t *testing.T) {
	ln, inherited, err := AcquireListener("127.0.0.1:0")
	if err != nil || inherited {
		t.Fatalf("AcquireListener: err=%v inherited=%v", err, inherited)
	}
	addr := ln.Addr().String()

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	pid, err := SpawnAndHandoff(
		exe,
		[]string{"-test.run=^TestListenerHandoffHelperChild$"},
		ln,
		map[string]string{"TON618_TEST_HANDOFF_CHILD": "1"},
		10*time.Second,
	)
	if err != nil {
		_ = ln.Close()
		t.Fatalf("SpawnAndHandoff failed: %v", err)
	}
	if pid <= 0 {
		t.Fatalf("expected valid child pid, got %d", pid)
	}
	// Close parent listener copy; child must continue serving on the same port.
	_ = ln.Close()

	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + addr + "/ping")
	if err != nil {
		t.Fatalf("GET handed-off listener failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	buf := make([]byte, 64)
	n, _ := resp.Body.Read(buf)
	if got := string(buf[:n]); got != "pong-from-child" {
		t.Fatalf("expected pong-from-child, got %q", got)
	}
}

// TestPeerHubLooksUpDrainingTurnTokens (TON-145): the active generation resolves a turn token
// a draining generation minted, through the drain socket, and stops once that peer forgets it.
func TestPeerHubLooksUpDrainingTurnTokens(t *testing.T) {
	dir, err := os.MkdirTemp("", "t618tk-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	ctrl := &fakeTurnController{activeTurns: map[string]string{"thread-1": "turn-1"}}
	drainSrv, err := StartDrainServer(filepath.Join(dir, "p-4343.sock"), ctrl)
	if err != nil {
		t.Fatal(err)
	}
	defer drainSrv.Close()
	expires := time.Now().Add(time.Hour)
	var mu sync.Mutex
	known := map[string]bool{"hash-live": true}
	drainSrv.SetTurnTokenLookup(func(hash string) (json.RawMessage, time.Time, bool) {
		mu.Lock()
		defer mu.Unlock()
		if !known[hash] {
			return nil, time.Time{}, false
		}
		return json.RawMessage(`{"kind":"turn","workspaceId":"ws","threadId":"thread-1","turnId":"turn-1"}`), expires, true
	})

	hub := NewPeerHub(PeerHubConfig{Dir: dir})
	defer hub.Close()
	hub.DiscoverAndAttach(context.Background())

	raw, exp, ok := hub.LookupTurnToken(context.Background(), "hash-live")
	if !ok || !strings.Contains(string(raw), `"turnId":"turn-1"`) || !exp.Equal(expires.UTC()) && exp.Sub(expires).Abs() > time.Second {
		t.Fatalf("lookup = %s %v %v", raw, exp, ok)
	}
	if _, _, ok := hub.LookupTurnToken(context.Background(), "hash-unknown"); ok {
		t.Fatal("unknown token resolved")
	}
}

// startSlowPeer serves the draining-peer HTTP API on a Unix socket: connections are accepted
// immediately, but GET /status answers only after delay and GET /events stays open until the
// test finishes.
func startSlowPeer(t *testing.T, sockPath string, delay time.Duration, status peerStatusResponse) {
	t.Helper()
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen %s: %v", sockPath, err)
	}
	stopCh := make(chan struct{})
	var once sync.Once
	stop := func() {
		once.Do(func() { close(stopCh) })
		_ = ln.Close()
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/status", func(w http.ResponseWriter, _ *http.Request) {
		select {
		case <-time.After(delay):
		case <-stopCh:
			return
		}
		writePeerJSON(w, http.StatusOK, status)
	})
	mux.HandleFunc("/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.WriteHeader(http.StatusOK)
		if raw, err := json.Marshal(peerStreamFrame{Kind: "sync", ActiveTurns: status.ActiveTurns}); err == nil {
			_, _ = w.Write(append(raw, '\n'))
		}
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case <-r.Context().Done():
		case <-stopCh:
		}
	})

	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() {
		stop()
		_ = srv.Close()
	})
}

func TestPeerProbeBudgetNeverOutrunsDial(t *testing.T) {
	if peerProbeTimeout <= peerDialTimeout {
		t.Fatalf("default probe timeout %v must exceed dial timeout %v", peerProbeTimeout, peerDialTimeout)
	}
	cases := []struct {
		dial, probe, want time.Duration
	}{
		{0, 0, peerProbeTimeout},
		// The audited inversion: a 1.5s probe arbitrating a 2s dial.
		{peerDialTimeout, 1500 * time.Millisecond, peerProbeTimeout},
		{50 * time.Millisecond, 0, 100 * time.Millisecond},
		{50 * time.Millisecond, 30 * time.Millisecond, 100 * time.Millisecond},
		{50 * time.Millisecond, time.Second, time.Second},
	}
	for _, tc := range cases {
		if got := peerProbeBudget(tc.dial, tc.probe); got != tc.want {
			t.Fatalf("peerProbeBudget(%v, %v) = %v, want %v", tc.dial, tc.probe, got, tc.want)
		}
	}
}

func TestPeerSocketGoneOnlyOnDefinitiveDialFailure(t *testing.T) {
	if peerSocketGone(nil) {
		t.Fatal("nil error must not count as a gone peer")
	}
	for _, err := range []error{
		context.DeadlineExceeded,
		fmt.Errorf("probe failed: %w", context.DeadlineExceeded),
		&net.OpError{Op: "dial", Net: "unix", Err: os.ErrDeadlineExceeded},
	} {
		if peerSocketGone(err) {
			t.Fatalf("timeout %v must not count as a gone peer", err)
		}
	}

	dir, err := os.MkdirTemp("", "t618hr-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	// A path with no listener behind it: connect is refused, which is proof of a stale socket.
	refusedPath := filepath.Join(dir, "p-1.sock")
	if err := os.WriteFile(refusedPath, []byte("stale"), 0o600); err != nil {
		t.Fatalf("write stale sock: %v", err)
	}
	client := newUnixHTTPClient(refusedPath, time.Second, time.Second)
	req, err := http.NewRequest(http.MethodGet, "http://peer/status", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	_, dialErr := client.Do(req)
	if dialErr == nil {
		t.Fatal("expected a dial error for a socket path with no listener")
	}
	if !peerSocketGone(dialErr) {
		t.Fatalf("refused dial %v must count as a gone peer", dialErr)
	}

	// A real socket left behind by a process that died without unlinking it.
	stalePath := filepath.Join(dir, "p-2.sock")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: stalePath, Net: "unix"})
	if err != nil {
		t.Fatalf("listen %s: %v", stalePath, err)
	}
	ln.SetUnlinkOnClose(false)
	_ = ln.Close()
	staleClient := newUnixHTTPClient(stalePath, time.Second, time.Second)
	staleReq, err := http.NewRequest(http.MethodGet, "http://peer/status", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	_, staleErr := staleClient.Do(staleReq)
	if staleErr == nil {
		t.Fatal("expected a dial error for a socket nobody listens on")
	}
	if !peerSocketGone(staleErr) {
		t.Fatalf("dial to a dead socket %v must count as a gone peer", staleErr)
	}
}

// A peer that is slow to answer /status is alive. The probe must not unlink its socket: the
// boot reconcile would then cancel the turns that peer is still draining.
func TestDiscoverAndAttachKeepsSocketOfSlowButAlivePeer(t *testing.T) {
	dir, err := os.MkdirTemp("", "t618hr-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	sockPath := filepath.Join(dir, "p-4242.sock")
	// Answers after the old 1.5s probe deadline but well inside a full dial + reply budget.
	startSlowPeer(t, sockPath, 1600*time.Millisecond, peerStatusResponse{
		PID:         4242,
		ActiveTurns: map[string]string{"thread-slow": "turn-slow"},
	})

	hub := NewPeerHub(PeerHubConfig{Dir: dir})
	defer hub.Close()

	alive := hub.DiscoverAndAttach(context.Background())
	if _, statErr := os.Stat(sockPath); statErr != nil {
		t.Fatalf("slow-but-alive peer socket was removed: %v", statErr)
	}
	if len(alive) != 1 || alive[0] != "thread-slow" {
		t.Fatalf("expected slow-but-alive peer to stay attached, got alive=%v", alive)
	}
	if hub.PeerCount() != 1 || hub.ActiveTurnID("thread-slow") != "turn-slow" {
		t.Fatalf("expected attached peer with turn-slow, got peers=%d turnID=%q", hub.PeerCount(), hub.ActiveTurnID("thread-slow"))
	}
}

// A probe that expires proves only that the peer was slow, never that it is dead.
func TestDiscoverAndAttachKeepsSocketWhenPeerDoesNotAnswer(t *testing.T) {
	dir, err := os.MkdirTemp("", "t618hr-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	sockPath := filepath.Join(dir, "p-5252.sock")
	startSlowPeer(t, sockPath, time.Hour, peerStatusResponse{PID: 5252})

	hub := NewPeerHub(PeerHubConfig{Dir: dir})
	defer hub.Close()
	hub.dialTimeout = 25 * time.Millisecond // probe budget becomes 50ms
	hub.probeTimeout = 0

	if alive := hub.DiscoverAndAttach(context.Background()); len(alive) != 0 {
		t.Fatalf("expected no attached threads from an unanswered probe, got %v", alive)
	}
	if hub.PeerCount() != 0 {
		t.Fatalf("expected 0 attached peers, got %d", hub.PeerCount())
	}
	if _, statErr := os.Stat(sockPath); statErr != nil {
		t.Fatalf("unanswered peer socket was removed: %v", statErr)
	}
}

// TON-305(3b): PeerHub must NOT hardcode a 10s http.Client.Timeout (which cuts off 120s /btw and
// 30s launching steers) and PeerHub.SteerTurn must forward TurnIntent across the drain socket.
func TestPeerHubNoFixedClientTimeoutAndPreservesSteerIntent(t *testing.T) {
	dir, err := os.MkdirTemp("", "t618hr-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	ctrl := &fakeTurnController{
		activeTurns: map[string]string{"thread-1": "turn-1"},
		steerDelay:  120 * time.Millisecond,
		btwDelay:    120 * time.Millisecond,
	}
	sockPath := filepath.Join(dir, "p-6262.sock")
	drainSrv, err := StartDrainServer(sockPath, ctrl)
	if err != nil {
		t.Fatalf("StartDrainServer: %v", err)
	}
	defer drainSrv.Close()

	hub := NewPeerHub(PeerHubConfig{Dir: dir})
	defer hub.Close()
	hub.DiscoverAndAttach(context.Background())

	hub.mu.RLock()
	pc := hub.peers[sockPath]
	hub.mu.RUnlock()
	if pc == nil {
		t.Fatal("peer not attached")
	}
	if pc.client.Timeout != 0 {
		t.Fatalf("PeerHub http.Client.Timeout = %v, want 0 (request context must govern)", pc.client.Timeout)
	}

	// Short request context deadline must cancel /btw and steer promptly.
	shortBtwCtx, cancelShortBtw := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancelShortBtw()
	if _, err := hub.AskBtw(shortBtwCtx, "thread-1", "quick?", nil); err == nil {
		t.Fatal("expected short-deadline AskBtw to fail")
	}
	shortSteerCtx, cancelShortSteer := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancelShortSteer()
	if _, err := hub.SteerTurn(shortSteerCtx, "thread-1", "quick steer", nil); err == nil {
		t.Fatal("expected short-deadline SteerTurn to fail")
	}

	// Longer request context succeeds, and TurnIntent is preserved across PeerHub -> DrainServer.
	steerCtx := turn.WithSteerIntent(context.Background(), protocol.TurnIntentOutcomeNew)
	receipt, err := hub.SteerTurn(steerCtx, "thread-1", "New outcome: faster CI", nil)
	if err != nil || receipt.SteerID != "steer-1" {
		t.Fatalf("SteerTurn: receipt=%+v err=%v", receipt, err)
	}
	ctrl.mu.Lock()
	gotIntent := ctrl.steeredIntent
	ctrl.mu.Unlock()
	if gotIntent != protocol.TurnIntentOutcomeNew {
		t.Fatalf("forwarded SteerIntent = %q, want %q", gotIntent, protocol.TurnIntentOutcomeNew)
	}

	// Unknown intents are dropped by protocol.NormalizeTurnIntent on the draining peer.
	unknownCtx := turn.WithSteerIntent(context.Background(), protocol.TurnIntent("unknown_intent"))
	if _, err := hub.SteerTurn(unknownCtx, "thread-1", "plain steer", nil); err != nil {
		t.Fatalf("SteerTurn unknown intent: %v", err)
	}
	ctrl.mu.Lock()
	gotUnknown := ctrl.steeredIntent
	ctrl.mu.Unlock()
	if gotUnknown != "" {
		t.Fatalf("unknown intent must normalize to empty, got %q", gotUnknown)
	}

	btwCtx, cancelBtw := context.WithTimeout(context.Background(), time.Second)
	defer cancelBtw()
	ans, err := hub.AskBtw(btwCtx, "thread-1", "status?", nil)
	if err != nil || ans.Answer != "peer-answer" {
		t.Fatalf("AskBtw: ans=%+v err=%v", ans, err)
	}
}

// TON-332 M2: a steer forwarded to a draining older server keeps who sent it. Losing the source
// made a crew message look like the owner's (or the owner's look like an inbound row).
func TestPeerHubPreservesSteerSourceAndPerson(t *testing.T) {
	dir, err := os.MkdirTemp("", "t618hr-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	ctrl := &fakeTurnController{activeTurns: map[string]string{"thread-1": "turn-1"}}
	sockPath := filepath.Join(dir, "p-7332.sock")
	drainSrv, err := StartDrainServer(sockPath, ctrl)
	if err != nil {
		t.Fatalf("StartDrainServer: %v", err)
	}
	defer drainSrv.Close()
	hub := NewPeerHub(PeerHubConfig{Dir: dir})
	defer hub.Close()
	hub.DiscoverAndAttach(context.Background())

	src := &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: "crew-1", ThreadCode: "TH-2783", Title: "Review"}
	if _, err := hub.SteerTurn(turn.WithSteerSource(context.Background(), src, false), "thread-1", "[message from TH-2783 \"Review\"]\nbody", nil); err != nil {
		t.Fatalf("crew SteerTurn: %v", err)
	}
	ctrl.mu.Lock()
	gotSrc, gotPerson := ctrl.steeredSource, ctrl.steeredPerson
	ctrl.mu.Unlock()
	if gotSrc == nil || gotSrc.Kind != protocol.MessageSourceThread || gotSrc.ThreadCode != "TH-2783" || gotPerson {
		t.Fatalf("crew steer forwarded as source=%+v person=%v", gotSrc, gotPerson)
	}

	if _, err := hub.SteerTurn(turn.WithSteerSource(context.Background(), nil, true), "thread-1", "[message from TH-9] copied by me", nil); err != nil {
		t.Fatalf("owner SteerTurn: %v", err)
	}
	ctrl.mu.Lock()
	gotSrc, gotPerson = ctrl.steeredSource, ctrl.steeredPerson
	ctrl.mu.Unlock()
	if gotSrc != nil || !gotPerson {
		t.Fatalf("owner steer forwarded as source=%+v person=%v", gotSrc, gotPerson)
	}
}
