package turn_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// memStore is a thread-safe in-memory implementation of turn.Store and realtime.EventStore.
type memStore struct {
	mu       sync.Mutex
	threads  map[string]protocol.Thread
	turns    map[string]protocol.TurnRecord
	events   map[string][]protocol.ThreadEventRecord
	blocks   map[string]map[string]protocol.ChatBlock
	usages   []protocol.TurnUsage
	quotas   []protocol.QuotaStatus
	targets  map[string]protocol.ExecutionTarget
	projects map[string]protocol.Project
}

func newMemStore() *memStore {
	s := &memStore{
		threads:  make(map[string]protocol.Thread),
		turns:    make(map[string]protocol.TurnRecord),
		events:   make(map[string][]protocol.ThreadEventRecord),
		blocks:   make(map[string]map[string]protocol.ChatBlock),
		targets:  make(map[string]protocol.ExecutionTarget),
		projects: make(map[string]protocol.Project),
	}
	s.targets["local-target"] = protocol.ExecutionTarget{
		ID:         "local-target",
		NodeID:     "local-node",
		Name:       "Local",
		Kind:       protocol.TargetKindLocal,
		Status:     protocol.TargetStatusOnline,
		DefaultCwd: "/tmp",
	}
	return s
}

func (s *memStore) GetThread(_ context.Context, id string) (protocol.Thread, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.threads[id]
	if !ok {
		return protocol.Thread{}, errors.New("not found")
	}
	return t, nil
}

func (s *memStore) UpdateThread(_ context.Context, t protocol.Thread) (protocol.Thread, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.threads[t.ID]
	t.LastSeq = prev.LastSeq
	s.threads[t.ID] = t
	return t, nil
}

func (s *memStore) UpdateThreadStatus(_ context.Context, threadID string, status protocol.ThreadStatus) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.threads[threadID]
	if !ok {
		return errors.New("not found")
	}
	t.Status = status
	s.threads[threadID] = t
	return nil
}

func (s *memStore) UpdateThreadSessionID(_ context.Context, threadID, sessionID string, clearResumeAt bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.threads[threadID]
	if !ok {
		return errors.New("not found")
	}
	t.HarnessSessionID = sessionID
	if clearResumeAt {
		t.ResumeSessionAt = ""
	}
	s.threads[threadID] = t
	return nil
}

func (s *memStore) UpdateThreadTitleAuto(_ context.Context, threadID, title string) (protocol.Thread, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.threads[threadID]
	if !ok {
		return protocol.Thread{}, false, errors.New("not found")
	}
	if t.TitleSource != "" && t.TitleSource != "default" {
		return protocol.Thread{}, false, nil
	}
	t.Title = title
	t.TitleSource = "auto"
	s.threads[threadID] = t
	return t, true, nil
}

func (s *memStore) ListTurns(_ context.Context, threadID string) ([]protocol.TurnRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]protocol.TurnRecord, 0)
	for _, tr := range s.turns {
		if tr.ThreadID == threadID {
			out = append(out, tr)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TurnIndex < out[j].TurnIndex })
	return out, nil
}

func (s *memStore) UpdateTurnHarnessIDs(_ context.Context, turnID, userMsgID, assistantMsgID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tr, ok := s.turns[turnID]
	if !ok {
		return nil
	}
	if userMsgID != "" {
		tr.HarnessUserMessageID = userMsgID
	}
	if assistantMsgID != "" {
		tr.HarnessAssistantMessageID = assistantMsgID
	}
	s.turns[turnID] = tr
	return nil
}

func (s *memStore) RewindTurnsFrom(_ context.Context, threadID string, fromTurnIndex int, nextSessionID, nextResumeAt *string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	type pair struct {
		idx int
		id  string
	}
	var removed []pair
	removedSet := make(map[string]bool)
	for id, tr := range s.turns {
		if tr.ThreadID == threadID && tr.TurnIndex >= fromTurnIndex {
			removed = append(removed, pair{idx: tr.TurnIndex, id: id})
			removedSet[id] = true
			delete(s.turns, id)
		}
	}
	sort.Slice(removed, func(i, j int) bool { return removed[i].idx < removed[j].idx })
	removedIDs := make([]string, len(removed))
	for i, p := range removed {
		removedIDs[i] = p.id
	}
	if blocks, ok := s.blocks[threadID]; ok {
		for bid, b := range blocks {
			if removedSet[b.TurnID] {
				delete(blocks, bid)
			}
		}
	}
	if evs, ok := s.events[threadID]; ok {
		kept := evs[:0]
		for _, ev := range evs {
			if !removedSet[ev.TurnID] {
				kept = append(kept, ev)
			}
		}
		s.events[threadID] = kept
	}
	keptUsage := s.usages[:0]
	for _, u := range s.usages {
		if !(u.ThreadID == threadID && removedSet[u.TurnID]) {
			keptUsage = append(keptUsage, u)
		}
	}
	s.usages = keptUsage

	if thr, ok := s.threads[threadID]; ok {
		count := 0
		maxIdx := 0
		lastID := ""
		for _, tr := range s.turns {
			if tr.ThreadID == threadID {
				count++
				if tr.TurnIndex >= maxIdx {
					maxIdx = tr.TurnIndex
					lastID = tr.ID
				}
			}
		}
		thr.MessageCount = count
		thr.LastTurnID = lastID
		thr.Status = protocol.ThreadStatusIdle
		if nextSessionID != nil {
			thr.HarnessSessionID = *nextSessionID
		}
		if nextResumeAt != nil {
			thr.ResumeSessionAt = *nextResumeAt
		}
		s.threads[threadID] = thr
	}
	return removedIDs, nil
}

func (s *memStore) CreateTurn(_ context.Context, tr protocol.TurnRecord) (protocol.TurnRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if tr.TurnIndex <= 0 {
		maxIdx := 0
		for _, existing := range s.turns {
			if existing.ThreadID == tr.ThreadID && existing.TurnIndex > maxIdx {
				maxIdx = existing.TurnIndex
			}
		}
		tr.TurnIndex = maxIdx + 1
	}
	tr.StartedAt = time.Now().UTC().Format(time.RFC3339Nano)
	s.turns[tr.ID] = tr
	if thr, ok := s.threads[tr.ThreadID]; ok {
		thr.LastTurnID = tr.ID
		thr.MessageCount++
		s.threads[tr.ThreadID] = thr
	}
	return tr, nil
}

func (s *memStore) GetTurn(_ context.Context, id string) (protocol.TurnRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tr, ok := s.turns[id]
	if !ok {
		return protocol.TurnRecord{}, turn.ErrTurnNotFound
	}
	return tr, nil
}

func (s *memStore) DeleteTurnsFrom(_ context.Context, threadID string, fromTurnIndex int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	removedTurnIDs := make(map[string]bool)
	for id, tr := range s.turns {
		if tr.ThreadID == threadID && tr.TurnIndex >= fromTurnIndex {
			removedTurnIDs[id] = true
			delete(s.turns, id)
		}
	}
	if blocks, ok := s.blocks[threadID]; ok {
		for bid, b := range blocks {
			if removedTurnIDs[b.TurnID] {
				delete(blocks, bid)
			}
		}
	}
	if evs, ok := s.events[threadID]; ok {
		kept := evs[:0]
		for _, ev := range evs {
			if !removedTurnIDs[ev.TurnID] {
				kept = append(kept, ev)
			}
		}
		s.events[threadID] = kept
	}
	keptUsage := s.usages[:0]
	for _, u := range s.usages {
		if !(u.ThreadID == threadID && removedTurnIDs[u.TurnID]) {
			keptUsage = append(keptUsage, u)
		}
	}
	s.usages = keptUsage

	if thr, ok := s.threads[threadID]; ok {
		count := 0
		maxIdx := 0
		lastID := ""
		for _, tr := range s.turns {
			if tr.ThreadID == threadID {
				count++
				if tr.TurnIndex >= maxIdx {
					maxIdx = tr.TurnIndex
					lastID = tr.ID
				}
			}
		}
		thr.MessageCount = count
		thr.LastTurnID = lastID
		s.threads[threadID] = thr
	}
	return nil
}

func (s *memStore) UpdateTurnStatus(_ context.Context, turnID string, status protocol.TurnStatus, errCode, errMsg string, dur *int64) (protocol.TurnRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tr := s.turns[turnID]
	tr.Status = status
	tr.ErrorCode = errCode
	tr.ErrorMessage = errMsg
	tr.DurationMS = dur
	s.turns[turnID] = tr
	return tr, nil
}

func (s *memStore) AppendEvent(_ context.Context, threadID, turnID, eventType string, payload any) (protocol.ThreadEventRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	thr := s.threads[threadID]
	thr.LastSeq++
	s.threads[threadID] = thr

	raw, _ := json.Marshal(payload)
	var ev protocol.StreamEvent
	_ = json.Unmarshal(raw, &ev)
	if ev.Type == "" {
		ev.Type = eventType
	}
	rec := protocol.ThreadEventRecord{
		ThreadID: threadID,
		TurnID:   turnID,
		Seq:      thr.LastSeq,
		Type:     eventType,
		TS:       time.Now().UTC().Format(time.RFC3339Nano),
		Event:    ev,
		Raw:      raw,
	}
	s.events[threadID] = append(s.events[threadID], rec)
	return rec, nil
}

func (s *memStore) ListEventsAfterSeq(_ context.Context, threadID string, afterSeq int64, limit int) ([]protocol.ThreadEventRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []protocol.ThreadEventRecord
	for _, ev := range s.events[threadID] {
		if ev.Seq > afterSeq {
			out = append(out, ev)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (s *memStore) UpsertBlock(_ context.Context, b protocol.ChatBlock) (protocol.ChatBlock, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.blocks[b.ThreadID] == nil {
		s.blocks[b.ThreadID] = make(map[string]protocol.ChatBlock)
	}
	s.blocks[b.ThreadID][b.ID] = b
	return b, nil
}

func (s *memStore) ListBlocks(_ context.Context, threadID string) ([]protocol.ChatBlock, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]protocol.ChatBlock, 0, len(s.blocks[threadID]))
	for _, b := range s.blocks[threadID] {
		out = append(out, b)
	}
	return out, nil
}

func (s *memStore) InsertTurnUsage(_ context.Context, u protocol.TurnUsage) (protocol.TurnUsage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.usages = append(s.usages, u)
	return u, nil
}

func (s *memStore) UpsertQuota(_ context.Context, q protocol.QuotaStatus) (protocol.QuotaStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.quotas = append(s.quotas, q)
	return q, nil
}

func (s *memStore) GetTarget(_ context.Context, id string) (protocol.ExecutionTarget, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.targets[id]
	if !ok {
		return protocol.ExecutionTarget{}, errors.New("target not found")
	}
	return t, nil
}

func (s *memStore) GetProject(_ context.Context, id string) (protocol.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.projects[id]
	if !ok {
		return protocol.Project{}, errors.New("project not found")
	}
	return p, nil
}

func (s *memStore) ListMCPServers(context.Context, string, string) ([]protocol.MCPServer, error) {
	return nil, nil
}

func (s *memStore) ListProviderConfigs(context.Context, string) ([]protocol.ProviderConfig, error) {
	return nil, nil
}

// stubTarget & stubNodeRuntime
type stubTarget struct {
	diffs *protocol.GitStatusAndDiff
}

func (t *stubTarget) Kind() string                                                    { return "local" }
func (t *stubTarget) CheckHealth(context.Context) target.HealthStatus                 { return target.HealthStatus{Healthy: true} }
func (t *stubTarget) ExecOnce(context.Context, target.ExecRequest) (*target.ExecResult, error) { return &target.ExecResult{}, nil }
func (t *stubTarget) ExecStream(context.Context, target.ExecRequest) (*target.StreamProcess, error) { return nil, errors.New("unused") }
func (t *stubTarget) ProbeHarnesses(context.Context) map[protocol.HarnessID]protocol.HarnessProbeInfo { return nil }
func (t *stubTarget) ListFiles(context.Context, string, string, int) ([]string, error) { return nil, nil }
func (t *stubTarget) ListDirs(context.Context, string, int) ([]protocol.DirEntry, error) {
	return nil, nil
}
func (t *stubTarget) ListBranches(context.Context, string) (*protocol.BranchList, error) {
	return &protocol.BranchList{Branches: []string{}}, nil
}
func (t *stubTarget) GitStatusAndDiff(context.Context, string) (*protocol.GitStatusAndDiff, error) {
	if t.diffs != nil {
		return t.diffs, nil
	}
	return &protocol.GitStatusAndDiff{IsRepo: false}, nil
}
func (t *stubTarget) EnsureWorktree(context.Context, string, string) (string, error) { return "", nil }

type stubNodeRuntime struct {
	tgt target.ExecutionTarget
}

func (n *stubNodeRuntime) Info() protocol.NodeInfo {
	return protocol.NodeInfo{ID: "local-node", Status: protocol.NodeStatusOnline}
}
func (n *stubNodeRuntime) Target(protocol.ExecutionTarget) (target.ExecutionTarget, error) { return n.tgt, nil }
func (n *stubNodeRuntime) ReadFile(context.Context, string) ([]byte, error)                 { return nil, nil }
func (n *stubNodeRuntime) HTTPGetLocal(context.Context, string) ([]byte, int, error)        { return nil, 0, nil }
func (n *stubNodeRuntime) ProxyHTTP(context.Context, node.ProxyHTTPRequest) (*node.ProxyHTTPResponse, error) {
	return &node.ProxyHTTPResponse{StatusCode: 200}, nil
}
func (n *stubNodeRuntime) DiscoverSSH(context.Context) ([]protocol.SSHConfigHost, error)    { return nil, nil }
func (n *stubNodeRuntime) DiscoverDocker(context.Context) ([]protocol.DockerContainerInfo, error) { return nil, nil }

type stubNodeResolver struct {
	rt node.NodeRuntime
}

func (r stubNodeResolver) GetNode(string) (node.NodeRuntime, bool) { return r.rt, true }
func (r stubNodeResolver) DefaultNode() (node.NodeRuntime, bool)   { return r.rt, true }

// fakeRunner lets each test control harness execution deterministically.
type fakeRunner struct {
	id  protocol.HarnessID
	run func(ctx context.Context, req harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error)
}

func (f *fakeRunner) ID() protocol.HarnessID { return f.id }
func (f *fakeRunner) StartTurn(ctx context.Context, _ target.ExecutionTarget, req harness.TurnRequest, cb harness.Callbacks) (harness.ActiveTurn, error) {
	act := &fakeActiveTurn{done: make(chan struct{})}
	go func() {
		defer close(act.done)
		act.out, act.err = f.run(ctx, req, cb)
	}()
	return act, nil
}

type fakeActiveTurn struct {
	done chan struct{}
	out  *harness.TurnOutcome
	err  error
}

func (a *fakeActiveTurn) Steer(context.Context, string) error  { return nil }
func (a *fakeActiveTurn) Cancel(context.Context) error         { return nil }
func (a *fakeActiveTurn) Wait() (*harness.TurnOutcome, error)  { <-a.done; return a.out, a.err }

func TestCoordinatorTurnLifecycleAndDiffSnapshot(t *testing.T) {
	store := newMemStore()
	store.threads["thr-1"] = protocol.Thread{
		ID:          "thr-1",
		WorkspaceID: "default",
		TargetID:    "local-target",
		Cwd:         "/tmp/repo",
		Title:       "New Thread",
		Harness:     protocol.HarnessClaudeCode,
		ModelKey:    "claude-opus-5-5",
		Effort:      protocol.EffortHigh,
		Status:      protocol.ThreadStatusIdle,
	}

	hub := realtime.NewHub(store)
	defer hub.Close()

	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
			cb.OnSessionID("sess-abc")
			cb.OnEvent(protocol.StreamEvent{Type: "thinking_delta", TurnID: req.TurnID, Delta: "**Plan**\nSteps"})
			dur := int64(25)
			cb.OnEvent(protocol.StreamEvent{Type: "thinking_done", TurnID: req.TurnID, DurationMS: &dur, Title: "Plan"})
			cb.OnEvent(protocol.StreamEvent{Type: "text_delta", TurnID: req.TurnID, Delta: "Hello "})
			cb.OnEvent(protocol.StreamEvent{Type: "text_delta", TurnID: req.TurnID, Delta: "ton618"})
			cb.OnEvent(protocol.StreamEvent{
				Type:     "rate_limit_updated",
				TurnID:   req.TurnID,
				Provider: "claude",
				Windows:  []protocol.QuotaWindow{{ID: "5h", Label: "5h", UsedPercent: 30, LeftPercent: 70}},
			})
			u := &protocol.TurnUsage{InputTokens: 100, OutputTokens: 50, TotalTokens: 150, CostUSD: 0.01}
			cb.OnEvent(protocol.StreamEvent{Type: "turn_usage", TurnID: req.TurnID, Usage: u})
			return &harness.TurnOutcome{SessionID: "sess-abc", FinalText: "Hello ton618", Usage: u}, nil
		},
	})

	tgt := &stubTarget{
		diffs: &protocol.GitStatusAndDiff{
			IsRepo:         true,
			TotalAdditions: 3,
			TotalDeletions: 1,
			Diffs:          []protocol.DiffFileSummary{{Path: "app.go", Status: protocol.DiffFileModified, Additions: 3, Deletions: 1, Patch: "+a\n+b\n+c\n-d"}},
		},
	}

	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: tgt}}, reg, hub, nil)
	hub.SetActions(coord)

	_, err := coord.StartTurn(context.Background(), "thr-1", turn.StartTurnInput{Message: "Refactor app.go"})
	if err != nil {
		t.Fatalf("StartTurn failed: %v", err)
	}
	if err := coord.WaitThreadIdle(context.Background(), "thr-1"); err != nil {
		t.Fatalf("WaitThreadIdle failed: %v", err)
	}

	thr, _ := store.GetThread(context.Background(), "thr-1")
	if thr.Status != protocol.ThreadStatusIdle || thr.HarnessSessionID != "sess-abc" {
		t.Fatalf("unexpected final thread state: %+v", thr)
	}
	if thr.Title != "Refactor app.go" {
		t.Fatalf("expected auto-derived title 'Refactor app.go', got %q", thr.Title)
	}

	blocks, _ := store.ListBlocks(context.Background(), "thr-1")
	var foundText, foundThinking, foundDiff bool
	for _, b := range blocks {
		switch b.Kind {
		case protocol.BlockKindText:
			if b.Content == "Hello ton618" && b.Streaming != nil && !*b.Streaming {
				foundText = true
			}
		case protocol.BlockKindThinking:
			if b.Title == "Plan" {
				foundThinking = true
			}
		case protocol.BlockKindDiff:
			if len(b.Files) == 1 && b.Files[0].Path == "app.go" {
				foundDiff = true
			}
		}
	}
	if !foundText || !foundThinking || !foundDiff {
		t.Fatalf("missing materialized blocks: text=%v thinking=%v diff=%v", foundText, foundThinking, foundDiff)
	}

	// Verify WebSocket `/ws/threads/thr-1?after_seq=2` replay works cleanly!
	r := chi.NewRouter()
	hub.Mount(r)
	ts := httptest.NewServer(r)
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/threads/thr-1?after_seq=2"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial ws failed: %v", err)
	}
	defer conn.Close()

	var hello protocol.WSServerMessage
	if err := conn.ReadJSON(&hello); err != nil || hello.Type != "hello" || hello.LatestSeq == nil || *hello.LatestSeq < 6 {
		t.Fatalf("unexpected hello: %+v (err=%v)", hello, err)
	}
	var rs protocol.WSServerMessage
	if err := conn.ReadJSON(&rs); err != nil || rs.Type != "replay_start" || *rs.FromSeq != 3 {
		t.Fatalf("unexpected replay_start: %+v (err=%v)", rs, err)
	}
	replayedCount := 0
	for {
		var m protocol.WSServerMessage
		if err := conn.ReadJSON(&m); err != nil {
			t.Fatalf("read replay msg failed: %v", err)
		}
		if m.Type == "replay_end" {
			break
		}
		if m.Type != "event" || *m.Seq <= 2 {
			t.Fatalf("unexpected replayed msg: %+v", m)
		}
		replayedCount++
	}
	if replayedCount == 0 {
		t.Fatalf("expected replayed events with seq > 2")
	}

	// Test ping -> pong
	_ = conn.WriteJSON(protocol.WSClientMessage{Type: "ping", TS: "2026-12-09T00:00:00Z"})
	var pong protocol.WSServerMessage
	if err := conn.ReadJSON(&pong); err != nil || pong.Type != "pong" {
		t.Fatalf("expected pong, got %+v (err=%v)", pong, err)
	}
}

func TestCoordinatorPlanModeApproveAndRequestChanges(t *testing.T) {
	store := newMemStore()
	store.threads["thr-plan"] = protocol.Thread{
		ID:          "thr-plan",
		WorkspaceID: "default",
		TargetID:    "local-target",
		Cwd:         "/tmp/repo",
		Title:       "Plan Thread",
		Harness:     protocol.HarnessClaudeCode,
		ModelKey:    "claude-opus-5-5",
		Effort:      protocol.EffortHigh,
		PlanMode:    true,
		Status:      protocol.ThreadStatusIdle,
	}

	var mu sync.Mutex
	var recordedReqs []harness.TurnRequest

	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
			mu.Lock()
			recordedReqs = append(recordedReqs, req)
			callIdx := len(recordedReqs)
			mu.Unlock()

			cb.OnSessionID("same-session-id")
			if req.Mode == "plan" {
				md := "# Plan v" + string(rune('0'+callIdx)) + "\n- Edit files"
				cb.OnEvent(protocol.StreamEvent{Type: "text_delta", TurnID: req.TurnID, Delta: md})
				// Claude Code proposes plans only through ExitPlanMode (never implicitly).
				planID := "plan-v" + string(rune('0'+callIdx))
				cb.OnEvent(protocol.StreamEvent{Type: "plan_proposed", TurnID: req.TurnID, PlanID: planID, Title: "Plan", Markdown: md})
				return &harness.TurnOutcome{SessionID: "same-session-id", FinalText: md}, nil
			}
			cb.OnEvent(protocol.StreamEvent{Type: "text_delta", TurnID: req.TurnID, Delta: "Implemented!"})
			return &harness.TurnOutcome{SessionID: "same-session-id", FinalText: "Implemented!"}, nil
		},
	})

	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)

	// 1. Initial plan turn
	_, err := coord.StartTurn(context.Background(), "thr-plan", turn.StartTurnInput{Message: "Design auth"})
	if err != nil {
		t.Fatalf("StartTurn failed: %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-plan")

	thr, _ := store.GetThread(context.Background(), "thr-plan")
	if thr.Status != protocol.ThreadStatusAwaitingPlan {
		t.Fatalf("expected awaiting_plan, got %s", thr.Status)
	}

	findProposedPlan := func() protocol.ChatBlock {
		blocks, _ := store.ListBlocks(context.Background(), "thr-plan")
		for _, b := range blocks {
			if b.Kind == protocol.BlockKindPlan && b.Status == string(protocol.PlanProposed) {
				return b
			}
		}
		t.Fatalf("no proposed plan block found in %+v", blocks)
		return protocol.ChatBlock{}
	}

	plan1 := findProposedPlan()

	// 2. Request changes -> should re-run in plan mode with same providerSessionID
	if err := coord.DecidePlan(context.Background(), "thr-plan", plan1.PlanID, protocol.PlanDecisionRequestChanges, "", "Add tests"); err != nil {
		t.Fatalf("DecidePlan request_changes failed: %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-plan")

	plan2 := findProposedPlan()
	if plan2.PlanID == plan1.PlanID {
		t.Fatalf("expected a new revised plan block after request_changes")
	}

	// 3. Approve plan -> clears plan_mode and runs normal execution turn on SAME providerSessionID
	if err := coord.DecidePlan(context.Background(), "thr-plan", plan2.PlanID, protocol.PlanDecisionApprove, "", ""); err != nil {
		t.Fatalf("DecidePlan approve failed: %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-plan")

	thr, _ = store.GetThread(context.Background(), "thr-plan")
	if thr.PlanMode || thr.Status != protocol.ThreadStatusIdle {
		t.Fatalf("expected planMode=false & status=idle after approval execution, got %+v", thr)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(recordedReqs) != 3 {
		t.Fatalf("expected 3 turns (plan -> revise -> execute), got %d", len(recordedReqs))
	}
	if recordedReqs[0].Mode != "plan" || recordedReqs[1].Mode != "plan" || recordedReqs[2].Mode != "normal" {
		t.Fatalf("unexpected mode sequence: %s -> %s -> %s", recordedReqs[0].Mode, recordedReqs[1].Mode, recordedReqs[2].Mode)
	}
	if recordedReqs[1].ProviderSessionID != "same-session-id" || recordedReqs[2].ProviderSessionID != "same-session-id" {
		t.Fatalf("expected session continuity across plan turns, got %q and %q", recordedReqs[1].ProviderSessionID, recordedReqs[2].ProviderSessionID)
	}
}

func TestCoordinatorInteractiveApprovalAndQuestion(t *testing.T) {
	store := newMemStore()
	store.threads["thr-int"] = protocol.Thread{
		ID:          "thr-int",
		WorkspaceID: "default",
		TargetID:    "local-target",
		Cwd:         "/tmp",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusIdle,
	}

	approvalRequested := make(chan string, 1)
	questionRequested := make(chan string, 1)

	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(ctx context.Context, req harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
			appID := "app-1"
			go func() { approvalRequested <- appID }()
			dec, err := cb.OnApproval(ctx, harness.ApprovalRequest{
				ApprovalID: appID,
				CallID:     "call-1",
				ToolName:   "Bash",
				Input:      map[string]any{"command": "echo hi"},
			})
			if err != nil || dec != string(protocol.ApprovalDecisionApprove) {
				return &harness.TurnOutcome{ErrorMessage: "approval denied"}, nil
			}

			qID := "q-1"
			go func() { questionRequested <- qID }()
			ans, skipped, err := cb.OnQuestion(ctx, harness.QuestionRequest{
				QuestionID: qID,
				Questions:  []protocol.QuestionItem{{ID: "env", Prompt: "Env?", Options: []protocol.QuestionOption{{Label: "prod"}}}},
			})
			if err != nil || skipped || len(ans["env"]) != 1 || ans["env"][0] != "prod" {
				return &harness.TurnOutcome{ErrorMessage: "question failed"}, nil
			}
			return &harness.TurnOutcome{FinalText: "all good"}, nil
		},
	})

	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	if _, err := coord.StartTurn(context.Background(), "thr-int", turn.StartTurnInput{Message: "Run interactive"}); err != nil {
		t.Fatalf("StartTurn failed: %v", err)
	}

	appID := <-approvalRequested
	// Poll briefly until broker registers the approval.
	deadline := time.Now().Add(2 * time.Second)
	for {
		err := coord.DecideApproval(context.Background(), "thr-int", appID, protocol.ApprovalDecisionApprove)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("DecideApproval timed out: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}

	qID := <-questionRequested
	deadline = time.Now().Add(2 * time.Second)
	for {
		err := coord.AnswerQuestion(context.Background(), "thr-int", qID, protocol.QuestionAnswers{"env": "prod"}, false)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("AnswerQuestion timed out: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}

	if err := coord.WaitThreadIdle(context.Background(), "thr-int"); err != nil {
		t.Fatalf("WaitThreadIdle failed: %v", err)
	}
	thr, _ := store.GetThread(context.Background(), "thr-int")
	if thr.Status != protocol.ThreadStatusIdle {
		t.Fatalf("expected final status idle, got %s", thr.Status)
	}
}

func TestCoordinatorEditTurnAndSteer(t *testing.T) {
	store := newMemStore()
	store.threads["thr-edit"] = protocol.Thread{
		ID:             "thr-edit",
		WorkspaceID:    "default",
		TargetID:       "local-target",
		Cwd:            "/tmp",
		Title:          "New Thread",
		Harness:        protocol.HarnessClaudeCode,
		PermissionMode: "default",
		Status:         protocol.ThreadStatusIdle,
	}

	var mu sync.Mutex
	var seenReqs []harness.TurnRequest
	var steeredText string
	blockRunning := make(chan struct{})
	releaseRunning := make(chan struct{})

	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(ctx context.Context, req harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
			mu.Lock()
			seenReqs = append(seenReqs, req)
			callNum := len(seenReqs)
			mu.Unlock()

			cb.OnSessionID("sess-edit-1")
			if callNum == 3 {
				// Simulate an in-flight turn that gets steered and then cancelled by EditTurn.
				close(blockRunning)
				select {
				case <-ctx.Done():
					return &harness.TurnOutcome{SessionID: "sess-edit-1", Cancelled: true}, nil
				case <-releaseRunning:
				}
			}
			cb.OnEvent(protocol.StreamEvent{Type: "text_delta", TurnID: req.TurnID, Delta: "Reply for: " + req.Prompt})
			return &harness.TurnOutcome{SessionID: "sess-edit-1", FinalText: "Reply for: " + req.Prompt}, nil
		},
	})

	// Capture Steer calls via a custom runner wrapper for turn 3.
	origRunner, _ := reg.Get(protocol.HarnessClaudeCode)
	reg.Register(&steerCapturingRunner{
		inner: origRunner,
		onSteer: func(txt string) {
			mu.Lock()
			steeredText = txt
			mu.Unlock()
		},
	})

	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)

	// Turn 1
	t1, err := coord.StartTurn(context.Background(), "thr-edit", turn.StartTurnInput{Message: "First question"})
	if err != nil {
		t.Fatalf("StartTurn 1 failed: %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-edit")

	// Turn 2
	t2, err := coord.StartTurn(context.Background(), "thr-edit", turn.StartTurnInput{Message: "Second question"})
	if err != nil {
		t.Fatalf("StartTurn 2 failed: %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-edit")

	// Turn 3 (stays running so we can test SteerTurn and EditTurn cancelling an active turn)
	_, err = coord.StartTurn(context.Background(), "thr-edit", turn.StartTurnInput{Message: "Third question"})
	if err != nil {
		t.Fatalf("StartTurn 3 failed: %v", err)
	}
	<-blockRunning

	if err := coord.SteerTurn(context.Background(), "thr-edit", "Focus on tests"); err != nil {
		t.Fatalf("SteerTurn failed: %v", err)
	}
	mu.Lock()
	gotSteer := steeredText
	mu.Unlock()
	if gotSteer != "Focus on tests" {
		t.Fatalf("expected steer text 'Focus on tests', got %q", gotSteer)
	}
	// Verify turn_steered event was persisted.
	evs, _ := store.ListEventsAfterSeq(context.Background(), "thr-edit", 0, 100)
	sawSteerEv := false
	for _, e := range evs {
		if e.Type == "turn_steered" && e.Event.SteerText == "Focus on tests" {
			sawSteerEv = true
		}
	}
	if !sawSteerEv {
		t.Fatalf("expected turn_steered event persisted on SteerTurn")
	}

	// Edit Turn 2 while Turn 3 is still active -> cancels Turn 3, deletes turns >= 2, keeps session & prefixes "[Edited previous message]"
	t2Edited, err := coord.EditTurn(context.Background(), "thr-edit", t2.ID, "Revised second question", turn.StartTurnInput{
		PermissionMode: "auto",
	})
	if err != nil {
		t.Fatalf("EditTurn 2 failed: %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-edit")

	if t2Edited.TurnIndex != 2 {
		t.Fatalf("expected edited turn 2 to occupy turn_index=2, got %d", t2Edited.TurnIndex)
	}
	mu.Lock()
	edit2Req := seenReqs[3]
	mu.Unlock()
	if edit2Req.ProviderSessionID != "sess-edit-1" {
		t.Fatalf("expected EditTurn on turn 2 to preserve session ID, got %q", edit2Req.ProviderSessionID)
	}
	if !strings.HasPrefix(edit2Req.Prompt, "[Edited previous message]") {
		t.Fatalf("expected resumed EditTurn prompt prefix, got %q", edit2Req.Prompt)
	}
	if edit2Req.PermissionMode != "bypassPermissions" {
		t.Fatalf("expected permissionMode='bypassPermissions' forwarded to harness, got %q", edit2Req.PermissionMode)
	}

	// Verify old turn 2 and turn 3 were deleted while turn 1 and t2Edited remain.
	if _, err := store.GetTurn(context.Background(), t1.ID); err != nil {
		t.Fatalf("expected turn 1 to remain: %v", err)
	}
	if _, err := store.GetTurn(context.Background(), t2.ID); err == nil {
		t.Fatalf("expected old turn 2 to be deleted")
	}

	// Edit Turn 1 -> deletes all turns and resets HarnessSessionID to ""!
	t1Edited, err := coord.EditTurn(context.Background(), "thr-edit", t1.ID, "Brand new first question", turn.StartTurnInput{})
	if err != nil {
		t.Fatalf("EditTurn 1 failed: %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-edit")

	if t1Edited.TurnIndex != 1 {
		t.Fatalf("expected edited turn 1 to occupy turn_index=1, got %d", t1Edited.TurnIndex)
	}
	mu.Lock()
	edit1Req := seenReqs[4]
	mu.Unlock()
	if edit1Req.ProviderSessionID != "" {
		t.Fatalf("expected EditTurn on turn 1 to reset providerSessionID, got %q", edit1Req.ProviderSessionID)
	}
	if edit1Req.Prompt != "Brand new first question" {
		t.Fatalf("expected clean prompt on fresh turn 1 edit, got %q", edit1Req.Prompt)
	}
}

func TestCoordinatorEditTurnReusesStoredImagesWithoutReupload(t *testing.T) {
	store := newMemStore()
	store.threads["thr-img-edit"] = protocol.Thread{
		ID:          "thr-img-edit",
		WorkspaceID: "default",
		TargetID:    "local-target",
		Title:       "Image edit",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusIdle,
	}

	var mu sync.Mutex
	var seenReqs []harness.TurnRequest
	runner := &fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
			mu.Lock()
			seenReqs = append(seenReqs, req)
			mu.Unlock()
			return &harness.TurnOutcome{SessionID: "sess-img-1"}, nil
		},
	}
	reg := harness.NewRegistry(nil)
	reg.Register(runner)
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)

	// Minimal valid 1x1 PNG data URL
	png1 := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	sz68 := int64(68)
	t1, err := coord.StartTurn(context.Background(), "thr-img-edit", turn.StartTurnInput{
		Message: "original prompt",
		Attachments: []protocol.TurnAttachment{
			{ID: "img-a", Kind: "image", Name: "a.png", MimeType: "image/png", DataURL: png1, Size: &sz68},
			{ID: "img-b", Kind: "image", Name: "b.png", MimeType: "image/png", DataURL: png1, Size: &sz68},
		},
	})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-img-edit")

	// Edit turn sending ONLY a lightweight stub (no DataURL) for img-a, dropping img-b, and adding img-c.
	t1Edited, err := coord.EditTurn(context.Background(), "thr-img-edit", t1.ID, "edited prompt", turn.StartTurnInput{
		AttachmentsProvided: true,
		Attachments: []protocol.TurnAttachment{
			{ID: "img-a", Kind: "image", Name: "a.png", MimeType: "image/png"}, // DataURL omitted — hydrated from stored turn
			{ID: "img-c", Kind: "image", Name: "c.png", MimeType: "image/png", DataURL: png1, Size: &sz68},
		},
	})
	if err != nil {
		t.Fatalf("EditTurn with stubs: %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-img-edit")

	if len(t1Edited.Attachments) != 2 || t1Edited.Attachments[0].ID != "img-a" || t1Edited.Attachments[0].DataURL != png1 || t1Edited.Attachments[1].ID != "img-c" {
		t.Fatalf("expected hydrated img-a + new img-c on edited turn, got %+v", t1Edited.Attachments)
	}
	mu.Lock()
	editedReq := seenReqs[len(seenReqs)-1]
	mu.Unlock()
	if len(editedReq.Attachments) != 2 || editedReq.Attachments[0].DataURL != png1 {
		t.Fatalf("expected harness TurnRequest to receive hydrated image DataURL, got %+v", editedReq.Attachments)
	}
}

type steerCapturingRunner struct {
	inner   harness.Runner
	onSteer func(string)
}

func (r *steerCapturingRunner) ID() protocol.HarnessID { return r.inner.ID() }
func (r *steerCapturingRunner) StartTurn(ctx context.Context, execTarget target.ExecutionTarget, req harness.TurnRequest, cb harness.Callbacks) (harness.ActiveTurn, error) {
	act, err := r.inner.StartTurn(ctx, execTarget, req, cb)
	if err != nil {
		return nil, err
	}
	return &steerCapturingTurn{ActiveTurn: act, onSteer: r.onSteer}, nil
}

type steerCapturingTurn struct {
	harness.ActiveTurn
	onSteer func(string)
}

func (t *steerCapturingTurn) Steer(ctx context.Context, text string) error {
	if t.onSteer != nil {
		t.onSteer(text)
	}
	return t.ActiveTurn.Steer(ctx, text)
}

func TestCoordinatorBackgroundTasksAndStopTask(t *testing.T) {
	store := newMemStore()
	store.threads["thr-bg"] = protocol.Thread{
		ID:          "thr-bg",
		WorkspaceID: "default",
		TargetID:    "local-target",
		Cwd:         "/tmp",
		Title:       "Background Tasks",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusIdle,
	}

	taskRunning := make(chan struct{})
	releaseTurn := make(chan struct{})
	var stoppedTaskID string
	var mu sync.Mutex

	reg := harness.NewRegistry(nil)
	reg.Register(&stopTaskFakeRunner{
		id: protocol.HarnessClaudeCode,
		onStopTask: func(taskID string) {
			mu.Lock()
			stoppedTaskID = taskID
			mu.Unlock()
		},
		run: func(ctx context.Context, req harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
			// Task 1: Subagent with nested steps that completes normally
			cb.OnEvent(protocol.StreamEvent{
				Type:   "task_started",
				TurnID: req.TurnID,
				TaskID: "sub-1",
				CallID: "sub-1",
				Task: &protocol.BackgroundTask{
					ID:           "sub-1",
					ThreadID:     req.ThreadID,
					TurnID:       req.TurnID,
					CallID:       "sub-1",
					Kind:         protocol.BackgroundTaskSubagent,
					Title:        "Explore codebase",
					Role:         "Explore",
					Harness:      protocol.HarnessClaudeCode,
					Status:       protocol.BackgroundTaskRunning,
					LiveActivity: "Thinking",
					StartedAt:    time.Now().UTC().Format(time.RFC3339Nano),
				},
			})
			cb.OnEvent(protocol.StreamEvent{
				Type:         "task_updated",
				TurnID:       req.TurnID,
				TaskID:       "sub-1",
				ParentCallID: "sub-1",
				LiveActivity: "Reading router.go",
				Step: &protocol.ChatBlock{
					ID:       "tool-child-1",
					Kind:     protocol.BlockKindToolCall,
					CallID:   "child-1",
					ToolName: "Read",
					Category: protocol.ToolCategoryRead,
					Status:   string(protocol.ToolCallRunning),
					Input:    map[string]any{"file_path": "router.go"},
				},
			})
			cb.OnEvent(protocol.StreamEvent{
				Type:         "task_updated",
				TurnID:       req.TurnID,
				TaskID:       "sub-1",
				ParentCallID: "sub-1",
				LiveActivity: "Thinking",
				Step: &protocol.ChatBlock{
					ID:     "tool-child-1",
					Kind:   protocol.BlockKindToolCall,
					CallID: "child-1",
					Status: string(protocol.ToolCallCompleted),
					Output: "package api",
				},
			})
			cb.OnEvent(protocol.StreamEvent{
				Type:    "task_completed",
				TurnID:  req.TurnID,
				TaskID:  "sub-1",
				Status:  string(protocol.BackgroundTaskCompleted),
				Summary: "Explored router.go",
				Output:  "Full router details",
			})

			// Task 2: Running background monitor stopped via StopTask
			cb.OnEvent(protocol.StreamEvent{
				Type:   "task_started",
				TurnID: req.TurnID,
				TaskID: "mon-1",
				CallID: "mon-1",
				Task: &protocol.BackgroundTask{
					ID:           "mon-1",
					ThreadID:     req.ThreadID,
					TurnID:       req.TurnID,
					Kind:         protocol.BackgroundTaskMonitor,
					Title:        "Tail server log",
					Command:      "tail -f server.log",
					Status:       protocol.BackgroundTaskRunning,
					LiveActivity: "Monitoring…",
					StartedAt:    time.Now().UTC().Format(time.RFC3339Nano),
				},
			})
			cb.OnEvent(protocol.StreamEvent{
				Type:        "task_updated",
				TurnID:      req.TurnID,
				TaskID:      "mon-1",
				OutputDelta: "line 1\n",
			})
			close(taskRunning)
			<-releaseTurn
			return &harness.TurnOutcome{FinalText: "Done"}, nil
		},
	})

	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	if _, err := coord.StartTurn(context.Background(), "thr-bg", turn.StartTurnInput{Message: "Run background tasks"}); err != nil {
		t.Fatalf("StartTurn failed: %v", err)
	}
	<-taskRunning

	if err := coord.StopTask(context.Background(), "thr-bg", "mon-1"); err != nil {
		t.Fatalf("StopTask failed: %v", err)
	}
	close(releaseTurn)
	_ = coord.WaitThreadIdle(context.Background(), "thr-bg")

	mu.Lock()
	gotStopped := stoppedTaskID
	mu.Unlock()
	if gotStopped != "mon-1" {
		t.Fatalf("expected harness TaskStopper called with mon-1, got %q", gotStopped)
	}

	blocks, _ := store.ListBlocks(context.Background(), "thr-bg")
	var subTask, monTask *protocol.BackgroundTask
	for _, b := range blocks {
		if b.Kind == protocol.BlockKindTask && b.Task != nil {
			switch b.Task.ID {
			case "sub-1":
				cp := *b.Task
				subTask = &cp
			case "mon-1":
				cp := *b.Task
				monTask = &cp
			}
		}
	}
	if subTask == nil || subTask.Status != protocol.BackgroundTaskCompleted || subTask.Summary != "Explored router.go" {
		t.Fatalf("unexpected materialized sub-1 task: %+v", subTask)
	}
	if len(subTask.Steps) != 1 || subTask.Steps[0].ToolName != "Read" || subTask.Steps[0].Status != string(protocol.ToolCallCompleted) || subTask.Steps[0].Output != "package api" {
		t.Fatalf("expected merged sub-1 step preserving ToolName/Input + updating Output, got: %+v", subTask.Steps)
	}
	if monTask == nil || monTask.Status != protocol.BackgroundTaskStopped || monTask.Output != "line 1\n" {
		t.Fatalf("unexpected materialized mon-1 task: %+v", monTask)
	}
}

func TestTurnCompletedFinalizesOpenTasksAndCancelReconcilesStuckThread(t *testing.T) {
	store := newMemStore()
	store.threads["thr-open-task"] = protocol.Thread{
		ID:          "thr-open-task",
		WorkspaceID: "default",
		TargetID:    "local-target",
		Harness:     protocol.HarnessClaudeCode,
		ModelKey:    "claude-sonnet-4-6",
		Status:      protocol.ThreadStatusIdle,
	}

	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
			// Start a task and intentionally finish the turn without emitting task_completed.
			cb.OnEvent(protocol.StreamEvent{
				Type:   "task_started",
				TurnID: req.TurnID,
				TaskID: "dangling-task",
				CallID: "dangling-task",
				Task: &protocol.BackgroundTask{
					ID:        "dangling-task",
					ThreadID:  req.ThreadID,
					TurnID:    req.TurnID,
					Kind:      protocol.BackgroundTaskShell,
					Title:     "Dangling shell",
					Status:    protocol.BackgroundTaskRunning,
					StartedAt: time.Now().UTC().Format(time.RFC3339Nano),
				},
			})
			return &harness.TurnOutcome{FinalText: "Finished"}, nil
		},
	})

	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	if _, err := coord.StartTurn(context.Background(), "thr-open-task", turn.StartTurnInput{Message: "Run shell"}); err != nil {
		t.Fatalf("StartTurn failed: %v", err)
	}
	_ = coord.WaitThreadIdle(context.Background(), "thr-open-task")

	blocks, _ := store.ListBlocks(context.Background(), "thr-open-task")
	var found *protocol.BackgroundTask
	for _, b := range blocks {
		if b.Kind == protocol.BlockKindTask && b.Task != nil && b.Task.ID == "dangling-task" {
			cp := *b.Task
			found = &cp
		}
	}
	if found == nil || found.Status != protocol.BackgroundTaskStopped {
		t.Fatalf("expected turn_completed to finalize dangling running task as stopped, got: %+v", found)
	}

	// Idle thread CancelTurn still returns ErrNoActiveTurn.
	if err := coord.CancelTurn(context.Background(), "thr-open-task"); !errors.Is(err, turn.ErrNoActiveTurn) {
		t.Fatalf("expected ErrNoActiveTurn for idle thread, got: %v", err)
	}

	// Simulate a thread stuck in running in DB with no active turn in coordinator memory.
	stuckTurn := protocol.TurnRecord{
		ID:       "stuck-turn-1",
		ThreadID: "thr-stuck",
		Status:   protocol.TurnStatusRunning,
	}
	store.mu.Lock()
	store.turns[stuckTurn.ID] = stuckTurn
	store.threads["thr-stuck"] = protocol.Thread{
		ID:          "thr-stuck",
		WorkspaceID: "default",
		TargetID:    "local-target",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusRunning,
		LastTurnID:  stuckTurn.ID,
	}
	store.mu.Unlock()
	_, _ = store.UpsertBlock(context.Background(), protocol.ChatBlock{
		ID:       "task-stuck-1",
		ThreadID: "thr-stuck",
		TurnID:   stuckTurn.ID,
		Kind:     protocol.BlockKindTask,
		Status:   string(protocol.BackgroundTaskRunning),
		Task: &protocol.BackgroundTask{
			ID:       "stuck-1",
			TaskID:   "stuck-1",
			ThreadID: "thr-stuck",
			TurnID:   stuckTurn.ID,
			Kind:     protocol.BackgroundTaskSubagent,
			Title:    "Orphaned subagent",
			Status:   protocol.BackgroundTaskRunning,
		},
	})

	if err := coord.CancelTurn(context.Background(), "thr-stuck"); err != nil {
		t.Fatalf("expected CancelTurn to reconcile DB-stuck thread, got: %v", err)
	}
	gotThread, _ := store.GetThread(context.Background(), "thr-stuck")
	if gotThread.Status != protocol.ThreadStatusIdle {
		t.Fatalf("expected stuck thread reset to idle, got %q", gotThread.Status)
	}
	gotTurn, _ := store.GetTurn(context.Background(), stuckTurn.ID)
	if gotTurn.Status != protocol.TurnStatusCancelled {
		t.Fatalf("expected stuck turn marked cancelled, got %q", gotTurn.Status)
	}
	stuckBlocks, _ := store.ListBlocks(context.Background(), "thr-stuck")
	if len(stuckBlocks) != 1 || stuckBlocks[0].Task == nil || stuckBlocks[0].Task.Status != protocol.BackgroundTaskStopped {
		t.Fatalf("expected stuck task marked stopped, got %+v", stuckBlocks)
	}
}

func TestCoordinatorReconcileStuckThreadPreservesCompletedTurn(t *testing.T) {
	store := newMemStore()
	reg := harness.NewRegistry(nil)
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)

	completedTurn, _ := store.CreateTurn(context.Background(), protocol.TurnRecord{
		ThreadID:    "thr-done",
		TurnIndex:   1,
		UserMessage: "finished prompt",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.TurnStatusCompleted,
	})
	store.mu.Lock()
	store.threads["thr-done"] = protocol.Thread{
		ID:          "thr-done",
		WorkspaceID: "default",
		TargetID:    "local-target",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusRunning,
		LastTurnID:  completedTurn.ID,
	}
	store.mu.Unlock()

	if err := coord.ReconcileStaleRunningThread(context.Background(), "thr-done"); err != nil {
		t.Fatalf("expected reconcile to succeed, got: %v", err)
	}
	gotThread, _ := store.GetThread(context.Background(), "thr-done")
	if gotThread.Status != protocol.ThreadStatusIdle {
		t.Fatalf("expected thread reset to idle, got %q", gotThread.Status)
	}
	gotTurn, _ := store.GetTurn(context.Background(), completedTurn.ID)
	if gotTurn.Status != protocol.TurnStatusCompleted {
		t.Fatalf("expected already-completed turn to stay completed, got %q", gotTurn.Status)
	}
	events, _ := store.ListEventsAfterSeq(context.Background(), "thr-done", 0, 100)
	for _, ev := range events {
		if ev.Type == "turn_cancelled" {
			t.Fatalf("unexpected turn_cancelled event appended for completed turn: %+v", ev)
		}
	}
}

type stopTaskFakeRunner struct {
	id         protocol.HarnessID
	run        func(ctx context.Context, req harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error)
	onStopTask func(taskID string)
}

func (r *stopTaskFakeRunner) ID() protocol.HarnessID { return r.id }
func (r *stopTaskFakeRunner) StartTurn(ctx context.Context, _ target.ExecutionTarget, req harness.TurnRequest, cb harness.Callbacks) (harness.ActiveTurn, error) {
	act := &stopTaskFakeTurn{done: make(chan struct{}), onStopTask: r.onStopTask}
	go func() {
		defer close(act.done)
		act.out, act.err = r.run(ctx, req, cb)
	}()
	return act, nil
}

type stopTaskFakeTurn struct {
	done       chan struct{}
	out        *harness.TurnOutcome
	err        error
	onStopTask func(taskID string)
}

func (a *stopTaskFakeTurn) Steer(context.Context, string) error { return nil }
func (a *stopTaskFakeTurn) Cancel(context.Context) error        { return nil }
func (a *stopTaskFakeTurn) Wait() (*harness.TurnOutcome, error) { <-a.done; return a.out, a.err }
func (a *stopTaskFakeTurn) StopTask(_ context.Context, taskID string) error {
	if a.onStopTask != nil {
		a.onStopTask(taskID)
	}
	return nil
}

func TestCoordinatorCaptainSupervisionInjectionAndRemoteRelayRouting(t *testing.T) {
	store := newMemStore()
	store.targets["ssh-devbox"] = protocol.ExecutionTarget{
		ID:         "ssh-devbox",
		NodeID:     "local-node",
		Name:       "CN Devbox",
		Kind:       protocol.TargetKindSSH,
		Status:     protocol.TargetStatusOnline,
		DefaultCwd: "/home/dev",
	}
	store.threads["cap-1"] = protocol.Thread{
		ID:                 "cap-1",
		WorkspaceID:        "default",
		TargetID:           "ssh-devbox",
		Cwd:                "/home/dev",
		Title:              "Release Captain",
		Harness:            protocol.HarnessClaudeCode,
		ModelKey:           "auto/claude-opus-5-5",
		RouteID:            "magpie",
		Effort:             protocol.EffortHigh,
		Status:             protocol.ThreadStatusIdle,
		IsCaptain:          true,
		CaptainDescription: "Coordinates backend and frontend workers",
	}

	var captured harness.TurnRequest
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
			captured = req
			return &harness.TurnOutcome{FinalText: "Coordinated"}, nil
		},
	})

	routeResolver := func(_ context.Context, _, _, modelKey string) turn.RouteInfo {
		return turn.RouteInfo{
			RouteKind: protocol.RouteKindMagpie,
			Meta: harness.RouteMeta{
				RouteID:         "magpie",
				BaseURL:         "http://127.0.0.1:3425",
				Provider:        "anthropic",
				ProviderModelID: modelKey,
			},
		}
	}

	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, routeResolver)
	coord.SetGatewayRelay(func(_ context.Context, kind protocol.TargetKind) string {
		if kind == protocol.TargetKindSSH {
			return "http://10.0.0.5:8618/gateway"
		}
		return ""
	})
	coord.SetCaptainConfig("http://127.0.0.1:8618", func(_ context.Context, _, _ string) (*protocol.FleetSummary, error) {
		return &protocol.FleetSummary{
			TotalThreads: 2,
			WorkingCount: 1,
			IdleCount:    1,
			Threads: []protocol.FleetThreadStatus{
				{
					ThreadID:   "crew-99",
					Title:      "Build API",
					Status:     protocol.ThreadStatusRunning,
					Harness:    protocol.HarnessCodex,
					Branch:     "feat/api",
					CaptainID:  "cap-1",
					LastPreview: "Implementing router endpoints",
				},
			},
		}, nil
	})

	if _, err := coord.StartTurn(context.Background(), "cap-1", turn.StartTurnInput{Message: "Check fleet"}); err != nil {
		t.Fatalf("StartTurn captain failed: %v", err)
	}
	if err := coord.WaitThreadIdle(context.Background(), "cap-1"); err != nil {
		t.Fatalf("WaitThreadIdle failed: %v", err)
	}

	if captured.ExtraEnv["TON618_API_URL"] != "http://127.0.0.1:8618" || captured.ExtraEnv["TON618_CAPTAIN_ID"] != "cap-1" || captured.ExtraEnv["TON618_THREAD_ID"] != "cap-1" {
		t.Fatalf("expected captain env vars injected, got %+v", captured.ExtraEnv)
	}
	if captured.ExtraEnv["TON618_THREAD_ID"] != "cap-1" || captured.ExtraEnv["TON618_TARGET_ID"] != "ssh-devbox" {
		t.Fatalf("expected thread/target self-awareness env, got %+v", captured.ExtraEnv)
	}
	if _, ok := captured.ExtraEnv["TON618_WORKTREE_PATH"]; ok {
		t.Fatalf("no worktree -> TON618_WORKTREE_PATH must be unset, got %+v", captured.ExtraEnv)
	}

	if !strings.Contains(captured.SystemInstructions, "ton fleet") || !strings.Contains(captured.SystemInstructions, "crew-99") {
		t.Fatalf("expected captain coordinator brief (`ton` CLI) + live fleet snapshot in SystemInstructions, got %q", captured.SystemInstructions)
	}
	if strings.Contains(captured.SystemInstructions, "## Ton618 Workspace CLI") {
		t.Fatalf("captain thread should receive Captain Coordinator Brief, not non-captain Workspace CLI brief")
	}
	if captured.RouteMeta.BaseURL != "http://10.0.0.5:8618/gateway" {
		t.Fatalf("expected remote SSH Magpie turn to use gateway relay URL, got %q", captured.RouteMeta.BaseURL)
	}
	// Crew thread (non-captain) in a worktree: same env, captain id points at its captain,
	// and a short workspace brief instead of the captain brief.
	store.threads["crew-7"] = protocol.Thread{
		ID:           "crew-7",
		WorkspaceID:  "default",
		ProjectID:    "proj-1",
		TargetID:     "ssh-devbox",
		Cwd:          "/home/dev/repo",
		Branch:       "feat/api",
		WorktreePath: "/home/dev/.ton618/worktrees/repo/feat-api",
		Title:        "Build API",
		Harness:      protocol.HarnessClaudeCode,
		ModelKey:     "auto/claude-opus-5-5",
		RouteID:      "magpie",
		Effort:       protocol.EffortHigh,
		Status:       protocol.ThreadStatusIdle,
		CaptainID:    "cap-1",
	}
	if _, err := coord.StartTurn(context.Background(), "crew-7", turn.StartTurnInput{Message: "Go"}); err != nil {
		t.Fatalf("StartTurn crew failed: %v", err)
	}
	if err := coord.WaitThreadIdle(context.Background(), "crew-7"); err != nil {
		t.Fatalf("WaitThreadIdle crew failed: %v", err)
	}
	want := map[string]string{
		"TON618_API_URL":       "http://127.0.0.1:8618",
		"TON618_THREAD_ID":     "crew-7",
		"TON618_TARGET_ID":     "ssh-devbox",
		"TON618_PROJECT_ID":    "proj-1",
		"TON618_WORKTREE_PATH": "/home/dev/.ton618/worktrees/repo/feat-api",
		"TON618_BRANCH":        "feat/api",
		"TON618_CAPTAIN_ID":    "cap-1",
	}
	for k, v := range want {
		if captured.ExtraEnv[k] != v {
			t.Fatalf("crew env %s=%q, want %q (all: %+v)", k, captured.ExtraEnv[k], v, captured.ExtraEnv)
		}
	}
	if !strings.Contains(captured.SystemInstructions, "ton worktree") || strings.Contains(captured.SystemInstructions, "ton fleet --attention") {
		t.Fatalf("crew should get the short workspace brief, not the captain brief: %q", captured.SystemInstructions)
	}
	brief := strings.TrimSpace(strings.TrimSuffix(captured.SystemInstructions, turn.CommitAttributionNote))
	if n := strings.Count(brief, "\n") + 1; n > 10 {
		t.Fatalf("workspace brief must stay <= 10 lines, got %d", n)
	}
	if !strings.HasSuffix(captured.SystemInstructions, turn.CommitCoAuthorTrailer+"`") {
		t.Fatalf("every agent turn must carry the ton618.dev co-author trailer note: %q", captured.SystemInstructions)
	}
}

func TestCoordinatorWorkspaceCLIInjectionForAllThreads(t *testing.T) {
	store := newMemStore()
	store.projects["proj-1"] = protocol.Project{
		ID:           "proj-1",
		WorkspaceID:  "default",
		Name:         "Backend",
		Cwd:          "/workspace/backend",
		Instructions: "Follow Go style guidelines.",
	}
	store.targets["docker-devbox"] = protocol.ExecutionTarget{
		ID:         "docker-devbox",
		NodeID:     "local-node",
		Name:       "Cloud Devbox",
		Kind:       protocol.TargetKindDocker,
		Status:     protocol.TargetStatusOnline,
		DefaultCwd: "/workspace",
	}
	store.targets["custom-env-target"] = protocol.ExecutionTarget{
		ID:         "custom-env-target",
		NodeID:     "local-node",
		Name:       "Custom Target",
		Kind:       protocol.TargetKindDocker,
		Status:     protocol.TargetStatusOnline,
		DefaultCwd: "/workspace",
		Env:        map[string]string{"TON618_API_URL": "http://custom.internal:9999"},
	}

	store.threads["thr-local"] = protocol.Thread{
		ID:          "thr-local",
		WorkspaceID: "default",
		ProjectID:   "proj-1",
		TargetID:    "local-target",
		Title:       "Regular Local Bot",
		TitleSource: "user",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusIdle,
	}
	store.threads["thr-docker"] = protocol.Thread{
		ID:          "thr-docker",
		WorkspaceID: "default",
		TargetID:    "docker-devbox",
		Title:       "Cloud Devbox Bot",
		TitleSource: "user",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusIdle,
	}
	store.threads["thr-custom"] = protocol.Thread{
		ID:          "thr-custom",
		WorkspaceID: "default",
		TargetID:    "custom-env-target",
		Title:       "Custom API URL Bot",
		TitleSource: "user",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusIdle,
	}

	var mu sync.Mutex
	capturedByThread := make(map[string]harness.TurnRequest)
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
			mu.Lock()
			capturedByThread[req.ThreadID] = req
			mu.Unlock()
			return &harness.TurnOutcome{FinalText: "ok"}, nil
		},
	})

	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	coord.SetCaptainConfig("http://127.0.0.1:8618", nil)

	for _, tid := range []string{"thr-local", "thr-docker", "thr-custom"} {
		if _, err := coord.StartTurn(context.Background(), tid, turn.StartTurnInput{Message: "How many threads are working?"}); err != nil {
			t.Fatalf("StartTurn %s failed: %v", tid, err)
		}
		if err := coord.WaitThreadIdle(context.Background(), tid); err != nil {
			t.Fatalf("WaitThreadIdle %s failed: %v", tid, err)
		}
	}

	// 1. Regular local thread receives TON618_API_URL + TON618_THREAD_ID and appends concise Workspace CLI brief after project instructions.
	localReq := capturedByThread["thr-local"]
	if localReq.ExtraEnv["TON618_API_URL"] != "http://127.0.0.1:8618" || localReq.ExtraEnv["TON618_THREAD_ID"] != "thr-local" {
		t.Fatalf("unexpected local thread env: %+v", localReq.ExtraEnv)
	}
	if _, hasCap := localReq.ExtraEnv["TON618_CAPTAIN_ID"]; hasCap {
		t.Fatalf("non-captain thread must not set TON618_CAPTAIN_ID: %+v", localReq.ExtraEnv)
	}
	if !strings.HasPrefix(localReq.SystemInstructions, "Follow Go style guidelines.\n\n## Ton618 Workspace CLI") {
		t.Fatalf("expected project instructions followed by Workspace CLI brief, got %q", localReq.SystemInstructions)
	}
	for _, want := range []string{"thr-local", "http://127.0.0.1:8618", "ton fleet", "ton threads list", "ton threads show", "ton tasks list", "ton projects list", "ton targets list", "curl", "![alt](/abs/path.png)"} {
		if !strings.Contains(localReq.SystemInstructions, want) {
			t.Fatalf("expected %q in non-captain SystemInstructions, got %q", want, localReq.SystemInstructions)
		}
	}
	if strings.Contains(localReq.SystemInstructions, "Ton618 Captain Coordinator Brief") {
		t.Fatalf("non-captain thread should not receive full Captain brief")
	}

	// 2. Docker target rewrites localhost TON618_API_URL to host.docker.internal for non-captain threads too.
	dockerReq := capturedByThread["thr-docker"]
	if dockerReq.ExtraEnv["TON618_API_URL"] != "http://host.docker.internal:8618" || dockerReq.ExtraEnv["TON618_THREAD_ID"] != "thr-docker" {
		t.Fatalf("unexpected docker thread env: %+v", dockerReq.ExtraEnv)
	}
	if !strings.Contains(dockerReq.SystemInstructions, "http://host.docker.internal:8618") {
		t.Fatalf("expected rewritten docker API URL in SystemInstructions, got %q", dockerReq.SystemInstructions)
	}

	// 3. Explicit target TON618_API_URL override is respected.
	customReq := capturedByThread["thr-custom"]
	if customReq.ExtraEnv["TON618_API_URL"] != "http://custom.internal:9999" || customReq.ExtraEnv["TON618_THREAD_ID"] != "thr-custom" {
		t.Fatalf("expected explicit target TON618_API_URL preserved, got %+v", customReq.ExtraEnv)
	}
	if !strings.Contains(customReq.SystemInstructions, "http://custom.internal:9999") {
		t.Fatalf("expected custom API URL in SystemInstructions, got %q", customReq.SystemInstructions)
	}

	// 4. ResolveWorkspaceAPIURL and backward-compatible ResolveCaptainAPIURL match.
	if got := turn.ResolveWorkspaceAPIURL("http://127.0.0.1:8618", protocol.TargetKindDocker); got != "http://host.docker.internal:8618" {
		t.Fatalf("ResolveWorkspaceAPIURL docker = %q, want http://host.docker.internal:8618", got)
	}
	if got := turn.ResolveCaptainAPIURL("http://127.0.0.1:8618", protocol.TargetKindDocker); got != "http://host.docker.internal:8618" {
		t.Fatalf("ResolveCaptainAPIURL docker = %q, want http://host.docker.internal:8618", got)
	}
}

// A project lives on one target; a thread on another target (e.g. a Cloud Devbox picked for a
// local project) must not inherit the project's path, which doesn't exist there (exit 127).
func TestCoordinatorIgnoresProjectCwdFromAnotherTarget(t *testing.T) {
	store := newMemStore()
	store.projects["proj-local"] = protocol.Project{
		ID:          "proj-local",
		WorkspaceID: "default",
		Name:        "ton618",
		TargetID:    "local-target",
		Cwd:         "/Users/dev/ton618",
	}
	store.targets["docker-devbox"] = protocol.ExecutionTarget{
		ID:         "docker-devbox",
		NodeID:     "local-node",
		Name:       "Cloud Devbox",
		Kind:       protocol.TargetKindDocker,
		Status:     protocol.TargetStatusOnline,
		DefaultCwd: "/workspace",
	}
	store.threads["thr-cross"] = protocol.Thread{
		ID:          "thr-cross",
		WorkspaceID: "default",
		ProjectID:   "proj-local",
		TargetID:    "docker-devbox",
		Cwd:         "/Users/dev/ton618",
		Title:       "Cross target",
		TitleSource: "user",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusIdle,
	}

	var mu sync.Mutex
	var captured harness.TurnRequest
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
			mu.Lock()
			captured = req
			mu.Unlock()
			return &harness.TurnOutcome{FinalText: "ok"}, nil
		},
	})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	if _, err := coord.StartTurn(context.Background(), "thr-cross", turn.StartTurnInput{Message: "hi"}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	if err := coord.WaitThreadIdle(context.Background(), "thr-cross"); err != nil {
		t.Fatalf("WaitThreadIdle: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if captured.Cwd != "/workspace" {
		t.Fatalf("cross-target thread cwd = %q, want the target default /workspace", captured.Cwd)
	}
}
