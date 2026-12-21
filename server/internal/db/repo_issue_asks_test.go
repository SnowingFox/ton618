package db_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestIssueAsksLifecycleAndPreviousStatus(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:6]

	bot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Title:       "OpsBot " + suffix,
		Harness:     protocol.HarnessClaudeCode,
		IsCaptain:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), bot.ID) })

	iss, err := store.CreateIssue(ctx, protocol.Issue{
		WorkspaceID: db.DefaultWorkspaceID,
		CaptainID:   bot.ID,
		Title:       "Storage providers " + suffix,
		Status:      protocol.IssueStatusInReview,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, iss.ID) })

	botCtx := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorBot, ID: bot.ID, Name: bot.Title})
	userCtx := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorUser, ID: db.DefaultUserID, Name: "Owner"})

	// 1. Validation errors
	allowFalse := false
	for _, bad := range []db.CreateIssueAskInput{
		{Question: "   "},
		{Question: "Pick one", Options: []protocol.IssueAskOption{{Label: "A"}, {Label: "B"}, {Label: "C"}, {Label: "D"}, {Label: "E"}}},
		{Question: "Pick one", Options: []protocol.IssueAskOption{{Label: "A"}, {Label: "a"}}},
		{Question: "Pick one", Options: []protocol.IssueAskOption{{Label: "  "}}},
		{Question: "No way to answer", AllowOther: &allowFalse},
	} {
		if _, err := store.CreateIssueAsk(botCtx, db.DefaultWorkspaceID, iss.ID, bad); !db.IsIssueAskValidationError(err) {
			t.Fatalf("expected validation error for %+v, got %v", bad, err)
		}
	}

	// 2. Ask #1 on an in_review issue sets needs_you and stores previous_status=in_review.
	asked1, err := store.CreateIssueAsk(botCtx, db.DefaultWorkspaceID, iss.Code, db.CreateIssueAskInput{
		Question: "Which storage backend should staging use?",
		Context:  "MinIO passes locally; R2 needs an S3 API token.",
		Options: []protocol.IssueAskOption{
			{Label: "Cloudflare R2", Description: "Use the real R2 bucket"},
			{Label: "Local disk"},
		},
		For: "Owner",
	})
	if err != nil {
		t.Fatalf("CreateIssueAsk #1: %v", err)
	}
	if asked1.Status != protocol.IssueStatusNeedsYou || !asked1.NeedsYou {
		t.Fatalf("expected needs_you after ask, got status=%q needsYou=%v", asked1.Status, asked1.NeedsYou)
	}
	if asked1.ActiveAsk == nil || asked1.ActiveAsk.PreviousStatus != protocol.IssueStatusInReview ||
		asked1.ActiveAsk.Question != "Which storage backend should staging use?" ||
		len(asked1.ActiveAsk.Options) != 2 || asked1.ActiveAsk.For != "Owner" ||
		asked1.ActiveAsk.AskedByID != bot.ID || asked1.ActiveAsk.AskedByKind != protocol.IssueActorBot ||
		!asked1.ActiveAsk.AllowOther || asked1.ActiveAsk.Legacy {
		t.Fatalf("unexpected activeAsk #1: %+v", asked1.ActiveAsk)
	}
	ask1ID := asked1.ActiveAsk.ID

	// 3. Ask #2 supersedes ask #1 while keeping previous_status=in_review (never needs_you).
	asked2, err := store.CreateIssueAsk(botCtx, db.DefaultWorkspaceID, iss.ID, db.CreateIssueAskInput{
		Question: "Create an R2 token and save it to ~/.ton618/r2.env?",
		Options:  []protocol.IssueAskOption{{Label: "Done, saved it"}, {Label: "Skip live R2 test"}},
	})
	if err != nil {
		t.Fatalf("CreateIssueAsk #2: %v", err)
	}
	if asked2.ActiveAsk == nil || asked2.ActiveAsk.ID == ask1ID || asked2.ActiveAsk.PreviousStatus != protocol.IssueStatusInReview {
		t.Fatalf("superseded ask must preserve previous_status=in_review: %+v", asked2.ActiveAsk)
	}

	// ListIssues hydrates ActiveAsk on the list row too (for Needs you lists).
	listed, err := store.ListIssues(ctx, db.IssueFilter{WorkspaceID: db.DefaultWorkspaceID, CaptainID: bot.ID, Status: "needs_you"})
	if err != nil || len(listed) != 1 || listed[0].ActiveAsk == nil || listed[0].ActiveAsk.ID != asked2.ActiveAsk.ID {
		t.Fatalf("ListIssues did not hydrate activeAsk: %+v err=%v", listed, err)
	}

	// Stale askId gets ErrAskConflict.
	if _, err := store.AnswerIssueAsk(userCtx, db.DefaultWorkspaceID, iss.ID, db.AnswerIssueAskInput{AskID: ask1ID, Answer: "Done"}); !errors.Is(err, db.ErrAskConflict) {
		t.Fatalf("stale askId error = %v, want ErrAskConflict", err)
	}

	// 4. Answer ask #2: clears needs_you back to in_review, clears ActiveAsk, writes answered + status_changed events.
	res, err := store.AnswerIssueAsk(userCtx, db.DefaultWorkspaceID, iss.Code, db.AnswerIssueAskInput{
		AskID:  asked2.ActiveAsk.ID,
		Answer: "Done, saved it",
	})
	if err != nil {
		t.Fatalf("AnswerIssueAsk: %v", err)
	}
	if res.Issue.Status != protocol.IssueStatusInReview || res.Issue.NeedsYou || res.Issue.ActiveAsk != nil {
		t.Fatalf("after answer: status=%q needsYou=%v activeAsk=%+v", res.Issue.Status, res.Issue.NeedsYou, res.Issue.ActiveAsk)
	}
	if res.Ask.Answer != "Done, saved it" || res.Ask.AskedByID != bot.ID || res.Ask.Status != protocol.IssueAskAnswered {
		t.Fatalf("unexpected resolved ask: %+v", res.Ask)
	}

	// Double-answering returns ErrNoPendingAsk.
	if _, err := store.AnswerIssueAsk(userCtx, db.DefaultWorkspaceID, iss.ID, db.AnswerIssueAskInput{Answer: "again"}); !errors.Is(err, db.ErrNoPendingAsk) {
		t.Fatalf("double answer error = %v, want ErrNoPendingAsk", err)
	}

	// Events include asked + answered + status_changed, and filter=comments includes answered.
	evs, err := store.ListIssueEvents(ctx, iss.ID, db.IssueEventFilterAll, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(eventsOfKind(evs, protocol.IssueEventAsked)) != 2 {
		t.Fatalf("expected 2 asked events, got %+v", evs)
	}
	answeredEvs := eventsOfKind(evs, protocol.IssueEventAnswered)
	if len(answeredEvs) != 1 || answeredEvs[0].Data["answer"] != "Done, saved it" || answeredEvs[0].Data["question"] != asked2.ActiveAsk.Question {
		t.Fatalf("unexpected answered event: %+v", answeredEvs)
	}
	commentFilterEvs, err := store.ListIssueEvents(ctx, iss.ID, db.IssueEventFilterComments, 50)
	if err != nil || len(eventsOfKind(commentFilterEvs, protocol.IssueEventAnswered)) != 1 {
		t.Fatalf("filter=comments should include answered event: %+v err=%v", commentFilterEvs, err)
	}
}

func TestIssueAsksLegacyNeedsYouFallbackAndDismissal(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:6]

	bot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Title:       "Cap " + suffix,
		Harness:     protocol.HarnessClaudeCode,
		IsCaptain:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), bot.ID) })

	crew, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		CaptainID:   bot.ID,
		Title:       "Crew " + suffix,
		Harness:     protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), crew.ID) })

	// Legacy issue already in needs_you without any issue_asks row.
	legacy, err := store.CreateIssue(ctx, protocol.Issue{
		WorkspaceID:      db.DefaultWorkspaceID,
		CaptainID:        bot.ID,
		AssignedThreadID: crew.ID,
		Title:            "Legacy R2 " + suffix,
		Status:           protocol.IssueStatusNeedsYou,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, legacy.ID) })

	// Crew comment + newer captain comment: captain comment is preferred as the question.
	if _, err := store.AddIssueComment(ctx, protocol.IssueComment{
		IssueID: legacy.ID, AuthorKind: "thread", AuthorID: crew.ID, AuthorName: crew.Title,
		Body: "Crew note before captain summary",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddIssueComment(ctx, protocol.IssueComment{
		IssueID: legacy.ID, AuthorKind: "bot", AuthorID: bot.ID, AuthorName: bot.Title,
		Body: "Create an R2 API token for live test?\n\nMeanwhile S3 conformance passes locally on MinIO.",
	}); err != nil {
		t.Fatal(err)
	}

	got, err := store.GetIssue(ctx, db.DefaultWorkspaceID, legacy.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ActiveAsk == nil || !got.ActiveAsk.Legacy ||
		got.ActiveAsk.Question != "Create an R2 API token for live test?" ||
		got.ActiveAsk.Context != "Meanwhile S3 conformance passes locally on MinIO." ||
		got.ActiveAsk.AskedByID != bot.ID {
		t.Fatalf("unexpected legacy activeAsk: %+v", got.ActiveAsk)
	}

	// Answering the legacy issue works and restores in_progress (since it has an assigned thread).
	userCtx := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorUser, ID: db.DefaultUserID, Name: "Owner"})
	res, err := store.AnswerIssueAsk(userCtx, db.DefaultWorkspaceID, legacy.ID, db.AnswerIssueAskInput{AskID: got.ActiveAsk.ID, Answer: "Skip live R2 for now"})
	if err != nil {
		t.Fatalf("AnswerIssueAsk legacy: %v", err)
	}
	if res.Issue.Status != protocol.IssueStatusInProgress || res.Issue.ActiveAsk != nil || !res.Ask.Legacy {
		t.Fatalf("unexpected legacy answer result: issue=%+v ask=%+v", res.Issue, res.Ask)
	}

	// Manual status PATCH away from needs_you dismisses any pending ask cleanly.
	botCtx := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorBot, ID: bot.ID, Name: bot.Title})
	if _, err := store.CreateIssueAsk(botCtx, db.DefaultWorkspaceID, legacy.ID, db.CreateIssueAskInput{
		Question: "Deploy now?",
		Options:  []protocol.IssueAskOption{{Label: "Yes"}},
	}); err != nil {
		t.Fatal(err)
	}
	done := protocol.IssueStatusDone
	patched, err := store.UpdateIssueFields(userCtx, db.DefaultWorkspaceID, legacy.ID, db.IssuePatch{Status: &done})
	if err != nil {
		t.Fatal(err)
	}
	if patched.Status != protocol.IssueStatusDone || patched.ActiveAsk != nil {
		t.Fatalf("manual status change must dismiss pending ask: %+v", patched)
	}
}

func TestIssueAsksTitleOnlyRevision(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := db.WithIssueActor(context.Background(), db.IssueActor{Kind: protocol.IssueActorUser, ID: db.DefaultUserID})
	iss, err := store.CreateIssue(ctx, protocol.Issue{
		WorkspaceID: db.DefaultWorkspaceID, Title: "Review changes", Status: protocol.IssueStatusNeedsYou,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteIssue(ctx, db.DefaultWorkspaceID, iss.ID) })
	got, err := store.GetIssue(ctx, db.DefaultWorkspaceID, iss.ID)
	if err != nil || got.ActiveAsk != nil {
		t.Fatalf("expected title-only request: %+v, %v", got.ActiveAsk, err)
	}
	answer, err := store.AnswerIssueAsk(ctx, db.DefaultWorkspaceID, iss.ID, db.AnswerIssueAskInput{
		AskID: "legacy:" + got.UpdatedAt, Answer: "Proceed",
	})
	if err != nil || answer.Ask.Question != iss.Title || answer.Issue.Status == protocol.IssueStatusNeedsYou {
		t.Fatalf("title-only answer: %+v, %v", answer.Ask, err)
	}
}

func TestIssueAsksLegacyRevision(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := context.Background()
	iss, err := store.CreateIssue(ctx, protocol.Issue{
		WorkspaceID: db.DefaultWorkspaceID, Title: "Review", Status: protocol.IssueStatusNeedsYou,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteIssue(ctx, db.DefaultWorkspaceID, iss.ID) })
	user := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorUser, ID: db.DefaultUserID})
	add := func(text string) string {
		t.Helper()
		if _, err := store.AddIssueComment(ctx, protocol.IssueComment{
			IssueID: iss.ID, AuthorKind: "bot", AuthorID: "captain", Body: text,
		}); err != nil {
			t.Fatal(err)
		}
		got, err := store.GetIssue(ctx, db.DefaultWorkspaceID, iss.ID)
		if err != nil || got.ActiveAsk == nil || !got.ActiveAsk.Legacy || got.ActiveAsk.ID == "" {
			t.Fatalf("legacy ask not hydrated: %+v, %v", got, err)
		}
		return got.ActiveAsk.ID
	}
	original := add("Proceed?")
	replacement := add("Proceed?")
	if original == replacement {
		t.Fatal("distinct comments shared a revision")
	}
	for _, stale := range []string{"", "legacy:" + iss.UpdatedAt, original} {
		if _, err := store.AnswerIssueAsk(user, db.DefaultWorkspaceID, iss.ID, db.AnswerIssueAskInput{
			AskID: stale, Answer: "Yes",
		}); !errors.Is(err, db.ErrAskConflict) {
			t.Fatalf("stale revision %q returned %v", stale, err)
		}
	}
	if _, err := store.AnswerIssueAsk(user, db.DefaultWorkspaceID, iss.ID, db.AnswerIssueAskInput{
		AskID: replacement, Answer: "No",
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCaptainCrewGateIDs(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := context.Background()
	create := func(captain string) protocol.Thread {
		t.Helper()
		thread, err := store.CreateThread(ctx, protocol.Thread{
			WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "Review",
			Harness: protocol.HarnessClaudeCode, IsCaptain: captain == "", CaptainID: captain,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.DeleteThread(ctx, thread.ID) })
		return thread
	}
	captain := create("")
	crew := create(captain.ID)
	turn, err := store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID: crew.ID, UserID: db.DefaultUserID, Harness: protocol.HarnessClaudeCode,
		UserMessage: "Check", Status: protocol.TurnStatusRunning,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateThreadStatus(ctx, crew.ID, protocol.ThreadStatusAwaitingApproval); err != nil {
		t.Fatal(err)
	}
	block := protocol.ChatBlock{ID: uuid.NewString(), ThreadID: crew.ID, TurnID: turn.ID, Kind: protocol.BlockKindApproval, Seq: 1}
	for _, id := range []string{"first", "second", ""} {
		block.ApprovalID, block.Status = id, "pending"
		if id == "" {
			block.Status = "approved"
		}
		if _, err := store.UpsertBlock(ctx, block); err != nil {
			t.Fatal(err)
		}
		rows, err := store.ListThreads(ctx, db.ThreadFilter{CaptainID: captain.ID})
		if err != nil || len(rows) != 1 {
			t.Fatalf("crew: %+v %v", rows, err)
		}
		got := rows[0].PendingGateIDs
		if (id == "" && len(got) != 0) || (id != "" && (len(got) != 1 || got[0] != block.ID+":"+id)) {
			t.Fatalf("gate %q returned %v", id, got)
		}
	}
}
