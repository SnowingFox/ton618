package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// TON-228: workstreams = team captains. Create needs Cloud by default (409 otherwise), lands on
// the selected runtime as a private captain with its members; only the owner/admin manage
// members; members leave; non-members can't see it.

func enableFakeCloud(t *testing.T, f *sharingFixture) {
	t.Helper()
	ctx := context.Background()
	svcID := fmt.Sprintf("svc_ws_%d", time.Now().UnixNano())
	drv := fake.New(fake.Options{Record: true})
	t.Cleanup(drv.Close)
	if _, err := f.store.UpsertCloudService(ctx, db.CloudServiceRow{ID: svcID, Name: svcID, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`)}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})
	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	svc := sandbox.New(sandbox.Options{Store: f.store, Config: cfg, Scope: "ws-api-test",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if r.ID != svcID {
				return nil, errors.New("not this test's service")
			}
			return drv, nil
		}},
		ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud.example"})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	f.srv.SetCloud(svc)
}

func decodeDetail(t *testing.T, body []byte) protocol.WorkstreamDetail {
	t.Helper()
	var d protocol.WorkstreamDetail
	if err := json.Unmarshal(body, &d); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	return d
}

func TestWorkstreamCreateMembersAndRuntime(t *testing.T) {
	f := newSharingFixture(t)
	ws := f.teamWS.ID
	create := map[string]any{"name": "Billing v2", "goal": "Move every account to Billing v2, then retire v1.", "memberUserIds": []string{f.editor.ID}}

	// Cloud off: default (no target/machine) returns 409 without claiming Workstreams are Cloud-only.
	if rec := f.do(f.creatorTok, ws, "POST", "/api/workstreams", create); rec.Code != http.StatusConflict || codeOf(rec) != protocol.CloudErrUnavailable {
		t.Fatalf("Cloud off: %d %s", rec.Code, rec.Body)
	} else if body := rec.Body.String(); strings.Contains(body, "only on Cloud") {
		t.Fatalf("Cloud off error still claims Cloud-only: %s", body)
	}

	// Cloud off: explicit targetId WITHOUT runOn="target" succeeds and creates a device workstream (TON-321).
	devProbe := f.thread("private", false)
	if rec := f.do(f.creatorTok, ws, "POST", "/api/workstreams", map[string]any{
		"name":     "Device Without RunOn",
		"targetId": devProbe.TargetID,
	}); rec.Code != http.StatusCreated {
		t.Fatalf("Cloud off with explicit targetId (no runOn): %d %s", rec.Code, rec.Body)
	} else {
		devWS := decodeDetail(t, rec.Body.Bytes())
		t.Cleanup(func() {
			_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM threads WHERE id = $1 OR captain_id = $1`, devWS.ID)
		})
		if devWS.TargetID != devProbe.TargetID || devWS.RunOn == "cloud" || devWS.TargetName == "" || devWS.TargetName == "Cloud" {
			t.Fatalf("device workstream without runOn: target=%q runOn=%q targetName=%q", devWS.TargetID, devWS.RunOn, devWS.TargetName)
		}
		// Crew under a device workstream inherits the device target (never forced onto Cloud).
		crewRec := f.do(f.creatorTok, ws, "POST", "/api/threads", map[string]any{"captainId": devWS.ID, "title": "device crew"})
		if crewRec.Code != http.StatusCreated {
			t.Fatalf("device workstream crew: %d %s", crewRec.Code, crewRec.Body)
		}
		var devCrew protocol.Thread
		_ = json.Unmarshal(crewRec.Body.Bytes(), &devCrew)
		if devCrew.TargetID != devProbe.TargetID || devCrew.RunOn == "cloud" {
			t.Fatalf("device workstream crew got target=%q runOn=%q, want %q", devCrew.TargetID, devCrew.RunOn, devProbe.TargetID)
		}
	}

	// Cloud off: explicit cloud targetId is still rejected with 409.
	if rec := f.do(f.creatorTok, ws, "POST", "/api/workstreams", map[string]any{
		"name":     "Direct Cloud Target",
		"targetId": db.CloudTargetID(ws),
	}); rec.Code != http.StatusConflict || codeOf(rec) != protocol.CloudErrUnavailable {
		t.Fatalf("Cloud off with explicit cloud targetId: %d %s", rec.Code, rec.Body)
	}
	enableFakeCloud(t, f)

	// Validation.
	if rec := f.do(f.creatorTok, ws, "POST", "/api/workstreams", map[string]any{"name": ""}); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty name: %d", rec.Code)
	}
	if rec := f.do(f.creatorTok, ws, "POST", "/api/workstreams", map[string]any{"name": "x", "goal": "g", "template": "migration"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("template: %d", rec.Code)
	}
	if rec := f.do(f.creatorTok, ws, "POST", "/api/workstreams", map[string]any{"name": "x", "goal": "g", "memberUserIds": []string{f.outsider.ID}}); rec.Code != http.StatusBadRequest || codeOf(rec) != "not_a_member" {
		t.Fatalf("outsider member: %d %s", rec.Code, rec.Body)
	}

	// Goal is optional (TON-242): creating without a goal succeeds with 0 initial turns (never posts the name as a first message).
	if rec := f.do(f.creatorTok, ws, "POST", "/api/workstreams", map[string]any{"name": "Quiet Room"}); rec.Code != http.StatusCreated {
		t.Fatalf("create without goal: %d %s", rec.Code, rec.Body)
	} else {
		noGoal := decodeDetail(t, rec.Body.Bytes())
		t.Cleanup(func() {
			_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM threads WHERE id = $1 OR captain_id = $1`, noGoal.ID)
		})
		if noGoal.Goal != "" {
			t.Fatalf("expected empty goal, got %q", noGoal.Goal)
		}
		if turns, err := f.store.ListTurns(context.Background(), noGoal.ID); err != nil || len(turns) != 0 {
			t.Fatalf("expected 0 initial turns when goal is omitted, got %d (%v)", len(turns), err)
		}
	}

	rec := f.do(f.creatorTok, ws, "POST", "/api/workstreams", create)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	d := decodeDetail(t, rec.Body.Bytes())
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM threads WHERE id = $1 OR captain_id = $1`, d.ID)
	})
	if !protocol.IsWorkstream(d.Thread) || d.RunOn != "cloud" || d.TargetID != db.CloudTargetID(ws) || d.Visibility != "private" {
		t.Fatalf("created: kind=%q runOn=%q target=%q vis=%q", d.CaptainKind, d.RunOn, d.TargetID, d.Visibility)
	}
	if d.Issue == nil || d.Issue.Status != protocol.IssueStatusInProgress || d.Issue.Code == "" {
		t.Fatalf("missing active tracker: %+v", d.Issue)
	}
	if d.Goal == "" || d.BotConfig == nil || d.BotConfig.ChatLayout != protocol.ChatLayoutChat || !d.CloudAvailable || !d.CanManageMembers {
		t.Fatalf("detail: %+v", d)
	}
	if len(d.Members) != 2 || !d.Members[0].Owner || d.Members[0].UserID != f.creator.ID || d.Members[1].UserID != f.editor.ID {
		t.Fatalf("members: %+v", d.Members)
	}

	// Members see it; a plain workspace member and other workspaces don't.
	if rec := f.do(f.editorTok, ws, "GET", "/api/workstreams/"+d.ID, nil); rec.Code != http.StatusOK || decodeDetail(t, rec.Body.Bytes()).CanManageMembers {
		t.Fatalf("editor get: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.viewerTok, ws, "GET", "/api/workstreams/"+d.ID, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("viewer sees it: %d", rec.Code)
	}
	if rec := f.do(f.outsideTok, f.otherWS.ID, "GET", "/api/workstreams/"+d.ID, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("outsider sees it: %d", rec.Code)
	}
	var list []protocol.WorkstreamCard
	rec = f.do(f.editorTok, ws, "GET", "/api/workstreams", nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list) != 1 || list[0].ID != d.ID {
		t.Fatalf("editor list: %s", rec.Body)
	}
	rec = f.do(f.viewerTok, ws, "GET", "/api/workstreams", nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list) != 0 {
		t.Fatalf("viewer list: %s", rec.Body)
	}

	// Members: only the owner or an admin.
	if rec := f.do(f.editorTok, ws, "PUT", "/api/workstreams/"+d.ID+"/members", map[string]any{"userIds": []string{f.editor.ID, f.viewer.ID}}); rec.Code != http.StatusForbidden {
		t.Fatalf("editor invited: %d", rec.Code)
	}
	rec = f.do(f.creatorTok, ws, "PUT", "/api/workstreams/"+d.ID+"/members", map[string]any{"userIds": []string{f.editor.ID, f.viewer.ID}})
	if rec.Code != http.StatusOK || len(decodeDetail(t, rec.Body.Bytes()).Members) != 3 {
		t.Fatalf("invite viewer: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.viewerTok, ws, "GET", "/api/workstreams/"+d.ID, nil); rec.Code != http.StatusOK {
		t.Fatalf("invited viewer can't see it: %d", rec.Code)
	}
	// The viewer leaves; the owner can't.
	if rec := f.do(f.viewerTok, ws, "DELETE", "/api/workstreams/"+d.ID+"/members/me", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("leave: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.viewerTok, ws, "GET", "/api/workstreams/"+d.ID, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("left but still sees it: %d", rec.Code)
	}
	if rec := f.do(f.creatorTok, ws, "DELETE", "/api/workstreams/"+d.ID+"/members/me", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("owner left: %d", rec.Code)
	}

	// Goal: members edit it.
	rec = f.do(f.editorTok, ws, "PATCH", "/api/workstreams/"+d.ID, map[string]any{"goal": "Move every account to Billing v2."})
	if rec.Code != http.StatusOK || decodeDetail(t, rec.Body.Bytes()).Goal != "Move every account to Billing v2." {
		t.Fatalf("goal: %d %s", rec.Code, rec.Body)
	}

	// A workstream's runtime may be changed through the normal thread runtime path.
	rec = f.do(f.creatorTok, ws, "POST", "/api/threads", map[string]any{"captainId": d.ID, "title": "crew"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("crew: %d %s", rec.Code, rec.Body)
	}
	var crew protocol.Thread
	_ = json.Unmarshal(rec.Body.Bytes(), &crew)
	if crew.RunOn != "cloud" || crew.Visibility != "private" {
		t.Fatalf("crew runOn=%q vis=%q", crew.RunOn, crew.Visibility)
	}
	// A personal captain is not a workstream.
	pc := f.thread("workspace", true)
	if rec := f.do(f.creatorTok, ws, "GET", "/api/workstreams/"+pc.ID, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("personal captain as workstream: %d", rec.Code)
	}
}

func TestWorkstreamMemberRemovalDropsQueueAndAccess(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()
	ws := f.teamWS.ID
	if _, err := f.store.EnsureCloudTarget(ctx, ws); err != nil {
		t.Fatal(err)
	}
	th, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws, TargetID: db.CloudTargetID(ws), CreatedByUserID: f.creator.ID, Visibility: "private",
		EditorUserIDs: []string{f.editor.ID, f.viewer.ID}, Title: "WS", Harness: protocol.HarnessClaudeCode,
		Status: protocol.ThreadStatusIdle, IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{ThreadID: th.ID, SenderUserID: f.viewer.ID, Message: "hi"}, ws); err != nil {
		t.Fatal(err)
	}
	q, err := f.store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{ThreadID: th.ID, SenderUserID: f.editor.ID, Message: "mine"}, ws)
	if err != nil {
		t.Fatal(err)
	}
	// Detail shows the queue and senders to members.
	rec := f.do(f.editorTok, ws, "GET", "/api/threads/"+th.ID, nil)
	var detail protocol.ThreadDetail
	_ = json.Unmarshal(rec.Body.Bytes(), &detail)
	if rec.Code != http.StatusOK || len(detail.QueuedMessages) != 2 {
		t.Fatalf("detail queue: %d %s", rec.Code, rec.Body)
	}
	// Withdraw: the viewer can't take back the editor's message; the editor can.
	if rec := f.do(f.viewerTok, ws, "DELETE", "/api/threads/"+th.ID+"/queue/"+q.ID, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("viewer withdrew another's: %d", rec.Code)
	}
	if rec := f.do(f.editorTok, ws, "DELETE", "/api/threads/"+th.ID+"/queue/"+q.ID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("withdraw: %d %s", rec.Code, rec.Body)
	}
	// The viewer leaves the workspace: their queued message is gone and so is their membership.
	if rec := f.do(f.adminTok, ws, "DELETE", "/api/workspaces/"+ws+"/members/"+f.viewer.ID, nil); rec.Code != http.StatusNoContent && rec.Code != http.StatusOK {
		t.Fatalf("remove member: %d %s", rec.Code, rec.Body)
	}
	if list, _ := f.store.ListThreadQueuedMessages(ctx, th.ID); len(list) != 0 {
		t.Fatalf("queue after removal: %+v", list)
	}
	got, _ := f.store.GetThread(ctx, th.ID)
	if protocol.IsWorkstreamMember(got, f.viewer.ID) || !protocol.IsWorkstreamMember(got, f.editor.ID) {
		t.Fatalf("members after removal: %v", got.EditorUserIDs)
	}
}

func TestWorkstreamSharedHistoryAndGoalNarrow(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()
	ws := f.teamWS.ID
	if _, err := f.store.EnsureCloudTarget(ctx, ws); err != nil {
		t.Fatal(err)
	}
	th, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws, TargetID: db.CloudTargetID(ws), CreatedByUserID: f.creator.ID, Visibility: "private",
		EditorUserIDs: []string{f.editor.ID}, Title: "WS", Harness: protocol.HarnessClaudeCode,
		Status: protocol.ThreadStatusIdle, IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
		BotConfig: &protocol.BotConfig{Workstream: &protocol.WorkstreamConfig{Goal: "old"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	creatorTurn, err := f.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserID: f.creator.ID, TurnIndex: 1, UserMessage: "mine", Status: protocol.TurnStatusCompleted})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserID: f.editor.ID, TurnIndex: 2, UserMessage: "theirs", Status: protocol.TurnStatusCompleted}); err != nil {
		t.Fatal(err)
	}
	// The editor can't rewrite (or rewind) the creator's message: the history is shared.
	if rec := f.do(f.editorTok, ws, "POST", "/api/threads/"+th.ID+"/turns/"+creatorTurn.ID+"/edit", map[string]any{"message": "x"}); rec.Code != http.StatusForbidden || codeOf(rec) != "workstream_history_shared" {
		t.Fatalf("edit other's: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.editorTok, ws, "POST", "/api/threads/"+th.ID+"/turns/"+creatorTurn.ID+"/rewind", map[string]any{}); rec.Code != http.StatusForbidden || codeOf(rec) != "workstream_history_shared" {
		t.Fatalf("rewind other's: %d %s", rec.Code, rec.Body)
	}
	// The goal update keeps the session.
	if err := f.store.UpdateThreadSessionID(ctx, th.ID, "sess-1", false); err != nil {
		t.Fatal(err)
	}
	if rec := f.do(f.editorTok, ws, "PATCH", "/api/workstreams/"+th.ID, map[string]any{"goal": "new goal"}); rec.Code != http.StatusOK {
		t.Fatalf("goal: %d %s", rec.Code, rec.Body)
	}
	got, _ := f.store.GetThread(ctx, th.ID)
	if got.HarnessSessionID != "sess-1" || got.BotConfig.Workstream.Goal != "new goal" {
		t.Fatalf("after goal: session %q goal %q", got.HarnessSessionID, got.BotConfig.Workstream.Goal)
	}
}

func TestWorkstreamThreadPatchAndRecruitGuards(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()
	ws := f.teamWS.ID
	if _, err := f.store.EnsureCloudTarget(ctx, ws); err != nil {
		t.Fatal(err)
	}
	th, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws, TargetID: db.CloudTargetID(ws), CreatedByUserID: f.creator.ID, Visibility: "private",
		EditorUserIDs: []string{f.editor.ID}, Title: "WS", Harness: protocol.HarnessClaudeCode,
		Status: protocol.ThreadStatusIdle, IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
	})
	if err != nil {
		t.Fatal(err)
	}
	// It can't stop being a captain, and its people change only through the members route.
	if rec := f.do(f.creatorTok, ws, "PATCH", "/api/threads/"+th.ID, map[string]any{"isCaptain": false}); rec.Code != http.StatusBadRequest {
		t.Fatalf("demote: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.creatorTok, ws, "PATCH", "/api/threads/"+th.ID, map[string]any{"editorUserIds": []string{}}); rec.Code != http.StatusBadRequest || codeOf(rec) != "workstream_members" {
		t.Fatalf("editors via thread patch: %d %s", rec.Code, rec.Body)
	}
	// Workstreams can run on a device or on Cloud, switch runtimes later, and recruit device crew (TON-242).
	enableFakeCloud(t, f)
	dev := f.thread("private", false)
	devTarget := dev.TargetID
	if rec := f.do(f.creatorTok, ws, "PATCH", "/api/captains/"+th.ID, map[string]any{"targetId": devTarget}); rec.Code != http.StatusOK {
		t.Fatalf("switch workstream cloud -> device via captain patch: %d %s", rec.Code, rec.Body)
	}
	got, _ := f.store.GetThread(ctx, th.ID)
	if got.TargetID != devTarget || got.RunOn == "cloud" {
		t.Fatalf("expected workstream on device %q, got target=%q runOn=%q", devTarget, got.TargetID, got.RunOn)
	}
	if rec := f.do(f.creatorTok, ws, "PATCH", "/api/threads/"+th.ID, map[string]any{"runOn": "cloud"}); rec.Code != http.StatusOK {
		t.Fatalf("switch workstream device -> cloud via thread patch: %d %s", rec.Code, rec.Body)
	}
	got, _ = f.store.GetThread(ctx, th.ID)
	if got.TargetID != db.CloudTargetID(ws) || got.RunOn != "cloud" {
		t.Fatalf("expected workstream back on cloud, got target=%q runOn=%q", got.TargetID, got.RunOn)
	}
	if rec := f.do(f.creatorTok, ws, "PATCH", "/api/threads/"+th.ID, map[string]any{"targetId": devTarget}); rec.Code != http.StatusOK {
		t.Fatalf("switch workstream cloud -> device via thread patch: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.creatorTok, ws, "POST", "/api/captains/"+th.ID+"/crew", map[string]any{"threadId": dev.ID}); rec.Code != http.StatusOK {
		t.Fatalf("recruit device thread into workstream crew: %d %s", rec.Code, rec.Body)
	}
	// Creating a workstream directly on a device target works even when Cloud is off and does not fire a turn when goal is omitted.
	if rec := f.do(f.creatorTok, ws, "POST", "/api/workstreams", map[string]any{
		"name": "Local WS", "runOn": "target", "targetId": devTarget,
	}); rec.Code != http.StatusCreated {
		t.Fatalf("create device workstream without goal: %d %s", rec.Code, rec.Body)
	} else {
		localWS := decodeDetail(t, rec.Body.Bytes())
		t.Cleanup(func() {
			_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM threads WHERE id = $1 OR captain_id = $1`, localWS.ID)
		})
		if localWS.TargetID != devTarget || localWS.RunOn == "cloud" {
			t.Fatalf("expected device workstream target=%q runOn!='cloud', got target=%q runOn=%q", devTarget, localWS.TargetID, localWS.RunOn)
		}
	}
}

// TON-301: removing a workstream member (via PUT /members or DELETE /members/me) must immediately
// close open interactive Cloud Shell/Desktop WebSockets for the workstream and its crew threads
// (including crew created by the removed member and workspace-visible workstreams), never waiting
// for the 30s periodic revalidator.
func TestWorkstreamMemberRemovalImmediatelyClosesCloudWS(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()
	ws := f.teamWS.ID
	enableFakeCloud(t, f)

	registerWS := func(threadID, userID string, role auth.Role) (*atomic.Bool, func()) {
		req := httptest.NewRequest(http.MethodGet, "/ws/cloud/sandboxes/sb-test/shell", nil)
		req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{
			Kind:        auth.PrincipalUser,
			WorkspaceID: ws,
			UserID:      userID,
			Role:        role,
		}))
		caller := f.srv.cloudCallerOf(req)
		box := "sb-test-" + threadID
		if _, err := f.store.Pool().Exec(ctx, `INSERT INTO cloud_sandboxes (id, workspace_id, thread_id, kind, state, request_id) VALUES ($1, $2, $3, 'thread', 'running', $1)
			ON CONFLICT DO NOTHING`, box, ws, threadID); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE id = $1`, box) })
		recheck := f.srv.cloudWSThreadRevalidator(req, db.CloudSandboxRow{ID: box, WorkspaceID: ws, ThreadID: threadID}, caller)
		var revoked atomic.Bool
		unreg := f.srv.registerCloudWS(req, caller, threadID, "", recheck, func() {
			revoked.Store(true)
		})
		t.Cleanup(unreg)
		return &revoked, unreg
	}

	// 1. Private workstream with a shared crew thread AND a crew thread created by editor.
	rec := f.do(f.creatorTok, ws, "POST", "/api/workstreams", map[string]any{
		"name":          "WS Immediate Revoke",
		"memberUserIds": []string{f.editor.ID},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create workstream: %d %s", rec.Code, rec.Body)
	}
	d := decodeDetail(t, rec.Body.Bytes())
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM threads WHERE id = $1 OR captain_id = $1`, d.ID)
	})
	crewShared, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws, TargetID: db.CloudTargetID(ws), CreatedByUserID: f.creator.ID,
		Visibility: "private", EditorUserIDs: []string{f.editor.ID}, Title: "Shared Crew",
		Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CaptainID: d.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	crewOwnedByEditor, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws, TargetID: db.CloudTargetID(ws), CreatedByUserID: f.editor.ID,
		Visibility: "private", EditorUserIDs: []string{f.creator.ID}, Title: "Editor Crew",
		Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CaptainID: d.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	edWorkstreamWS, _ := registerWS(d.ID, f.editor.ID, auth.RoleMember)
	edSharedCrewWS, _ := registerWS(crewShared.ID, f.editor.ID, auth.RoleMember)
	edOwnedCrewWS, _ := registerWS(crewOwnedByEditor.ID, f.editor.ID, auth.RoleMember)
	creatorWorkstreamWS, _ := registerWS(d.ID, f.creator.ID, auth.RoleOwner)

	if rec := f.do(f.creatorTok, ws, "PUT", "/api/workstreams/"+d.ID+"/members", map[string]any{"userIds": []string{}}); rec.Code != http.StatusOK {
		t.Fatalf("remove member: %d %s", rec.Code, rec.Body)
	}
	if !edWorkstreamWS.Load() {
		t.Fatal("removed member's Cloud WS on workstream was NOT closed immediately")
	}
	if !edSharedCrewWS.Load() {
		t.Fatal("removed member's Cloud WS on shared crew thread was NOT closed immediately")
	}
	if !edOwnedCrewWS.Load() {
		t.Fatal("removed member's Cloud WS on reassigned crew thread was NOT closed immediately")
	}
	if creatorWorkstreamWS.Load() {
		t.Fatal("creator's Cloud WS on workstream was wrongly closed")
	}

	// 2. Workspace-visible workstream (AllowPrivateThreads off): editor leaving via DELETE /members/me
	//    loses write access, so their Cloud WS must close immediately, although they may still read.
	wsVisible, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws, TargetID: db.CloudTargetID(ws), CreatedByUserID: f.creator.ID,
		Visibility: "workspace", EditorUserIDs: []string{f.editor.ID}, Title: "Open WS",
		Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle,
		IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM threads WHERE id = $1`, wsVisible.ID)
	})
	edWritableWS, _ := registerWS(wsVisible.ID, f.editor.ID, auth.RoleMember)

	if rec := f.do(f.editorTok, ws, "DELETE", "/api/workstreams/"+wsVisible.ID+"/members/me", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("leave workstream: %d %s", rec.Code, rec.Body)
	}
	if !edWritableWS.Load() {
		t.Fatal("departed editor's writable Cloud WS on workspace-visible workstream was NOT closed immediately")
	}
}

// TON-321: switching a workstream's runtime between Cloud and a device keeps RunOn, TargetID,
// TargetName, BotHome, and crew defaults consistent across PATCH /api/captains/{id} and
// PATCH /api/threads/{id}, while preserving valid explicit crew overrides and pruning only
// incompatible ones.
func TestWorkstreamRuntimeSwitchAndCrewInheritance(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()
	ws := f.teamWS.ID
	enableFakeCloud(t, f)

	devTarget := f.thread("private", false).TargetID
	devTgt, err := f.store.GetTarget(ctx, devTarget)
	if err != nil {
		t.Fatal(err)
	}
	otherTarget, err := f.store.CreateTarget(ctx, protocol.ExecutionTarget{
		ID:          fmt.Sprintf("tgt-other-%d", time.Now().UnixNano()),
		WorkspaceID: ws,
		NodeID:      devTgt.NodeID,
		Name:        "Secondary Box",
		Kind:        protocol.TargetKindLocal,
		Status:      protocol.TargetStatusOnline,
		DefaultCwd:  "/tmp",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.store.DeleteTarget(context.Background(), otherTarget.ID) })

	// Create on device target without specifying runOn.
	rec := f.do(f.creatorTok, ws, "POST", "/api/workstreams", map[string]any{
		"name":     "Switchable WS",
		"targetId": devTarget,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create device workstream: %d %s", rec.Code, rec.Body)
	}
	d := decodeDetail(t, rec.Body.Bytes())
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM threads WHERE id = $1 OR captain_id = $1`, d.ID)
	})
	if d.TargetID != devTarget || d.RunOn == "cloud" {
		t.Fatalf("initial device workstream: target=%q runOn=%q", d.TargetID, d.RunOn)
	}

	spawnCrew := func(title string) protocol.Thread {
		t.Helper()
		crec := f.do(f.creatorTok, ws, "POST", "/api/threads", map[string]any{"captainId": d.ID, "title": title})
		if crec.Code != http.StatusCreated {
			t.Fatalf("spawn crew %q: %d %s", title, crec.Code, crec.Body)
		}
		var crew protocol.Thread
		_ = json.Unmarshal(crec.Body.Bytes(), &crew)
		return crew
	}

	// 1. Crew inherits the device target.
	c1 := spawnCrew("crew-device-1")
	if c1.TargetID != devTarget || c1.RunOn == "cloud" {
		t.Fatalf("crew on device workstream: target=%q runOn=%q, want %q", c1.TargetID, c1.RunOn, devTarget)
	}

	decodeCard := func(body []byte) protocol.CaptainCard {
		t.Helper()
		var c protocol.CaptainCard
		if err := json.Unmarshal(body, &c); err != nil {
			t.Fatalf("decode captain card: %v (%s)", err, body)
		}
		return c
	}

	// 2. Switch device -> Cloud via PATCH /api/captains/{id}: response & crew follow Cloud.
	rec = f.do(f.creatorTok, ws, "PATCH", "/api/captains/"+d.ID, map[string]any{"runOn": "cloud"})
	if rec.Code != http.StatusOK {
		t.Fatalf("switch device -> cloud: %d %s", rec.Code, rec.Body)
	}
	card := decodeCard(rec.Body.Bytes())
	if card.TargetID != db.CloudTargetID(ws) || card.RunOn != "cloud" || card.TargetName != "Cloud" {
		t.Fatalf("after device->cloud card: target=%q runOn=%q targetName=%q", card.TargetID, card.RunOn, card.TargetName)
	}
	c2 := spawnCrew("crew-cloud")
	if c2.TargetID != db.CloudTargetID(ws) || c2.RunOn != "cloud" {
		t.Fatalf("crew after device->cloud: target=%q runOn=%q", c2.TargetID, c2.RunOn)
	}

	// 3. Explicit compatible CrewTargetID override is preserved across a runtime switch.
	rec = f.do(f.creatorTok, ws, "PATCH", "/api/captains/"+d.ID, map[string]any{
		"botConfig": map[string]any{"crewTargetId": otherTarget.ID},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("set crewTargetId: %d %s", rec.Code, rec.Body)
	}
	rec = f.do(f.creatorTok, ws, "PATCH", "/api/captains/"+d.ID, map[string]any{"targetId": devTarget})
	if rec.Code != http.StatusOK {
		t.Fatalf("switch cloud -> device with explicit crew override: %d %s", rec.Code, rec.Body)
	}
	card = decodeCard(rec.Body.Bytes())
	if card.TargetID != devTarget || card.RunOn == "cloud" {
		t.Fatalf("after cloud->device: target=%q runOn=%q", card.TargetID, card.RunOn)
	}
	if card.BotConfig == nil || card.BotConfig.CrewTargetID != otherTarget.ID {
		t.Fatalf("valid explicit crewTargetId was lost on runtime switch: %+v", card.BotConfig)
	}
	c3 := spawnCrew("crew-override")
	if c3.TargetID != otherTarget.ID || c3.RunOn == "cloud" {
		t.Fatalf("crew should keep valid override %q, got target=%q runOn=%q", otherTarget.ID, c3.TargetID, c3.RunOn)
	}

	// 4. Explicitly clearing CrewTargetID restores inheritance of the workstream's current device target.
	rec = f.do(f.creatorTok, ws, "PATCH", "/api/captains/"+d.ID, map[string]any{
		"botConfig": map[string]any{"crewTargetId": ""},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("clear crewTargetId: %d %s", rec.Code, rec.Body)
	}
	c4 := spawnCrew("crew-inherited-device")
	if c4.TargetID != devTarget || c4.RunOn == "cloud" {
		t.Fatalf("crew after clearing override: target=%q runOn=%q, want %q", c4.TargetID, c4.RunOn, devTarget)
	}

	// 5. Incompatible stale Cloud CrewTargetID is pruned on switch when Cloud is turned off.
	rec = f.do(f.creatorTok, ws, "PATCH", "/api/captains/"+d.ID, map[string]any{
		"botConfig": map[string]any{"crewTargetId": db.CloudTargetID(ws)},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("set cloud crewTargetId while cloud enabled: %d %s", rec.Code, rec.Body)
	}
	f.srv.SetCloud(nil)
	rec = f.do(f.creatorTok, ws, "PATCH", "/api/captains/"+d.ID, map[string]any{"targetId": otherTarget.ID})
	if rec.Code != http.StatusOK {
		t.Fatalf("switch target with stale cloud crewTargetId while cloud off: %d %s", rec.Code, rec.Body)
	}
	card = decodeCard(rec.Body.Bytes())
	if card.BotConfig != nil && card.BotConfig.CrewTargetID != "" {
		t.Fatalf("stale incompatible cloud crewTargetId should be cleared, got %q", card.BotConfig.CrewTargetID)
	}
	c5 := spawnCrew("crew-after-prune")
	if c5.TargetID != otherTarget.ID || c5.RunOn == "cloud" {
		t.Fatalf("crew after pruning incompatible cloud override: target=%q runOn=%q, want %q", c5.TargetID, c5.RunOn, otherTarget.ID)
	}

	// 6. PATCH /api/captains/{id} validation for runOn combinations.
	if rec := f.do(f.creatorTok, ws, "PATCH", "/api/captains/"+d.ID, map[string]any{"runOn": "cloud", "targetId": devTarget}); rec.Code != http.StatusBadRequest {
		t.Fatalf("runOn cloud + targetId should 400, got %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.creatorTok, ws, "PATCH", "/api/captains/"+d.ID, map[string]any{"runOn": "target"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("runOn target without targetId should 400, got %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.creatorTok, ws, "PATCH", "/api/captains/"+d.ID, map[string]any{"runOn": "bogus"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid runOn should 400, got %d %s", rec.Code, rec.Body)
	}

	// 7. PATCH /api/threads/{id} clears BotHome when switching a workstream's runtime.
	if err := f.store.SetThreadBotHome(ctx, d.ID, "/workspace/.ton618/bots/old"); err != nil {
		t.Fatal(err)
	}
	if rec := f.do(f.creatorTok, ws, "PATCH", "/api/threads/"+d.ID, map[string]any{"targetId": devTarget}); rec.Code != http.StatusOK {
		t.Fatalf("thread patch switch runtime: %d %s", rec.Code, rec.Body)
	}
	got, _ := f.store.GetThread(ctx, d.ID)
	if got.TargetID != devTarget || got.BotHome != "" || got.RunOn == "cloud" {
		t.Fatalf("after thread patch switch: target=%q botHome=%q runOn=%q", got.TargetID, got.BotHome, got.RunOn)
	}
}

func TestCrewDefaultsForWorkstreamTargets(t *testing.T) {
	devBot := protocol.Thread{ID: "ws-dev", TargetID: "local-target", IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream}
	if d := crewDefaultsFor(devBot); d.targetID != "local-target" || d.runOn != "" || d.machineID != "" {
		t.Fatalf("device workstream defaults = %+v", d)
	}
	cloudBot := protocol.Thread{ID: "ws-cloud", TargetID: db.CloudTargetID("w1"), RunOn: "cloud", IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream}
	if d := crewDefaultsFor(cloudBot); d.targetID != db.CloudTargetID("w1") || d.runOn != "cloud" {
		t.Fatalf("cloud workstream defaults = %+v", d)
	}
	cloudRunOnOnly := protocol.Thread{ID: "ws-cloud2", RunOn: "cloud", IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream}
	if d := crewDefaultsFor(cloudRunOnOnly); d.targetID != "" || d.runOn != "cloud" {
		t.Fatalf("cloud runOn-only defaults = %+v", d)
	}
	overrideBot := protocol.Thread{
		ID: "ws-ov", TargetID: db.CloudTargetID("w1"), RunOn: "cloud", IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
		BotConfig: &protocol.BotConfig{CrewTargetID: "ssh-devbox"},
	}
	if d := crewDefaultsFor(overrideBot); d.targetID != "ssh-devbox" || d.runOn != "" {
		t.Fatalf("override defaults = %+v", d)
	}
}
