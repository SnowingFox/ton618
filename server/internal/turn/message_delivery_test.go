package turn_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// deliveryEnv is a thread whose agent says that it has the prompt only when the test lets it.
type deliveryEnv struct {
	*holdEnv
	c       *turn.Coordinator
	th      protocol.Thread
	runs    chan *agentRun
	bySelf  bool // the agent confirms its prompt at once
	outcome harness.TurnOutcome
}

type agentRun struct {
	req  harness.TurnRequest
	cb   harness.Callbacks
	turn *steerableFakeTurn
	end  chan harness.TurnOutcome
}

func newDeliveryEnv(t *testing.T) *deliveryEnv {
	e := &deliveryEnv{holdEnv: newHoldEnv(t), runs: make(chan *agentRun, 8)}
	e.th = e.thread(false)
	e.wrap = func(harness.Runner) harness.Runner {
		return &steerableFakeRunner{id: protocol.HarnessClaudeCode, silent: func(harness.TurnRequest) bool { return !e.bySelf },
			onTurn: func(ctx context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn {
				ft := &steerableFakeTurn{steers: map[string]string{}, consumed: map[string]bool{}, cb: cb, turnID: req.TurnID, done: make(chan struct{})}
				run := &agentRun{req: req, cb: cb, turn: ft, end: make(chan harness.TurnOutcome, 1)}
				go func() {
					select {
					case out := <-run.end:
						ft.out = &out
					case <-ctx.Done():
						ft.out = &harness.TurnOutcome{Cancelled: true}
					}
					close(ft.done)
				}()
				e.runs <- run
				return ft
			}}
	}
	e.c = e.server()
	return e
}

func (e *deliveryEnv) send(in turn.StartTurnInput) turn.SendResult {
	e.t.Helper()
	if in.UserID == "" {
		in.UserID = db.DefaultUserID
	}
	res, err := e.c.SendOrSteer(context.Background(), e.th.ID, in)
	if err != nil {
		e.t.Fatalf("send %q: %v", in.Message, err)
	}
	return res
}

func (e *deliveryEnv) run() *agentRun {
	e.t.Helper()
	select {
	case r := <-e.runs:
		return r
	case <-time.After(startLimit):
		e.t.Fatal("no agent started")
		return nil
	}
}

func (e *deliveryEnv) idle() {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), startLimit)
	defer cancel()
	if err := e.c.WaitThreadIdle(ctx, e.th.ID); err != nil {
		e.t.Fatal(err)
	}
}

func (e *deliveryEnv) stopTurn() {
	e.t.Helper()
	if err := e.c.CancelTurn(context.Background(), e.th.ID); err != nil {
		e.t.Fatal(err)
	}
	e.idle()
}

func (e *deliveryEnv) delivery(turnID string, want protocol.MessageDelivery) protocol.TurnRecord {
	e.t.Helper()
	got, err := e.store.GetTurn(context.Background(), turnID)
	if err != nil || got.Delivery != want {
		e.t.Fatalf("the message of the turn is %q, %v, want %q", got.Delivery, err, want)
	}
	return got
}

func (e *deliveryEnv) prompt(r *agentRun, texts ...string) {
	e.t.Helper()
	at := -1
	for _, text := range texts {
		i := strings.Index(r.req.Prompt, text)
		if i <= at || strings.Count(r.req.Prompt, text) != 1 {
			e.t.Fatalf("%q is at %d, %d times, in %q", text, i, strings.Count(r.req.Prompt, text), r.req.Prompt)
		}
		at = i
	}
}

var picture = protocol.TurnAttachment{ID: "p", Kind: "image", Name: "a.png", MimeType: "image/png", DataURL: "data:image/png;base64,iVBORw0KGgo="}

// The case of 2026-12-29: a long message with pictures, stopped before the agent had it. The next message takes it along.
func TestAStoppedMessageThatNobodyReadComesWithTheNextOne(t *testing.T) {
	e := newDeliveryEnv(t)
	old := e.send(turn.StartTurnInput{Message: "the long plan", Attachments: []protocol.TurnAttachment{picture}}).Turn
	e.run()
	e.delivery(old.ID, protocol.DeliveryPending)
	e.stopTurn()
	if got := e.delivery(old.ID, protocol.DeliveryPending); !got.NeverRead() {
		t.Fatalf("%+v counts as read", got)
	}
	if n := e.events(old.ID, `event_type = 'turn_cancelled' AND payload->>'unread' = 'true'`); n != 1 {
		t.Fatal("the page isn't told that nobody has read it")
	}
	next := e.send(turn.StartTurnInput{Message: "resume"}).Turn
	r := e.run()
	e.prompt(r, "The turn ended before you read it", "the long plan", "the new message follows", "resume")
	if len(r.req.Attachments) != 1 || r.req.Attachments[0].Name != "a.png" {
		t.Fatalf("files = %+v", r.req.Attachments)
	}
	// Stopped again: both are still unread.
	e.stopTurn()
	e.delivery(old.ID, protocol.DeliveryPending)
	e.delivery(next.ID, protocol.DeliveryPending)
	last := e.send(turn.StartTurnInput{Message: "third-message"}).Turn
	r = e.run()
	e.prompt(r, "the long plan", "resume", "the new message follows", "third-message")
	r.cb.OnSessionID("session-1")
	r.cb.OnPromptTaken()
	r.end <- harness.TurnOutcome{FinalText: "ok"}
	e.idle()
	e.delivery(old.ID, protocol.DeliveryDelivered)
	if got := e.delivery(last.ID, protocol.DeliveryDelivered); got.HarnessSessionID != "session-1" {
		t.Fatalf("it is in the session %q", got.HarnessSessionID)
	}
	e.send(turn.StartTurnInput{Message: "and then"})
	r = e.run()
	if strings.Contains(r.req.Prompt[strings.LastIndex(r.req.Prompt, "</prior_conversation>")+1:], "before you read it") {
		t.Fatalf("it came twice: %q", r.req.Prompt)
	}
	r.end <- harness.TurnOutcome{FinalText: "ok"}
	e.idle()
}

func (e *deliveryEnv) events(turnID, where string) (n int) {
	e.t.Helper()
	if err := e.store.Pool().QueryRow(context.Background(), `SELECT COUNT(*) FROM thread_events WHERE turn_id = $1 AND `+where, turnID).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// A Stop after the agent has it takes nothing along: it is in the agent's own session. The agent says so, or it says anything.
func TestAStoppedMessageThatTheAgentHas(t *testing.T) {
	for name, reads := range map[string]func(r *agentRun){
		"confirmed": func(r *agentRun) { r.cb.OnPromptTaken() },
		"it speaks": func(r *agentRun) {
			r.cb.OnEvent(protocol.StreamEvent{Type: "text_delta", TurnID: r.req.TurnID, Delta: "I see"})
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newDeliveryEnv(t)
			old := e.send(turn.StartTurnInput{Message: "first"}).Turn
			reads(e.run())
			e.stopTurn()
			e.delivery(old.ID, protocol.DeliveryDelivered)
			if n := e.events(old.ID, `event_type = 'turn_cancelled' AND payload ? 'unread'`); n != 0 {
				t.Fatal("the page is told that nobody has read it")
			}
			if _, err := e.c.TakeBack(context.Background(), e.th.ID, old.ID, db.DefaultUserID); err == nil {
				t.Fatal("a message that was read went back")
			}
			e.send(turn.StartTurnInput{Message: "second"})
			if r := e.run(); strings.Contains(r.req.Prompt, "before you read it") {
				t.Fatalf("%q", r.req.Prompt)
			}
		})
	}
}

// Taking a message back gives all of it, once, and no agent hears of it.
func TestTakeBackAMessage(t *testing.T) {
	e := newDeliveryEnv(t)
	ctx := context.Background()
	old := e.send(turn.StartTurnInput{Message: "not like this", Attachments: []protocol.TurnAttachment{picture}}).Turn
	e.run()
	if _, err := e.c.TakeBack(ctx, e.th.ID, old.ID, db.DefaultUserID); err == nil {
		t.Fatal("it went back while its turn runs")
	}
	e.stopTurn()
	if _, err := e.c.TakeBack(ctx, e.th.ID, old.ID, "somebody-else"); err == nil {
		t.Fatal("somebody else has it")
	}
	back, err := e.c.TakeBack(ctx, e.th.ID, old.ID, db.DefaultUserID)
	if err != nil || back.UserMessage != "not like this" || len(back.Attachments) != 1 {
		t.Fatalf("%+v, %v", back, err)
	}
	if _, err := e.c.TakeBack(ctx, e.th.ID, old.ID, db.DefaultUserID); err == nil {
		t.Fatal("two pages have it")
	}
	e.delivery(old.ID, protocol.DeliveryWithdrawn)
	e.send(turn.StartTurnInput{Message: "like that"})
	if r := e.run(); strings.Contains(r.req.Prompt, "not like this") {
		t.Fatalf("%q", r.req.Prompt)
	}
}

// Sent again by hand, a message is not there twice.
func TestTheSameMessageSentAgain(t *testing.T) {
	e := newDeliveryEnv(t)
	old := e.send(turn.StartTurnInput{Message: "do it"}).Turn
	e.run()
	e.stopTurn()
	e.send(turn.StartTurnInput{Message: "do it"})
	r := e.run()
	if at := strings.LastIndex(r.req.Prompt, "</prior_conversation>"); strings.Count(r.req.Prompt[at+1:], "do it") != 1 {
		t.Fatalf("%q", r.req.Prompt)
	}
	r.cb.OnPromptTaken()
	r.end <- harness.TurnOutcome{FinalText: "ok"}
	e.idle()
	e.delivery(old.ID, protocol.DeliveryDelivered)
}

// What another agent sends into a running turn waits for the next one when the agent never took it. What it took is read.
func TestAMessageIntoATurnThatEndsBeforeItIsRead(t *testing.T) {
	e := newDeliveryEnv(t)
	e.bySelf = true
	from := &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: "crew", ThreadCode: "TH-7", NoReply: true}
	e.send(turn.StartTurnInput{Message: "work"})
	r := e.run()
	read := e.send(turn.StartTurnInput{Message: "read this", Source: from}).Steer
	lost := e.send(turn.StartTurnInput{Message: "the result", Source: from}).Steer
	if read == nil || lost == nil {
		t.Fatal("the running turn didn't take them")
	}
	r.turn.consume(read.SteerID)
	e.stopTurn()
	var waiting []string
	rows, err := e.store.Pool().Query(context.Background(), `SELECT message FROM thread_notes WHERE thread_id = $1 AND read_at IS NULL AND turn_id = ''`, e.th.ID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			t.Fatal(err)
		}
		waiting = append(waiting, m)
	}
	rows.Close()
	if len(waiting) != 1 || waiting[0] != "the result" {
		t.Fatalf("%q wait", waiting)
	}
	e.send(turn.StartTurnInput{Message: "go on"})
	r = e.run()
	e.prompt(r, "go on", "the result")
	r.end <- harness.TurnOutcome{FinalText: "ok"}
	e.idle()
}
