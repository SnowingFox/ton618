package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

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

// Others see a new thread before its first message is in. What they did in that moment is never undone with it.
func TestTakingAThreadBackLeavesTheWorkOfOthers(t *testing.T) {
	for name, tc := range map[string]struct {
		meanwhile string // SQL while the upload is bound, NEW is its row
		stays     bool
	}{
		"a message": {`INSERT INTO thread_queued_messages (id, thread_id, workspace_id, user_id, message) VALUES ('other-' || NEW.id, NEW.thread_id, NEW.workspace_id, NEW.user_id, 'from another tab')`, true},
		"a note":    {`INSERT INTO thread_notes (id, thread_id, message) VALUES ('other-' || NEW.id, NEW.thread_id, 'from an agent')`, true},
		"the issue": {`UPDATE issues SET status = 'done', updated_at = clock_timestamp() + interval '1 second' WHERE assigned_thread_id = NEW.thread_id`, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSharingFixture(t)
			blobs, err := blobstore.NewLocalFS(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			f.srv.blobs = blobs
			issue, err := f.store.CreateIssue(f.ctx, protocol.Issue{WorkspaceID: f.teamWS.ID, Title: "Refunds", Status: protocol.IssueStatusTodo})
			if err != nil {
				t.Fatal(err)
			}
			upload, err := f.store.CreateUploadedAttachment(f.ctx, protocol.UploadedAttachment{ID: "up-" + randomHex(4), WorkspaceID: f.teamWS.ID, UserID: f.creator.ID, BlobKey: "k-" + randomHex(4), Filename: "totals.csv", MimeType: "text/csv", SizeBytes: 3})
			if err != nil {
				t.Fatal(err)
			}
			fn := "other_" + randomHex(4)
			t.Cleanup(func() {
				_, _ = f.store.Pool().Exec(f.ctx, `DROP FUNCTION IF EXISTS `+fn+`() CASCADE; DROP FUNCTION IF EXISTS `+fn+`_refuse() CASCADE`)
			})
			for _, q := range []string{
				`CREATE FUNCTION ` + fn + `() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.thread_id IS NOT NULL THEN ` + tc.meanwhile + `; END IF; RETURN NEW; END $$`,
				`CREATE TRIGGER ` + fn + ` AFTER UPDATE ON uploaded_attachments FOR EACH ROW WHEN (NEW.id = '` + upload.ID + `') EXECUTE FUNCTION ` + fn + `()`,
				`CREATE FUNCTION ` + fn + `_refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no room'; END $$`,
				`CREATE TRIGGER ` + fn + `_refuse BEFORE INSERT ON thread_queued_messages FOR EACH ROW WHEN (NEW.workspace_id = '` + f.teamWS.ID + `' AND NEW.message = 'Check it') EXECUTE FUNCTION ` + fn + `_refuse()`,
			} {
				if _, err := f.store.Pool().Exec(f.ctx, q); err != nil {
					t.Fatal(err)
				}
			}
			code, _, raw := f.create("/api/threads", map[string]any{"targetId": f.offlineComputer(), "cwd": "/w/p", "harness": "claude-code", "initialMessage": "Check it", "issueId": issue.ID,
				"attachments": []map[string]any{{"id": upload.ID, "blobId": upload.ID, "kind": "file", "name": "totals.csv"}}})
			if code != http.StatusInternalServerError || !strings.Contains(raw, "no room") {
				t.Fatalf("create = %d %s, want it refused by the queue", code, raw)
			}
			var threads, others int
			if err := f.store.Pool().QueryRow(f.ctx, `SELECT (SELECT COUNT(*) FROM threads WHERE workspace_id = $1),
				(SELECT COUNT(*) FROM thread_queued_messages q JOIN threads t ON t.id = q.thread_id WHERE t.workspace_id = $1) + (SELECT COUNT(*) FROM thread_notes n JOIN threads t ON t.id = n.thread_id WHERE t.workspace_id = $1)`, f.teamWS.ID).Scan(&threads, &others); err != nil {
				t.Fatal(err)
			}
			is, err := f.store.GetIssue(f.ctx, f.teamWS.ID, issue.ID)
			if err != nil {
				t.Fatal(err)
			}
			if tc.stays && (threads != 1 || others != 1 || is.AssignedThreadID == "") {
				t.Fatalf("%d threads, %d messages of others, issue %+v: want them all to stay", threads, others, is)
			}
			if !tc.stays && (threads != 0 || is.Status != protocol.IssueStatusDone) {
				t.Fatalf("%d threads, issue %+v: want no thread, and the newer change of the issue", threads, is)
			}
		})
	}
}

// refusedCreate sends a first message that the queue refuses, on a computer that is offline. meanwhile runs while the queue
// stores it, and so must not touch the thread, which is locked then.
func (f *sharingFixture) refusedCreate(path string, body map[string]any, meanwhile func()) {
	f.t.Helper()
	fn := "refuse_" + randomHex(4)
	f.t.Cleanup(func() { _, _ = f.store.Pool().Exec(f.ctx, `DROP FUNCTION IF EXISTS `+fn+`() CASCADE`) })
	gate, err := f.store.Pool().Begin(f.ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = gate.Rollback(f.ctx) }()
	key := int64(len(fn)) * 7919
	mustExecAPI(f.t, f.store, `CREATE FUNCTION `+fn+`() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_advisory_xact_lock(`+strconv.FormatInt(key, 10)+`); RAISE EXCEPTION 'no room'; END $$`)
	mustExecAPI(f.t, f.store, `CREATE TRIGGER `+fn+` BEFORE INSERT ON thread_queued_messages FOR EACH ROW WHEN (NEW.workspace_id = '`+f.teamWS.ID+`') EXECUTE FUNCTION `+fn+`()`)
	if _, err := gate.Exec(f.ctx, `SELECT pg_advisory_xact_lock($1)`, key); err != nil {
		f.t.Fatal(err)
	}
	type answer struct {
		code int
		raw  string
	}
	done := make(chan answer, 1)
	go func() {
		rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodPost, path, body)
		done <- answer{rec.Code, rec.Body.String()}
	}()
	for waiting := false; !waiting; time.Sleep(5 * time.Millisecond) {
		if err := f.store.Pool().QueryRow(f.ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database() AND $1::int = ANY(pg_blocking_pids(pid)))`, int(gate.Conn().PgConn().PID())).Scan(&waiting); err != nil {
			f.t.Fatal(err)
		}
		select {
		case got := <-done:
			f.t.Fatalf("create ended before its message was refused: %d %s", got.code, got.raw)
		default:
		}
	}
	if meanwhile != nil {
		meanwhile()
	}
	if err := gate.Commit(f.ctx); err != nil {
		f.t.Fatal(err)
	}
	if got := <-done; got.code != http.StatusInternalServerError || !strings.Contains(got.raw, "no room") {
		f.t.Fatalf("create = %d %s, want it refused by the queue", got.code, got.raw)
	}
}

// Migration 079 archives the issues of a private thread that is deleted. One that was there before is not the thread's.
func TestRefusedPrivateThreadLeavesTheIssue(t *testing.T) {
	for name, tc := range map[string]struct {
		visibility string
		meanwhile  string // on the issue, while the thread is there
		stays      bool   // the thread
		status     protocol.IssueStatus
		events     string
	}{
		"private":                        {"private", "", false, protocol.IssueStatusTodo, "created"},
		"workspace":                      {"workspace", "", false, protocol.IssueStatusTodo, "created"},
		"private, edited meanwhile":      {"private", `UPDATE issues SET status = 'in_review', updated_at = now() WHERE id = $1`, false, protocol.IssueStatusInReview, "created status_changed"},
		"workspace, moved and back":      {"workspace", `INSERT INTO issue_events (id, issue_id, workspace_id, kind, actor_kind, created_at) SELECT 'm-' || id, id, workspace_id, 'status_changed', 'user', clock_timestamp() + interval '1 second' FROM issues WHERE id = $1`, false, protocol.IssueStatusInProgress, "created status_changed status_changed"},
		"private, commented meanwhile":   {"private", `INSERT INTO issue_events (id, issue_id, workspace_id, kind, actor_kind, created_at) SELECT 'c-' || id, id, workspace_id, 'commented', 'user', clock_timestamp() + interval '1 second' FROM issues WHERE id = $1`, true, protocol.IssueStatusInProgress, "created status_changed assignee_changed commented"},
		"workspace, commented meanwhile": {"workspace", `INSERT INTO issue_events (id, issue_id, workspace_id, kind, actor_kind, created_at) SELECT 'c-' || id, id, workspace_id, 'commented', 'user', clock_timestamp() + interval '1 second' FROM issues WHERE id = $1`, false, protocol.IssueStatusTodo, "created commented"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSharingFixture(t)
			issue, err := f.store.CreateIssue(f.ctx, protocol.Issue{WorkspaceID: f.teamWS.ID, Title: "Refunds", Status: protocol.IssueStatusTodo})
			if err != nil {
				t.Fatal(err)
			}
			body := map[string]any{"title": "Secret plan", "visibility": tc.visibility, "targetId": f.offlineComputer(), "cwd": "/w/p", "harness": "claude-code", "initialMessage": "Check it", "issueId": issue.ID}
			f.refusedCreate("/api/threads", body, func() {
				if tc.meanwhile != "" {
					mustExecAPI(t, f.store, tc.meanwhile, issue.ID)
				}
			})
			got, err := f.store.GetIssue(f.ctx, f.teamWS.ID, issue.ID)
			if err != nil {
				t.Fatalf("the issue is gone: %v", err)
			}
			var threads, archived int
			var events, history string
			if err := f.store.Pool().QueryRow(f.ctx, `SELECT (SELECT COUNT(*) FROM threads WHERE workspace_id = $1), (SELECT COUNT(*) FROM private_issue_archive WHERE id = $2),
				(SELECT string_agg(kind, ' ' ORDER BY created_at, id) FROM issue_events WHERE issue_id = $2), (SELECT string_agg(data::text, ' ') FROM issue_events WHERE issue_id = $2)`,
				f.teamWS.ID, issue.ID).Scan(&threads, &archived, &events, &history); err != nil {
				t.Fatal(err)
			}
			if archived != 0 || got.Status != tc.status || (threads == 1) != tc.stays || (got.AssignedThreadID != "") != tc.stays || events != tc.events {
				t.Fatalf("%d threads, %d archived, assigned to %q, status %s, history %q", threads, archived, got.AssignedThreadID, got.Status, events)
			}
			if !tc.stays && strings.Contains(history, "Secret plan") {
				t.Fatalf("the history still names the thread: %s", history)
			}
		})
	}
}

// What somebody has set up for a new captain keeps it, and an unused one goes.
func TestRefusedCaptain(t *testing.T) {
	for name, meanwhile := range map[string]string{
		"unused":     "",
		"a memory":   `INSERT INTO captain_memories (id, workspace_id, captain_id, kind, text) VALUES ('m-' || NEW.id, NEW.workspace_id, NEW.id, 'preference', 'short answers')`,
		"a crew":     `INSERT INTO threads (id, workspace_id, target_id, title, harness, captain_id) VALUES ('crew-' || NEW.id, NEW.workspace_id, NEW.target_id, 'crew', NEW.harness, NEW.id)`,
		"a reminder": `INSERT INTO thread_wakeups (id, workspace_id, thread_id, fire_at, message) VALUES ('w-' || NEW.id, NEW.workspace_id, NEW.id, now() + interval '1 day', 'look again')`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newSharingFixture(t)
			if meanwhile != "" {
				fn := "setup_" + randomHex(4)
				t.Cleanup(func() { _, _ = f.store.Pool().Exec(f.ctx, `DROP FUNCTION IF EXISTS `+fn+`() CASCADE`) })
				mustExecAPI(t, f.store, `CREATE FUNCTION `+fn+`() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN `+meanwhile+`; RETURN NEW; END $$`)
				mustExecAPI(t, f.store, `CREATE TRIGGER `+fn+` AFTER INSERT ON threads FOR EACH ROW WHEN (NEW.workspace_id = '`+f.teamWS.ID+`' AND NEW.is_captain) EXECUTE FUNCTION `+fn+`()`)
			}
			f.refusedCreate("/api/bots", map[string]any{"name": "Totals", "targetId": f.offlineComputer(), "cwd": "/w/p", "harness": "claude-code", "initialMessage": "Check it"}, nil)
			var captains int
			if err := f.store.Pool().QueryRow(f.ctx, `SELECT COUNT(*) FROM threads WHERE workspace_id = $1 AND is_captain`, f.teamWS.ID).Scan(&captains); err != nil {
				t.Fatal(err)
			}
			if (captains == 1) != (meanwhile != "") {
				t.Fatalf("%d captains", captains)
			}
		})
	}
}
