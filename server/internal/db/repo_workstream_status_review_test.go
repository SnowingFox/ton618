package db_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-342 review fixes: a person's pick survives asks and archive cycles (M1), a sync waiting on
// the tracker lock reads the room after the lock (M2), and the PR check is an indexed probe (M4).

func personCtx() context.Context {
	return db.WithIssueActor(context.Background(), db.IssueActor{Kind: protocol.IssueActorUser, ID: db.DefaultUserID, Name: "Owner"})
}

func setIssueStatusAsPerson(t *testing.T, store *db.DB, issueID string, st protocol.IssueStatus) {
	t.Helper()
	if _, err := store.UpdateIssueFields(personCtx(), db.DefaultWorkspaceID, issueID, db.IssuePatch{Status: &st}); err != nil {
		t.Fatal(err)
	}
}

func linkPR(t *testing.T, store *db.DB, issueID string, n int) {
	t.Helper()
	if _, err := store.AddIssueLink(context.Background(), protocol.IssueLink{IssueID: issueID, Kind: protocol.IssueLinkPR,
		PRURL: "https://github.com/acme/app/pull/" + itoa(n), Repo: "acme/app", PRNumber: n}); err != nil {
		t.Fatal(err)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for n > 0 {
		s = string(rune('0'+n%10)) + s
		n /= 10
	}
	return s
}

func setArchived(t *testing.T, store *db.DB, id string, archived bool) {
	t.Helper()
	th, err := store.GetThread(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	th.Archived = archived
	th.Status = protocol.ThreadStatusIdle
	if archived {
		th.Status = protocol.ThreadStatusArchived
	}
	if _, err := store.UpdateThread(context.Background(), th); err != nil {
		t.Fatal(err)
	}
}

// M1: an explicit in_progress PATCH on a waiting issue is a choice, not an answer.
func TestWorkstreamHeldInProgressFromNeedsYouPatch(t *testing.T) {
	store := openTestDB(t)
	room, issue := newTrackedWorkstream(t, store, "Patch room")
	startTurn(t, store, room.ID)
	syncWorkstream(t, store, room.ID)
	linkPR(t, store, issue.ID, 11)
	if _, err := store.CreateIssueAsk(context.Background(), db.DefaultWorkspaceID, issue.ID, db.CreateIssueAskInput{Question: "Ship?"}); err != nil {
		t.Fatal(err)
	}
	setIssueStatusAsPerson(t, store, issue.ID, protocol.IssueStatusInProgress)
	if got := syncWorkstream(t, store, room.ID); got != nil {
		t.Fatalf("explicit in_progress from needs_you overridden to %s", got.Status)
	}
}

// heldInProgressRoom: a room whose PR moved it to review, then a person pulled it back.
func heldInProgressRoom(t *testing.T, store *db.DB, title string, pr int) (protocol.Thread, protocol.Issue) {
	t.Helper()
	room, issue := newTrackedWorkstream(t, store, title)
	startTurn(t, store, room.ID)
	linkPR(t, store, issue.ID, pr)
	if got := syncWorkstream(t, store, room.ID); got == nil || got.Status != protocol.IssueStatusInReview {
		t.Fatalf("setup review: %+v", got)
	}
	setIssueStatusAsPerson(t, store, issue.ID, protocol.IssueStatusInProgress)
	if got := syncWorkstream(t, store, room.ID); got != nil {
		t.Fatalf("setup hold overridden to %s", got.Status)
	}
	return room, issue
}

// M1: a held in_progress survives an ask/answer cycle.
func TestWorkstreamHeldInProgressSurvivesAsk(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	room, issue := heldInProgressRoom(t, store, "Ask room", 12)
	asked, err := store.CreateIssueAsk(ctx, db.DefaultWorkspaceID, issue.ID, db.CreateIssueAskInput{Question: "Which name?"})
	if err != nil || asked.ActiveAsk == nil {
		t.Fatalf("ask: %+v %v", asked.ActiveAsk, err)
	}
	if _, err := store.AnswerIssueAsk(personCtx(), db.DefaultWorkspaceID, issue.ID, db.AnswerIssueAskInput{AskID: asked.ActiveAsk.ID, Answer: "Atlas"}); err != nil {
		t.Fatal(err)
	}
	if st := trackingStatus(t, store, issue.ID); st != protocol.IssueStatusInProgress {
		t.Fatalf("after answer: %s", st)
	}
	if got := syncWorkstream(t, store, room.ID); got != nil {
		t.Fatalf("held in_progress advanced to %s after answering an ask", got.Status)
	}
}

// M1: holds survive archive and restore, including a further sync after restore.
func TestWorkstreamHoldsSurviveArchiveRestore(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()

	room, issue := heldInProgressRoom(t, store, "Held progress room", 13)
	_ = issue
	setArchived(t, store, room.ID, true)
	if got := syncWorkstream(t, store, room.ID); got == nil || got.Status != protocol.IssueStatusCancelled {
		t.Fatalf("archive: %+v", got)
	}
	setArchived(t, store, room.ID, false)
	if got := syncWorkstream(t, store, room.ID); got == nil || got.Status != protocol.IssueStatusInProgress {
		t.Fatalf("restore of held in_progress: %+v", got)
	}
	if got := syncWorkstream(t, store, room.ID); got != nil {
		t.Fatalf("held in_progress advanced after restore to %s", got.Status)
	}

	todoRoom, todoIssue := newTrackedWorkstream(t, store, "Held todo room")
	startTurn(t, store, todoRoom.ID)
	syncWorkstream(t, store, todoRoom.ID)
	setIssueStatusAsPerson(t, store, todoIssue.ID, protocol.IssueStatusTodo)
	setArchived(t, store, todoRoom.ID, true)
	syncWorkstream(t, store, todoRoom.ID)
	setArchived(t, store, todoRoom.ID, false)
	if got := syncWorkstream(t, store, todoRoom.ID); got == nil || got.Status != protocol.IssueStatusTodo {
		t.Fatalf("restore of held todo: %+v", got)
	}
	if got := syncWorkstream(t, store, todoRoom.ID); got != nil {
		t.Fatalf("held todo advanced on old messages after restore to %s", got.Status)
	}
	// A new turn after the restore still starts work.
	if _, err := store.Pool().Exec(ctx, `UPDATE issue_events SET created_at = created_at - interval '1 second' WHERE issue_id = $1`, todoIssue.ID); err != nil {
		t.Fatal(err)
	}
	startTurn(t, store, todoRoom.ID)
	if got := syncWorkstream(t, store, todoRoom.ID); got == nil || got.Status != protocol.IssueStatusInProgress {
		t.Fatalf("new turn after held todo restore: %+v", got)
	}
}

// M2: a sync blocked on the tracker lock must not promote a room that started running meanwhile.
func TestWorkstreamSyncReadsRoomAfterLock(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	room, issue := newTrackedWorkstream(t, store, "Lock room")
	startTurn(t, store, room.ID)
	syncWorkstream(t, store, room.ID)
	linkPR(t, store, issue.ID, 14)
	setThreadStatus(t, store, room.ID, protocol.ThreadStatusIdle)

	blocker, err := store.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := blocker.Exec(ctx, `SELECT 1 FROM issues WHERE id = $1 FOR UPDATE`, issue.ID); err != nil {
		t.Fatal(err)
	}
	done := make(chan *protocol.Issue, 1)
	errs := make(chan error, 1)
	go func() {
		got, err := store.SyncWorkstreamIssueStatus(ctx, room.ID)
		errs <- err
		done <- got
	}()
	time.Sleep(300 * time.Millisecond) // the sync is now parked on the issue lock (under lock_timeout)
	setThreadStatus(t, store, room.ID, protocol.ThreadStatusRunning)
	if err := blocker.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	if got := <-done; got != nil && got.Status == protocol.IssueStatusInReview {
		t.Fatal("stale idle read promoted a running room to in_review")
	}
	if st := trackingStatus(t, store, issue.ID); st != protocol.IssueStatusInProgress {
		t.Fatalf("status = %s", st)
	}
}

// The sync gives up on a tracker another writer holds past the short lock_timeout (the
// reconciler re-marks the room) instead of queueing behind it.
func TestWorkstreamSyncSkipsLockedTracker(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	room, issue := newTrackedWorkstream(t, store, "Busy lock room")
	startTurn(t, store, room.ID)
	blocker, err := store.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Rollback(ctx)
	if _, err := blocker.Exec(ctx, `SELECT 1 FROM issues WHERE id = $1 FOR UPDATE`, issue.ID); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err = store.SyncWorkstreamIssueStatus(ctx, room.ID)
	if !db.IsWorkstreamSyncBusy(err) {
		t.Fatalf("expected busy, got %v", err)
	}
	if waited := time.Since(start); waited > 3*time.Second {
		t.Fatalf("sync waited %s on a held lock (lock_timeout is 2s)", waited)
	}
}

// M4: the PR check probes links by issue id, not a scan over every link. The fixture mirrors
// the review: thousands of unrelated issues with PR links, a few open crew issues on the room.
func TestWorkstreamReviewCheckUsesIssueIndex(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	room, issue := newTrackedWorkstream(t, store, "Plan room")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := store.Pool().Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	tag := "ton342plan-" + room.ID[:8]
	exec(`INSERT INTO issues (id, workspace_id, code, number, title, status)
        SELECT $1 || '-' || g, 'default', 'PLN-' || g, 100000 + g, 'unrelated', 'in_progress' FROM generate_series(1, 2000) g`, tag)
	exec(`INSERT INTO issue_links (id, issue_id, kind, pr_url, created_at)
        SELECT 'l-' || $1 || '-' || g || '-' || k, $1 || '-' || g, 'pr', 'https://github.com/acme/x/pull/' || g || k, now()
        FROM generate_series(1, 2000) g, generate_series(1, 3) k`, tag)
	exec(`INSERT INTO issues (id, workspace_id, code, number, title, status, captain_id)
        SELECT $1 || '-crew-' || g, 'default', 'PLC-' || g, 200000 + g, 'crew', 'in_progress', $2 FROM generate_series(1, 3) g`, tag, room.ID)
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM issues WHERE id LIKE $1`, tag+"-%")
	})
	exec(`ANALYZE issue_links`)
	exec(`ANALYZE issues`)
	plan, err := store.ExplainWorkstreamFacts(ctx, room.ID, issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(plan, "\n") {
		executed := !strings.Contains(line, "never executed")
		if executed && (strings.Contains(line, "Seq Scan on issue_links") || strings.Contains(line, "Seq Scan on issues")) {
			t.Fatalf("review check scans a whole table:\n%s", plan)
		}
	}
	if !strings.Contains(plan, "idx_issue_links_issue_id") {
		t.Fatalf("review check does not probe links by issue id:\n%s", plan)
	}
}

// v2 M1: an ask a PERSON posts must not clear their own Todo / In progress hold. Only the ask
// lifecycle toggles needs_you; answering restores the held status and the hold stays.
func TestWorkstreamHumanAskKeepsHold(t *testing.T) {
	store := openTestDB(t)
	for _, tc := range []struct {
		name  string
		hold  protocol.IssueStatus
		asker context.Context
	}{
		{"human ask, held in_progress", protocol.IssueStatusInProgress, personCtx()},
		{"bot ask, held in_progress", protocol.IssueStatusInProgress, botCtx()},
		{"human ask, held todo", protocol.IssueStatusTodo, personCtx()},
		{"bot ask, held todo", protocol.IssueStatusTodo, botCtx()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			room, issue := heldInProgressRoom(t, store, "Ask hold "+tc.name, 40+len(tc.name))
			if tc.hold == protocol.IssueStatusTodo {
				setIssueStatusAsPerson(t, store, issue.ID, protocol.IssueStatusTodo)
				if got := syncWorkstream(t, store, room.ID); got != nil {
					t.Fatalf("held todo overridden to %s", got.Status)
				}
			}
			asked, err := store.CreateIssueAsk(tc.asker, db.DefaultWorkspaceID, issue.ID, db.CreateIssueAskInput{Question: "Go?"})
			if err != nil || asked.ActiveAsk == nil {
				t.Fatalf("ask: %v", err)
			}
			if got := syncWorkstream(t, store, room.ID); got != nil {
				t.Fatalf("needs_you changed to %s", got.Status)
			}
			if _, err := store.AnswerIssueAsk(personCtx(), db.DefaultWorkspaceID, issue.ID, db.AnswerIssueAskInput{AskID: asked.ActiveAsk.ID, Answer: "yes"}); err != nil {
				t.Fatal(err)
			}
			if st := trackingStatus(t, store, issue.ID); st != tc.hold {
				t.Fatalf("after answer: %s, want %s", st, tc.hold)
			}
			if got := syncWorkstream(t, store, room.ID); got != nil {
				t.Fatalf("hold %s lost after the ask cycle: moved to %s", tc.hold, got.Status)
			}
		})
	}
}

func botCtx() context.Context {
	return db.WithIssueActor(context.Background(), db.IssueActor{Kind: protocol.IssueActorBot, ID: "captain-x", Name: "Captain"})
}

// v2 M2: room, crew and PR facts come from ONE statement after the lock. Pausing between the
// lock and the facts read, then flipping the room to running and linking the first PR, must
// never yield a promotion from a mixed (idle + linked) view.
func TestWorkstreamFactsAreOneSnapshot(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	room, issue := newTrackedWorkstream(t, store, "Snapshot room")
	startTurn(t, store, room.ID)
	syncWorkstream(t, store, room.ID)
	setThreadStatus(t, store, room.ID, protocol.ThreadStatusIdle)
	// An open child issue of the room: linking its PR never touches the locked tracker row
	// (review v3 L5: a PR on the tracker itself would wait on the FK check and time the sync out).
	child, err := store.CreateIssue(ctx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, Title: "child", CaptainID: room.ID, Status: protocol.IssueStatusInProgress})
	if err != nil {
		t.Fatal(err)
	}

	// Barrier: hold issue_events exclusively, so the sync parks after the tracker lock, at the
	// facts read (the reviewer's barrier).
	blocker, err := store.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Rollback(ctx)
	if _, err := blocker.Exec(ctx, `LOCK TABLE issue_events IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	var blockerPID int
	if err := blocker.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&blockerPID); err != nil {
		t.Fatal(err)
	}
	type outcome struct {
		got *protocol.Issue
		err error
	}
	result := make(chan outcome, 1)
	go func() {
		got, err := store.SyncWorkstreamIssueStatus(ctx, room.ID)
		result <- outcome{got, err}
	}()
	// Wait until the sync is actually parked at the barrier (holding the tracker lock).
	deadline := time.Now().Add(3 * time.Second)
	for {
		var waiting bool
		// Blocked by the barrier backend (query text is truncated in pg_stat_activity, so match
		// on the blocking pid rather than the statement).
		if err := store.Pool().QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
            WHERE $1 = ANY(pg_blocking_pids(pid)))`, blockerPID).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("sync never reached the issue_events barrier")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// While parked: the room starts running, then the first PR is linked to the child issue.
	setThreadStatus(t, store, room.ID, protocol.ThreadStatusRunning)
	if _, err := store.Pool().Exec(ctx, `INSERT INTO issue_links (id, issue_id, kind, pr_url, created_at)
        VALUES ($1, $2, 'pr', 'https://github.com/acme/app/pull/77', now())`, "l-snap-"+child.ID, child.ID); err != nil {
		t.Fatal(err)
	}
	if err := blocker.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	res := <-result
	if res.err != nil {
		t.Fatalf("sync failed instead of reading one snapshot: %v", res.err)
	}
	if res.got != nil && res.got.Status == protocol.IssueStatusInReview {
		t.Fatal("promotion from a mixed view (idle room + linked PR never coexisted)")
	}
	if st := trackingStatus(t, store, issue.ID); st != protocol.IssueStatusInProgress {
		t.Fatalf("status = %s", st)
	}
	if got := syncWorkstream(t, store, room.ID); got != nil {
		t.Fatalf("running room moved to %s", got.Status)
	}
}

// Review v5: a crew turn that already finished counts as work started (durable rows), and a
// person's Todo still holds until a room or crew turn starts after their pick.
func TestWorkstreamFinishedCrewTurnStartsWork(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	room, issue := newTrackedWorkstream(t, store, "Crew turn room")
	crew, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Title: "crew", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CaptainID: room.ID})
	if err != nil {
		t.Fatal(err)
	}
	if got := syncWorkstream(t, store, room.ID); got != nil {
		t.Fatalf("idle room with idle crew moved to %s", got.Status)
	}
	// The crew ran a turn and is idle again before any sync saw it busy.
	startTurn(t, store, crew.ID)
	setThreadStatus(t, store, crew.ID, protocol.ThreadStatusIdle)
	if got := syncWorkstream(t, store, room.ID); got == nil || got.Status != protocol.IssueStatusInProgress {
		t.Fatalf("finished crew turn not counted as work: %+v", got)
	}

	// A person sets Todo: it holds, even though the crew worked before the pick.
	setIssueStatusAsPerson(t, store, issue.ID, protocol.IssueStatusTodo)
	if got := syncWorkstream(t, store, room.ID); got != nil {
		t.Fatalf("person's todo overridden by an older crew turn: %s", got.Status)
	}
	// A crew turn after the pick ends the hold.
	if _, err := store.Pool().Exec(ctx, `UPDATE issue_events SET created_at = created_at - interval '1 second' WHERE issue_id = $1`, issue.ID); err != nil {
		t.Fatal(err)
	}
	startTurn(t, store, crew.ID)
	setThreadStatus(t, store, crew.ID, protocol.ThreadStatusIdle)
	if got := syncWorkstream(t, store, room.ID); got == nil || got.Status != protocol.IssueStatusInProgress {
		t.Fatalf("crew turn after the person's todo did not resume work: %+v", got)
	}
}
