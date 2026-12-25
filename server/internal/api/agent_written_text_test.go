package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// What an agent writes for others to read, with the CLI. What a person writes in the same places stays.
func TestWhatAnAgentWritesHasNoToken(t *testing.T) {
	const token = "ghs_A1b2A1b2A1b2A1b2A1b2A1b2A1b2A1b2A1b2"
	store := openAPITestDB(t)
	ctx := context.Background()
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	pool := harness.NewWarmSessionPool(harness.DefaultWarmIdleTTL)
	defer pool.CloseAll()
	router := NewServer(Dependencies{Config: config.Load(), DB: store, NodeHub: hub, Coordinator: turn.NewCoordinator(store, hub, harness.NewRegistry(pool), nil, nil), WarmPool: pool}).Router()
	captain, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "c", IsCaptain: true, CreatedByUserID: db.DefaultUserID, Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), captain.ID) })

	for _, by := range []struct{ name, thread, want string }{{"an agent", captain.ID, hiddentoken.ShownGitHub}, {"a person", "", token}} {
		send := func(method, path string, body any) (int, string) {
			t.Helper()
			raw, _ := json.Marshal(body)
			req := httptest.NewRequest(method, path, strings.NewReader(string(raw)))
			if by.thread != "" {
				req.Header.Set(ActingThreadHeader, by.thread)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			return rec.Code, rec.Body.String()
		}
		check := func(method, path string, body any) (out struct{ ID string }) {
			t.Helper()
			code, got := send(method, path, body)
			if code >= 300 || !strings.Contains(got, by.want) || (by.want != token && strings.Contains(got, "A1b2")) {
				t.Errorf("%s: %s %s: %d %s", by.name, method, path, code, got)
			}
			_ = json.Unmarshal([]byte(got), &out)
			return out
		}
		iss := check(http.MethodPost, "/api/issues", map[string]any{"title": "with " + token, "captainId": captain.ID})
		check(http.MethodPatch, "/api/issues/"+iss.ID, map[string]any{"description": "with " + token})
		check(http.MethodPost, "/api/issues/"+iss.ID+"/comments", map[string]any{"body": "with " + token})
		check(http.MethodPost, "/api/flows", protocol.CreateFlowRequest{CaptainID: captain.ID, Title: "f", Summary: "with " + token, Steps: []protocol.FlowStepSpec{{Key: "a", Title: "step " + token}}})
		check(http.MethodPost, "/api/outcomes", protocol.CreateOutcomeRequest{CaptainID: captain.ID, Title: "o", Metric: "m", Goal: "with " + token})

		bot := check(http.MethodPost, "/api/captains", map[string]any{"title": "c2", "description": "with " + token, "targetId": db.DefaultLocalTargetID, "harness": "claude-code"})
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), bot.ID) })
		check(http.MethodPatch, "/api/captains/"+bot.ID, map[string]any{"captainDescription": "now " + token})

		// The memory refuses both, and says why.
		if code, got := send(http.MethodPost, "/api/captains/"+captain.ID+"/memory", map[string]any{"text": "with " + token}); code != http.StatusBadRequest || !strings.Contains(got, "secret_detected") {
			t.Errorf("%s: memory: %d %s", by.name, code, got)
		}
	}
}
