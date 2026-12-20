package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func automationInput(captainID string) map[string]any {
	return map[string]any{
		"name":         "Daily PR sweep",
		"instructions": "Sweep open PRs",
		"captainId":    captainID,
		"threadMode":   "single",
		"triggers":     []map[string]any{{"kind": "schedule", "cron": "0 9 * * 1-5", "timezone": "Asia/Shanghai"}},
	}
}

// TestAutomationsAPIAccess (TON-168, TON-254): who may see, run, change and approve an automation,
// and what an agent may do with its turn token.
//   - members who can see the captain see its automations; other workspaces get 404; a private
//     captain's automations are hidden from members who can't see it;
//   - edit, enable, Run now, Test: its run-as owner only (plain members and non-owner workspace
//     admins are refused);
//   - moderation (disable / delete): its owner or a workspace admin;
//   - a captain's own turn drafts automations for itself (pending, off) and cannot approve;
//     crew turns cannot create them; a person approves and becomes its run-as user.
func TestAutomationsAPIAccess(t *testing.T) {
	f := newSharingFixture(t)
	svc := automations.NewService(f.store, f.srv.AutomationHooks(), automations.Options{Logf: func(string, ...any) {}})
	f.srv.SetAutomations(svc)
	captain := f.thread("workspace", true)
	private := f.thread("private", true)

	// Create as the creator.
	rec := f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/automations", automationInput(captain.ID))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	var a protocol.Automation
	_ = json.Unmarshal(rec.Body.Bytes(), &a)
	if a.RunAs.UserID != f.creator.ID || !a.Enabled || a.Approval != "" || a.NextRunAt == "" || a.WhenSummary != "Weekdays at 9:00 AM Asia/Shanghai" {
		t.Fatalf("created = %+v", a)
	}

	// A retried create with the same idempotency key returns the same row.
	req := map[string]any{"name": "Once", "instructions": "x", "captainId": captain.ID, "triggers": []map[string]any{{"kind": "manual"}}}
	key := "k-" + randomHex(4)
	r1 := f.doWith(f.creatorTok, f.teamWS.ID, "POST", "/api/automations", req, map[string]string{"Idempotency-Key": key})
	r2 := f.doWith(f.creatorTok, f.teamWS.ID, "POST", "/api/automations", req, map[string]string{"Idempotency-Key": key})
	var x1, x2 protocol.Automation
	_ = json.Unmarshal(r1.Body.Bytes(), &x1)
	_ = json.Unmarshal(r2.Body.Bytes(), &x2)
	if r1.Code != http.StatusCreated || r2.Code != http.StatusOK || x1.ID != x2.ID {
		t.Fatalf("idempotent create: %d %d %s %s", r1.Code, r2.Code, x1.ID, x2.ID)
	}

	// Validation: the 5-minute floor and a bad zone.
	bad := automationInput(captain.ID)
	bad["triggers"] = []map[string]any{{"kind": "schedule", "cron": "*/2 * * * *"}}
	if rec := f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/automations", bad); rec.Code != http.StatusBadRequest {
		t.Fatalf("2-minute cron: %d", rec.Code)
	}
	bad["triggers"] = []map[string]any{{"kind": "schedule", "cron": "0 9 * * *", "timezone": "Mars/Base"}}
	if rec := f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/automations", bad); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad zone: %d", rec.Code)
	}

	// Visibility.
	for _, tc := range []struct {
		name string
		tok  string
		ws   string
		want int
	}{
		{"viewer sees it", f.viewerTok, f.teamWS.ID, 200},
		{"admin sees it", f.adminTok, f.teamWS.ID, 200},
		{"outsider gets 404", f.outsideTok, f.otherWS.ID, 404},
	} {
		if rec := f.do(tc.tok, tc.ws, "GET", "/api/automations/"+a.ID, nil); rec.Code != tc.want {
			t.Errorf("%s: %d %s", tc.name, rec.Code, rec.Body)
		}
	}
	var list []protocol.Automation
	_ = json.Unmarshal(f.do(f.outsideTok, f.otherWS.ID, "GET", "/api/automations", nil).Body.Bytes(), &list)
	for _, x := range list {
		if x.ID == a.ID {
			t.Fatal("outsider lists another workspace's automation")
		}
	}

	// A private captain's automation is hidden from a member who can't see that captain.
	rec = f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/automations", automationInput(private.ID))
	if rec.Code != http.StatusCreated {
		t.Fatalf("private create: %d %s", rec.Code, rec.Body)
	}
	var pa protocol.Automation
	_ = json.Unmarshal(rec.Body.Bytes(), &pa)
	if rec := f.do(f.viewerTok, f.teamWS.ID, "GET", "/api/automations/"+pa.ID, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("viewer sees a private captain's automation: %d", rec.Code)
	}
	// A viewer can't create one on a captain they can only read.
	if rec := f.do(f.viewerTok, f.teamWS.ID, "POST", "/api/automations", automationInput(captain.ID)); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer create on read-only captain: %d %s", rec.Code, rec.Body)
	}

	// Edit: owner only; plain members and non-owner workspace admins cannot mutate substantive fields.
	if rec := f.do(f.viewerTok, f.teamWS.ID, "PATCH", "/api/automations/"+a.ID, map[string]any{"name": "Hijack"}); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer edit: %d", rec.Code)
	}
	if rec := f.do(f.editorTok, f.teamWS.ID, "DELETE", "/api/automations/"+a.ID, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("editor (not owner) delete: %d", rec.Code)
	}
	if rec := f.do(f.adminTok, f.teamWS.ID, "PATCH", "/api/automations/"+a.ID, map[string]any{"maxRunsPerDay": 2}); rec.Code != http.StatusForbidden {
		t.Fatalf("non-owner admin substantive edit: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/automations/"+a.ID, map[string]any{"maxRunsPerDay": 2}); rec.Code != http.StatusOK {
		t.Fatalf("owner edit: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.viewerTok, f.teamWS.ID, "POST", "/api/automations/"+a.ID+"/run", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer run: %d", rec.Code)
	}
	if rec := f.do(f.viewerTok, f.teamWS.ID, "POST", "/api/automations/"+a.ID+"/test", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer test: %d", rec.Code)
	}

	// Non-owner workspace admin may pause (disable) for moderation, but may not re-enable.
	if rec := f.do(f.adminTok, f.teamWS.ID, "PATCH", "/api/automations/"+a.ID, map[string]any{"enabled": false}); rec.Code != http.StatusOK {
		t.Fatalf("admin disable: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.adminTok, f.teamWS.ID, "PATCH", "/api/automations/"+a.ID, map[string]any{"enabled": true}); rec.Code != http.StatusForbidden {
		t.Fatalf("admin re-enable: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/automations/"+a.ID, map[string]any{"enabled": true}); rec.Code != http.StatusOK {
		t.Fatalf("owner re-enable: %d %s", rec.Code, rec.Body)
	}

	// Turning it off and on again restarts the schedule from now.
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/automations/"+a.ID, map[string]any{"enabled": false}); rec.Code != http.StatusOK {
		t.Fatalf("disable: %d", rec.Code)
	}
	var off protocol.Automation
	_ = json.Unmarshal(f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/automations/"+a.ID, nil).Body.Bytes(), &struct {
		Automation *protocol.Automation `json:"automation"`
	}{&off})
	if off.Enabled || off.NextRunAt != "" {
		t.Fatalf("off automation still shows a next run: %+v", off)
	}

	// Agents: the captain's own turn drafts for itself; crew turns and other captains can't.
	capTok, err := f.authn.IssueTurnTokenForUser(f.ctx, f.teamWS.ID, f.creator.ID, captain.ID, "tu-cap-"+randomHex(3), "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	crew, err := f.store.CreateThread(f.ctx, protocol.Thread{WorkspaceID: f.teamWS.ID, TargetID: "tgt-" + f.teamWS.ID, CreatedByUserID: f.creator.ID, CaptainID: captain.ID, Title: "crew", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	crewTok, _ := f.authn.IssueTurnTokenForUser(f.ctx, f.teamWS.ID, f.creator.ID, crew.ID, "tu-crew-"+randomHex(3), "", "", time.Hour)

	rec = f.do(capTok, "", "POST", "/api/automations", automationInput(""))
	if rec.Code != http.StatusCreated {
		t.Fatalf("captain draft: %d %s", rec.Code, rec.Body)
	}
	var draft protocol.Automation
	_ = json.Unmarshal(rec.Body.Bytes(), &draft)
	if draft.Approval != "pending" || draft.Enabled || draft.CaptainID != captain.ID || draft.CreatedByThreadID != captain.ID || draft.RunAs.UserID != f.creator.ID {
		t.Fatalf("draft = %+v", draft)
	}
	if rec := f.do(capTok, "", "GET", "/api/automations", nil); rec.Code != http.StatusOK {
		t.Fatalf("captain list: %d", rec.Code)
	}
	if rec := f.do(capTok, "", "POST", "/api/automations/"+draft.ID+"/approve", nil); rec.Code == http.StatusOK {
		t.Fatal("a captain approved its own draft")
	}
	if rec := f.do(capTok, "", "POST", "/api/automations/"+draft.ID+"/run", nil); rec.Code != http.StatusConflict {
		t.Fatalf("running a pending draft: %d", rec.Code)
	}
	if rec := f.do(capTok, "", "PATCH", "/api/automations/"+draft.ID, map[string]any{"enabled": true}); rec.Code != http.StatusConflict {
		t.Fatalf("captain enabling its own pending draft: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(capTok, "", "DELETE", "/api/automations/"+draft.ID, nil); rec.Code == http.StatusNoContent {
		t.Fatal("a captain deleted an automation")
	}
	if rec := f.do(crewTok, "", "POST", "/api/automations", automationInput(captain.ID)); rec.Code != http.StatusForbidden {
		t.Fatalf("crew create: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(capTok, "", "POST", "/api/automations", automationInput(private.ID)); rec.Code == http.StatusCreated {
		t.Fatal("a captain drafted for another captain")
	}

	// A plain member can't approve someone else's draft; the owner does, and becomes run-as.
	if rec := f.do(f.viewerTok, f.teamWS.ID, "POST", "/api/automations/"+draft.ID+"/approve", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer approve: %d", rec.Code)
	}
	rec = f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/automations/"+draft.ID+"/approve", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body)
	}
	var approved protocol.Automation
	_ = json.Unmarshal(rec.Body.Bytes(), &approved)
	if approved.Approval != "approved" || !approved.Enabled || approved.NextRunAt == "" {
		t.Fatalf("approved = %+v", approved)
	}

	// Finding 43: Disabling and re-enabling via PATCH clears pending retries and prevents an
	// earlier failed run from re-arming retry_at afterwards.
	runRow, err := f.store.CreateAutomationRun(f.ctx, db.AutomationRunRow{
		AutomationID: approved.ID,
		WorkspaceID:  f.teamWS.ID,
		TriggerKind:  "schedule",
		Status:       string(protocol.AutomationRunFailed),
		Reason:       "HTTP 429 reset after 1h",
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/automations/"+approved.ID, map[string]any{"enabled": false}); rec.Code != http.StatusOK {
		t.Fatalf("disable via PATCH: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/automations/"+approved.ID, map[string]any{"enabled": true}); rec.Code != http.StatusOK {
		t.Fatalf("re-enable via PATCH: %d %s", rec.Code, rec.Body)
	}
	scheduled, _, _, err := f.store.ScheduleAutomationRunRetry(f.ctx, approved.ID, runRow.ID, time.Now().Add(time.Hour), time.Now(), runRow.Reason)
	if err != nil {
		t.Fatal(err)
	}
	if scheduled {
		t.Fatal("pre-disable run must not schedule a quota retry after PATCH disable/re-enable")
	}
}

// TestWakeupsAPI (TON-168): `ton wake` from a turn pins the wake-up to the token's own thread
// and runs it as the turn's person; people stop wake-ups on threads they can change; viewers
// and other workspaces can't.
func TestWakeupsAPI(t *testing.T) {
	f := newSharingFixture(t)
	svc := automations.NewService(f.store, f.srv.AutomationHooks(), automations.Options{Logf: func(string, ...any) {}})
	f.srv.SetAutomations(svc)
	th := f.thread("workspace", true)
	other := f.thread("workspace", false)

	tok, err := f.authn.IssueTurnTokenForUser(f.ctx, f.teamWS.ID, f.editor.ID, th.ID, "tu-"+randomHex(3), "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	rec := f.do(tok, "", "POST", "/api/threads/"+th.ID+"/wakeups", map[string]any{"inSeconds": 7200, "message": "Check the deploy"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("wake from turn: %d %s", rec.Code, rec.Body)
	}
	var w protocol.ThreadWakeup
	_ = json.Unmarshal(rec.Body.Bytes(), &w)
	if w.CreatedByUserID != f.editor.ID || w.Source != protocol.WakeupSourceTimer || w.CreatedByThreadID != "" && w.CreatedByThreadID != th.ID {
		t.Fatalf("wakeup = %+v", w)
	}
	// The turn can't set one on another thread, or more than 7 days out.
	if rec := f.do(tok, "", "POST", "/api/threads/"+other.ID+"/wakeups", map[string]any{"inSeconds": 600, "message": "x"}); rec.Code < 400 {
		t.Fatalf("wake on another thread: %d", rec.Code)
	}
	if rec := f.do(tok, "", "POST", "/api/threads/"+th.ID+"/wakeups", map[string]any{"inSeconds": 8 * 86400, "message": "x"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("8 days out: %d", rec.Code)
	}

	// Thread.waiting is filled on reads.
	var detail struct {
		Thread protocol.Thread `json:"thread"`
	}
	_ = json.Unmarshal(f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/threads/"+th.ID, nil).Body.Bytes(), &detail)
	if detail.Thread.Waiting == nil || detail.Thread.Waiting.WakeupID != w.ID || detail.Thread.Waiting.Reason != "Reminder you set" {
		t.Fatalf("waiting = %+v", detail.Thread.Waiting)
	}

	// Viewers can't stop it; outsiders don't see it; the creator stops it.
	if rec := f.do(f.viewerTok, f.teamWS.ID, "DELETE", "/api/threads/"+th.ID+"/wakeups", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer stop: %d", rec.Code)
	}
	if rec := f.do(f.outsideTok, f.otherWS.ID, "DELETE", "/api/wakeups/"+w.ID, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("outsider cancel: %d", rec.Code)
	}
	rec = f.do(f.creatorTok, f.teamWS.ID, "DELETE", "/api/threads/"+th.ID+"/wakeups", nil)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"cancelled":1`)) {
		t.Fatalf("stop: %d %s", rec.Code, rec.Body)
	}
}

// TestAutomationTurnTokenRoutes: the turn-token allowlist covers `ton automations` and `ton wake`.
func TestAutomationTurnTokenRoutes(t *testing.T) {
	captain := TurnScope{ThreadID: "cap", Captain: func() bool { return true }, Controls: func(id string) bool { return id == "cap" }}
	crew := TurnScope{ThreadID: "crew", Captain: func() bool { return false }, Controls: func(id string) bool { return id == "crew" }}
	for _, tc := range []struct {
		sc           TurnScope
		method, path string
		want         bool
	}{
		{captain, "GET", "/api/automations", true},
		{captain, "GET", "/api/automations/a1", true},
		{captain, "GET", "/api/automations/a1/runs", true},
		{captain, "POST", "/api/automations", true},
		{captain, "PATCH", "/api/automations/a1", true},
		{captain, "POST", "/api/automations/a1/run", true},
		{captain, "POST", "/api/automations/a1/approve", false},
		{captain, "DELETE", "/api/automations/a1", false},
		{crew, "POST", "/api/automations", false},
		{crew, "GET", "/api/automations", true},
		{crew, "GET", "/api/wakeups", true},
		{crew, "POST", "/api/threads/crew/wakeups", true},
		{crew, "DELETE", "/api/threads/crew/wakeups", true},
		{crew, "POST", "/api/threads/cap/wakeups", false},
		{crew, "DELETE", "/api/wakeups/w1", true},
	} {
		if got := TurnTokenMayCall(tc.method, tc.path, tc.sc); got != tc.want {
			t.Errorf("%s %s (thread %s) = %v, want %v", tc.method, tc.path, tc.sc.ThreadID, got, tc.want)
		}
	}
}

func (f *sharingFixture) doWith(tok, ws, method, path string, body any, headers map[string]string) *httptest.ResponseRecorder {
	f.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Authorization", "Bearer "+tok)
	if ws != "" {
		req.Header.Set(WorkspaceHeader, ws)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

var _ = context.Background
var _ = auth.PrincipalTurn
