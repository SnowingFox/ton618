package turn_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TON-357: a crew message is either news for the owner (done) or not (routine). The server says which one
// when it delivers the message.

const allCrewDone = "No crew of yours is working any more."

// crewOf adds a crew thread to bot.
func (e *holdEnv) crewOf(bot protocol.Thread) protocol.Thread {
	e.t.Helper()
	th := e.thread(false)
	th.CaptainID = bot.ID
	if _, err := e.store.UpdateThread(context.Background(), th); err != nil {
		e.t.Fatal(err)
	}
	return th
}

// updates are the crew updates that started a turn of the captain, in order.
func (e *holdEnv) updates(botID string) (out []protocol.TurnRecord) {
	e.t.Helper()
	turns, err := e.store.ListTurns(context.Background(), botID)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, tr := range turns {
		if tr.Source != nil && tr.Source.Kind == protocol.MessageSourceCrewUpdate {
			out = append(out, tr)
		}
	}
	return out
}

// ended saves how a crew turn ended without running it.
func (e *holdEnv) ended(c *turn.Coordinator, crewID, status string) protocol.TurnRecord {
	e.t.Helper()
	tr, err := e.store.CreateTurn(context.Background(), protocol.TurnRecord{ThreadID: crewID, UserMessage: "work", Status: protocol.TurnStatusCompleted})
	if err != nil {
		e.t.Fatal(err)
	}
	if err := c.SaveCrewTurnEnd(context.Background(), tr, status); err != nil {
		e.t.Fatal(err)
	}
	return tr
}

func TestCrewUpdateReport(t *testing.T) {
	for name, tc := range map[string]struct {
		status  string
		working string // "other" crew, or "same" for the crew thread itself, has a turn running
		want    protocol.CrewReport
		atEnd   bool
	}{
		"finished, nobody works":                {"completed", "", protocol.CrewReportDone, true},
		"finished, another crew works":          {"completed", "other", protocol.CrewReportRoutine, false},
		"finished, and works again":             {"completed", "same", protocol.CrewReportRoutine, false},
		"failed, another crew works":            {"failed", "other", protocol.CrewReportDone, false},
		"failed, but it went on":                {"failed", "same", protocol.CrewReportRoutine, false},
		"asks something, another crew works":    {"question_requested", "other", "", false},
		"proposes a plan, another crew works":   {"plan_proposed", "other", "", false},
		"proposes a plan, and nobody else does": {"plan_proposed", "", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			e := newHoldEnv(t)
			c := e.server()
			c.SetCrewWakeDebounce(time.Hour)
			bot, crew := e.crew()
			switch tc.working {
			case "other":
				e.runTurn(c, e.crewOf(bot).ID, "work")
			case "same":
				e.runTurn(c, crew.ID, "work")
			}
			e.ended(c, crew.ID, tc.status)
			c.FlushPendingCrewWakes()
			got := e.updates(bot.ID)
			if len(got) != 1 || got[0].Source.Report != tc.want {
				t.Fatalf("the captain's updates = %+v, want one with report %q", got, tc.want)
			}
			if has := strings.Contains(got[0].UserMessage, "\n"+allCrewDone); has != tc.atEnd {
				t.Fatalf("message %q, want the end of the batch named: %v", got[0].UserMessage, tc.atEnd)
			}
		})
	}
}

// Crew of an integration thread report there, not to the captain: they don't keep the captain's batch open.
func TestCrewOfAnIntegrationThreadIsNotInTheBatch(t *testing.T) {
	e := newHoldEnv(t)
	c := e.server()
	c.SetCrewWakeDebounce(time.Hour)
	bot, crew := e.crew()
	lark := e.thread(false)
	other := e.crewOf(bot)
	if _, err := e.store.Pool().Exec(context.Background(), `UPDATE threads SET integration_bot_id = $2 WHERE id = $1`, lark.ID, bot.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Pool().Exec(context.Background(), `UPDATE threads SET origin_thread_id = $2 WHERE id = $1`, other.ID, lark.ID); err != nil {
		t.Fatal(err)
	}
	e.runTurn(c, other.ID, "work for a Lark chat")
	e.ended(c, crew.ID, "completed")
	c.FlushPendingCrewWakes()
	if got := e.updates(bot.ID); len(got) != 1 || got[0].Source.Report != protocol.CrewReportDone {
		t.Fatalf("the captain's updates = %+v, want one that is done", got)
	}
}

// More crew than any list shows: the one that still works is the oldest (review of #362, M3).
func TestOldCrewAtWorkKeepsTheBatchOpen(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	c := e.server()
	c.SetCrewWakeDebounce(time.Hour)
	bot, crew := e.crew()
	busy := e.crewOf(bot)
	e.runTurn(c, busy.ID, "a long build")
	if _, err := e.store.Pool().Exec(ctx, `UPDATE threads SET last_activity_at = NOW() - INTERVAL '1 day' WHERE id = $1`, busy.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Pool().Exec(ctx, `INSERT INTO threads (id, workspace_id, target_id, title, harness, captain_id)
		SELECT $1 || '-' || n, $2, $3, 'crew', 'claude-code', $1 FROM generate_series(1, 600) n`, bot.ID, e.ws, db.DefaultLocalTargetID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM threads WHERE captain_id = $1`, bot.ID)
	})
	e.ended(c, crew.ID, "completed")
	c.FlushPendingCrewWakes()
	got := e.updates(bot.ID)
	if len(got) != 1 || got[0].Source.Report != protocol.CrewReportRoutine || strings.Contains(got[0].UserMessage, allCrewDone) {
		t.Fatalf("updates = %+v, want one that is routine", got)
	}
}

// The cap on wakes without a person holds back what comes in the middle of a batch, never its end. One end
// may pass: after it the cap holds, so crew and captain can't keep each other awake.
func TestEndOfABatchPassesTheWakeCap(t *testing.T) {
	e := newHoldEnv(t)
	c, end := e.serverEndingByThread()
	c.SetCrewWakeDebounce(time.Hour)
	bot, crew := e.crew()
	last := e.crewOf(bot)
	e.runTurn(c, last.ID, "work")
	for range 10 {
		e.ended(c, crew.ID, "completed")
		c.FlushPendingCrewWakes()
		e.waitStarted()
		end(bot.ID)
	}
	e.ended(c, crew.ID, "completed")
	c.FlushPendingCrewWakes()
	e.noneStarted()

	end(last.ID)
	c.FlushPendingCrewWakes()
	e.waitStarted()
	end(bot.ID)
	got := e.updates(bot.ID)
	if len(got) != 11 || got[10].Source.Report != protocol.CrewReportDone || got[10].Source.Items[0].ThreadID != last.ID {
		t.Fatalf("%d updates, want the end of the batch as the eleventh", len(got))
	}
	e.ended(c, last.ID, "completed")
	c.FlushPendingCrewWakes()
	e.noneStarted()
	c.ResetAutoWakes(bot.ID)
	e.ended(c, last.ID, "completed")
	c.FlushPendingCrewWakes()
	e.waitStarted()
}

// serverEndingByThread is a server whose turns end one thread at a time, or are stopped.
func (e *holdEnv) serverEndingByThread() (*turn.Coordinator, func(threadID string)) {
	var mu sync.Mutex
	running := map[string]chan struct{}{}
	reg := harness.NewRegistry(nil)
	reg.Register(&steerableFakeRunner{id: protocol.HarnessClaudeCode, onTurn: func(ctx context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn {
		ft := &steerableFakeTurn{steers: map[string]string{}, consumed: map[string]bool{}, cb: cb, turnID: req.TurnID, done: make(chan struct{})}
		finish := make(chan struct{})
		mu.Lock()
		running[req.ThreadID] = finish
		mu.Unlock()
		e.started <- req.TurnID
		go func() {
			ft.out = &harness.TurnOutcome{FinalText: "ok"}
			select {
			case <-finish:
			case <-ctx.Done():
				ft.out = &harness.TurnOutcome{Cancelled: true}
			}
			close(ft.done)
		}()
		return ft
	}})
	c := turn.NewCoordinator(e.store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, &captureBroadcaster{}, nil)
	e.t.Cleanup(func() { e.stop(c) })
	return c, func(threadID string) {
		e.t.Helper()
		mu.Lock()
		close(running[threadID])
		mu.Unlock()
		if err := c.WaitThreadIdle(context.Background(), threadID); err != nil {
			e.t.Fatal(err)
		}
	}
}

// A stopped crew turn is the end of a batch like any other. While other crew work, or when the crew thread
// goes on at once, it is no news.
func TestStoppedCrewTurn(t *testing.T) {
	for name, tc := range map[string]struct {
		otherWorks, goesOn bool
		want               int
	}{
		"the last one":       {false, false, 1},
		"others still work":  {true, false, 0},
		"it goes on at once": {false, true, 0},
	} {
		t.Run(name, func(t *testing.T) {
			e := newHoldEnv(t)
			ctx := context.Background()
			c, _ := e.serverEndingByThread()
			c.SetCrewWakeDebounce(time.Hour)
			bot, crew := e.crew()
			if tc.otherWorks {
				e.runTurn(c, e.crewOf(bot).ID, "work")
			}
			e.runTurn(c, crew.ID, "work")
			if err := c.CancelTurn(ctx, crew.ID); err != nil {
				t.Fatal(err)
			}
			if err := c.WaitThreadIdle(ctx, crew.ID); err != nil {
				t.Fatal(err)
			}
			if tc.goesOn {
				e.runTurn(c, crew.ID, "do this instead")
			}
			c.FlushPendingCrewWakes()
			got := e.updates(bot.ID)
			if len(got) != tc.want {
				t.Fatalf("%d updates, want %d", len(got), tc.want)
			}
			if tc.want == 1 && (got[0].Source.Report != protocol.CrewReportDone || got[0].Source.Items[0].Status != "cancelled") {
				t.Fatalf("update = %+v", got[0].Source)
			}
			var pending int
			if err := e.store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM crew_updates WHERE settled_at IS NULL`).Scan(&pending); err != nil || pending != 0 {
				t.Fatalf("%d updates still stored, %v", pending, err)
			}
		})
	}
}

// A server that stops ends its turns too. That is not the crew's doing, and nobody hears about it.
func TestTurnsAStoppingServerEndsAreNotReported(t *testing.T) {
	e := newHoldEnv(t)
	c, _ := e.serverEndingByThread()
	_, crew := e.crew()
	e.runTurn(c, crew.ID, "work")
	e.stop(c)
	var stored int
	if err := e.store.Pool().QueryRow(context.Background(), `SELECT COUNT(*) FROM crew_updates`).Scan(&stored); err != nil || stored != 0 {
		t.Fatalf("%d updates stored, %v", stored, err)
	}
}

// Messages of one crew thread that waited together become one turn. When one of them is done, the turn is.
func TestQueuedCrewMessagesKeepTheDoneMark(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	c := e.server()
	bot, crew := e.crew()
	e.hold(c)
	for _, report := range []protocol.CrewReport{protocol.CrewReportRoutine, protocol.CrewReportDone, protocol.CrewReportRoutine} {
		e.keep(c, bot.ID, turn.StartTurnInput{Message: "news", UserID: db.DefaultUserID, AutoWake: true,
			Source: &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: crew.ID, Report: report}})
	}
	if _, err := e.store.EndTurnHold(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	c.DrainThreadQueue(ctx, bot.ID)
	e.waitStarted()
	turns, err := e.store.ListTurns(ctx, bot.ID)
	if err != nil || len(turns) != 1 || turns[0].Source == nil || turns[0].Source.Report != protocol.CrewReportDone {
		t.Fatalf("turns = %+v, %v, want one that is done", turns, err)
	}
}

// CrewAtWork is the crew with a turn running.
func (m *memStore) CrewAtWork(_ context.Context, botID string) (crew []db.CrewAtWork, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, th := range m.threads {
		if th.CaptainID == botID && th.Status == protocol.ThreadStatusRunning {
			crew = append(crew, db.CrewAtWork{ThreadID: th.ID, ActsFor: th.CreatedByUserID})
		}
	}
	return crew, nil
}

// ownerMarkPeer is an older server that still runs the captain's turn.
type ownerMarkPeer struct {
	drainingPeer
	marked []string
	err    error
}

func (p *ownerMarkPeer) MarkTurnForOwner(_ context.Context, threadID, turnID, via string) error {
	p.marked = append(p.marked, threadID+" "+turnID+" "+via)
	return p.err
}

func TestMarkTurnForOwner(t *testing.T) {
	store := newMemStore()
	store.threads["cap-1"] = protocol.Thread{ID: "cap-1", WorkspaceID: "default", TargetID: "local-target", Cwd: "/tmp/home",
		Title: "aaa", Harness: protocol.HarnessClaudeCode, IsCaptain: true, Status: protocol.ThreadStatusIdle}
	release := make(chan struct{})
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(ctx context.Context, _ harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return &harness.TurnOutcome{FinalText: "A correction."}, nil
	}})
	c := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	ctx := context.Background()
	if err := c.MarkTurnForOwner(ctx, "cap-1", "", turn.ForOwnerMarked); !errors.Is(err, turn.ErrNoActiveTurn) {
		t.Fatalf("with no turn running: %v", err)
	}
	rec, err := c.StartTurn(ctx, "cap-1", turn.StartTurnInput{Message: "[crew update]", AutoWake: true, Source: &protocol.MessageSource{Kind: protocol.MessageSourceCrewUpdate}})
	if err != nil {
		t.Fatal(err)
	}
	// A call from another turn, an ended one for example, marks nothing.
	for _, from := range []string{"", "an-earlier-turn"} {
		if err := c.MarkTurnForOwner(ctx, "cap-1", from, turn.ForOwnerMarked); !errors.Is(err, turn.ErrNoActiveTurn) {
			t.Fatalf("a call from turn %q: %v", from, err)
		}
	}
	if err := c.MarkTurnForOwner(ctx, "cap-1", rec.ID, turn.ForOwnerMarked); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := c.WaitThreadIdle(ctx, "cap-1"); err != nil {
		t.Fatal(err)
	}
	blocks, _ := store.ListBlocks(ctx, "cap-1")
	var got []protocol.ChatBlock
	for _, b := range blocks {
		if b.ToolName == protocol.ForOwnerToolName {
			got = append(got, b)
		}
	}
	if len(got) != 1 || got[0].TurnID != rec.ID || got[0].ToolKind != protocol.ToolKindForOwner || got[0].Display != protocol.ToolDisplayHidden || got[0].Input["via"] != turn.ForOwnerMarked {
		t.Fatalf("marks = %+v", got)
	}

	// The turn runs on an older server that is being replaced: the mark goes there, and a mark that did not
	// arrive is an error, never silence.
	peer := &ownerMarkPeer{}
	c.SetPeerProxy(peer)
	if err := c.MarkTurnForOwner(ctx, "cap-1", "peer-turn", turn.ForOwnerAsked); err != nil || len(peer.marked) != 1 || peer.marked[0] != "cap-1 peer-turn "+turn.ForOwnerAsked {
		t.Fatalf("mark on the older server: %q, %v", peer.marked, err)
	}
	peer.err = errors.New("away")
	if err := c.MarkTurnForOwner(ctx, "cap-1", "peer-turn", turn.ForOwnerMarked); err == nil {
		t.Fatal("a mark that did not arrive was reported as set")
	}
	c.SetPeerProxy(&drainingPeer{})
	if err := c.MarkTurnForOwner(ctx, "cap-1", "peer-turn", turn.ForOwnerMarked); err == nil {
		t.Fatal("an older server that can't take the mark was reported as marked")
	}
}
