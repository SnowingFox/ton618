package turn_test

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Workstreams (TON-228): every member's message makes the team captain answer. While Alice's turn
// runs, Bob's message waits on the server (never steering her turn) and starts its own turn as
// Bob when hers ends; consecutive messages from one person merge; leavers never run; system
// wakes continue for the last member who wrote; workstreams can run on a selected device.

// queueMemStore adds the workstream queue and the home snapshot to memStore.
type queueMemStore struct {
	*memStore
	qmu   sync.Mutex
	queue []protocol.QueuedMessage
	seq   int
	snaps map[string]db.BotHomeSnapshot
}

func (s *queueMemStore) EnqueueThreadMessage(_ context.Context, q protocol.QueuedMessage, _ string) (protocol.QueuedMessage, error) {
	s.qmu.Lock()
	defer s.qmu.Unlock()
	if q.ID == "" {
		q.ID = uuid.NewString()
	}
	s.seq++
	q.CreatedAt = time.Unix(int64(s.seq), 0).UTC().Format(time.RFC3339Nano)
	s.queue = append(s.queue, q)
	return q, nil
}

func (s *queueMemStore) ListThreadQueuedMessages(_ context.Context, threadID string) ([]protocol.QueuedMessage, error) {
	s.qmu.Lock()
	defer s.qmu.Unlock()
	var out []protocol.QueuedMessage
	for _, q := range s.queue {
		if q.ThreadID == threadID {
			out = append(out, q)
		}
	}
	return out, nil
}

func (s *queueMemStore) DeleteThreadQueuedMessage(_ context.Context, threadID, id, sender string) (bool, error) {
	s.qmu.Lock()
	defer s.qmu.Unlock()
	for i, q := range s.queue {
		if q.ThreadID == threadID && q.ID == id && (sender == "" || q.SenderUserID == sender) {
			s.queue = append(s.queue[:i], s.queue[i+1:]...)
			return true, nil
		}
	}
	return false, nil
}

func (s *queueMemStore) NextQueuedRun(ctx context.Context, threadID string) ([]protocol.QueuedMessage, error) {
	list, _ := s.ListThreadQueuedMessages(ctx, threadID)
	return db.QueuedRun(slices.DeleteFunc(list, func(q protocol.QueuedMessage) bool { return q.StartError != "" })), nil
}

// errRowNotFound is what the database says about a missing row.
var errRowNotFound = db.ErrNotFound

func (s *memStore) StartThreadTurn(ctx context.Context, tr protocol.TurnRecord, _ []string, settings *protocol.Thread) (protocol.TurnRecord, error) {
	out, err := s.CreateTurn(ctx, tr)
	s.mu.Lock()
	defer s.mu.Unlock()
	if thr, ok := s.threads[tr.ThreadID]; ok && err == nil {
		if settings != nil {
			lastTurn, count := thr.LastTurnID, thr.MessageCount
			thr = *settings
			thr.LastTurnID, thr.MessageCount = lastTurn, count
		}
		thr.Status = protocol.ThreadStatusRunning
		s.threads[tr.ThreadID] = thr
	}
	return out, err
}

func (s *queueMemStore) StartThreadTurn(ctx context.Context, tr protocol.TurnRecord, ids []string, settings *protocol.Thread) (protocol.TurnRecord, error) {
	if !s.take(ids) {
		return protocol.TurnRecord{}, db.ErrQueuedMessageGone
	}
	return s.memStore.StartThreadTurn(ctx, tr, ids, settings)
}

func (s *queueMemStore) DropQueuedMessages(_ context.Context, _ string, ids []string, _ string) error {
	s.take(ids)
	return nil
}

func (s *queueMemStore) SetQueuedStartError(_ context.Context, _ string, ids []string, reason string) error {
	s.qmu.Lock()
	defer s.qmu.Unlock()
	for i := range s.queue {
		if slices.Contains(ids, s.queue[i].ID) {
			s.queue[i].StartError, s.queue[i].Held = reason, false
		}
	}
	return nil
}

// take removes the messages, all or none.
func (s *queueMemStore) take(ids []string) bool {
	s.qmu.Lock()
	defer s.qmu.Unlock()
	kept := slices.DeleteFunc(slices.Clone(s.queue), func(q protocol.QueuedMessage) bool { return slices.Contains(ids, q.ID) })
	if len(s.queue)-len(kept) != len(ids) {
		return false
	}
	s.queue = kept
	return true
}

func (s *queueMemStore) ThreadsWithQueuedMessages(context.Context) ([]string, error) {
	s.qmu.Lock()
	defer s.qmu.Unlock()
	seen := map[string]bool{}
	var out []string
	for _, q := range s.queue {
		if !seen[q.ThreadID] {
			seen[q.ThreadID] = true
			out = append(out, q.ThreadID)
		}
	}
	return out, nil
}

func (s *queueMemStore) SaveBotHomeSnapshot(_ context.Context, threadID string, snap db.BotHomeSnapshot) error {
	s.qmu.Lock()
	defer s.qmu.Unlock()
	if s.snaps == nil {
		s.snaps = map[string]db.BotHomeSnapshot{}
	}
	s.snaps[threadID] = db.FitBotHomeSnapshot(snap)
	return nil
}

func (s *queueMemStore) GetBotHomeSnapshot(_ context.Context, threadID string) (db.BotHomeSnapshot, bool, error) {
	s.qmu.Lock()
	defer s.qmu.Unlock()
	snap, ok := s.snaps[threadID]
	return snap, ok && !snap.Empty(), nil
}

// workstreamEnv is a workstream on the cloud target with Alice (owner) and Bob; the harness
// blocks each turn until released, and records what each turn was asked.
type workstreamEnv struct {
	store   *queueMemStore
	coord   *turn.Coordinator
	bc      *captureBroadcaster
	mu      sync.Mutex
	prompts []string
	users   []string
	started chan string
	release chan struct{}
}

const wsThreadID = "th-ws"

func newWorkstreamEnv(t *testing.T) *workstreamEnv {
	t.Helper()
	base := newMemStore()
	cloud := protocol.ExecutionTarget{ID: db.CloudTargetID("default"), WorkspaceID: "default", NodeID: "local-node", Name: "Cloud", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline, DefaultCwd: "/tmp"}
	base.targets[cloud.ID] = cloud
	base.threads[wsThreadID] = protocol.Thread{
		ID: wsThreadID, WorkspaceID: "default", TargetID: cloud.ID, Title: "Billing v2", Harness: protocol.HarnessClaudeCode,
		Status: protocol.ThreadStatusIdle, CreatedByUserID: "u-alice", EditorUserIDs: []string{"u-bob", "u-cat"},
		IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
	}
	e := &workstreamEnv{store: &queueMemStore{memStore: base}, started: make(chan string, 16), release: make(chan struct{}, 16), bc: &captureBroadcaster{}}
	reg := harness.NewRegistry(nil)
	reg.Register(&steerableFakeRunner{id: protocol.HarnessClaudeCode, onTurn: func(ctx context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn {
		e.mu.Lock()
		e.prompts = append(e.prompts, req.Prompt)
		e.mu.Unlock()
		ft := &steerableFakeTurn{steers: map[string]string{}, consumed: map[string]bool{}, cb: cb, turnID: req.TurnID, done: make(chan struct{})}
		e.started <- req.TurnID
		go func() {
			select {
			case <-e.release:
			case <-ctx.Done():
			case <-time.After(10 * time.Second):
			}
			ft.out = &harness.TurnOutcome{FinalText: "ok"}
			close(ft.done)
		}()
		return ft
	}})
	e.coord = turn.NewCoordinator(e.store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, e.bc, nil)
	e.coord.SetWorkstreamPeopleProvider(func(context.Context, protocol.Thread) []turn.WorkstreamPerson {
		return []turn.WorkstreamPerson{{UserID: "u-alice", Name: "Alice", Owner: true}, {UserID: "u-bob", Name: "Bob"}, {UserID: "u-cat", Name: "Cat"}}
	})
	return e
}

func (e *workstreamEnv) waitStarted(t *testing.T) {
	t.Helper()
	select {
	case <-e.started:
	case <-time.After(5 * time.Second):
		t.Fatal("no turn started")
	}
}

func (e *workstreamEnv) turnUsers() []string {
	e.store.mu.Lock()
	defer e.store.mu.Unlock()
	type tu struct {
		idx  int
		user string
	}
	var list []tu
	for _, tr := range e.store.turns {
		if tr.ThreadID == wsThreadID {
			list = append(list, tu{tr.TurnIndex, tr.UserID})
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].idx < list[j].idx })
	out := make([]string, len(list))
	for i, x := range list {
		out[i] = x.user
	}
	return out
}

func TestWorkstreamQueuesOtherMembersAndDrainsInOrder(t *testing.T) {
	e := newWorkstreamEnv(t)
	ctx := context.Background()

	res, err := e.coord.SendOrQueue(ctx, wsThreadID, turn.StartTurnInput{Message: "plan the cutover", UserID: "u-alice"})
	if err != nil || res.Turn == nil {
		t.Fatalf("alice: %+v %v", res, err)
	}
	e.waitStarted(t)

	// Bob and Cat write while Alice's turn runs: both wait on the server.
	for _, m := range []struct{ user, text string }{{"u-bob", "map coupons too"}, {"u-bob", "and invoices"}, {"u-cat", "what about webhooks?"}} {
		r, err := e.coord.SendOrQueue(ctx, wsThreadID, turn.StartTurnInput{Message: m.text, UserID: m.user})
		if err != nil || r.Queued == nil || r.Queued.SenderUserID != m.user {
			t.Fatalf("%s queued: %+v %v", m.user, r, err)
		}
	}
	// Alice's own follow-up still steers her turn.
	if r, err := e.coord.SendOrQueue(ctx, wsThreadID, turn.StartTurnInput{Message: "also the retry test", UserID: "u-alice"}); err != nil || r.Steer == nil {
		t.Fatalf("alice steer: %+v %v", r, err)
	}
	if q := e.coord.QueuedMessages(ctx, wsThreadID); len(q) != 3 {
		t.Fatalf("queue = %d", len(q))
	}
	// Everyone sees the queue change.
	if !e.bc.sawWorkspaceEvent("thread.queue") {
		t.Fatal("no thread.queue event")
	}

	e.release <- struct{}{} // Alice's turn ends → Bob's two messages run as one turn, as Bob.
	e.waitStarted(t)
	e.mu.Lock()
	bobPrompt := e.prompts[len(e.prompts)-1]
	e.mu.Unlock()
	if !strings.Contains(bobPrompt, "[from Bob]") || !strings.Contains(bobPrompt, "map coupons too") || !strings.Contains(bobPrompt, "and invoices") {
		t.Fatalf("bob's merged prompt = %q", bobPrompt)
	}
	e.release <- struct{}{} // → Cat's turn.
	e.waitStarted(t)
	e.release <- struct{}{}
	if err := e.coord.WaitThreadIdle(ctx, wsThreadID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if got := e.turnUsers(); strings.Join(got, ",") != "u-alice,u-bob,u-cat" {
		t.Fatalf("turns acted as %v", got)
	}
	if q := e.coord.QueuedMessages(ctx, wsThreadID); len(q) != 0 {
		t.Fatalf("queue left = %+v", q)
	}
}

func TestWorkstreamQueueSkipsLeaversAndJoinsBehindWaiters(t *testing.T) {
	e := newWorkstreamEnv(t)
	ctx := context.Background()
	if _, err := e.coord.SendOrQueue(ctx, wsThreadID, turn.StartTurnInput{Message: "go", UserID: "u-alice"}); err != nil {
		t.Fatal(err)
	}
	e.waitStarted(t)
	if _, err := e.coord.SendOrQueue(ctx, wsThreadID, turn.StartTurnInput{Message: "bob here", UserID: "u-bob"}); err != nil {
		t.Fatal(err)
	}
	r, err := e.coord.SendOrQueue(ctx, wsThreadID, turn.StartTurnInput{Message: "cat here", UserID: "u-cat"})
	if err != nil || r.Queued == nil {
		t.Fatalf("cat: %+v %v", r, err)
	}
	// Cat withdraws; Bob leaves before Alice's turn ends: nothing of theirs runs.
	if ok, err := e.coord.WithdrawQueued(ctx, wsThreadID, r.Queued.ID, "u-bob"); ok || err != nil {
		t.Fatalf("bob withdrew cat's message: %v %v", ok, err)
	}
	if ok, err := e.coord.WithdrawQueued(ctx, wsThreadID, r.Queued.ID, "u-cat"); !ok || err != nil {
		t.Fatalf("cat withdraw: %v %v", ok, err)
	}
	e.store.mu.Lock()
	th := e.store.threads[wsThreadID]
	th.EditorUserIDs = []string{"u-cat"}
	e.store.threads[wsThreadID] = th
	e.store.mu.Unlock()

	e.release <- struct{}{}
	if err := e.coord.WaitThreadIdle(ctx, wsThreadID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	select {
	case id := <-e.started:
		t.Fatalf("a turn %s started for a leaver", id)
	default:
	}
	if got := e.turnUsers(); strings.Join(got, ",") != "u-alice" {
		t.Fatalf("turns = %v", got)
	}
}

func TestWorkstreamSystemWakeActsAsLastMember(t *testing.T) {
	e := newWorkstreamEnv(t)
	ctx := context.Background()
	if _, err := e.coord.StartTurn(ctx, wsThreadID, turn.StartTurnInput{Message: "start", UserID: "u-bob"}); err != nil {
		t.Fatal(err)
	}
	e.waitStarted(t)
	e.release <- struct{}{}
	if err := e.coord.WaitThreadIdle(ctx, wsThreadID); err != nil {
		t.Fatal(err)
	}
	// A crew update (no sender) continues for Bob.
	if _, err := e.coord.StartTurn(ctx, wsThreadID, turn.StartTurnInput{Message: "[crew update]", AutoWake: true}); err != nil {
		t.Fatal(err)
	}
	e.waitStarted(t)
	e.release <- struct{}{}
	if err := e.coord.WaitThreadIdle(ctx, wsThreadID); err != nil {
		t.Fatal(err)
	}
	if got := e.turnUsers(); strings.Join(got, ",") != "u-bob,u-bob" {
		t.Fatalf("wake acted as %v", got)
	}
	// Bob left: the next wake runs as nobody (it is refused, never as Alice).
	e.store.mu.Lock()
	th := e.store.threads[wsThreadID]
	th.EditorUserIDs = nil
	e.store.threads[wsThreadID] = th
	e.store.mu.Unlock()
	if _, err := e.coord.StartTurn(ctx, wsThreadID, turn.StartTurnInput{Message: "[crew update]", AutoWake: true}); !errors.Is(err, turn.ErrWorkstreamNoSender) {
		t.Fatalf("wake after leaving = %v", err)
	}
}

func TestWorkstreamPrivateDispatchAfterOwnerDeletion(t *testing.T) {
	for _, scenario := range []string{"queued editor", "member wake", "first wake", "direct editor"} {
		t.Run(scenario, func(t *testing.T) {
			e := newWorkstreamEnv(t)
			ctx := context.Background()
			th := e.store.threads[wsThreadID]
			th.Visibility = "private"
			e.store.threads[wsThreadID] = th
			input := turn.StartTurnInput{UserID: "u-bob", Message: "review"}
			if scenario == "member wake" {
				if _, err := e.coord.StartTurn(ctx, wsThreadID, input); err != nil {
					t.Fatal(err)
				}
				e.waitStarted(t)
				e.release <- struct{}{}
				if err := e.coord.WaitThreadIdle(ctx, wsThreadID); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "queued editor" {
				if _, err := e.store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{ThreadID: th.ID, SenderUserID: input.UserID, Message: input.Message}, th.WorkspaceID); err != nil {
					t.Fatal(err)
				}
			}
			e.store.mu.Lock()
			th.CreatedByUserID = ""
			e.store.threads[wsThreadID] = th
			e.store.mu.Unlock()
			before := len(e.turnUsers())
			switch scenario {
			case "queued editor":
				e.coord.DrainThreadQueue(ctx, wsThreadID)
				if len(e.coord.QueuedMessages(ctx, wsThreadID)) != 0 {
					t.Error("queued message should be discarded")
				}
			case "direct editor":
				if _, err := e.coord.SendOrQueue(ctx, wsThreadID, input); !errors.Is(err, turn.ErrWorkstreamNotMember) {
					t.Errorf("direct dispatch returned %v", err)
				}
			default:
				if _, err := e.coord.StartTurn(ctx, wsThreadID, turn.StartTurnInput{AutoWake: true, Message: "wake"}); !errors.Is(err, turn.ErrWorkstreamNoSender) {
					t.Errorf("system wake returned %v", err)
				}
			}
			e.release <- struct{}{}
			if len(e.turnUsers()) != before {
				t.Error("started a turn in an ownerless private room")
			}
		})
	}
}

func TestWorkstreamRunsOnDevices(t *testing.T) {
	e := newWorkstreamEnv(t)
	e.store.targets["local-target"] = protocol.ExecutionTarget{
		ID: "local-target", WorkspaceID: "default", NodeID: "local-node", Name: "Device",
		Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline, DefaultCwd: "/tmp",
	}
	e.store.mu.Lock()
	th := e.store.threads[wsThreadID]
	th.TargetID = "local-target"
	e.store.threads[wsThreadID] = th
	e.store.mu.Unlock()
	if _, err := e.coord.StartTurn(context.Background(), wsThreadID, turn.StartTurnInput{Message: "go", UserID: "u-alice"}); err != nil {
		t.Fatalf("device turn = %v", err)
	}
	e.waitStarted(t)
	e.release <- struct{}{}
	if err := e.coord.WaitThreadIdle(context.Background(), wsThreadID); err != nil {
		t.Fatal(err)
	}
}

// A personal captain's turn still takes input only from its own person; another editor's message is the
// next turn, as that editor.
func TestPersonalCaptainKeepsOwnerOnlyRule(t *testing.T) {
	e := newWorkstreamEnv(t)
	e.store.mu.Lock()
	th := e.store.threads[wsThreadID]
	th.CaptainKind = ""
	e.store.threads[wsThreadID] = th
	e.store.mu.Unlock()
	ctx := context.Background()
	if _, err := e.coord.SendOrQueue(ctx, wsThreadID, turn.StartTurnInput{Message: "go", UserID: "u-alice"}); err != nil {
		t.Fatal(err)
	}
	e.waitStarted(t)
	defer func() { e.release <- struct{}{} }()
	if res, err := e.coord.SendOrQueue(ctx, wsThreadID, turn.StartTurnInput{Message: "hi", UserID: "u-bob"}); err != nil || res.Queued == nil {
		t.Fatalf("personal captain, other member = %+v, %v, want it queued", res, err)
	}
	e.release <- struct{}{}
	e.waitStarted(t)
	if got := e.turnUsers(); !slices.Equal(got, []string{"u-alice", "u-bob"}) {
		t.Fatalf("turns ran as %q", got)
	}
}

func TestWorkstreamPreambleNamesPeopleAndGoal(t *testing.T) {
	th := protocol.Thread{ID: "b1", Title: "Billing v2", TargetID: "tgt-cloud-ws", RunOn: "cloud", IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
		BotConfig: &protocol.BotConfig{Workstream: &protocol.WorkstreamConfig{Goal: "Move every account to Billing v2.\nRetire v1."}}}
	got := turn.BuildBotPreamble(turn.BotPreambleInput{Bot: th, Home: "/workspace/.ton618/bots/b", APIURL: "http://x",
		WorkstreamIssueCode: "TON-327",
		Members:             []turn.WorkstreamPerson{{UserID: "u-a", Name: "Alice", Owner: true}, {UserID: "u-b", Name: "Bob"}}, Sender: "Bob"})
	for _, want := range []string{
		"## Your workstream",
		"Alice (owner), Bob",
		"This message is from Bob",
		"> Move every account",
		`this workstream and its crew run on cloud target "Cloud"`,
		"Drive",
		"isolated worktrees",
		"Flows",
		"Memory",
		"Outcomes",
		"one-time requests and long-running work",
		"human budget approval",
		"primary tracking issue is `TON-327`",
		"in_progress to in_review to done",
		"Do not interfere with other Workstreams or personal Captains unless explicitly asked by a human",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("preamble lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "only on Cloud") {
		t.Fatalf("workstream preamble must not claim Cloud-only:\n%s", got)
	}

	// Device workstream: both setup and workstream section name the device for captain and crew.
	devWS := protocol.Thread{ID: "b-dev", Title: "Local Ops", TargetID: "local-target", IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream}
	devSetup := turn.ResolveBotSetup(devWS, nil, protocol.ExecutionTarget{ID: "local-target", Name: "Local Machine", Kind: protocol.TargetKindLocal})
	devGot := turn.BuildBotPreamble(turn.BotPreambleInput{Bot: devWS, Home: "/Users/me/.ton618/bots/b-dev", APIURL: "http://x", Setup: devSetup})
	for _, want := range []string{
		`- You run on: local target "Local Machine" (` + "`local-target`" + `).`,
		`this workstream and its crew run on local target "Local Machine" (` + "`local-target`" + `)`,
	} {
		if !strings.Contains(devGot, want) {
			t.Fatalf("device workstream preamble lacks %q:\n%s", want, devGot)
		}
	}
	if strings.Contains(devGot, "only on Cloud") {
		t.Fatalf("device workstream preamble must not claim Cloud-only:\n%s", devGot)
	}

	// Device workstream with explicit crew override names both runtimes clearly.
	ovWS := devWS
	ovWS.BotConfig = &protocol.BotConfig{CrewTargetID: "ssh-devbox"}
	ovSetup := turn.ResolveBotSetup(ovWS, nil, protocol.ExecutionTarget{ID: "local-target", Name: "Local Machine", Kind: protocol.TargetKindLocal})
	ovSetup.CrewWhereName = "Devbox"
	ovGot := turn.BuildBotPreamble(turn.BotPreambleInput{Bot: ovWS, Home: "/Users/me/.ton618/bots/b-dev", APIURL: "http://x", Setup: ovSetup})
	if !strings.Contains(ovGot, `this workstream runs on local target "Local Machine" (`+"`local-target`"+`); its crew default to target "Devbox" (`+"`ssh-devbox`"+`).`) {
		t.Fatalf("override workstream preamble missing expected runtime line:\n%s", ovGot)
	}

	personal := turn.BuildBotPreamble(turn.BotPreambleInput{Bot: protocol.Thread{ID: "b2", Title: "Ops", IsCaptain: true}, APIURL: "http://x"})
	if strings.Contains(personal, "## Your workstream") {
		t.Fatal("personal captain got the workstream section")
	}
}

func TestWorkstreamSendOrQueueEnforcesPersonalDeviceOwner(t *testing.T) {
	e := newWorkstreamEnv(t)
	e.coord.SetSenderDeviceCheck(func(_ context.Context, _ protocol.Thread, sender string) bool {
		return sender == "u-alice"
	})
	ctx := context.Background()
	if _, err := e.coord.SendOrQueue(ctx, wsThreadID, turn.StartTurnInput{Message: "hi", UserID: "u-bob"}); !errors.Is(err, turn.ErrSenderNotDeviceOwner) {
		t.Fatalf("non-owner SendOrQueue = %v, want ErrSenderNotDeviceOwner", err)
	}
}

func (b *captureBroadcaster) sawWorkspaceEvent(typ string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, ev := range b.wsEv {
		if ev.Type == typ {
			return true
		}
	}
	return false
}

// Review fixes (TON-228): non-members never run turns; slash commands keep their slash; a
// workstream's shared history can only be rewritten by the sender of the latest messages; a
// queued run that hits a transient error stays queued.

func TestWorkstreamRefusesExplicitNonMemberSender(t *testing.T) {
	e := newWorkstreamEnv(t)
	if _, err := e.coord.StartTurn(context.Background(), wsThreadID, turn.StartTurnInput{Message: "hi", UserID: "u-outsider"}); !errors.Is(err, turn.ErrWorkstreamNotMember) {
		t.Fatalf("outsider turn = %v", err)
	}
}

func TestWorkstreamSlashCommandKeepsItsSlash(t *testing.T) {
	e := newWorkstreamEnv(t)
	ctx := context.Background()
	if _, err := e.coord.StartTurn(ctx, wsThreadID, turn.StartTurnInput{Message: "/compact", UserID: "u-bob"}); err != nil {
		t.Fatal(err)
	}
	e.waitStarted(t)
	e.release <- struct{}{}
	_ = e.coord.WaitThreadIdle(ctx, wsThreadID)
	e.mu.Lock()
	defer e.mu.Unlock()
	if p := e.prompts[len(e.prompts)-1]; !strings.HasPrefix(strings.TrimSpace(p), "/compact") {
		t.Fatalf("slash command prompt = %q", p)
	}
}

func TestWorkstreamHistoryRewriteOnlyOwnLatest(t *testing.T) {
	e := newWorkstreamEnv(t)
	ctx := context.Background()
	run := func(user, msg string) string {
		rec, err := e.coord.StartTurn(ctx, wsThreadID, turn.StartTurnInput{Message: msg, UserID: user})
		if err != nil {
			t.Fatal(err)
		}
		e.waitStarted(t)
		e.release <- struct{}{}
		_ = e.coord.WaitThreadIdle(ctx, wsThreadID)
		return rec.ID
	}
	aliceTurn := run("u-alice", "one")
	bobTurn := run("u-bob", "two")
	// Bob can't rewrite Alice's message, and Alice can't rewrite hers now that Bob wrote after.
	if _, err := e.coord.EditTurn(ctx, wsThreadID, aliceTurn, "x", turn.StartTurnInput{UserID: "u-bob"}); !errors.Is(err, turn.ErrWorkstreamHistoryShared) {
		t.Fatalf("bob edits alice = %v", err)
	}
	if _, err := e.coord.EditTurn(ctx, wsThreadID, aliceTurn, "x", turn.StartTurnInput{UserID: "u-alice"}); !errors.Is(err, turn.ErrWorkstreamHistoryShared) {
		t.Fatalf("alice edits under bob = %v", err)
	}
	if _, err := e.coord.RewindTurn(turn.WithSender(ctx, "u-alice"), wsThreadID, aliceTurn, false); !errors.Is(err, turn.ErrWorkstreamHistoryShared) {
		t.Fatalf("alice rewinds under bob = %v", err)
	}
	// Bob may edit his own latest message.
	if _, err := e.coord.EditTurn(ctx, wsThreadID, bobTurn, "two, edited", turn.StartTurnInput{UserID: "u-bob"}); err != nil {
		t.Fatalf("bob edits his own: %v", err)
	}
	e.waitStarted(t)
	e.release <- struct{}{}
	_ = e.coord.WaitThreadIdle(ctx, wsThreadID)
}

func TestWorkstreamQueueKeepsRunOnTransientFailure(t *testing.T) {
	e := newWorkstreamEnv(t)
	ctx := context.Background()
	// Bob's message waits behind Alice's turn.
	if _, err := e.coord.SendOrQueue(ctx, wsThreadID, turn.StartTurnInput{Message: "go", UserID: "u-alice"}); err != nil {
		t.Fatal(err)
	}
	e.waitStarted(t)
	if r, err := e.coord.SendOrQueue(ctx, wsThreadID, turn.StartTurnInput{Message: "bob here", UserID: "u-bob"}); err != nil || r.Queued == nil {
		t.Fatalf("bob: %+v %v", r, err)
	}
	// The thread's target vanishes (a transient lookup failure) before Alice's turn ends.
	e.store.mu.Lock()
	th := e.store.threads[wsThreadID]
	th.TargetID = db.CloudTargetID("gone")
	e.store.threads[wsThreadID] = th
	e.store.mu.Unlock()
	e.release <- struct{}{}
	_ = e.coord.WaitThreadIdle(ctx, wsThreadID)
	time.Sleep(150 * time.Millisecond)
	if q := e.coord.QueuedMessages(ctx, wsThreadID); len(q) != 1 || q[0].SenderUserID != "u-bob" {
		t.Fatalf("queue after a transient failure = %+v", q)
	}
}

func TestWorkstreamQueueDropsRunAfterRepeatedFailures(t *testing.T) {
	e := newWorkstreamEnv(t)
	ctx := context.Background()
	// The target is gone for good: every drain fails to start Bob's run.
	if _, err := e.store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{ThreadID: wsThreadID, SenderUserID: "u-bob", Message: "stuck"}, "default"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{ThreadID: wsThreadID, SenderUserID: "u-cat", Message: "after"}, "default"); err != nil {
		t.Fatal(err)
	}
	e.store.mu.Lock()
	th := e.store.threads[wsThreadID]
	th.TargetID = db.CloudTargetID("gone")
	e.store.threads[wsThreadID] = th
	e.store.mu.Unlock()
	for i := 0; i < 8; i++ {
		e.coord.DrainThreadQueue(ctx, wsThreadID)
	}
	q := e.coord.QueuedMessages(ctx, wsThreadID)
	for _, m := range q {
		if m.SenderUserID == "u-bob" {
			t.Fatalf("bob's failing run never left the head: %+v", q)
		}
	}
}

// A cloud captain's saved memory survives a turn on a home that came back with starter files.
func TestCloudCaptainHomeRestoreIsIdempotent(t *testing.T) {
	e := newWorkstreamEnv(t)
	ctx := context.Background()
	if err := e.store.SaveBotHomeSnapshot(ctx, wsThreadID, db.BotHomeSnapshot{Memory: "# Memory\n\n- finance wants larger discount wins"}); err != nil {
		t.Fatal(err)
	}
	// A turn on a fresh home (stubTarget reports no files): the run still works, the saved
	// memory is not lost when absorb saves the snapshot again.
	if _, err := e.coord.StartTurn(ctx, wsThreadID, turn.StartTurnInput{Message: "go", UserID: "u-alice"}); err != nil {
		t.Fatal(err)
	}
	e.waitStarted(t)
	e.release <- struct{}{}
	_ = e.coord.WaitThreadIdle(ctx, wsThreadID)
	snap, found, _ := e.store.GetBotHomeSnapshot(ctx, wsThreadID)
	if !found || !strings.Contains(snap.Memory, "larger discount wins") {
		t.Fatalf("saved memory lost: %+v", snap)
	}
}
