package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// What a captain remembered before the database had it is only in MEMORY.md. While that file can't be read, it is neither taken
// for an empty one nor written over, whoever asks: the page, an agent that adds something, a turn (TON-566).
func TestMemoryFileSurvivesAFailedRead(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads every file")
	}
	const old, added = "Remember the launch date.", "Use the blue cover."
	store := openAPITestDB(t)
	ctx := context.Background()
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "", ""))
	srv := NewServer(Dependencies{Config: config.Load(), DB: store, NodeHub: hub})
	router := srv.Router()
	for name, during := range map[string]func(t *testing.T, bot protocol.Thread, call func(method string, body any) string){
		"it is only looked at": func(_ *testing.T, _ protocol.Thread, call func(string, any) string) { call(http.MethodGet, nil) },
		"something is added": func(_ *testing.T, _ protocol.Thread, call func(string, any) string) {
			call(http.MethodPost, map[string]any{"text": added})
		},
		"a turn starts": func(t *testing.T, bot protocol.Thread, _ func(string, any) string) {
			if _, _, usedDB, err := srv.loadCaptainMemoryForPreamble(ctx, bot, nil); err != nil || !usedDB {
				t.Fatalf("memory of the turn: %v, %v", usedDB, err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			file := filepath.Join(home, "MEMORY.md")
			if err := os.WriteFile(file, []byte("# Memory\n\n- 2026-12-10 "+old+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			bot, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, CreatedByUserID: db.DefaultUserID,
				Title: "Memory " + uuid.NewString()[:6], IsCaptain: true, BotHome: home, Harness: protocol.HarnessClaudeCode})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.DeleteThread(context.Background(), bot.ID) })
			call := func(method string, body any) string {
				t.Helper()
				raw, _ := json.Marshal(body)
				req := httptest.NewRequest(method, "/api/captains/"+bot.ID+"/memory", bytes.NewReader(raw))
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				if rec.Code >= 300 {
					t.Fatalf("%s: %d %s", method, rec.Code, rec.Body)
				}
				return rec.Body.String()
			}

			if err := os.Chmod(file, 0); err != nil {
				t.Fatal(err)
			}
			during(t, bot, call)
			if imported, err := store.HasImportedCaptainMemory(ctx, bot.ID); err != nil || imported {
				t.Errorf("a file that wasn't read counts as imported (%v)", err)
			}
			if err := os.Chmod(file, 0o600); err != nil {
				t.Fatal(err)
			}
			if raw, err := os.ReadFile(file); err != nil || !strings.Contains(string(raw), old) {
				t.Errorf("the file was written over: %q, %v", raw, err)
			}
			if got := call(http.MethodGet, nil); !strings.Contains(got, old) {
				t.Errorf("not imported afterwards: %s", got)
			}
			call(http.MethodPost, map[string]any{"text": added + " Again."})
			raw, err := os.ReadFile(file)
			if err != nil || !strings.Contains(string(raw), old) || !strings.Contains(string(raw), added+" Again.") {
				t.Errorf("the file after the next change: %q, %v", raw, err)
			}
			if name == "something is added" && !strings.Contains(string(raw), added+"\n") {
				t.Errorf("what was added meanwhile is missing: %q", raw)
			}
		})
	}
}
