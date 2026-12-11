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

// TestTurnTokenStaysInItsThread: the turn token of a thread on a cloud machine (what an agent in
// the container holds as TON618_TOKEN) may start crew threads only on its own target, in its own
// permission mode, may keep only its own machine awake, and can never decide approvals or change
// thread settings.
func TestTurnTokenStaysInItsThread(t *testing.T) {
	svc := auth.NewService(newMemAuthStore(), kv.NewMemory(), config.Config{AuthMode: "local"}, auth.Options{})
	srv, _ := newMachinesAPITestServerWithAuth(t, svc)
	h := srv.Router()
	ctx := context.Background()

	mk := func(name string) lifecycle.MachineDetail {
		rec := machinesDoJSON(t, h, http.MethodPost, "/api/machines", map[string]any{"name": name, "size": "small", "start": false})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create machine: %d %s", rec.Code, rec.Body)
		}
		var m lifecycle.MachineDetail
		_ = json.Unmarshal(rec.Body.Bytes(), &m)
		t.Cleanup(func() { _ = srv.machines.Delete(context.Background(), m.ID) })
		return m
	}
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
	me := thread(own.TargetID, "", "default")
	crew := thread(own.TargetID, me.ID, "default")
	stranger := thread(db.DefaultLocalTargetID, "", "default")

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
		{"crew thread on another machine", "POST", "/api/threads", map[string]any{"machineId": other.ID, "title": "x"}, 403},
		{"crew thread escalating to bypass", "POST", "/api/threads", map[string]any{"machineId": own.ID, "permissionMode": "bypassPermissions"}, 403},
		{"crew thread for another captain", "POST", "/api/threads", map[string]any{"machineId": own.ID, "captainId": stranger.ID}, 403},
		{"captain thread", "POST", "/api/threads", map[string]any{"machineId": own.ID, "isCaptain": true}, 403},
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

	// Allowed: a crew thread on its own machine (mode and captain pinned), keeping its own
	// machine awake, reading the fleet.
	rec := call("POST", "/api/threads", map[string]any{"machineId": own.ID, "title": "subtask"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("crew thread on own machine: %d %s", rec.Code, rec.Body)
	}
	var sub protocol.Thread
	_ = json.Unmarshal(rec.Body.Bytes(), &sub)
	t.Cleanup(func() { _ = srv.db.DeleteThread(context.Background(), sub.ID) })
	if sub.TargetID != own.TargetID || sub.CaptainID != me.ID || sub.PermissionMode != "default" {
		t.Fatalf("crew thread %+v: want target %s captain %s mode default", sub, own.TargetID, me.ID)
	}
	if rec := call("POST", "/api/threads", map[string]any{"targetId": own.TargetID, "permissionMode": "default"}); rec.Code != http.StatusCreated {
		t.Fatalf("crew thread on own target: %d %s", rec.Code, rec.Body)
	} else {
		var th protocol.Thread
		_ = json.Unmarshal(rec.Body.Bytes(), &th)
		t.Cleanup(func() { _ = srv.db.DeleteThread(context.Background(), th.ID) })
	}
	if rec := call("POST", "/api/machines/"+own.ID+"/keep-awake", map[string]any{"hours": 1}); rec.Code == http.StatusForbidden || rec.Code == http.StatusUnauthorized {
		t.Fatalf("keep own machine awake: %d %s", rec.Code, rec.Body)
	}
	for _, path := range []string{"/api/fleet/summary", "/api/machines", "/api/machines/" + own.ID, "/api/targets", "/api/threads/" + stranger.ID} {
		if rec := call("GET", path, nil); rec.Code == http.StatusForbidden || rec.Code == http.StatusUnauthorized {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body)
		}
	}
}
