package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// What a person writes reaches a crew that works at once: a comment or an answer on whichever issue, and "stop" also when a job of
// the captain waits already (TON-638).
func TestAPersonReachesAWorkingCrewAtOnce(t *testing.T) {
	f := newCrewDispatch(t)
	ctx := t.Context()
	a, b := f.issue("Check export", protocol.IssueStatusInProgress), f.issue("Pick theme", protocol.IssueStatusNeedsYou)
	if rec := f.tell("Recheck", dispatchIssue(a.Code)); rec.Code != http.StatusCreated {
		t.Fatalf("tell: %d %s", rec.Code, rec.Body)
	}
	running := f.next(f.crew)
	joined := func(when string, want ...string) {
		t.Helper()
		added, err := f.store.AddedMessages(ctx, f.crew.ID, running.TurnID)
		if err != nil || len(added) != len(want) {
			t.Fatalf("%s: %d messages joined the turn, want %d (%v)", when, len(added), len(want), err)
		}
		for i, text := range want {
			if !strings.Contains(added[i].Text, text) {
				t.Errorf("%s: message %d is %q, want %q", when, i, added[i].Text, text)
			}
		}
	}
	comment := func(iss protocol.Issue, text string) {
		t.Helper()
		if err := f.coord.NotifyIssueComment(ctx, f.crew.ID, iss, protocol.IssueComment{AuthorKind: string(protocol.IssueActorUser), Body: text}, db.DefaultUserID); err != nil {
			t.Fatal(err)
		}
	}
	comment(a, "msg-same")
	comment(b, "msg-other")
	if err := f.coord.NotifyIssueAskAnswers(ctx, f.crew.ID, []turn.ResolvedIssueAsk{{Issue: b}}, "Reviewer", db.DefaultUserID); err != nil {
		t.Fatal(err)
	}
	joined("nothing waits", "msg-same", "msg-other", b.Code)

	for _, atts := range [][]protocol.TurnAttachment{{dispatchIssue(b.Code)}, nil} { // the captain's next job, and more of its words
		if rec := f.tell("Later", atts...); rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"queued":`) {
			t.Fatalf("it has to wait: %d %s", rec.Code, rec.Body)
		}
	}
	comment(a, "msg-behind-a-job")
	if res, err := f.coord.SendOrSteer(ctx, f.crew.ID, turn.StartTurnInput{Message: "stop", UserID: db.DefaultUserID}); err != nil || res.Steer == nil {
		t.Fatalf("a person's message behind the job: %+v, %v", res, err)
	}
	joined("a job waits", "msg-same", "msg-other", b.Code, "msg-behind-a-job", "stop")
	if turns, err := f.store.ListTurns(ctx, f.crew.ID); err != nil || len(turns) != 1 {
		t.Errorf("%d turns, %v", len(turns), err)
	}
	f.runner.release <- struct{}{}
	f.checkLaunch(f.next(f.crew), b.Code, "", "") // the job kept its place
}

// A dispatch was accepted and waits. When it can't start a turn then, it is kept for the next one.
func TestAnAcceptedDispatchIsNeverLost(t *testing.T) {
	for name, tc := range map[string]struct {
		block func(*turn.Coordinator)
		note  string
	}{
		"the model needs a person": {func(c *turn.Coordinator) {
			c.SetRouteNeedsPerson(func(context.Context, string, string, string, string) bool { return true })
		}, turn.UnconfirmedNote},
		"the computer refuses its sender": {func(c *turn.Coordinator) {
			c.SetSenderDeviceCheck(func(context.Context, protocol.Thread, string) bool { return false })
		}, turn.NotStartedNote},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCrewDispatch(t)
			ctx := t.Context()
			a := f.issue("Check export", protocol.IssueStatusInProgress)
			if rec := f.tell("First", dispatchIssue(a.Code)); rec.Code != http.StatusCreated {
				t.Fatalf("tell: %d %s", rec.Code, rec.Body)
			}
			f.next(f.crew)
			if rec := f.tell("msg-later", dispatchIssue(a.Code)); rec.Code != http.StatusAccepted {
				t.Fatalf("it has to wait: %d %s", rec.Code, rec.Body)
			}
			tc.block(f.coord)
			f.finish(f.crew)
			f.coord.DrainThreadQueue(ctx, f.crew.ID)
			if turns, err := f.store.ListTurns(ctx, f.crew.ID); err != nil || len(turns) != 1 {
				t.Errorf("%d turns, %v", len(turns), err)
			}
			if q, err := f.store.ListThreadQueuedMessages(ctx, f.crew.ID); err != nil || len(q) != 0 {
				t.Errorf("still in the queue: %+v, %v", q, err)
			}
			var text, issue string
			if err := f.store.Pool().QueryRow(ctx, `SELECT message, source->>'issueCode' FROM thread_notes WHERE thread_id = $1 AND read_at IS NULL`, f.crew.ID).Scan(&text, &issue); err != nil {
				t.Fatalf("the message is lost: %v", err)
			}
			if !strings.Contains(text, "msg-later") || !strings.HasSuffix(text, tc.note) || issue != a.Code {
				t.Errorf("kept %q for issue %q", text, issue)
			}
		})
	}
}

// A message that names no issue is about the only one that is still open.
func TestAPlainMessageTakesTheOnlyOpenIssue(t *testing.T) {
	f := newCrewDispatch(t)
	done, dropped := f.issue("Done", protocol.IssueStatusDone), f.issue("Dropped", protocol.IssueStatusCancelled)
	says := func(want string) {
		t.Helper()
		if rec := f.tell("Go on"); rec.Code != http.StatusCreated {
			t.Fatalf("tell: %d %s", rec.Code, rec.Body)
		}
		f.checkLaunch(f.next(f.crew), want, "", "")
		f.finish(f.crew)
		f.next(f.captain)
		f.finish(f.captain)
	}
	says("") // two finished ones: nobody knows which
	open := f.issue("Open", protocol.IssueStatusNeedsYou)
	says(open.Code)
	f.issue("Open too", protocol.IssueStatusTodo)
	says("")
	if rec := f.tell("Once more", dispatchIssue(done.Code)); rec.Code != http.StatusCreated {
		t.Fatalf("tell: %d %s", rec.Code, rec.Body)
	}
	f.checkLaunch(f.next(f.crew), done.Code, "", "") // named, so it counts although it is finished
	_ = dropped
}

// The server before migration 155 recorded no issue. Such a turn that goes on after the restart chooses like a new one with its
// message, and one that is known to have none stays without.
func TestATurnOfTheOlderServerFindsItsIssue(t *testing.T) {
	f := newRestartFixture(t)
	f.online()
	lead := f.thread("workspace", true)
	crew := f.thread("workspace", false)
	crew.CaptainID = lead.ID
	if _, err := f.store.UpdateThread(f.ctx, crew); err != nil {
		t.Fatal(err)
	}
	issue := func(title string) protocol.Issue {
		t.Helper()
		iss, err := f.store.CreateIssue(f.ctx, protocol.Issue{WorkspaceID: f.teamWS.ID, CaptainID: lead.ID, AssignedThreadID: crew.ID, Title: title})
		if err != nil {
			t.Fatal(err)
		}
		return iss
	}
	goesOn := func(name, recorded string, prepare func(cut protocol.TurnRecord), want string) {
		t.Helper()
		cut := f.cut(crew, f.editor.ID, nil)
		f.exec(`UPDATE turns SET crew_issue_id = NULLIF($2, 'nothing') WHERE id = $1`, cut.ID, recorded)
		if prepare != nil {
			prepare(cut)
		}
		if err := f.srv.goOn(f.ctx, db.TurnToContinue{ThreadID: crew.ID, TurnID: cut.ID, UserID: f.editor.ID, TargetID: crew.TargetID}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		next := f.next(cut)
		if next == nil {
			t.Fatalf("%s: it did not go on", name)
		}
		var got *string
		if err := f.store.Pool().QueryRow(f.ctx, `SELECT crew_issue_id FROM turns WHERE id = $1`, next.ID).Scan(&got); err != nil || got == nil || *got != want {
			t.Errorf("%s: issue %v, want %q (%v)", name, got, want, err)
		}
		// The end of the older turn is told with the same issue.
		if iss, err := f.store.CrewTurnIssue(db.WithIssueViewer(f.ctx, f.creator.ID, lead.ID), crew.ID, cut.ID); recorded == "nothing" && iss.ID != want || want != "" && err != nil {
			t.Errorf("%s: its own update names %q, want %q (%v)", name, iss.ID, want, err)
		}
		if err := f.srv.coordinator.CancelTurn(f.ctx, crew.ID); err != nil {
			t.Fatal(err)
		}
		if err := f.srv.coordinator.WaitThreadIdle(f.ctx, crew.ID); err != nil {
			t.Fatal(err)
		}
	}
	a := issue("Check export")
	goesOn("the only issue", "nothing", nil, a.ID)
	goesOn("known to have none", "", nil, "")
	b := issue("Pick theme")
	goesOn("two issues, a plain message", "nothing", nil, "")
	goesOn("recorded", b.ID, nil, b.ID)
	named := func(id, code string) {
		f.exec(`UPDATE turns SET source = jsonb_build_object('kind', 'thread', 'relation', 'captain', 'threadId', $2::text, 'issueCode', $3::text) WHERE id = $1`, id, lead.ID, code)
	}
	goesOn("two issues, one was named", "nothing", func(cut protocol.TurnRecord) { named(cut.ID, a.Code) }, a.ID)
	goesOn("it went on once before", "nothing", func(cut protocol.TurnRecord) {
		first, err := f.store.CreateTurn(f.ctx, protocol.TurnRecord{ThreadID: crew.ID, UserMessage: "first", Status: protocol.TurnStatusCancelled})
		if err != nil {
			t.Fatal(err)
		}
		named(first.ID, b.Code)
		f.exec(`UPDATE turns SET crew_issue_id = NULL WHERE id = $1`, first.ID)
		f.exec(`UPDATE turns SET source = jsonb_build_object('kind', 'restart', 'cutTurnId', $2::text) WHERE id = $1`, cut.ID, first.ID)
		f.exec(`UPDATE threads SET last_turn_id = $2 WHERE id = $1`, crew.ID, cut.ID)
	}, b.ID)
}

// Retry of a failed turn from before the update: at once, and from the queue while it waits for credits.
func TestRetryOfATurnOfTheOlderServer(t *testing.T) {
	for name, waits := range map[string]bool{"at once": false, "after a pause": true} {
		t.Run(name, func(t *testing.T) {
			f := newCrewDispatch(t)
			ctx := t.Context()
			a := f.issue("Check export", protocol.IssueStatusInProgress)
			old, err := f.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: f.crew.ID, UserID: db.DefaultUserID, Status: protocol.TurnStatusFailed, UserMessage: "Check"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.store.Pool().Exec(ctx, `UPDATE turns SET crew_issue_id = NULL WHERE id = $1`, old.ID); err != nil {
				t.Fatal(err)
			}
			paused := waits
			f.coord.SetWorkPause(func(context.Context, turn.PausedWork) (*protocol.WorkPause, bool, error) {
				if paused {
					return &protocol.WorkPause{Code: "out_of_credits"}, false, nil
				}
				return nil, true, nil
			})
			if _, err := f.coord.EditTurn(ctx, f.crew.ID, old.ID, old.UserMessage, turn.StartTurnInput{UserID: db.DefaultUserID}); err != nil {
				t.Fatal(err)
			}
			if waits {
				paused = false
				f.coord.DrainThreadQueue(ctx, f.crew.ID)
			}
			f.checkLaunch(f.next(f.crew), a.Code, "", "")
		})
	}
}
