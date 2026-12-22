package db_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func skipTestIssue(t *testing.T, store *db.DB, status protocol.IssueStatus) protocol.Issue {
	t.Helper()
	ctx := context.Background()
	iss, err := store.CreateIssue(ctx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, Title: "Skip an ask", Status: status})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteIssue(ctx, db.DefaultWorkspaceID, iss.ID) })
	return iss
}

func askStatus(t *testing.T, store *db.DB, id string) string {
	t.Helper()
	var status string
	if err := store.Pool().QueryRow(context.Background(), `SELECT status FROM issue_asks WHERE id = $1`, id).Scan(&status); err != nil {
		t.Fatal(err)
	}
	return status
}

// TON-358: giving up on an ask dismisses it, restores the status from before the ask and records it.
func TestSkipIssueAsk(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := context.Background()
	owner := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorUser, ID: db.DefaultUserID, Name: "Owner"})
	iss := skipTestIssue(t, store, protocol.IssueStatusInReview)
	asked, err := store.CreateIssueAsk(ctx, db.DefaultWorkspaceID, iss.ID, db.CreateIssueAskInput{Question: "Ship today?"})
	if err != nil {
		t.Fatal(err)
	}
	ask := asked.ActiveAsk.ID

	if _, err := store.AnswerIssueAsk(owner, db.DefaultWorkspaceID, iss.ID, db.AnswerIssueAskInput{AskID: ask, Answer: "Yes", Skipped: true}); !db.IsIssueAskValidationError(err) {
		t.Fatalf("an answer and a skip together = %v, want a validation error", err)
	}
	for _, stale := range []string{"", "other"} {
		if _, err := store.AnswerIssueAsk(owner, db.DefaultWorkspaceID, iss.ID, db.AnswerIssueAskInput{AskID: stale, Skipped: true}); !errors.Is(err, db.ErrAskConflict) {
			t.Fatalf("skip of ask %q = %v, want ErrAskConflict", stale, err)
		}
	}

	res, err := store.AnswerIssueAsk(owner, db.DefaultWorkspaceID, iss.ID, db.AnswerIssueAskInput{AskID: ask, Skipped: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Issue.Status != protocol.IssueStatusInReview || res.Issue.NeedsYou || res.Issue.ActiveAsk != nil {
		t.Fatalf("after skip: %+v", res.Issue)
	}
	if res.Ask.Status != protocol.IssueAskDismissed || res.Ask.Answer != "" || res.Ask.AnsweredByID != "" || askStatus(t, store, ask) != "dismissed" {
		t.Fatalf("skipped ask: %+v", res.Ask)
	}
	for _, filter := range []string{db.IssueEventFilterAll, db.IssueEventFilterComments} {
		evs, err := store.ListIssueEvents(ctx, iss.ID, filter, 50)
		if err != nil {
			t.Fatal(err)
		}
		got := eventsOfKind(evs, protocol.IssueEventSkipped)
		if len(got) != 1 || got[0].ActorID != db.DefaultUserID || got[0].Data["question"] != "Ship today?" || got[0].Data["askId"] != ask {
			t.Fatalf("%s: skipped events %+v", filter, got)
		}
		if len(eventsOfKind(evs, protocol.IssueEventAnswered)) != 0 {
			t.Fatalf("%s: a skip must not read as an answer", filter)
		}
	}
	if !db.IsValidIssueEventKind(protocol.IssueEventSkipped) {
		t.Fatal("skipped must be a known event kind")
	}
}

// A needs_you issue with no ask row (set by status or comment) can be given up on as well.
func TestSkipStatusOnlyRequest(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := context.Background()
	owner := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorUser, ID: db.DefaultUserID, Name: "Owner"})
	iss := skipTestIssue(t, store, protocol.IssueStatusInProgress)
	needsYou := protocol.IssueStatusNeedsYou
	if _, err := store.UpdateIssueFields(ctx, db.DefaultWorkspaceID, iss.ID, db.IssuePatch{Status: &needsYou}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddIssueComment(ctx, protocol.IssueComment{IssueID: iss.ID, AuthorKind: "bot", AuthorID: "captain", Body: "Please create the App"}); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetIssue(ctx, db.DefaultWorkspaceID, iss.ID)
	if err != nil || got.ActiveAsk == nil || !got.ActiveAsk.Legacy {
		t.Fatalf("status-only request: %+v %v", got.ActiveAsk, err)
	}
	res, err := store.AnswerIssueAsk(owner, db.DefaultWorkspaceID, iss.ID, db.AnswerIssueAskInput{AskID: got.ActiveAsk.ID, Skipped: true})
	if err != nil || res.Issue.Status != protocol.IssueStatusInProgress || res.Issue.ActiveAsk != nil ||
		res.Ask.Status != protocol.IssueAskDismissed || res.Ask.AskedByID != "captain" {
		t.Fatalf("skip status-only request: %+v %v", res, err)
	}
}

// A skip racing an answer has one winner; the loser is told the ask is gone and changes nothing.
func TestSkipRacingAnswerHasOneOutcome(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := context.Background()
	owner := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorUser, ID: db.DefaultUserID, Name: "Owner"})
	for round := 0; round < 12; round++ {
		iss := skipTestIssue(t, store, protocol.IssueStatusInReview)
		asked, err := store.CreateIssueAsk(ctx, db.DefaultWorkspaceID, iss.ID, db.CreateIssueAskInput{Question: "Go?"})
		if err != nil {
			t.Fatal(err)
		}
		ask := asked.ActiveAsk.ID
		inputs := []db.AnswerIssueAskInput{{AskID: ask, Skipped: true}, {AskID: ask, Answer: "Yes"}}
		errs := make([]error, len(inputs))
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i, in := range inputs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, errs[i] = store.AnswerIssueAsk(owner, db.DefaultWorkspaceID, iss.ID, in)
			}()
		}
		close(start)
		wg.Wait()

		winner := 0
		if errs[0] != nil {
			winner = 1
		}
		if errs[winner] != nil || !errors.Is(errs[1-winner], db.ErrNoPendingAsk) {
			t.Fatalf("round %d: skip = %v, answer = %v; want one success and one ErrNoPendingAsk", round, errs[0], errs[1])
		}
		evs, err := store.ListIssueEvents(ctx, iss.ID, db.IssueEventFilterAll, 50)
		if err != nil {
			t.Fatal(err)
		}
		skips, answers := len(eventsOfKind(evs, protocol.IssueEventSkipped)), len(eventsOfKind(evs, protocol.IssueEventAnswered))
		if skips != 1-winner || answers != winner || askStatus(t, store, ask) != []string{"dismissed", "answered"}[winner] {
			t.Fatalf("round %d: winner %d left %d skipped, %d answered, ask %s", round, winner, skips, answers, askStatus(t, store, ask))
		}
	}
}
