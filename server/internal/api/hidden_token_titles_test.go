package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// A real setup key, and the titles that an agent can give a thread or a captain with the CLI.
func TestTitlesHaveNoToken(t *testing.T) {
	store := openAPITestDB(t)
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	pool := harness.NewWarmSessionPool(harness.DefaultWarmIdleTTL)
	defer pool.CloseAll()
	srv := NewServer(Dependencies{Config: config.Load(), DB: store, NodeHub: hub, Coordinator: turn.NewCoordinator(store, hub, harness.NewRegistry(pool), nil, nil), WarmPool: pool})
	router := srv.Router()

	key, err := srv.mintSetupKey(context.Background(), setupKeyGrant{ID: "sk-titles", WorkspaceID: db.DefaultWorkspaceID, UserID: db.DefaultUserID, Access: deviceAccessPrivate, ExpiresAt: time.Now().Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	const want = "use " + hiddentoken.Shown
	call := func(method, path string, body map[string]any) (out struct{ ID, Title string }) {
		t.Helper()
		raw, _ := json.Marshal(body)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(string(raw))))
		if rec.Code >= 300 {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Title != want {
			t.Errorf("%s %s: title %q, want %q, %v", method, path, out.Title, want, err)
		}
		if th, err := store.GetThread(context.Background(), out.ID); err != nil || th.Title != want {
			t.Errorf("%s %s: stored title %q, %v", method, path, th.Title, err)
		}
		return out
	}
	title := map[string]any{"title": "use " + key}
	th := call(http.MethodPost, "/api/threads", map[string]any{"title": "use " + key, "targetId": db.DefaultLocalTargetID, "harness": "claude-code"})
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
	call(http.MethodPatch, "/api/threads/"+th.ID, title)
	bot := call(http.MethodPost, "/api/captains", map[string]any{"title": "use " + key, "targetId": db.DefaultLocalTargetID, "harness": "claude-code"})
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), bot.ID) })
	call(http.MethodPatch, "/api/captains/"+bot.ID, title)
}
