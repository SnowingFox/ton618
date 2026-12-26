package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type createdWithMessage struct {
	protocol.Thread
	FirstMessage *protocol.FirstMessage `json:"firstMessage"`
	StartError   string                 `json:"startError"`
}

// offlineComputer is the creator's own computer. It was turned off, so nobody expects it back in a moment.
func (f *sharingFixture) offlineComputer() (targetID string) {
	f.t.Helper()
	id := "dev-" + randomHex(4)
	dev, err := f.store.CreatePairedDevice(f.ctx, db.PairedDeviceRow{NodeID: id, WorkspaceID: f.teamWS.ID, Name: "Studio Mac", Hostname: id, OS: "darwin", Arch: "arm64", Kind: "device", Access: "personal", OwnerUserID: f.creator.ID})
	if err == nil {
		_, err = f.store.EnsureDeviceTarget(f.ctx, dev)
	}
	if err == nil {
		_, err = f.store.UpsertNode(f.ctx, protocol.NodeInfo{ID: id, WorkspaceID: f.teamWS.ID, Name: "Studio Mac", Kind: "device", Access: "personal", OwnerUserID: f.creator.ID, Status: protocol.NodeStatusOffline})
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return db.DeviceTargetID(id)
}

func (f *sharingFixture) create(path string, body map[string]any) (int, createdWithMessage, string) {
	f.t.Helper()
	rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodPost, path, body)
	var out createdWithMessage
	if rec.Code == http.StatusCreated {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			f.t.Fatal(err)
		}
	}
	return rec.Code, out, rec.Body.String()
}

func TestFirstMessageToAnOfflineComputerIsStored(t *testing.T) {
	f := newSharingFixture(t)
	target := f.offlineComputer()
	const text = "Please check that the December totals include the refunds."
	for path, body := range map[string]map[string]any{
		"/api/threads":     {"targetId": target, "cwd": "/w/p", "harness": "claude-code", "initialMessage": text},
		"/api/bots":        {"name": "Totals", "targetId": target, "cwd": "/w/p", "harness": "claude-code", "initialMessage": text},
		"/api/workstreams": {"name": "Totals", "targetId": target, "runOn": "target", "goal": text},
	} {
		t.Run(path, func(t *testing.T) {
			code, made, raw := f.create(path, body)
			if code != http.StatusCreated {
				t.Fatalf("create = %d %s", code, raw)
			}
			if made.FirstMessage == nil || !made.FirstMessage.Stored || made.FirstMessage.Waits != "its computer is offline" || made.StartError != "" {
				t.Fatalf("answer = %s", raw)
			}
			waiting, err := f.store.ListThreadQueuedMessages(f.ctx, made.ID)
			if err != nil || len(waiting) != 1 || waiting[0].Message != text || waiting[0].SenderUserID != f.creator.ID {
				t.Fatalf("waiting = %+v, %v", waiting, err)
			}
		})
	}
	// Without a message there is nothing to say about one.
	if code, made, raw := f.create("/api/threads", map[string]any{"targetId": target, "cwd": "/w/p", "harness": "claude-code"}); code != http.StatusCreated || made.FirstMessage != nil {
		t.Fatalf("without a message = %d %s", code, raw)
	}
}

// A message that can't be stored leaves no thread behind, and what its sender put into it is theirs again.
func TestRefusedFirstMessageTakesTheThreadBack(t *testing.T) {
	f := newSharingFixture(t)
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f.srv.blobs = blobs
	target := f.offlineComputer()
	issue, err := f.store.CreateIssue(f.ctx, protocol.Issue{WorkspaceID: f.teamWS.ID, Title: "Refunds", Status: protocol.IssueStatusTodo})
	if err != nil {
		t.Fatal(err)
	}
	upload, err := f.store.CreateUploadedAttachment(f.ctx, protocol.UploadedAttachment{ID: "up-" + randomHex(4), WorkspaceID: f.teamWS.ID, UserID: f.creator.ID, BlobKey: "k-" + randomHex(4), Filename: "totals.csv", MimeType: "text/csv", SizeBytes: 3})
	if err != nil {
		t.Fatal(err)
	}
	count := func() (n int) {
		if err := f.store.Pool().QueryRow(f.ctx, `SELECT COUNT(*) FROM threads WHERE workspace_id = $1`, f.teamWS.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := count()
	// The queue refuses it, as a database that fails in that moment does.
	if _, err := f.store.Pool().Exec(f.ctx, `CREATE FUNCTION refuse_`+f.teamWS.ID[:8]+`() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no room'; END $$`); err != nil {
		t.Fatal(err)
	}
	fn := "refuse_" + f.teamWS.ID[:8]
	if _, err := f.store.Pool().Exec(f.ctx, `CREATE TRIGGER `+fn+` BEFORE INSERT ON thread_queued_messages FOR EACH ROW WHEN (NEW.workspace_id = '`+f.teamWS.ID+`') EXECUTE FUNCTION `+fn+`()`); err != nil {
		t.Fatal(err)
	}
	drop := func() { _, _ = f.store.Pool().Exec(f.ctx, `DROP FUNCTION IF EXISTS `+fn+`() CASCADE`) }
	t.Cleanup(drop)
	body := map[string]any{"targetId": target, "cwd": "/w/p", "harness": "claude-code", "initialMessage": "Check it", "issueId": issue.ID,
		"attachments": []map[string]any{{"id": upload.ID, "blobId": upload.ID, "kind": "file", "name": "totals.csv"}}}
	if code, _, raw := f.create("/api/threads", body); code != http.StatusInternalServerError || !strings.Contains(raw, "no room") {
		t.Fatalf("create = %d %s, want it refused by the queue", code, raw)
	}
	if n := count(); n != before {
		t.Fatalf("%d threads, want %d: one was left behind", n, before)
	}
	if up, err := f.store.GetUploadedAttachment(f.ctx, upload.ID); err != nil || up.ThreadID != "" || up.AttachedAt != "" {
		t.Fatalf("upload = %+v, %v, want it free again", up, err)
	}
	if is, err := f.store.GetIssue(f.ctx, f.teamWS.ID, issue.ID); err != nil || is.AssignedThreadID != "" || is.Status != protocol.IssueStatusTodo {
		t.Fatalf("issue = %+v, %v, want it as before", is, err)
	}
	drop()
	code, made, raw := f.create("/api/threads", body) // the same draft again
	if code != http.StatusCreated || made.FirstMessage == nil || !made.FirstMessage.Stored {
		t.Fatalf("second try = %d %s", code, raw)
	}
	if up, err := f.store.GetUploadedAttachment(f.ctx, upload.ID); errors.Is(err, db.ErrNotFound) || up.ThreadID != made.ID {
		t.Fatalf("upload = %+v, %v", up, err)
	}
}
