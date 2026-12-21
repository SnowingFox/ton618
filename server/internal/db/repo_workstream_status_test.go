package db_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-342: the tracking issue follows the Workstream: todo → in_progress when work starts,
// in_review when a PR waits and everyone is idle, cancelled on archive, the old status on
// restore. A person's choice sticks; every sync is idempotent and attributed to the room.

func newTrackedWorkstream(t *testing.T, store *db.DB, title string) (protocol.Thread, protocol.Issue) {
	t.Helper()
	ctx := context.Background()
	room, issue, err := store.CreateWorkstream(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, CreatedByUserID: db.DefaultUserID,
		Title: title, Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle,
		IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
	}, "")
	if err != nil {
		t.Fatalf("create workstream: %v", err)
	}
	t.Cleanup(func() {
		// FK-safe order (review v4 L6): note the room's issues, delete crew, then the room (the
		// tracker guard rejects deleting a tracker while its room exists), then those issues.
		bg := context.Background()
		rows, err := store.Pool().Query(bg, `SELECT id FROM issues WHERE captain_id = $1 OR workstream_id = $1`, room.ID)
		if err != nil {
			t.Errorf("cleanup %s: %v", room.ID, err)
			return
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Errorf("cleanup %s: %v", room.ID, err)
			return
		}
		for _, step := range []struct {
			sql string
			arg any
		}{
			{`DELETE FROM threads WHERE captain_id = $1`, room.ID},
			{`DELETE FROM threads WHERE id = $1`, room.ID},
			{`DELETE FROM issues WHERE id = ANY($1)`, ids},
		} {
			if _, err := store.Pool().Exec(bg, step.sql, step.arg); err != nil {
				t.Errorf("cleanup %s: %v", room.ID, err)
			}
		}
	})
	if issue.Status != protocol.IssueStatusTodo {
		t.Fatalf("new tracking issue status = %s", issue.Status)
	}
	return room, issue
}

func syncWorkstream(t *testing.T, store *db.DB, id string) *protocol.Issue {
	t.Helper()
	got, err := store.SyncWorkstreamIssueStatus(context.Background(), id)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	return got
}

func trackingStatus(t *testing.T, store *db.DB, issueID string) protocol.IssueStatus {
	t.Helper()
	iss, err := store.GetIssue(context.Background(), db.DefaultWorkspaceID, issueID)
	if err != nil {
		t.Fatal(err)
	}
	return iss.Status
}

func setThreadStatus(t *testing.T, store *db.DB, id string, st protocol.ThreadStatus) {
	t.Helper()
	if err := store.UpdateThreadStatus(context.Background(), id, st); err != nil {
		t.Fatal(err)
	}
}

func startTurn(t *testing.T, store *db.DB, threadID string) {
	t.Helper()
	if _, err := store.CreateTurn(context.Background(), protocol.TurnRecord{
		ID: uuid.NewString(), ThreadID: threadID,
		UserMessage: "go", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusRunning,
	}); err != nil {
		t.Fatalf("create turn: %v", err)
	}
}

func lastStatusEvent(t *testing.T, store *db.DB, issueID string) protocol.IssueEvent {
	t.Helper()
	events, err := store.ListIssueEvents(context.Background(), issueID, db.IssueEventFilterAll, 200)
	if err != nil {
		t.Fatal(err)
	}
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Kind == protocol.IssueEventStatusChanged {
			return events[i]
		}
	}
	t.Fatal("no status_changed event")
	return protocol.IssueEvent{}
}

func TestWorkstreamIssueFollowsTheRoom(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	room, issue := newTrackedWorkstream(t, store, "Status room")

	// Nothing happened yet: no change, no event.
	if got := syncWorkstream(t, store, room.ID); got != nil {
		t.Fatalf("idle new room changed status to %s", got.Status)
	}

	// The first turn starts: in progress, attributed to the room itself.
	setThreadStatus(t, store, room.ID, protocol.ThreadStatusRunning)
	startTurn(t, store, room.ID)
	got := syncWorkstream(t, store, room.ID)
	if got == nil || got.Status != protocol.IssueStatusInProgress {
		t.Fatalf("after first turn: %+v", got)
	}
	ev := lastStatusEvent(t, store, issue.ID)
	if ev.ActorKind != protocol.IssueActorBot || ev.ActorID != room.ID || ev.ActorName != "Status room" ||
		ev.From != "todo" || ev.To != "in_progress" || ev.Data["auto"] != true || ev.Data["reason"] != "started" {
		t.Fatalf("event = %+v", ev)
	}
	// Idempotent: a second sync writes nothing.
	if again := syncWorkstream(t, store, room.ID); again != nil {
		t.Fatalf("second sync changed status to %s", again.Status)
	}

	// A PR is linked while the room still runs: stays in progress.
	if _, err := store.AddIssueLink(ctx, protocol.IssueLink{IssueID: issue.ID, Kind: protocol.IssueLinkPR,
		PRURL: "https://github.com/acme/app/pull/7", Repo: "acme/app", PRNumber: 7}); err != nil {
		t.Fatal(err)
	}
	if got := syncWorkstream(t, store, room.ID); got != nil {
		t.Fatalf("busy room moved to %s", got.Status)
	}
	// A crew thread still works: stays in progress after the room goes idle.
	crew, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Title: "crew", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusRunning, CaptainID: room.ID})
	if err != nil {
		t.Fatal(err)
	}
	setThreadStatus(t, store, crew.ID, protocol.ThreadStatusRunning)
	setThreadStatus(t, store, room.ID, protocol.ThreadStatusIdle)
	if got := syncWorkstream(t, store, room.ID); got != nil {
		t.Fatalf("room with busy crew moved to %s", got.Status)
	}
	// Everyone idle with a PR waiting: in review.
	setThreadStatus(t, store, crew.ID, protocol.ThreadStatusIdle)
	got = syncWorkstream(t, store, room.ID)
	if got == nil || got.Status != protocol.IssueStatusInReview {
		t.Fatalf("idle with PR: %+v", got)
	}
	// Automation never moves review back while work resumes.
	setThreadStatus(t, store, room.ID, protocol.ThreadStatusRunning)
	if got := syncWorkstream(t, store, room.ID); got != nil {
		t.Fatalf("in review moved back to %s", got.Status)
	}
	setThreadStatus(t, store, room.ID, protocol.ThreadStatusIdle)

	// A person pulls it back to in progress: that sticks while idle with the PR.
	person := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorUser, ID: db.DefaultUserID, Name: "Owner"})
	inProgress := protocol.IssueStatusInProgress
	if _, err := store.UpdateIssueFields(person, db.DefaultWorkspaceID, issue.ID, db.IssuePatch{Status: &inProgress}); err != nil {
		t.Fatal(err)
	}
	if got := syncWorkstream(t, store, room.ID); got != nil {
		t.Fatalf("person's in_progress overridden to %s", got.Status)
	}

	// A person marks it done: automation never reopens it.
	done := protocol.IssueStatusDone
	if _, err := store.UpdateIssueFields(person, db.DefaultWorkspaceID, issue.ID, db.IssuePatch{Status: &done}); err != nil {
		t.Fatal(err)
	}
	setThreadStatus(t, store, room.ID, protocol.ThreadStatusRunning)
	if got := syncWorkstream(t, store, room.ID); got != nil {
		t.Fatalf("done reopened to %s", got.Status)
	}
}

func TestWorkstreamIssueArchiveAndRestore(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	room, issue := newTrackedWorkstream(t, store, "Archive room")
	startTurn(t, store, room.ID)
	if got := syncWorkstream(t, store, room.ID); got == nil || got.Status != protocol.IssueStatusInProgress {
		t.Fatalf("start: %+v", got)
	}
	// An ask makes it needs_you; archiving cancels it and dismisses the ask.
	if _, err := store.CreateIssueAsk(ctx, db.DefaultWorkspaceID, issue.ID, db.CreateIssueAskInput{Question: "Ship it?"}); err != nil {
		t.Fatal(err)
	}
	if got := syncWorkstream(t, store, room.ID); got != nil {
		t.Fatalf("needs_you changed to %s", got.Status)
	}
	archived, err := store.GetThread(ctx, room.ID)
	if err != nil {
		t.Fatal(err)
	}
	archived.Archived, archived.Status = true, protocol.ThreadStatusArchived
	if _, err := store.UpdateThread(ctx, archived); err != nil {
		t.Fatal(err)
	}
	got := syncWorkstream(t, store, room.ID)
	if got == nil || got.Status != protocol.IssueStatusCancelled || got.ActiveAsk != nil {
		t.Fatalf("archive: %+v", got)
	}
	if ev := lastStatusEvent(t, store, issue.ID); ev.Data["reason"] != "archived" || ev.From != "needs_you" {
		t.Fatalf("archive event = %+v", ev)
	}
	if again := syncWorkstream(t, store, room.ID); again != nil {
		t.Fatalf("second archive sync changed to %s", again.Status)
	}

	// Restore: the ask is gone, so it goes back to in progress (work had started).
	archived.Archived, archived.Status = false, protocol.ThreadStatusIdle
	if _, err := store.UpdateThread(ctx, archived); err != nil {
		t.Fatal(err)
	}
	got = syncWorkstream(t, store, room.ID)
	if got == nil || got.Status != protocol.IssueStatusInProgress {
		t.Fatalf("restore: %+v", got)
	}
	if ev := lastStatusEvent(t, store, issue.ID); ev.Data["reason"] != "restored" {
		t.Fatalf("restore event = %+v", ev)
	}

	// A person cancels it themselves: restore logic never reopens a human cancel.
	person := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorUser, ID: db.DefaultUserID})
	cancelled := protocol.IssueStatusCancelled
	if _, err := store.UpdateIssueFields(person, db.DefaultWorkspaceID, issue.ID, db.IssuePatch{Status: &cancelled}); err != nil {
		t.Fatal(err)
	}
	if got := syncWorkstream(t, store, room.ID); got != nil {
		t.Fatalf("human cancel reopened to %s", got.Status)
	}
	if st := trackingStatus(t, store, issue.ID); st != protocol.IssueStatusCancelled {
		t.Fatalf("status = %s", st)
	}
}

func TestWorkstreamIssueHeldTodoUntilNextTurn(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	room, issue := newTrackedWorkstream(t, store, "Held room")
	startTurn(t, store, room.ID)
	if got := syncWorkstream(t, store, room.ID); got == nil || got.Status != protocol.IssueStatusInProgress {
		t.Fatalf("start: %+v", got)
	}
	person := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorUser, ID: db.DefaultUserID})
	todo := protocol.IssueStatusTodo
	if _, err := store.UpdateIssueFields(person, db.DefaultWorkspaceID, issue.ID, db.IssuePatch{Status: &todo}); err != nil {
		t.Fatal(err)
	}
	if got := syncWorkstream(t, store, room.ID); got != nil {
		t.Fatalf("person's todo overridden to %s", got.Status)
	}
	// Ensure the next turn is strictly later than the status event.
	if _, err := store.Pool().Exec(ctx, `UPDATE issue_events SET created_at = created_at - interval '1 second' WHERE issue_id = $1`, issue.ID); err != nil {
		t.Fatal(err)
	}
	startTurn(t, store, room.ID)
	if got := syncWorkstream(t, store, room.ID); got == nil || got.Status != protocol.IssueStatusInProgress {
		t.Fatalf("next turn: %+v", got)
	}
}

// The sweep page finds exactly the rooms whose desired status differs: a room that started
// work, an archived room still open, a restored room still cancelled; never unchanged ones.
func TestWorkstreamSweepPageFindsOnlyChangedRooms(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	idle, _ := newTrackedWorkstream(t, store, "Sweep idle")
	started, _ := newTrackedWorkstream(t, store, "Sweep started")
	startTurn(t, store, started.ID)
	archived, _ := newTrackedWorkstream(t, store, "Sweep archived")
	setArchived(t, store, archived.ID, true)
	restored, _ := newTrackedWorkstream(t, store, "Sweep restored")
	startTurn(t, store, restored.ID)
	syncWorkstream(t, store, restored.ID)
	setArchived(t, store, restored.ID, true)
	syncWorkstream(t, store, restored.ID) // cancelled by the archive
	setArchived(t, store, restored.ID, false)

	var changed, seen []string
	cursor := ""
	for {
		rooms, ids, next, err := store.WorkstreamSweepPage(ctx, cursor, 2)
		if err != nil {
			t.Fatal(err)
		}
		seen = append(seen, rooms...)
		changed = append(changed, ids...)
		if next == "" {
			break
		}
		cursor = next
	}
	for _, want := range []string{started.ID, archived.ID, restored.ID} {
		if !contains(changed, want) {
			t.Fatalf("sweep missed a changed room %s: %v", want, changed)
		}
	}
	if contains(changed, idle.ID) {
		t.Fatalf("sweep marked an unchanged room: %v", changed)
	}
	// Every room read is reported for the room index, changed or not (review v4 M8).
	for _, want := range []string{idle.ID, started.ID, archived.ID, restored.ID} {
		if !contains(seen, want) {
			t.Fatalf("sweep did not report room %s for the index: %v", want, seen)
		}
	}
}
