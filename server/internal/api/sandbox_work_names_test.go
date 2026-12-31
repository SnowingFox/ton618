package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

const leftName = "family-draft-640.pem"

// unsavedWork gives a sandbox work that isn't saved: 5,000 files that all have leftName in their names, and events about them.
func unsavedWork(t *testing.T, f *sharingFixture, box, stateReason, pushed string) {
	t.Helper()
	names := make([]string, 5000)
	for i := range names {
		names[i] = fmt.Sprintf("%04d-%s", i, leftName)
	}
	why := "Not pushed: commits contain " + leftName
	state, _ := json.Marshal(db.CloudSaveState{Error: why, Pushed: pushed, Files: names, Reason: "commits contain " + leftName})
	mustExecAPI(t, f.store, `UPDATE cloud_sandboxes SET error = $2, state_reason = $3, save_failed_at = NOW(), save_failures = 1, save_state = $4::jsonb WHERE id = $1`, box, why, stateReason, string(state))
	for _, kind := range []string{protocol.CloudEventWIPFailed, protocol.CloudEventWIPPushed, protocol.CloudEventDiskCopied, protocol.CloudEventCopyFailed} {
		if err := f.store.AppendCloudSandboxEvent(f.ctx, db.CloudEventRow{SandboxID: box, Type: kind, Data: map[string]any{
			"branch": "ton/x", "error": why, "not_saved": names, "emptied": names[:30], "doubts": []string{leftName}}}); err != nil {
			t.Fatal(err)
		}
	}
}

// The names of unsaved files and the reason are for the person of the sandbox, and nobody gets more than 20 names (TON-640).
func TestOnlyTheSandboxsPersonReadsWhatIsUnsaved(t *testing.T) {
	f := newSharingFixture(t)
	th, _, box, _ := usedSandboxes(t, f)
	cloud, err := f.store.EnsureCloudTarget(f.ctx, f.teamWS.ID)
	if err != nil {
		t.Fatal(err)
	}
	mustExecAPI(t, f.store, `UPDATE threads SET editor_user_ids = ARRAY[$2], target_id = $3 WHERE id = $1`, th.ID, f.editor.ID, cloud.ID)
	agent, err := f.authn.IssueTurnTokenForUser(f.ctx, f.teamWS.ID, f.editor.ID, th.ID, "tu-"+randomHex(4), "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	people := []struct {
		name, token string
		mine        bool
	}{{"the person", f.creatorTok, true}, {"an editor", f.editorTok, false}, {"an admin", f.adminTok, false}, {"a reader", f.viewerTok, false}, {"an agent of an editor", agent, false}}
	srv := httptest.NewServer(f.router)
	t.Cleanup(srv.Close)

	for _, about := range []struct{ reason, pushed string }{{protocol.CloudStateNotPushed, db.CloudPushedNot}, {protocol.CloudStateLeftOut, db.CloudPushedAll}, {protocol.CloudStateWaits, db.CloudPushedAll}, {protocol.CloudStateWaits, db.CloudPushedUnknown}} {
		unsavedWork(t, f, box, about.reason, about.pushed)
		check := func(who, what, raw string, mine bool) {
			t.Helper()
			if n := strings.Count(raw, leftName); (n > 0) != mine {
				t.Errorf("%s/%s, %s, %s: %d times a name", about.reason, about.pushed, who, what, n)
			}
			if strings.Contains(raw, "0020-") {
				t.Errorf("%s/%s, %s, %s: more than 20 names", about.reason, about.pushed, who, what)
			}
			if strings.Contains(raw, `":5000`) != mine {
				t.Errorf("%s/%s, %s, %s: has the number: %v", about.reason, about.pushed, who, what, !mine)
			}
			if len(raw) > 60_000 {
				t.Errorf("%s: %d bytes", what, len(raw))
			}
		}
		for _, p := range people {
			for method, paths := range map[string][]string{
				http.MethodGet:  {"/api/cloud/sandboxes", "/api/cloud/sandboxes/" + box, "/api/cloud/sandboxes/" + box + "/events", "/api/cloud/sandboxes/" + box + "/events?before=0", "/api/threads/" + th.ID + "/sandbox", "/api/threads/" + th.ID + "/cloud-usage"},
				http.MethodPost: {"/api/threads/" + th.ID + "/sandbox/wake", "/api/cloud/sandboxes/" + box + "/timeout"},
			} {
				for _, path := range paths {
					rec := f.do(p.token, f.teamWS.ID, method, path, map[string]any{"minutes": 30, "source": "manual"})
					if rec.Code != http.StatusOK {
						if p.mine || p.name == "an editor" && strings.HasSuffix(path, "/wake") || method == http.MethodGet && strings.HasSuffix(path, box) {
							t.Errorf("%s, %s: %d %.200s", p.name, path, rec.Code, rec.Body)
						}
						if strings.Contains(rec.Body.String(), leftName) {
							t.Errorf("%s, %s: a refusal has a name", p.name, path)
						}
						continue
					}
					check(p.name, method+" "+strings.ReplaceAll(strings.ReplaceAll(path, box, "ID"), th.ID, "ID"), rec.Body.String(), p.mine)
				}
			}
			// The state is for everybody who sees the sandbox.
			var sb protocol.CloudSandbox
			rec := f.do(p.token, f.teamWS.ID, http.MethodGet, "/api/threads/"+th.ID+"/sandbox", nil)
			if err := json.Unmarshal(rec.Body.Bytes(), &sb); err != nil || sb.StateReason == "" || sb.Pushed != about.pushed || p.mine && (sb.FilesCount != 5000 || len(sb.Files) != 20) {
				t.Errorf("%s: %d, state %q, pushed %q, %d of %d names, %v", p.name, rec.Code, sb.StateReason, sb.Pushed, len(sb.Files), sb.FilesCount, err)
			}
		}

		heard := map[string]*listener{}
		for _, p := range people[:4] {
			conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/events?token="+p.token+"&workspaceId="+f.teamWS.ID, nil)
			if err != nil {
				t.Fatal(err)
			}
			l := &listener{conn: conn, frames: make(chan string, 64)}
			go func() {
				defer close(l.frames)
				for {
					_, raw, err := conn.ReadMessage()
					if err != nil {
						return
					}
					l.frames <- string(raw)
				}
			}()
			l.heard(t, "ready")
			heard[p.name] = l
		}
		row, err := f.store.GetCloudSandbox(f.ctx, box)
		if err != nil {
			t.Fatal(err)
		}
		f.srv.BroadcastCloudSandbox(f.srv.cloud.View(row))
		for _, p := range people[:4] {
			raw := strings.Join(heard[p.name].heard(t, "after"), "\n")
			if !strings.Contains(raw, box) {
				t.Errorf("%s hears nothing", p.name)
			}
			check(p.name, "a live update", raw, p.mine)
			_ = heard[p.name].conn.Close()
		}
	}
}

// The answer to an action that failed names files only to the person of the sandbox.
func TestAFailedActionNamesFilesOnlyToThePerson(t *testing.T) {
	err := error(&sandbox.KeptError{Why: sandbox.SecretsInCommits([]string{leftName}), How: "The sandbox is paused"})
	if got := cloudActionProblem(err, false); strings.Contains(got, leftName) || !strings.Contains(got, "paused") {
		t.Errorf("others read %q", got)
	}
	if got := cloudActionProblem(err, true); !strings.Contains(got, leftName) {
		t.Errorf("the person reads %q", got)
	}
}

// The copy of a thread's work that goes back to a computer: the same rule for what it lacks and for its conflicts.
func TestOnlyThePersonReadsWhatACopyLacks(t *testing.T) {
	f := newSharingFixture(t)
	th := f.thread("workspace", false)
	names := make([]string, 5000)
	for i := range names {
		names[i] = fmt.Sprintf("%04d-%s", i, leftName)
	}
	now := time.Now().UTC()
	if _, err := f.store.UpsertCloudThreadSync(f.ctx, db.CloudThreadSyncRow{ThreadID: th.ID, WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, Mode: "folder", ChangesetBlobKey: "k", ChangesetAt: &now,
		ChangesetSummary: cloudsync.Summary{Skipped: names, NotNewest: "only " + leftName + " is left"}, ChangesetApplyResult: &protocol.CloudApplyResult{Files: 1, Conflicts: names}}); err != nil {
		t.Fatal(err)
	}
	for who, tok := range map[string]string{"creator": f.creatorTok, "editor": f.editorTok, "viewer": f.viewerTok, "admin": f.adminTok} {
		rec := f.do(tok, f.teamWS.ID, http.MethodGet, "/api/threads/"+th.ID+"/cloud-changes", nil)
		raw, mine := rec.Body.String(), who == "creator"
		var out protocol.ThreadCloudChanges
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK || out.NotSaved == "" || out.Summary == nil || out.LastApply == nil {
			t.Fatalf("%s: %d %.300s", who, rec.Code, raw)
		}
		if strings.Contains(raw, leftName) != mine || strings.Contains(raw, "0020-") || strings.Contains(raw, `":5000`) != mine {
			t.Errorf("%s: %d bytes, %.300s", who, len(raw), raw)
		}
		if mine && (len(out.Summary.Skipped) != 20 || out.Summary.SkippedCount != 5000 || len(out.LastApply.Conflicts) != 20 || out.LastApply.ConflictsCount != 5000) {
			t.Errorf("%s: %d of %d, %d of %d", who, len(out.Summary.Skipped), out.Summary.SkippedCount, len(out.LastApply.Conflicts), out.LastApply.ConflictsCount)
		}
	}
}
