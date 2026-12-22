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

func TestCommentRequestNeverReusesAResolvedAsk(t *testing.T) {
	store := openIssuesTestStore(t)
	start := func(t *testing.T) askSourceIssue {
		return askSourceIssue{t: t, store: store, id: skipTestIssue(t, store, protocol.IssueStatusInProgress).ID}
	}
	captainAsks := func(i askSourceIssue) {
		i.comment(askCaptain, "Use R2 for staging?")
		i.status(askCaptain, protocol.IssueStatusNeedsYou)
	}

	// Every way a request can close: none of them may bring the captain's question back.
	for name, closeRequest := range map[string]func(askSourceIssue){
		"skipped":       func(i askSourceIssue) { i.resolve("") },
		"answered":      func(i askSourceIssue) { i.resolve("Yes") },
		"status change": func(i askSourceIssue) { i.status(askOwner, protocol.IssueStatusInProgress) },
		"owner comment": func(i askSourceIssue) { i.comment(askOwner, "Go ahead") },
	} {
		t.Run(name+", then a crew comment asks", func(t *testing.T) {
			i := start(t)
			captainAsks(i)
			closeRequest(i)
			i.comment(askCrew, "Rename the bucket?")
			i.status(askCrew, protocol.IssueStatusNeedsYou)
			i.wantShown("Rename the bucket?", askCrew)
		})
		t.Run(name+", then only the status asks", func(t *testing.T) {
			i := start(t)
			captainAsks(i)
			closeRequest(i)
			i.status(askCrew, protocol.IssueStatusNeedsYou)
			if ask := i.shown(); ask != nil {
				t.Fatalf("a request without a comment shows %+v, want no question", ask)
			}
			if got := i.resolve(""); got.Question != "Skip an ask" || got.AskedByID != askCrew.ID || got.AskedByKind != askCrew.Kind {
				t.Fatalf("resolved ask = %+v, want the issue title from the crew", got)
			}
		})
	}

	t.Run("a structured ask resolved after the comment closes both", func(t *testing.T) {
		i := start(t)
		i.comment(askCaptain, "Use R2 for staging?")
		if _, err := store.CreateIssueAsk(db.WithIssueActor(context.Background(), askCaptain), db.DefaultWorkspaceID, i.id, db.CreateIssueAskInput{Question: "Use R2?"}); err != nil {
			t.Fatal(err)
		}
		i.resolve("")
		i.comment(askCrew, "Rename the bucket?")
		i.status(askCrew, protocol.IssueStatusNeedsYou)
		i.wantShown("Rename the bucket?", askCrew)
	})
}

func TestCommentRequestFollowsWhoAsked(t *testing.T) {
	store := openIssuesTestStore(t)
	start := func(t *testing.T) askSourceIssue {
		return askSourceIssue{t: t, store: store, id: skipTestIssue(t, store, protocol.IssueStatusInProgress).ID}
	}
	t.Run("the crew's request beats an older captain note", func(t *testing.T) {
		i := start(t)
		i.comment(askCaptain, "Started on this.")
		i.comment(askCrew, "Rename the bucket?")
		i.status(askCrew, protocol.IssueStatusNeedsYou)
		i.wantShown("Rename the bucket?", askCrew)
	})
	t.Run("the captain's reply to a skip is not the crew's question", func(t *testing.T) {
		i := start(t)
		i.comment(askCaptain, "Use R2 for staging?")
		i.status(askCaptain, protocol.IssueStatusNeedsYou)
		i.resolve("")
		i.comment(askCrew, "Rename the bucket?")
		i.comment(askCaptain, "Going with R2.")
		i.status(askCrew, protocol.IssueStatusNeedsYou)
		i.wantShown("Rename the bucket?", askCrew)
	})
	t.Run("a question posted while another was open survives the skip of that one", func(t *testing.T) {
		for name, structured := range map[string]bool{"comment": false, "structured ask": true} {
			i := start(t)
			i.comment(askCaptain, "Use R2 for staging?")
			if structured {
				if _, err := store.CreateIssueAsk(db.WithIssueActor(context.Background(), askCaptain), db.DefaultWorkspaceID, i.id, db.CreateIssueAskInput{Question: "Use R2?"}); err != nil {
					t.Fatal(name, err)
				}
			} else {
				i.status(askCaptain, protocol.IssueStatusNeedsYou)
			}
			i.comment(askCrew, "Rename the bucket?")
			i.resolve("")
			i.status(askCrew, protocol.IssueStatusNeedsYou)
			i.wantShown("Rename the bucket?", askCrew)
			// It is resolved now too: asking again without a comment has no question to show.
			i.status(askCrew, protocol.IssueStatusNeedsYou)
			if ask := i.shown(); ask != nil {
				t.Fatalf("%s: a skipped question came back: %+v", name, ask)
			}
		}
	})
	t.Run("the same words asked again are a new question", func(t *testing.T) {
		i := start(t)
		i.comment(askCrew, "Rename the bucket?")
		i.status(askCrew, protocol.IssueStatusNeedsYou)
		first := i.shown()
		i.resolve("")
		i.comment(askCrew, "Rename the bucket?")
		i.status(askCrew, protocol.IssueStatusNeedsYou)
		if again := i.shown(); again == nil || again.ID == first.ID {
			t.Fatalf("asked again = %+v, want a new revision of %s", again, first.ID)
		}
		i.wantShown("Rename the bucket?", askCrew)
	})
	t.Run("a crew progress note does not replace the captain's open question", func(t *testing.T) {
		i := start(t)
		i.comment(askCaptain, "Use R2 for staging?")
		i.status(askCaptain, protocol.IssueStatusNeedsYou)
		i.comment(askCrew, "Tests are green.")
		i.wantShown("Use R2 for staging?", askCaptain)
	})
	t.Run("a person's status change points at the newest agent comment", func(t *testing.T) {
		i := start(t)
		i.comment(askCaptain, "Started on this.")
		i.comment(askCrew, "Rename the bucket?")
		i.status(askOwner, protocol.IssueStatusNeedsYou)
		i.wantShown("Rename the bucket?", askCrew)
	})
}
