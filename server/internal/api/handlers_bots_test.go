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

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestBotsHomeSoulAndMemoryEndpoints(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()

	// A local target whose $HOME is a temp dir, so the bot's home never lands in the real ~/.ton618.
	home := t.TempDir()
	tgt, err := store.CreateTarget(ctx, protocol.ExecutionTarget{
		WorkspaceID: db.DefaultWorkspaceID, NodeID: db.DefaultLocalNodeID, Name: "bots-test " + filepath.Base(home),
		Kind: protocol.TargetKindLocal, DefaultCwd: home, Env: map[string]string{"HOME": home},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteTarget(context.Background(), tgt.ID) })

	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "", t.TempDir()))
	router := NewServer(Dependencies{Config: config.Load(), DB: store, NodeHub: hub}).Router()

	do := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		var rdr *bytes.Buffer
		if body != "" {
			rdr = bytes.NewBufferString(body)
		} else {
			rdr = &bytes.Buffer{}
		}
		req := httptest.NewRequest(method, path, rdr)
		req.Header.Set("Origin", "http://127.0.0.1:8618") // a person in the browser
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// POST /api/bots seeds SOUL.md from the soul field and starts the bot in its home.
	rec := do(http.MethodPost, "/api/bots", `{"name":"Release Bot","description":"Ships releases","targetId":"`+tgt.ID+`","soul":"# Release Bot\n\nShips releases on Tuesdays.\n\n## Never\n\n- force-push main"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/bots: %d %s", rec.Code, rec.Body.String())
	}
	var card protocol.CaptainCard
	if err := json.Unmarshal(rec.Body.Bytes(), &card); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), card.ID) })

	wantHome := filepath.Join(home, ".ton618", "bots", "release-bot-"+strings.ReplaceAll(card.ID, "-", "")[:8])
	if !card.IsCaptain || card.BotHome != wantHome || card.Cwd != wantHome {
		t.Fatalf("new bot: isCaptain=%v botHome=%q cwd=%q, want home %q", card.IsCaptain, card.BotHome, card.Cwd, wantHome)
	}
	for _, f := range []string{"SOUL.md", "MEMORY.md", "AGENTS.md", "CLAUDE.md", "memory"} {
		if _, err := os.Stat(filepath.Join(wantHome, f)); err != nil {
			t.Fatalf("%s missing in bot home: %v", f, err)
		}
	}

	// GET /api/bots lists it; GET /api/bots/{id} and the /api/captains/{id} alias return the card.
	rec = do(http.MethodGet, "/api/bots", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), card.ID) {
		t.Fatalf("GET /api/bots: %d", rec.Code)
	}
	for _, p := range []string{"/api/bots/" + card.ID, "/api/captains/" + card.ID} {
		rec = do(http.MethodGet, p, "")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"botHome":"`+wantHome+`"`) {
			t.Fatalf("GET %s: %d %s", p, rec.Code, rec.Body.String())
		}
	}

	// Soul.
	rec = do(http.MethodGet, "/api/bots/"+card.ID+"/soul", "")
	var soul protocol.BotSoul
	_ = json.Unmarshal(rec.Body.Bytes(), &soul)
	if rec.Code != http.StatusOK || soul.Soul != "# Release Bot\n\nShips releases on Tuesdays.\n\n## Never\n\n- force-push main" || soul.Starter || soul.Home != wantHome {
		t.Fatalf("GET soul: %d %+v", rec.Code, soul)
	}
	rec = do(http.MethodPut, "/api/bots/"+card.ID+"/soul", `{"soul":"# Release Bot\n\nOwner's words, with 'quotes' and $(no) expansion."}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT soul: %d %s", rec.Code, rec.Body.String())
	}
	if b, _ := os.ReadFile(filepath.Join(wantHome, "SOUL.md")); string(b) != "# Release Bot\n\nOwner's words, with 'quotes' and $(no) expansion.\n" {
		t.Fatalf("SOUL.md after PUT: %q", b)
	}
	if rec = do(http.MethodPut, "/api/bots/"+card.ID+"/soul", `{}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT soul without soul: %d", rec.Code)
	}

	// Memory: add a dated fact, dedupe, list memory/ notes.
	rec = do(http.MethodPost, "/api/bots/"+card.ID+"/memory", `{"fact":"Owner releases on Tuesdays","date":"2026-12-10"}`)
	var mem protocol.BotMemory
	_ = json.Unmarshal(rec.Body.Bytes(), &mem)
	if rec.Code != http.StatusCreated || mem.Added == nil || !*mem.Added || !strings.Contains(mem.Memory, "- 2026-12-10 Owner releases on Tuesdays\n") || mem.LineCap != 200 {
		t.Fatalf("POST memory: %d %+v", rec.Code, mem)
	}
	rec = do(http.MethodPost, "/api/bots/"+card.ID+"/memory", `{"fact":"owner releases on tuesdays"}`)
	_ = json.Unmarshal(rec.Body.Bytes(), &mem)
	if rec.Code != http.StatusOK || mem.Added == nil || *mem.Added {
		t.Fatalf("duplicate fact should not be added: %d %s", rec.Code, rec.Body.String())
	}
	if rec = do(http.MethodPost, "/api/bots/"+card.ID+"/memory", `{"fact":"two\nlines"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("multi-line fact: %d", rec.Code)
	}
	_ = os.WriteFile(filepath.Join(wantHome, "memory", "releases.md"), []byte("# Releases\n\n- v1 shipped\n"), 0o644)
	rec = do(http.MethodGet, "/api/bots/"+card.ID+"/memory", "")
	mem = protocol.BotMemory{}
	_ = json.Unmarshal(rec.Body.Bytes(), &mem)
	if rec.Code != http.StatusOK || len(mem.Notes) != 1 || mem.Notes[0].Path != "memory/releases.md" || mem.Notes[0].Content != "# Releases\n\n- v1 shipped\n" || mem.Added != nil {
		t.Fatalf("GET memory: %d %+v", rec.Code, mem)
	}

	// An existing captain with no home gets one lazily, keeping its cwd.
	legacy, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: tgt.ID, Title: "Old Captain", Cwd: "/work/repo",
		IsCaptain: true, CaptainDescription: "Legacy",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), legacy.ID) })
	rec = do(http.MethodGet, "/api/bots/"+legacy.ID+"/soul", "")
	_ = json.Unmarshal(rec.Body.Bytes(), &soul)
	if rec.Code != http.StatusOK || soul.Soul != "# Old Captain\n\nLegacy\n" {
		t.Fatalf("legacy soul: %d %s", rec.Code, rec.Body.String())
	}
	if got, _ := store.GetThread(ctx, legacy.ID); got.BotHome == "" || got.Cwd != "/work/repo" {
		t.Fatalf("legacy captain: botHome=%q cwd=%q", got.BotHome, got.Cwd)
	}

	// Non-bots are 404.
	plain, _ := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: tgt.ID, Title: "plain"})
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), plain.ID) })
	if rec = do(http.MethodGet, "/api/bots/"+plain.ID+"/memory", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("plain thread memory: %d", rec.Code)
	}

	// Workspace files: list, read, write, block read-only & traversal.
	rec = do(http.MethodPut, "/api/bots/"+card.ID+"/file", `{"path":"CREW.md","content":"# Crew Rules\n\nAlways run go test.\n"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT file CREW.md: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPut, "/api/bots/"+card.ID+"/file", `{"path":"reports/weekly.md","content":"# Weekly\n"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT file reports/weekly.md: %d %s", rec.Code, rec.Body.String())
	}
	if rec = do(http.MethodPut, "/api/bots/"+card.ID+"/file", `{"path":"AGENTS.md","content":"nope"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("PUT read-only AGENTS.md should be 403, got %d", rec.Code)
	}
	if rec = do(http.MethodGet, "/api/bots/"+card.ID+"/file?path=../etc/passwd", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("GET traversal should be 400, got %d", rec.Code)
	}
	rec = do(http.MethodGet, "/api/bots/"+card.ID+"/file?path=CREW.md", "")
	var fc protocol.BotFileContent
	_ = json.Unmarshal(rec.Body.Bytes(), &fc)
	if rec.Code != http.StatusOK || fc.Path != "CREW.md" || !strings.Contains(fc.Content, "Always run go test.") || !fc.Editable {
		t.Fatalf("GET file CREW.md: %d %+v", rec.Code, fc)
	}
	rec = do(http.MethodGet, "/api/bots/"+card.ID+"/files", "")
	var fl protocol.BotFilesResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &fl)
	if rec.Code != http.StatusOK || len(fl.Files) < 4 {
		t.Fatalf("GET files: %d %+v", rec.Code, fl)
	}

	// DELETE /api/bots/{id} archives the crew (they keep their captain, so they never land in
	// the owner's own thread list) and removes the bot.
	mkCrew := func(title string, status protocol.ThreadStatus) protocol.Thread {
		t.Helper()
		th, err := store.CreateThread(ctx, protocol.Thread{
			WorkspaceID: db.DefaultWorkspaceID, TargetID: tgt.ID, Title: title, CaptainID: card.ID, Status: status,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
		return th
	}
	idleCrew := mkCrew("crew-for-delete", protocol.ThreadStatusIdle)
	busyCrew := mkCrew("busy-crew-for-delete", protocol.ThreadStatusRunning)
	if rec = do(http.MethodDelete, "/api/bots/"+card.ID, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE /api/bots/{id}: %d %s", rec.Code, rec.Body.String())
	}
	for _, crew := range []protocol.Thread{idleCrew, busyCrew} {
		refreshed, err := store.GetThread(ctx, crew.ID)
		if err != nil || !refreshed.Archived || refreshed.Status != protocol.ThreadStatusArchived || refreshed.CaptainID != card.ID {
			t.Fatalf("crew %s should be archived with its captain kept on bot delete: %+v err=%v", crew.Title, refreshed, err)
		}
	}
	if _, err := store.GetThread(ctx, card.ID); err == nil {
		t.Fatal("bot thread should be deleted")
	}
}
