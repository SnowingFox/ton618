package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/machines/lifecycle"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestTurnTokenStaysInItsThread: the turn token of a thread on a cloud sandbox (what an agent in
// the container holds as TON618_TOKEN) may start crew threads only on its own runtime (a crew
// thread on cloud gets a sandbox of its own), in its own permission mode, never writes machines,
// and can never decide approvals or change thread settings.
func TestTurnTokenStaysInItsThread(t *testing.T) {
	svc := auth.NewService(newMemAuthStore(), kv.NewMemory(), config.Config{AuthMode: "local"}, auth.Options{})
	srv, _ := newMachinesAPITestServerWithAuth(t, svc)
	h := srv.Router()
	ctx := context.Background()

	mk := func(name string) lifecycle.MachineDetail { return testSandbox(t, srv, name, "") }
	own, other := mk("w12-own"), mk("w12-other")

	thread := func(target, captain, mode string) protocol.Thread {
		th, err := srv.db.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: target, Title: "w12",
			Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CaptainID: captain, PermissionMode: mode})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = srv.db.DeleteThread(context.Background(), th.ID) })
		return th
	}
	// Since 656d3fa every non-plan thread runs with bypassPermissions; plan is the only other
	// mode, so the escalation case below is "plan" -> bypassPermissions.
	me := thread(own.TargetID, "", "plan")
	crew := thread(db.DefaultLocalTargetID, me.ID, "plan")
	stranger := thread(db.DefaultLocalTargetID, "", "plan")
	if err := srv.db.SetMachineThread(ctx, own.ID, me.ID); err != nil {
		t.Fatal(err)
	}

	tok, err := svc.IssueTurnToken(ctx, db.DefaultWorkspaceID, me.ID, "tu-w12", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		_ = json.NewEncoder(&buf).Encode(body)
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok)
		req.RemoteAddr = "127.0.0.1:50000"
		req.Host = "host.docker.internal:8628"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	for _, tc := range []struct {
		name, method, path string
		body               any
		want               int
	}{
		{"crew thread on another target", "POST", "/api/threads", map[string]any{"targetId": db.DefaultLocalTargetID, "title": "x"}, 403},
		{"crew thread on another machine by id", "POST", "/api/threads", map[string]any{"machineId": other.ID, "title": "x"}, 400},
		{"crew thread on another sandbox's target", "POST", "/api/threads", map[string]any{"targetId": other.TargetID, "title": "x"}, 400},
		{"crew thread escalating to bypass", "POST", "/api/threads", map[string]any{"runOn": "cloud", "permissionMode": "bypassPermissions"}, 403},
		{"crew thread for another captain", "POST", "/api/threads", map[string]any{"runOn": "cloud", "captainId": stranger.ID}, 403},
		{"captain thread", "POST", "/api/threads", map[string]any{"runOn": "cloud", "isCaptain": true}, 403},
		{"keep own machine awake", "POST", "/api/machines/" + own.ID + "/keep-awake", map[string]any{"hours": 1}, 403},
		{"keep another machine awake", "POST", "/api/machines/" + other.ID + "/keep-awake", map[string]any{"hours": 1}, 403},
		{"wake own machine", "POST", "/api/machines/" + own.ID + "/wake", map[string]any{}, 403},
		{"delete own machine", "DELETE", "/api/machines/" + own.ID, nil, 403},
		{"decide own approval", "POST", "/api/threads/" + me.ID + "/approvals/a1/decide", map[string]any{"decision": "approve"}, 403},
		{"decide crew approval", "POST", "/api/threads/" + crew.ID + "/approvals/a1/decide", map[string]any{"decision": "approve"}, 403},
		{"answer own question", "POST", "/api/threads/" + me.ID + "/questions/q1/answer", map[string]any{}, 403},
		{"decide own plan", "POST", "/api/threads/" + me.ID + "/plans/p1/decide", map[string]any{}, 403},
		{"patch own thread mode", "PATCH", "/api/threads/" + me.ID, map[string]any{"permissionMode": "bypassPermissions"}, 403},
		{"send to a stranger", "POST", "/api/threads/" + stranger.ID + "/turns", map[string]any{"message": "hi"}, 403},
		{"cancel a stranger", "POST", "/api/threads/" + stranger.ID + "/cancel", nil, 403},
		{"send escalating mode", "POST", "/api/threads/" + crew.ID + "/turns", map[string]any{"message": "hi", "permissionMode": "bypassPermissions"}, 403},
		{"mint api key", "POST", "/api/api-keys", map[string]any{"name": "x"}, 403},
		{"top up", "POST", "/api/billing/topup", map[string]any{"amountMicros": 1}, 403},
	} {
		if rec := call(tc.method, tc.path, tc.body); rec.Code != tc.want {
			t.Errorf("%s: %d want %d (%s)", tc.name, rec.Code, tc.want, rec.Body)
		}
	}

	// Allowed: a crew thread on cloud (its own sandbox; mode and captain pinned), also when it
	// asks for its own target, and reading the fleet.
	crewSandbox := func(name string, rec *httptest.ResponseRecorder) protocol.Thread {
		t.Helper()
		if rec.Code != http.StatusCreated {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
		var th protocol.Thread
		_ = json.Unmarshal(rec.Body.Bytes(), &th)
		t.Cleanup(func() { _ = srv.db.DeleteThread(context.Background(), th.ID) })
		m, err := srv.db.GetMachineByThread(ctx, th.ID)
		if err != nil {
			t.Fatalf("%s: crew thread has no sandbox: %v", name, err)
		}
		t.Cleanup(func() { _ = srv.machines.Delete(context.Background(), m.ID) })
		if th.TargetID != m.TargetID || th.TargetID == own.TargetID || th.CaptainID != me.ID {
			t.Fatalf("%s: crew thread %+v: want its own sandbox %s (not %s), captain %s", name, th, m.TargetID, own.TargetID, me.ID)
		}
		return th
	}
	crewSandbox("crew thread on cloud", call("POST", "/api/threads", map[string]any{"runOn": "cloud", "title": "subtask"}))
	crewSandbox("crew thread on own target", call("POST", "/api/threads", map[string]any{"targetId": own.TargetID, "title": "on own target"}))
	for _, path := range []string{"/api/fleet/summary", "/api/machines", "/api/machines/" + own.ID, "/api/targets", "/api/threads/" + stranger.ID} {
		if rec := call("GET", path, nil); rec.Code == http.StatusForbidden || rec.Code == http.StatusUnauthorized {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body)
		}
	}

	// Turn token may create/update issues but cannot delete them.
	issRec := call("POST", "/api/issues", map[string]any{"title": "From turn token"})
	if issRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/issues by turn token: %d %s", issRec.Code, issRec.Body)
	}
	var createdIss protocol.Issue
	_ = json.Unmarshal(issRec.Body.Bytes(), &createdIss)
	t.Cleanup(func() { _ = srv.db.DeleteIssue(context.Background(), db.DefaultWorkspaceID, createdIss.ID) })
	if rec := call("PATCH", "/api/issues/"+createdIss.ID, map[string]any{"status": "in_progress"}); rec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/issues by turn token: %d %s", rec.Code, rec.Body)
	}
	if rec := call("DELETE", "/api/issues/"+createdIss.ID, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("DELETE /api/issues by turn token must be 403, got %d %s", rec.Code, rec.Body)
	}

	// A bot whose crew runs on cloud (CrewMachineID) gives every crew thread its own sandbox; it
	// is still refused another thread's sandbox.
	third := mk("w12-third")
	bot, err := srv.db.CreateThread(ctx, protocol.Thread{
		WorkspaceID:    db.DefaultWorkspaceID,
		TargetID:       own.TargetID,
		Title:          "Deploy Bot",
		Harness:        protocol.HarnessClaudeCode,
		Status:         protocol.ThreadStatusIdle,
		PermissionMode: "default",
		IsCaptain:      true,
		BotConfig: &protocol.BotConfig{
			CrewMachineID: other.ID,
			CrewHarness:   protocol.HarnessCodex,
			CrewEffort:    protocol.EffortMedium,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.db.DeleteThread(context.Background(), bot.ID) })

	botTok, err := svc.IssueTurnToken(ctx, db.DefaultWorkspaceID, bot.ID, "tu-bot-w12", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	botCall := func(method, path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		_ = json.NewEncoder(&buf).Encode(body)
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+botTok)
		req.RemoteAddr = "127.0.0.1:50000"
		req.Host = "host.docker.internal:8628"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Inherited CrewMachineID + CrewHarness + CrewEffort.
	botCrewRec := botCall("POST", "/api/threads", map[string]any{"title": "inherited crew"})
	if botCrewRec.Code != http.StatusCreated {
		t.Fatalf("bot crew thread inheriting CrewMachineID: %d %s", botCrewRec.Code, botCrewRec.Body)
	}
	var botCrew protocol.Thread
	_ = json.Unmarshal(botCrewRec.Body.Bytes(), &botCrew)
	t.Cleanup(func() { _ = srv.db.DeleteThread(context.Background(), botCrew.ID) })
	crewBox, err := srv.db.GetMachineByThread(ctx, botCrew.ID)
	if err != nil {
		t.Fatalf("bot crew thread has no sandbox: %v", err)
	}
	t.Cleanup(func() { _ = srv.machines.Delete(context.Background(), crewBox.ID) })
	if botCrew.TargetID != crewBox.TargetID || botCrew.TargetID == other.TargetID || botCrew.CaptainID != bot.ID ||
		botCrew.Harness != protocol.HarnessCodex || botCrew.Effort != protocol.EffortMedium {
		t.Fatalf("unexpected inherited bot crew thread: %+v", botCrew)
	}

	// Another thread's sandbox is still refused.
	if rec := botCall("POST", "/api/threads", map[string]any{"targetId": third.TargetID, "title": "blocked"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("bot spawning on another sandbox must be 400, got %d %s", rec.Code, rec.Body)
	}
}
