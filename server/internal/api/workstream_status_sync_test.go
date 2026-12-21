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
