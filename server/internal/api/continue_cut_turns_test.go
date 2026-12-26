package api

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// restartFixture is a team after a planned restart of its server. No turn starts a real agent.
type restartFixture struct{ *sharingFixture }

func newRestartFixture(t *testing.T) restartFixture {
	t.Helper()
	t.Setenv("HOME", t.TempDir()) // a turn puts the ton CLI there
	f := restartFixture{newSharingFixture(t)}
	runner := &heldTurnRunner{release: make(chan struct{}), started: make(chan string, 8)}
	reg := harness.NewRegistry(nil)
	reg.Register(runner)
	coord := turn.NewCoordinator(f.store, f.srv.nodeHub, reg, nil, nil)
	f.srv = NewServer(Dependencies{Config: f.srv.cfg, DB: f.store, Auth: f.authn, NodeHub: f.srv.nodeHub, Coordinator: coord})
	t.Cleanup(func() {
		close(runner.release)
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		coord.Shutdown(c)
	})
	return f
}

// online puts a computer behind the team's device.
func (f restartFixture) online() {
	id := "node-" + f.teamWS.ID
	f.srv.nodeHub.RegisterRuntime(node.NewEmbeddedLocalNode(id, f.teamWS.ID, "", f.t.TempDir()))
}

func (f restartFixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.store.Pool().Exec(f.ctx, sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

// cut is a turn that a planned stop of the server cut after its agent had ended.
func (f restartFixture) cut(th protocol.Thread, actor string, source *protocol.MessageSource) protocol.TurnRecord {
	f.t.Helper()
	f.exec(`UPDATE threads SET harness_session_id = 'session' WHERE id = $1`, th.ID)
	tr, err := f.store.StartThreadTurn(f.ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "work", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusRunning}, nil, nil)
	if err == nil && source != nil {
		f.exec(`UPDATE turns SET source = jsonb_build_object('kind', $2::text, 'via', $3::text, 'conversationId', $4::text, 'externalMessageId', $5::text) WHERE id = $1`,
			tr.ID, string(source.Kind), source.Via, source.ConversationID, source.ExternalMessageID)
	}
	if err == nil {
		err = f.store.EndCutTurn(f.ctx, tr.ID, protocol.TurnStatusCancelled, turn.ServerRestartedCode, turn.ServerRestartedMessage, nil, true, db.GoOn{UserID: actor, TargetID: th.TargetID})
	}
	if err == nil {
		err = f.store.UpdateThreadStatus(f.ctx, th.ID, protocol.ThreadStatusIdle)
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return tr
}

func (f restartFixture) round() {
	f.t.Helper()
	if err := f.srv.continueCutTurns(f.ctx, true); err != nil {
		f.t.Fatal(err)
	}
}

// next returns the turn that went on after the cut one, nil for none.
func (f restartFixture) next(cut protocol.TurnRecord) *protocol.TurnRecord {
	f.t.Helper()
	turns, err := f.store.ListTurns(f.ctx, cut.ThreadID)
	if err != nil {
		f.t.Fatal(err)
	}
	if last := &turns[len(turns)-1]; last.ID != cut.ID && last.Source != nil && last.Source.Kind == protocol.MessageSourceRestart {
		return last
	}
	return nil
}

func (f restartFixture) waits(cut protocol.TurnRecord) bool {
	f.t.Helper()
	list, err := f.store.TurnsToContinue(f.ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, w := range list {
		if w.TurnID == cut.ID {
			return true
		}
	}
	return false
}

func TestThreadGoesOnAsTheSamePersonInTheSameSession(t *testing.T) {
	f := newRestartFixture(t)
	cut := f.cut(f.thread("workspace", false), f.editor.ID, nil)
	f.round()
	if f.next(cut) != nil || !f.waits(cut) {
		t.Fatal("it must wait while its device is away")
	}
	f.online()
	f.round()
	next := f.next(cut)
	if next == nil {
		t.Fatal("it did not go on")
	}
	if next.UserID != f.editor.ID || next.UserMessage != continueMessage {
		t.Errorf("went on as %s with:\n%s", next.UserID, next.UserMessage)
	}
	if next.Source.CutTurnID != cut.ID {
		t.Errorf("it goes on with %q, want %q", next.Source.CutTurnID, cut.ID)
	}
	f.round()
	if last := f.next(cut); last == nil || last.ID != next.ID || f.waits(cut) {
		t.Error("it went on twice")
	}
}

// Everything that can happen after the restart. What counts is the moment the turn would start.
func TestThreadWaitsForAPersonWhenSomethingChanged(t *testing.T) {
	f := newRestartFixture(t)
	f.online()
	for name, change := range map[string]func(th protocol.Thread, cut protocol.TurnRecord){
		"Stop": func(th protocol.Thread, _ protocol.TurnRecord) { _ = f.srv.coordinator.CancelTurn(f.ctx, th.ID) },
		"a Stop that only the turn knows of": func(_ protocol.Thread, cut protocol.TurnRecord) {
			f.exec(`UPDATE turns SET stop_asked = TRUE WHERE id = $1`, cut.ID)
		},
		"archived": func(th protocol.Thread, _ protocol.TurnRecord) {
			f.exec(`UPDATE threads SET archived = TRUE WHERE id = $1`, th.ID)
		},
		"a newer turn": func(th protocol.Thread, _ protocol.TurnRecord) {
			if _, err := f.store.StartThreadTurn(f.ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "hi", Status: protocol.TurnStatusCompleted}, nil, nil); err != nil {
				t.Error(err)
			}
		},
		"a message waits": func(th protocol.Thread, _ protocol.TurnRecord) {
			if _, err := f.store.EnqueueThreadMessage(f.ctx, protocol.QueuedMessage{ThreadID: th.ID, SenderUserID: f.creator.ID, Message: "next"}, th.WorkspaceID); err != nil {
				t.Error(err)
			}
		},
		"Retry": func(_ protocol.Thread, cut protocol.TurnRecord) { f.exec(`DELETE FROM turns WHERE id = $1`, cut.ID) },
		"another device": func(th protocol.Thread, _ protocol.TurnRecord) {
			f.exec(`UPDATE threads SET target_id = (SELECT id FROM execution_targets WHERE id <> $2 LIMIT 1) WHERE id = $1`, th.ID, th.TargetID)
		},
		"another agent program": func(th protocol.Thread, _ protocol.TurnRecord) {
			f.exec(`UPDATE threads SET harness = 'codex', harness_session_id = 'other' WHERE id = $1`, th.ID)
		},
		"its session is gone": func(th protocol.Thread, _ protocol.TurnRecord) {
			f.exec(`UPDATE threads SET harness_session_id = '' WHERE id = $1`, th.ID)
		},
		"another owner": func(th protocol.Thread, _ protocol.TurnRecord) {
			f.exec(`UPDATE threads SET created_by_user_id = $2, editor_user_ids = '{}' WHERE id = $1`, th.ID, f.editor.ID)
		},
		"3 hours later": func(th protocol.Thread, _ protocol.TurnRecord) {
			f.exec(`UPDATE turns_to_continue SET until = clock_timestamp() - INTERVAL '1 second' WHERE thread_id = $1`, th.ID)
		},
	} {
		t.Run(name, func(t *testing.T) {
			th := f.thread("workspace", false)
			cut := f.cut(th, f.creator.ID, nil)
			if !f.waits(cut) {
				t.Fatal("it was not going to go on: this proves nothing")
			}
			change(th, cut)
			// The check in the transaction alone, without the friendlier ones before it.
			_, err := f.store.StartThreadTurn(f.ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "x", UserID: f.creator.ID, Status: protocol.TurnStatusRunning,
				Source: &protocol.MessageSource{Kind: protocol.MessageSourceRestart, CutTurnID: cut.ID}}, nil, nil)
			if !errors.Is(err, db.ErrContinueOver) {
				t.Errorf("the transaction says %v", err)
			}
			f.round()
			if turns, err := f.store.ListTurns(f.ctx, th.ID); err != nil || f.waits(cut) || len(turns) > 0 && turns[len(turns)-1].Source != nil {
				t.Errorf("it still waits = %v, or went on: %+v, %v", f.waits(cut), turns, err)
			}
		})
	}
}

// Two planned stops. The first cut still waits for its device when newer work of the same person is cut too: it
// must not start in the name of the newer one, nor take its place away.
func TestAnEarlierCutNeverGoesOnForALaterOne(t *testing.T) {
	f := newRestartFixture(t)
	th := f.thread("workspace", true)
	first := f.cut(th, f.creator.ID, nil)
	f.round() // its device is away
	latest := f.cut(th, f.creator.ID, nil)
	f.online()
	if !f.waits(first) || !f.waits(latest) {
		t.Fatal("both were going to go on: else this proves nothing")
	}
	if err := f.srv.goOn(f.ctx, db.TurnToContinue{ThreadID: th.ID, TurnID: first.ID, UserID: f.creator.ID, TargetID: th.TargetID}); !errors.Is(err, db.ErrContinueOver) {
		t.Errorf("the earlier cut: %v", err)
	}
	if f.next(latest) != nil || !f.waits(latest) {
		t.Fatal("the earlier cut used up the newer one")
	}
	f.round()
	if next := f.next(latest); next == nil || next.Source.CutTurnID != latest.ID || f.waits(first) || f.waits(latest) {
		t.Errorf("went on with %+v, the first still waits = %v", next, f.waits(first))
	}
}

// Whoever wrote in a chat may have got an answer already, so such a turn waits for a person.
func TestTurnsThatAnswerAChatNeverGoOn(t *testing.T) {
	f := newRestartFixture(t)
	f.online()
	for _, via := range []string{"lark", "github"} {
		cut := f.cut(f.thread("workspace", true), f.creator.ID, &protocol.MessageSource{Kind: protocol.MessageSourceConnector, Via: via, ConversationID: "c1", ExternalMessageID: "m1"})
		if f.waits(cut) {
			t.Errorf("%s: it waits to go on", via)
		}
		if f.round(); f.next(cut) != nil {
			t.Errorf("%s: it went on", via)
		}
	}
}

// Going on is switched off for a start so short that the scheduler hardly leads: what waited stays with the
// person all the same.
func TestAShortStartWithTheSwitchOffCounts(t *testing.T) {
	f := newRestartFixture(t)
	f.online()
	cut := f.cut(f.thread("workspace", false), f.creator.ID, nil)
	ctx, stop := context.WithCancel(f.ctx)
	done := make(chan struct{})
	go func() { defer close(done); f.srv.ContinueCutTurns(ctx, false) }() // no scheduler here, so it never leads
	for deadline := time.Now().Add(3 * time.Second); f.waits(cut) && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	stop()
	<-done
	if f.round(); f.next(cut) != nil {
		t.Error("it went on after the switch was on again")
	}
}

// The person who left is never replaced by the one who takes the thread over.
func TestThreadNeverGoesOnAsSomeoneElse(t *testing.T) {
	f := newRestartFixture(t)
	f.online()
	room, err := f.store.CreateThread(f.ctx, protocol.Thread{WorkspaceID: f.teamWS.ID, TargetID: "tgt-" + f.teamWS.ID, CreatedByUserID: f.creator.ID, EditorUserIDs: []string{f.editor.ID},
		Visibility: "private", Title: "room", IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream, Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	crew, err := f.store.CreateThread(f.ctx, protocol.Thread{WorkspaceID: f.teamWS.ID, TargetID: room.TargetID, CreatedByUserID: f.editor.ID, EditorUserIDs: []string{f.creator.ID},
		Visibility: "private", Title: "crew", CaptainID: room.ID, Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	handedOver, left := f.cut(crew, f.editor.ID, nil), f.cut(f.thread("workspace", false), f.editor.ID, nil)
	if _, _, err := f.store.ChangeWorkstreamMembers(f.ctx, room, nil, f.editor.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.store.RemoveWorkspaceMember(f.ctx, f.teamWS.ID, f.editor.ID, f.creator.ID); err != nil {
		t.Fatal(err)
	}
	f.round()
	for _, cut := range []protocol.TurnRecord{handedOver, left} {
		if f.next(cut) != nil || f.waits(cut) {
			t.Errorf("went on = %v, still waits = %v", f.next(cut) != nil, f.waits(cut))
		}
	}
}

func TestThreadsGoOnAFewAtATimePeopleFirst(t *testing.T) {
	f := newRestartFixture(t)
	f.online()
	captain := f.cut(f.thread("workspace", true), f.creator.ID, nil)
	var people []protocol.TurnRecord
	for range 3 {
		people = append(people, f.cut(f.thread("workspace", false), f.creator.ID, nil))
	}
	went := func() (n int) {
		for _, cut := range people {
			if f.next(cut) != nil {
				n++
			}
		}
		return n
	}
	if _, err := f.srv.coordinator.HoldTurns(f.ctx, "test", 5); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = f.srv.coordinator.ResumeTurns(context.Background(), "test") })
	if f.round(); went() != 0 || !f.waits(people[0]) {
		t.Fatalf("%d went on while new turns are held", went())
	}
	if _, err := f.srv.coordinator.ResumeTurns(f.ctx, "test"); err != nil {
		t.Fatal(err)
	}
	if f.round(); went() != 2 || f.next(captain) != nil {
		t.Fatalf("after one round %d went on, the captain = %v", went(), f.next(captain) != nil)
	}
	if f.round(); went() != 3 || f.next(captain) == nil {
		t.Fatalf("after two rounds %d went on, the captain = %v", went(), f.next(captain) != nil)
	}
}

func TestThreadsThatNeverGoOnByThemselves(t *testing.T) {
	f := newRestartFixture(t)
	f.online()
	loop := f.thread("workspace", false)
	for i := range 4 {
		if cut := f.cut(loop, f.creator.ID, &protocol.MessageSource{Kind: protocol.MessageSourceRestart}); f.waits(cut) != (i < 2) {
			t.Errorf("cut %d in a row: waits = %v", i+1, f.waits(cut))
		}
	}
	f.exec(`UPDATE execution_targets SET kind = 'ssh' WHERE id = $1`, "tgt-"+f.teamWS.ID)
	if f.waits(f.cut(f.thread("workspace", false), f.creator.ID, nil)) {
		t.Error("an SSH host")
	}
	f.exec(`UPDATE execution_targets SET kind = 'local' WHERE id = $1`, "tgt-"+f.teamWS.ID)
	if f.waits(f.cut(f.thread("workspace", false), "", nil)) {
		t.Error("nobody knows who it acted as")
	}
	captain := f.thread("workspace", true)
	for f.srv.coordinator.CanAutoWakeCaptain(f.ctx, captain.ID) {
		f.srv.coordinator.CountAutoWake(captain.ID)
	}
	tired := f.cut(captain, f.creator.ID, nil)
	if f.round(); f.next(tired) != nil || f.waits(tired) {
		t.Error("a captain at its wake limit")
	}
	// Switched off: also what waited before stays with the person, for good.
	off := f.cut(f.thread("workspace", false), f.creator.ID, nil)
	if err := f.srv.continueCutTurns(f.ctx, false); err != nil {
		t.Fatal(err)
	}
	if f.round(); f.next(off) != nil || f.waits(off) {
		t.Error("switched off")
	}
	if !strings.HasPrefix(continueMessage, "[server restart]\n") {
		t.Error("the app knows the message by its first line")
	}
}
