package turn_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// hidden fails when text has a part of a token, or nothing that stands for one.
func hidden(t *testing.T, what, text string) {
	t.Helper()
	if strings.Contains(text, ownToken[7:20]) || !strings.Contains(text, "[hidden token]") {
		t.Errorf("%s: %q", what, text)
	}
}

func sideAnswerEnv(t *testing.T, reply string, out *harness.TurnOutcome) (*turn.Coordinator, *memStore, *captureBroadcaster, func()) {
	t.Helper()
	store := newMemStore()
	store.threads["th"] = protocol.Thread{ID: "th", WorkspaceID: "default", TargetID: "local-target", Title: "t", TitleSource: "user", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle}
	ready, release := make(chan struct{}), make(chan struct{})
	reg := harness.NewRegistry(nil)
	reg.Register(&steerableFakeRunner{id: protocol.HarnessClaudeCode, onTurn: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn {
		ft := &steerableFakeTurn{steers: map[string]string{}, consumed: map[string]bool{}, cb: cb, turnID: req.TurnID, done: make(chan struct{}), sideReply: reply}
		go func() {
			defer close(ft.done)
			<-release
			ft.out = out
		}()
		close(ready)
		return ft
	}})
	b := &captureBroadcaster{}
	c := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, b, nil)
	if _, err := c.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: "go"}); err != nil {
		t.Fatal(err)
	}
	<-ready
	return c, store, b, func() {
		close(release)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := c.WaitThreadIdle(ctx, "th"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTokenInASideAnswer(t *testing.T) {
	c, _, _, end := sideAnswerEnv(t, "It is "+ownToken+".", &harness.TurnOutcome{FinalText: "ok"})
	defer end()
	for c.ActiveHarnessTurn("th") == nil {
		time.Sleep(time.Millisecond)
	}
	ans, err := c.AskBtw(context.Background(), "th", "Which token?", nil)
	if err != nil {
		t.Fatal(err)
	}
	hidden(t, "side answer", ans.Answer)
}

func TestTokenInTheErrorOfATurn(t *testing.T) {
	_, store, _, end := sideAnswerEnv(t, "", &harness.TurnOutcome{ErrorCode: "api_error", ErrorMessage: "API Error: 400 bad header " + ownToken})
	end()
	store.mu.Lock()
	defer store.mu.Unlock()
	for _, tr := range store.turns {
		hidden(t, "the turn's error", tr.ErrorMessage)
	}
	raw, _ := json.Marshal([]any{store.events["th"], store.blocks["th"]})
	hidden(t, "the error block", string(raw))
}

func TestTokenInTheErrorOfAStart(t *testing.T) {
	store := newMemStore()
	store.threads["th"] = protocol.Thread{ID: "th", WorkspaceID: "default", TargetID: "local-target", Title: "t", TitleSource: "user", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle}
	reg := harness.NewRegistry(nil)
	reg.Register(refusingRunner{})
	c := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	if _, err := c.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: "go"}); err != nil {
		t.Fatal(err)
	}
	if err := c.WaitThreadIdle(context.Background(), "th"); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	for _, tr := range store.turns {
		hidden(t, "the turn's error", tr.ErrorMessage)
	}
}

type refusingRunner struct{}

func (refusingRunner) ID() protocol.HarnessID { return protocol.HarnessClaudeCode }
func (refusingRunner) StartTurn(context.Context, target.ExecutionTarget, harness.TurnRequest, harness.Callbacks) (harness.ActiveTurn, error) {
	return nil, errors.New("spawn claude --token " + ownToken + ": no such file")
}

func TestTokenInATitle(t *testing.T) {
	for name, generated := range map[string]string{"generated": "Use " + ownToken, "from the message": ""} {
		t.Run(name, func(t *testing.T) {
			store := newMemStore()
			store.threads["th"] = protocol.Thread{ID: "th", WorkspaceID: "default", TargetID: "local-target", Title: "New Thread", TitleSource: "default", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle}
			reg := harness.NewRegistry(nil)
			reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(context.Context, harness.TurnRequest, harness.Callbacks) (*harness.TurnOutcome, error) {
				return &harness.TurnOutcome{FinalText: "ok"}, nil
			}})
			c := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
			c.SetTitleGenerator(func(context.Context, protocol.Thread, target.ExecutionTarget, harness.TurnRequest, string) (string, error) {
				return generated, nil
			})
			if _, err := c.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: "Why is " + ownToken + " refused?"}); err != nil {
				t.Fatal(err)
			}
			for until := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
				th, _ := store.GetThread(context.Background(), "th")
				if th.TitleSource != "default" && th.Title != "New Thread" {
					hidden(t, "title", th.Title)
					break
				}
				if time.Now().After(until) {
					t.Fatalf("no title: %+v", th)
				}
			}
			// The message itself is the person's, and the agent gets it as it is.
			if raw := seen(t, store, "th"); !strings.Contains(raw, "Why is "+ownToken+" refused?") {
				t.Errorf("the person's message was changed: %s", raw)
			}
		})
	}
}

// A crew's result is stored for its captain, wakes it, and is a turn of its chat.
func TestTokenInACrewResult(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	bot, crew := e.crew()
	c := e.serverWithOutcomes(e.store, harness.TurnOutcome{FinalText: "Done.\nThe token is " + ownToken}, harness.TurnOutcome{FinalText: "ok"})
	c.SetCrewWakeDebounce(time.Hour)
	e.runTurn(c, crew.ID, "work")
	e.endTurn(c, crew.ID)
	var summary string
	if err := e.store.Pool().QueryRow(ctx, `SELECT summary FROM crew_updates WHERE thread_id = $1`, crew.ID).Scan(&summary); err != nil {
		t.Fatal(err)
	}
	hidden(t, "stored update", summary)
	c.FlushPendingCrewWakes()
	e.waitStarted()
	for _, tr := range e.updates(bot.ID) {
		raw, _ := json.Marshal(tr)
		hidden(t, "the captain's wake", string(raw))
	}
	e.endTurn(c, bot.ID)
}

// Messages of one agent to another, however they get there. Those of a person stay as they are.
func TestTokenInAMessageBetweenThreads(t *testing.T) {
	e := newNoteEnv(t)
	ctx := context.Background()
	stored := func(table, column, threadID string) (out []string) {
		t.Helper()
		rows, err := e.store.Pool().Query(ctx, `SELECT `+column+`::text FROM `+table+` WHERE thread_id = $1`, threadID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			out = append(out, s)
		}
		return out
	}

	e.tell(e.bot, e.crew, "", "note "+ownToken, turn.TellRoutine)
	for _, m := range stored("thread_notes", "message", e.bot.ID) {
		hidden(t, "note", m)
	}
	e.windowOver(e.c)
	id := e.waitStarted()
	hidden(t, "the prompt", e.told(id))

	e.queue(e.crew, "person "+ownToken, nil) // what a person wrote and still waits
	e.tell(e.crew, e.bot, "", "brief "+ownToken, turn.TellNow)
	for _, m := range stored("thread_queued_messages", "message", e.crew.ID) {
		if strings.HasPrefix(m, "person ") {
			if m != "person "+ownToken {
				t.Errorf("a person's message was changed: %q", m)
			}
			continue
		}
		hidden(t, "queued message", m)
	}

	e.tell(e.busy, e.bot, "", "steer "+ownToken, turn.TellNow) // into a running turn
	th := e.thread(false)
	e.tell(th, e.bot, "", "start "+ownToken, turn.TellNow)
	e.waitStarted()
	for _, m := range e.messages(th.ID) {
		hidden(t, "a turn that it started", m)
	}
	person := e.thread(false)
	if _, err := e.c.SendOrSteer(ctx, person.ID, turn.StartTurnInput{Message: "mine " + ownToken, UserID: db.DefaultUserID}); err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		var told string
		if turns, _ := e.store.ListTurns(ctx, person.ID); len(turns) > 0 {
			told = e.told(turns[0].ID)
		}
		if strings.Contains(told, "mine "+ownToken) {
			break
		}
		if time.Now().After(until) {
			t.Fatalf("the agent did not get what the person pasted: %q", told)
		}
	}
}

// An agent's message that the route refuses is kept as well, and one that waits for the owner.
func TestTokenInAMessageThatWaitsForAPerson(t *testing.T) {
	ctx := context.Background()
	e := newPayEnv(t)
	e.needsPerson()
	news := turn.StartTurnInput{Message: "news " + ownToken, UserID: e.alice, AutoWake: true, Source: &protocol.MessageSource{Kind: protocol.MessageSourcePullRequest}}
	if res, err := e.c.StartOrHold(ctx, e.bot.ID, news); err != nil || res.Queued == nil {
		t.Fatalf("news: %+v, %v", res, err)
	}
	if _, err := e.c.Wake(ctx, e.bot.ID, news, ""); err != nil {
		t.Fatal(err)
	}
	rows, err := e.store.Pool().Query(ctx, `SELECT message FROM thread_notes WHERE thread_id = $1`, e.bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	notes, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(notes) == 0 {
		t.Fatalf("%d notes, %v", len(notes), err)
	}
	for _, m := range notes {
		hidden(t, "a message that waits", m)
	}
}
