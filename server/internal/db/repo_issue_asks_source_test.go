package db_test

import (
	"context"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// askSourceIssue drives one issue the way agents without `ton issues ask` do: a comment, then needs_you.
type askSourceIssue struct {
	t     *testing.T
	store *db.DB
	id    string
}

var (
	askCaptain = db.IssueActor{Kind: protocol.IssueActorBot, ID: "captain-1", Name: "Atlas"}
	askCrew    = db.IssueActor{Kind: protocol.IssueActorThread, ID: "crew-1", Name: "Payments"}
	askOwner   = db.IssueActor{Kind: protocol.IssueActorUser, ID: db.DefaultUserID, Name: "Owner"}
)

func (i askSourceIssue) comment(by db.IssueActor, body string) {
	i.t.Helper()
	if _, err := i.store.AddIssueComment(context.Background(), protocol.IssueComment{
		IssueID: i.id, AuthorKind: string(by.Kind), AuthorID: by.ID, AuthorName: by.Name, Body: body,
	}); err != nil {
		i.t.Fatal(err)
	}
}

func (i askSourceIssue) status(by db.IssueActor, status protocol.IssueStatus) {
	i.t.Helper()
	ctx := db.WithIssueActor(context.Background(), by)
	if _, err := i.store.UpdateIssueFields(ctx, db.DefaultWorkspaceID, i.id, db.IssuePatch{Status: &status}); err != nil {
		i.t.Fatal(err)
	}
}

// shown is the ask the owner sees on the issue; Overview and the lists hydrate it the same way.
func (i askSourceIssue) shown() *protocol.IssueAsk {
	i.t.Helper()
	iss, err := i.store.GetIssue(context.Background(), db.DefaultWorkspaceID, i.id)
	if err != nil {
		i.t.Fatal(err)
	}
	return iss.ActiveAsk
}

// resolve answers (or skips, without an answer) the current request and returns what was resolved.
func (i askSourceIssue) resolve(answer string) protocol.IssueAsk {
	i.t.Helper()
	ctx := db.WithIssueActor(context.Background(), askOwner)
	iss, err := i.store.GetIssue(ctx, db.DefaultWorkspaceID, i.id)
	if err != nil {
		i.t.Fatal(err)
	}
	id := "legacy:" + iss.UpdatedAt
	if iss.ActiveAsk != nil {
		id = iss.ActiveAsk.ID
	}
	res, err := i.store.AnswerIssueAsk(ctx, db.DefaultWorkspaceID, i.id, db.AnswerIssueAskInput{AskID: id, Answer: answer, Skipped: answer == ""})
	if err != nil {
		i.t.Fatal(err)
	}
	return res.Ask
}

func (i askSourceIssue) wantShown(question string, by db.IssueActor) {
	i.t.Helper()
	ask := i.shown()
	if ask == nil || ask.Question != question || ask.AskedByID != by.ID || ask.AskedByKind != by.Kind {
		i.t.Fatalf("shown ask = %+v, want %q from %s", ask, question, by.ID)
	}
	if got := i.resolve(""); got.Question != question || got.AskedByID != by.ID || got.AskedByKind != by.Kind {
		i.t.Fatalf("resolved ask = %+v, want %q from %s", got, question, by.ID)
	}
}

// wantTitleOnly: no question to show, and nobody recorded as having asked one.
func (i askSourceIssue) wantTitleOnly() {
	i.t.Helper()
	if ask := i.shown(); ask != nil {
		i.t.Fatalf("a request without a new comment shows %+v, want no question", ask)
	}
	if got := i.resolve(""); got.Question != "Skip an ask" || got.AskedByID != "" || got.AskedByKind != "" {
		i.t.Fatalf("resolved ask = %+v, want the bare issue title", got)
	}
}

// A needs_you issue without an ask row shows the newest agent comment since it last left needs_you,
// else only its title: a resolved question never comes back (TON-361).
func TestCommentRequestShowsTheNewestCommentSinceTheLastOne(t *testing.T) {
	store := openIssuesTestStore(t)
	start := func(t *testing.T) askSourceIssue {
		return askSourceIssue{t: t, store: store, id: skipTestIssue(t, store, protocol.IssueStatusInProgress).ID}
	}
	for name, closeRequest := range map[string]func(askSourceIssue){
		"skipped":       func(i askSourceIssue) { i.resolve("") },
		"answered":      func(i askSourceIssue) { i.resolve("Yes") },
		"status change": func(i askSourceIssue) { i.status(askOwner, protocol.IssueStatusInProgress) },
		"owner comment": func(i askSourceIssue) { i.comment(askOwner, "Go ahead") },
	} {
		t.Run(name, func(t *testing.T) {
			i := start(t)
			i.comment(askCaptain, "Use R2 for staging?")
			i.status(askCaptain, protocol.IssueStatusNeedsYou)
			closeRequest(i)
			for _, by := range []db.IssueActor{askCrew, askOwner} {
				i.status(by, protocol.IssueStatusNeedsYou)
				i.wantTitleOnly()
			}
			i.comment(askCrew, "Rename the bucket?")
			i.status(askCrew, protocol.IssueStatusNeedsYou)
			i.wantShown("Rename the bucket?", askCrew)
		})
	}

	t.Run("two agents in one window show the newest, and neither returns", func(t *testing.T) {
		i := start(t)
		i.comment(askCrew, "Which region?")
		i.status(askCrew, protocol.IssueStatusNeedsYou)
		i.comment(askCaptain, "Which language?")
		i.wantShown("Which language?", askCaptain)
		i.status(askOwner, protocol.IssueStatusNeedsYou)
		i.wantTitleOnly()
	})
	t.Run("a structured ask closes the comments before its answer", func(t *testing.T) {
		i := start(t)
		i.comment(askCaptain, "Use R2 for staging?")
		if _, err := store.CreateIssueAsk(db.WithIssueActor(context.Background(), askCaptain), db.DefaultWorkspaceID, i.id, db.CreateIssueAskInput{Question: "Use R2?"}); err != nil {
			t.Fatal(err)
		}
		i.resolve("")
		i.status(askCrew, protocol.IssueStatusNeedsYou)
		i.wantTitleOnly()
	})
	t.Run("the same words asked again are a new question", func(t *testing.T) {
		i := start(t)
		var last string
		for range 2 {
			i.comment(askCrew, "Rename the bucket?")
			i.status(askCrew, protocol.IssueStatusNeedsYou)
			ask := i.shown()
			if ask == nil || ask.ID == last {
				t.Fatalf("shown ask = %+v, want a new revision after %q", ask, last)
			}
			last = ask.ID
			i.wantShown("Rename the bucket?", askCrew)
		}
	})
}
