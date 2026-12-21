package api

import (
	"context"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-342: archive/restore through the API, PR links and crew snapshots move a Workstream's
// tracking issue; the boot pass fixes rooms left behind by older servers.

func waitTrackingStatus(t *testing.T, f *sharingFixture, issueID string, want protocol.IssueStatus) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		iss, err := f.store.GetIssue(f.ctx, f.teamWS.ID, issueID)
		if err == nil && iss.Status == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("tracking issue status = %s (%v), want %s", iss.Status, err, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestWorkstreamStatusTriggers(t *testing.T) {
	f := newSharingFixture(t)
	ws := f.teamWS.ID
	room := privateRoom(t, f, f.editor.ID)
	issueID := room.Issue.ID

	// A legacy room that worked before this server: the boot pass moves it on.
	if _, err := f.store.Pool().Exec(f.ctx, `UPDATE threads SET message_count = 3 WHERE id = $1`, room.ID); err != nil {
		t.Fatal(err)
	}
	f.srv.runWorkstreamStatusPass(context.Background())
	waitTrackingStatus(t, f, issueID, protocol.IssueStatusInProgress)

	// A crew thread's snapshot syncs its Workstream captain: a PR waits and everyone is idle.
	crew, err := f.store.CreateThread(f.ctx, protocol.Thread{WorkspaceID: ws, TargetID: "tgt-" + ws, CreatedByUserID: f.creator.ID,
		Title: "crew", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CaptainID: room.ID, Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := f.store.CreateIssue(f.ctx, protocol.Issue{WorkspaceID: ws, Title: "Ship it", CaptainID: room.ID, AssignedThreadID: crew.ID, Status: protocol.IssueStatusInProgress})
	if err != nil {
		t.Fatal(err)
	}
	if r := f.do(f.creatorTok, ws, "POST", "/api/issues/"+child.ID+"/links", map[string]any{
		"kind": "pr", "prUrl": "https://github.com/acme/app/pull/9",
	}); r.Code != 201 {
		t.Fatalf("link PR: %d %s", r.Code, r.Body)
	}
	waitTrackingStatus(t, f, issueID, protocol.IssueStatusInReview)

	// Archive through the API cancels it; restore brings review back.
	if r := f.do(f.creatorTok, ws, "PATCH", "/api/captains/"+room.ID, map[string]any{"archived": true}); r.Code != 200 {
		t.Fatalf("archive: %d %s", r.Code, r.Body)
	}
	waitTrackingStatus(t, f, issueID, protocol.IssueStatusCancelled)
	if r := f.do(f.creatorTok, ws, "PATCH", "/api/threads/"+room.ID, map[string]any{"archived": false}); r.Code != 200 {
		t.Fatalf("restore: %d %s", r.Code, r.Body)
	}
	waitTrackingStatus(t, f, issueID, protocol.IssueStatusInReview)

	// A plain crew thread with no Workstream captain is a no-op.
	f.srv.syncWorkstreamIssueFor(protocol.Thread{ID: "x", CaptainID: "not-a-room"})
	f.srv.syncWorkstreamIssueFor(crew)
	waitTrackingStatus(t, f, issueID, protocol.IssueStatusInReview)
}

// M3: ordinary threads and ordinary captains' crew cost no tracker query, the captain check is
// cached, and a burst for one room collapses into a couple of runs.
func TestWorkstreamSyncHotPathIsCheap(t *testing.T) {
	f := newSharingFixture(t)
	ws := f.teamWS.ID
	room := privateRoom(t, f, f.editor.ID)
	w := f.srv.workstreamSync()

	plain, err := f.store.CreateThread(f.ctx, protocol.Thread{WorkspaceID: ws, TargetID: "tgt-" + ws, CreatedByUserID: f.creator.ID,
		Title: "plain captain", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, IsCaptain: true})
	if err != nil {
		t.Fatal(err)
	}
	crewOfPlain, err := f.store.CreateThread(f.ctx, protocol.Thread{WorkspaceID: ws, TargetID: "tgt-" + ws, CreatedByUserID: f.creator.ID,
		Title: "crew", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusRunning, CaptainID: plain.ID})
	if err != nil {
		t.Fatal(err)
	}
	crewOfPlain, _ = f.store.GetThread(f.ctx, crewOfPlain.ID)
	if !crewOfPlain.CrewOfCaptain {
		t.Fatal("fixture: crew thread not marked as crew of a captain")
	}
	before := w.runs.Load()
	for i := 0; i < 60; i++ {
		f.srv.syncWorkstreamIssueFor(protocol.Thread{ID: "solo"}) // ordinary thread
		f.srv.syncWorkstreamIssueFor(plain)                       // ordinary captain
		f.srv.syncWorkstreamIssueFor(crewOfPlain)                 // crew of an ordinary captain
	}
	deadline := time.Now().Add(2 * time.Second)
	for w.lookups.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if got := w.runs.Load() - before; got != 0 {
		t.Fatalf("ordinary snapshots ran %d tracker syncs", got)
	}
	if got := w.lookups.Load(); got > 3 {
		t.Fatalf("captain kind looked up %d times for one captain (not cached)", got)
	}

	// A burst of 200 snapshots for one room collapses into a few runs.
	before = w.runs.Load()
	for i := 0; i < 200; i++ {
		f.srv.syncWorkstreamIssueFor(protocol.Thread{ID: room.ID, IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream})
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		w.mu.Lock()
		idle := !w.running[room.ID]
		w.mu.Unlock()
		if idle {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := w.runs.Load() - before; got < 1 || got > 4 {
		t.Fatalf("200 snapshots for one room ran %d syncs, want 1–4", got)
	}
}

// L1: a legacy room the backfill creates a tracker for gets its status without another trigger.
func TestWorkstreamBackfillSyncsNewTracker(t *testing.T) {
	f := newSharingFixture(t)
	ws := f.teamWS.ID
	legacy, err := f.store.CreateThread(f.ctx, protocol.Thread{
		WorkspaceID: ws, CreatedByUserID: f.creator.ID, Visibility: "private", Title: "Quiet legacy",
		TargetID: "tgt-" + ws, IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream, Status: protocol.ThreadStatusIdle,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Pool().Exec(f.ctx, `UPDATE threads SET message_count = 5 WHERE id = $1`, legacy.ID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	go f.srv.runWorkstreamIssueBackfill(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for {
		code, err := f.store.WorkstreamIssueCode(f.ctx, ws, legacy.ID)
		if err == nil && code != "" {
			iss, gErr := f.store.GetIssue(f.ctx, ws, code)
			if gErr == nil && iss.Status == protocol.IssueStatusInProgress {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("backfilled legacy room never left Todo (code=%q err=%v)", code, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
