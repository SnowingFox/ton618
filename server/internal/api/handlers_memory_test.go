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

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestCaptainMemoryAuthzSecretScrubbingAndImportIdempotency(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "Mem API WS", Slug: "mem-api-" + strings.ToLower(t.Name())})
	if err != nil {
		t.Fatal(err)
	}
	otherWS, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "Other Mem WS", Slug: "other-mem-" + strings.ToLower(t.Name())})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = ANY($1)`, []string{ws.ID, otherWS.ID})
	})

	creator, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Email: "creator@mem.test", Name: "Creator", Role: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	editor, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Email: "editor@mem.test", Name: "Editor", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Email: "viewer@mem.test", Name: "Viewer", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	outsider, err := store.CreateUser(ctx, protocol.User{WorkspaceID: otherWS.ID, Email: "outsider@mem.test", Name: "Outsider", Role: "owner"})
	if err != nil {
		t.Fatal(err)
	}

	// Prepare a local home folder with a pre-existing MEMORY.md to verify first-read import + mirror.
	homeDir := t.TempDir()
	legacyMD := "# Memory\n\n- 2026-12-10 Legacy fact one\n- 2026-12-11 [decision] Legacy decision\n- 2026-12-12 Leaked ghp" + "_abcdefghijklmnopqrstuvwxyz1234567890\n"
	if err := os.WriteFile(filepath.Join(homeDir, "MEMORY.md"), []byte(legacyMD), 0o644); err != nil {
		t.Fatal(err)
	}
	localNodeID := "node-" + ws.ID
	if _, err := store.Pool().Exec(ctx, `
		INSERT INTO nodes (id, workspace_id, name, kind, status)
		VALUES ($1, $2, 'test-local', 'local', 'online')
		ON CONFLICT (id) DO NOTHING`, localNodeID, ws.ID); err != nil {
		t.Fatal(err)
	}
	localTgt, err := store.CreateTarget(ctx, protocol.ExecutionTarget{
		WorkspaceID: ws.ID,
		NodeID:      localNodeID,
		Name:        "local-mem-test",
		Kind:        protocol.TargetKindLocal,
		DefaultCwd:  homeDir,
		Env:         map[string]string{"HOME": homeDir},
	})
	if err != nil {
		t.Fatal(err)
	}

	bot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     ws.ID,
		TargetID:        localTgt.ID,
		Title:           "Workstream Billing",
		IsCaptain:       true,
		CaptainKind:     protocol.CaptainKindWorkstream,
		BotHome:         homeDir,
		Visibility:      "workspace",
		CreatedByUserID: creator.ID,
		EditorUserIDs:   []string{editor.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	privateBot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     ws.ID,
		TargetID:        localTgt.ID,
		Title:           "Private Captain",
		IsCaptain:       true,
		Visibility:      "private",
		CreatedByUserID: creator.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	crew1, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     ws.ID,
		TargetID:        localTgt.ID,
		Title:           "Crew One",
		CaptainID:       bot.ID,
		Visibility:      "workspace",
		CreatedByUserID: creator.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	crew2, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     ws.ID,
		TargetID:        localTgt.ID,
		Title:           "Crew Two",
		CaptainID:       bot.ID,
		Visibility:      "workspace",
		CreatedByUserID: creator.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	otherCrew, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     ws.ID,
		TargetID:        localTgt.ID,
		Title:           "Private Crew",
		CaptainID:       privateBot.ID,
		Visibility:      "private",
		CreatedByUserID: creator.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Cloud captain with saved bot_home_snapshot MEMORY.md (no sandbox running).
	cloudTgt, err := store.EnsureCloudTarget(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	cloudTargetID := cloudTgt.ID
	cloudBot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     ws.ID,
		TargetID:        cloudTargetID,
		Title:           "Cloud Workstream",
		IsCaptain:       true,
		CaptainKind:     protocol.CaptainKindWorkstream,
		Visibility:      "workspace",
		CreatedByUserID: creator.ID,
		EditorUserIDs:   []string{editor.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveBotHomeSnapshot(ctx, cloudBot.ID, db.BotHomeSnapshot{
		Memory: "# Memory\n\n- 2026-12-15 Cloud snapshot fact\n",
	}); err != nil {
		t.Fatal(err)
	}

	tokens := map[string]auth.Principal{
		"tok_creator":  {Kind: auth.PrincipalUser, WorkspaceID: ws.ID, UserID: creator.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}},
		"tok_editor":   {Kind: auth.PrincipalUser, WorkspaceID: ws.ID, UserID: editor.ID, Role: auth.RoleMember, Scopes: []auth.Scope{auth.ScopeAll}},
		"tok_viewer":   {Kind: auth.PrincipalUser, WorkspaceID: ws.ID, UserID: viewer.ID, Role: auth.RoleMember, Scopes: []auth.Scope{auth.ScopeAll}},
		"tok_outsider": {Kind: auth.PrincipalUser, WorkspaceID: otherWS.ID, UserID: outsider.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}},
		"tt_crew1":     {Kind: auth.PrincipalTurn, WorkspaceID: ws.ID, ThreadID: crew1.ID, TurnID: "tu-c1"},
		"tt_crew2":     {Kind: auth.PrincipalTurn, WorkspaceID: ws.ID, ThreadID: crew2.ID, TurnID: "tu-c2"},
		"tt_other":     {Kind: auth.PrincipalTurn, WorkspaceID: ws.ID, ThreadID: otherCrew.ID, TurnID: "tu-other"},
	}

	hub := node.NewNodeHub(ws.ID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(localNodeID, ws.ID, "", homeDir))

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	router := NewServer(Dependencies{
		Config:  cfg,
		DB:      store,
		NodeHub: hub,
		Auth:    fakeResolver{tokens: tokens},
	}).Router()

	doJSON := func(tok, method, path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			if err := json.NewEncoder(&buf).Encode(body); err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequest(method, path, &buf)
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// 1. First read imports legacy MEMORY.md idempotently, skipping secret lines.
	rec := doJSON("tok_creator", http.MethodGet, "/api/captains/"+bot.ID+"/memory", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET memory status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listRes protocol.CaptainMemoryListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &listRes); err != nil {
		t.Fatal(err)
	}
	if len(listRes.Entries) != 2 || !listRes.CanEdit {
		t.Fatalf("expected 2 imported entries + canEdit=true, got %+v", listRes)
	}
	for _, e := range listRes.Entries {
		if strings.Contains(e.Text, "ghp_") {
			t.Fatalf("secret line must not be imported: %+v", e)
		}
	}

	// Delete one imported entry, then re-read: must stay deleted (import runs once).
	delRec := doJSON("tok_creator", http.MethodDelete, "/api/captains/"+bot.ID+"/memory/"+listRes.Entries[0].ID, nil)
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE imported entry status=%d body=%s", delRec.Code, delRec.Body.String())
	}
	rec2 := doJSON("tok_creator", http.MethodGet, "/api/captains/"+bot.ID+"/memory", nil)
	var listRes2 protocol.CaptainMemoryListResponse
	_ = json.Unmarshal(rec2.Body.Bytes(), &listRes2)
	if len(listRes2.Entries) != 1 {
		t.Fatalf("deleted imported entry reappeared: got %d entries", len(listRes2.Entries))
	}

	// 2. Cloud captain imports from bot_home_snapshot without waking any sandbox, and writes mirror back to snapshot.
	cloudGet := doJSON("tok_editor", http.MethodGet, "/api/captains/"+cloudBot.ID+"/memory", nil)
	if cloudGet.Code != http.StatusOK {
		t.Fatalf("cloud GET status=%d body=%s", cloudGet.Code, cloudGet.Body.String())
	}
	var cloudList protocol.CaptainMemoryListResponse
	_ = json.Unmarshal(cloudGet.Body.Bytes(), &cloudList)
	if len(cloudList.Entries) != 1 || cloudList.Entries[0].Text != "Cloud snapshot fact" {
		t.Fatalf("expected cloud snapshot import, got %+v", cloudList.Entries)
	}

	// 3. Secret scrubbing refuses secrets on create, patch, and legacy /api/bots/{id}/memory.
	for _, bad := range []map[string]any{
		{"kind": "fact", "text": "Use key sk-" + "ant-api03-abcdefghijklmnopqrstuvwxyz123456"},
		{"kind": "learning", "text": "Safe title", "detail": "Authorization: Bearer supersecrettokenvalue12345"},
	} {
		r := doJSON("tok_creator", http.MethodPost, "/api/captains/"+bot.ID+"/memory", bad)
		if r.Code != http.StatusBadRequest || !strings.Contains(r.Body.String(), "secret_detected") {
			t.Fatalf("expected 400 secret_detected, got %d %s", r.Code, r.Body.String())
		}
	}
	legacySecret := doJSON("tok_creator", http.MethodPost, "/api/bots/"+bot.ID+"/memory", map[string]any{
		"fact": "token ghp" + "_abcdefghijklmnopqrstuvwxyz1234567890",
	})
	if legacySecret.Code != http.StatusBadRequest || !strings.Contains(legacySecret.Body.String(), "secret_detected") {
		t.Fatalf("legacy endpoint must refuse secrets, got %d %s", legacySecret.Code, legacySecret.Body.String())
	}

	// 4. Authz: private captain returns 404 to non-members & outsiders.
	if r := doJSON("tok_viewer", http.MethodGet, "/api/captains/"+privateBot.ID+"/memory", nil); r.Code != http.StatusNotFound {
		t.Fatalf("viewer reading private captain expected 404, got %d", r.Code)
	}
	if r := doJSON("tok_outsider", http.MethodGet, "/api/captains/"+bot.ID+"/memory", nil); r.Code != http.StatusNotFound {
		t.Fatalf("outsider reading workspace captain expected 404, got %d", r.Code)
	}

	// 5. View-only member can read (canEdit=false) but gets 403 on write.
	vGet := doJSON("tok_viewer", http.MethodGet, "/api/captains/"+bot.ID+"/memory", nil)
	if vGet.Code != http.StatusOK {
		t.Fatalf("viewer GET expected 200, got %d", vGet.Code)
	}
	var vList protocol.CaptainMemoryListResponse
	_ = json.Unmarshal(vGet.Body.Bytes(), &vList)
	if vList.CanEdit {
		t.Fatalf("expected viewer canEdit=false")
	}
	if r := doJSON("tok_viewer", http.MethodPost, "/api/captains/"+bot.ID+"/memory", map[string]any{"kind": "fact", "text": "viewer write"}); r.Code != http.StatusForbidden {
		t.Fatalf("viewer POST expected 403, got %d", r.Code)
	}

	// 6. Editor can create, pin, edit, and mirror updates MEMORY.md on disk.
	edPost := doJSON("tok_editor", http.MethodPost, "/api/captains/"+bot.ID+"/memory", map[string]any{
		"kind":   "preference",
		"text":   "Prefer restrained UI cards",
		"detail": "Match hairline borders and @ton618/ui buttons.",
		"pinned": true,
	})
	if edPost.Code != http.StatusCreated {
		t.Fatalf("editor POST expected 201, got %d %s", edPost.Code, edPost.Body.String())
	}
	var edMut protocol.CaptainMemoryMutationResponse
	_ = json.Unmarshal(edPost.Body.Bytes(), &edMut)
	if edMut.Entry.Source != protocol.MemorySourcePerson || edMut.Entry.AuthorName != "Editor" || !edMut.Entry.Pinned {
		t.Fatalf("unexpected editor entry: %+v", edMut.Entry)
	}
	mirrorBytes, err := os.ReadFile(filepath.Join(homeDir, "MEMORY.md"))
	if err != nil || !strings.Contains(string(mirrorBytes), "Prefer restrained UI cards") {
		t.Fatalf("MEMORY.md mirror was not updated: err=%v body=%s", err, string(mirrorBytes))
	}

	// 7. Turn token rules:
	// - Crew of bot may ADD to bot's memory.
	c1Post := doJSON("tt_crew1", http.MethodPost, "/api/captains/"+bot.ID+"/memory", map[string]any{
		"kind": "learning",
		"text": "Run go-test.sh against throwaway DB",
	})
	if c1Post.Code != http.StatusCreated {
		t.Fatalf("crew1 POST expected 201, got %d %s", c1Post.Code, c1Post.Body.String())
	}
	var c1Mut protocol.CaptainMemoryMutationResponse
	_ = json.Unmarshal(c1Post.Body.Bytes(), &c1Mut)
	if c1Mut.Entry.Source != protocol.MemorySourceAgent || c1Mut.Entry.SourceThreadID != crew1.ID {
		t.Fatalf("unexpected crew1 entry provenance: %+v", c1Mut.Entry)
	}

	// - Crew1 CANNOT delete or edit Editor's entry (403).
	if r := doJSON("tt_crew1", http.MethodDelete, "/api/captains/"+bot.ID+"/memory/"+edMut.Entry.ID, nil); r.Code != http.StatusForbidden {
		t.Fatalf("crew1 deleting human entry expected 403, got %d", r.Code)
	}
	if r := doJSON("tt_crew1", http.MethodPatch, "/api/captains/"+bot.ID+"/memory/"+edMut.Entry.ID, map[string]any{"text": "hijacked"}); r.Code != http.StatusForbidden {
		t.Fatalf("crew1 editing human entry expected 403, got %d", r.Code)
	}

	// - Crew2 CANNOT delete Crew1's entry (403).
	if r := doJSON("tt_crew2", http.MethodDelete, "/api/captains/"+bot.ID+"/memory/"+c1Mut.Entry.ID, nil); r.Code != http.StatusForbidden {
		t.Fatalf("crew2 deleting crew1 entry expected 403, got %d", r.Code)
	}

	// - Crew1 CAN edit and delete its own entry.
	if r := doJSON("tt_crew1", http.MethodPatch, "/api/captains/"+bot.ID+"/memory/"+c1Mut.Entry.ID, map[string]any{"pinned": true}); r.Code != http.StatusOK {
		t.Fatalf("crew1 editing own entry expected 200, got %d %s", r.Code, r.Body.String())
	}
	if r := doJSON("tt_crew1", http.MethodDelete, "/api/captains/"+bot.ID+"/memory/"+c1Mut.Entry.ID, nil); r.Code != http.StatusOK {
		t.Fatalf("crew1 deleting own entry expected 200, got %d %s", r.Code, r.Body.String())
	}

	// - Crew of privateBot CANNOT write to bot's memory (403).
	if r := doJSON("tt_other", http.MethodPost, "/api/captains/"+bot.ID+"/memory", map[string]any{"kind": "fact", "text": "cross-captain"}); r.Code != http.StatusForbidden {
		t.Fatalf("other crew writing to unrelated captain expected 403, got %d", r.Code)
	}

	// 8. Side-thread turn token under captain: gets its OWN thread ID provenance and CANNOT mutate
	// entries authored by its parent captain (Astra review finding).
	sideThread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     ws.ID,
		TargetID:        localTgt.ID,
		Title:           "Side Thread",
		ParentThreadID:  bot.ID,
		Visibility:      "workspace",
		CreatedByUserID: creator.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	tokens["tt_captain"] = auth.Principal{Kind: auth.PrincipalTurn, WorkspaceID: ws.ID, ThreadID: bot.ID, TurnID: "tu-cap"}
	tokens["tt_side"] = auth.Principal{Kind: auth.PrincipalTurn, WorkspaceID: ws.ID, ThreadID: sideThread.ID, TurnID: "tu-side"}

	capPost := doJSON("tt_captain", http.MethodPost, "/api/captains/"+bot.ID+"/memory", map[string]any{
		"kind": "decision",
		"text": "Parent captain authored decision",
	})
	if capPost.Code != http.StatusCreated {
		t.Fatalf("captain POST expected 201, got %d %s", capPost.Code, capPost.Body.String())
	}
	var capMut protocol.CaptainMemoryMutationResponse
	_ = json.Unmarshal(capPost.Body.Bytes(), &capMut)
	if capMut.Entry.SourceThreadID != bot.ID {
		t.Fatalf("expected captain sourceThreadId=%s, got %q", bot.ID, capMut.Entry.SourceThreadID)
	}

	// Side thread may add (recorded under sideThread.ID, NOT parent bot.ID).
	sidePost := doJSON("tt_side", http.MethodPost, "/api/captains/"+bot.ID+"/memory", map[string]any{
		"kind": "learning",
		"text": "Side thread learning",
	})
	if sidePost.Code != http.StatusCreated {
		t.Fatalf("side thread POST expected 201, got %d %s", sidePost.Code, sidePost.Body.String())
	}
	var sideMut protocol.CaptainMemoryMutationResponse
	_ = json.Unmarshal(sidePost.Body.Bytes(), &sideMut)
	if sideMut.Entry.SourceThreadID != sideThread.ID {
		t.Fatalf("side thread entry must record real sideThread.ID=%s, got %q", sideThread.ID, sideMut.Entry.SourceThreadID)
	}
	// Side thread CANNOT edit or delete parent captain's entry (403).
	if r := doJSON("tt_side", http.MethodPatch, "/api/captains/"+bot.ID+"/memory/"+capMut.Entry.ID, map[string]any{"archived": true}); r.Code != http.StatusForbidden {
		t.Fatalf("side thread editing parent captain entry expected 403, got %d", r.Code)
	}
	if r := doJSON("tt_side", http.MethodDelete, "/api/captains/"+bot.ID+"/memory/"+capMut.Entry.ID, nil); r.Code != http.StatusForbidden {
		t.Fatalf("side thread deleting parent captain entry expected 403, got %d", r.Code)
	}
	// Side thread CAN delete its own entry.
	if r := doJSON("tt_side", http.MethodDelete, "/api/captains/"+bot.ID+"/memory/"+sideMut.Entry.ID, nil); r.Code != http.StatusOK {
		t.Fatalf("side thread deleting own entry expected 200, got %d", r.Code)
	}

	// 9. Offset pagination via HTTP query params.
	pg1 := doJSON("tok_creator", http.MethodGet, "/api/captains/"+bot.ID+"/memory?limit=2&offset=0", nil)
	if pg1.Code != http.StatusOK {
		t.Fatalf("paged GET 1 expected 200, got %d", pg1.Code)
	}
	var pg1Res protocol.CaptainMemoryListResponse
	_ = json.Unmarshal(pg1.Body.Bytes(), &pg1Res)
	if len(pg1Res.Entries) != 2 || !pg1Res.HasMore || pg1Res.NextOffset != 2 {
		t.Fatalf("page 1 expected len=2 hasMore=true nextOffset=2, got %+v", pg1Res)
	}
	pg2 := doJSON("tok_creator", http.MethodGet, "/api/captains/"+bot.ID+"/memory?limit=2&offset=2", nil)
	var pg2Res protocol.CaptainMemoryListResponse
	_ = json.Unmarshal(pg2.Body.Bytes(), &pg2Res)
	if len(pg2Res.Entries) != 1 || pg2Res.HasMore {
		t.Fatalf("page 2 expected len=1 hasMore=false, got %+v", pg2Res)
	}

	// 10. Private captain memory.updated realtime event is scoped ONLY to the private captain's
	// audience (and ownerless private captains fail closed rather than broadcasting workspace-wide).
	if ev, ok := memoryUpdatedEvent(privateBot); !ok || len(ev.OnlyUserIDs) != 1 || ev.OnlyUserIDs[0] != creator.ID {
		t.Fatalf("expected privateBot event scoped to [%s], got ok=%v ev=%+v", creator.ID, ok, ev)
	}
	if _, ok := memoryUpdatedEvent(protocol.Thread{ID: "p-no-owner", WorkspaceID: ws.ID, Visibility: "private"}); ok {
		t.Fatalf("ownerless private captain must fail closed on realtime broadcast")
	}
	if ev, ok := memoryUpdatedEvent(bot); !ok || len(ev.OnlyUserIDs) != 0 {
		t.Fatalf("workspace captain event should broadcast to workspace, got ok=%v only=%v", ok, ev.OnlyUserIDs)
	}
}
