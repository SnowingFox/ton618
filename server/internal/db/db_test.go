package db_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func openTestDB(t *testing.T) *db.DB {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = config.DefaultDatabaseURL
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	store, err := db.Open(ctx, dsn)
	if err != nil {
		t.Skipf("skipping postgres integration test (unreachable at %s): %v", dsn, err)
	}
	t.Cleanup(func() { store.Close() })

	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("second Migrate failed: %v", err)
	}
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatalf("SeedLocalDefaults failed: %v", err)
	}
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatalf("second SeedLocalDefaults failed: %v", err)
	}
	return store
}

func TestSeedLocalDefaultsAndRepositories(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()

	ws, err := store.GetWorkspace(ctx, db.DefaultWorkspaceID)
	if err != nil || ws.Slug != "default" {
		t.Fatalf("expected default workspace, got %+v err=%v", ws, err)
	}
	u, err := store.GetUser(ctx, db.DefaultUserID)
	if err != nil || u.Email != db.DefaultUserEmail || u.Role != "owner" {
		t.Fatalf("expected default owner user, got %+v err=%v", u, err)
	}
	prefs, err := store.GetUserPreferences(ctx, db.DefaultUserID)
	if err != nil || prefs.DefaultHarness == "" || prefs.ThemeMode == "" || prefs.ColorTheme == "" {
		t.Fatalf("unexpected default preferences: %+v err=%v", prefs, err)
	}
	localNode, err := store.GetNode(ctx, db.DefaultLocalNodeID)
	if err != nil || !localNode.Embedded {
		t.Fatalf("unexpected default local node: %+v err=%v", localNode, err)
	}
	localTarget, err := store.GetTarget(ctx, db.DefaultLocalTargetID)
	if err != nil || localTarget.Kind != protocol.TargetKindLocal || !localTarget.IsDefault {
		t.Fatalf("unexpected default local target: %+v err=%v", localTarget, err)
	}

	// Target CRUD + probe cache update
	sshTarget, err := store.CreateTarget(ctx, protocol.ExecutionTarget{
		WorkspaceID: db.DefaultWorkspaceID,
		NodeID:      db.DefaultLocalNodeID,
		Name:        "Test Devbox " + uuid.NewString()[:8],
		Kind:        protocol.TargetKindSSH,
		SSH:         &protocol.SSHTargetConfig{Host: "devbox-cn"},
	})
	if err != nil {
		t.Fatalf("CreateTarget: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteTarget(context.Background(), sshTarget.ID) })

	probed, err := store.UpdateTargetProbe(ctx, sshTarget.ID, protocol.TargetStatusOnline, "", []protocol.HarnessProbeInfo{
		{
			Harness:   protocol.HarnessClaudeCode,
			Installed: true,
			Version:   "2.1.0",
			AuthState: protocol.AuthStateSubscription,
			ProbedAt:  time.Now().UTC().Format(time.RFC3339Nano),
		},
	})
	if err != nil || probed.Status != protocol.TargetStatusOnline || len(probed.Harnesses) != 1 || !probed.Harnesses[0].Installed {
		t.Fatalf("UpdateTargetProbe: %+v err=%v", probed, err)
	}

	// Project CRUD
	proj, err := store.CreateProject(ctx, protocol.Project{
		WorkspaceID:    db.DefaultWorkspaceID,
		TargetID:       db.DefaultLocalTargetID,
		Name:           "Test Project",
		Cwd:            "/tmp/ton618-test-proj",
		DefaultBranch:  "main",
		DefaultHarness: protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteProject(context.Background(), proj.ID) })

	// ProviderConfig CRUD (never leaks APIKey in JSON!)
	prov, err := store.CreateProviderConfig(ctx, protocol.ProviderConfig{
		WorkspaceID: db.DefaultWorkspaceID,
		Kind:        "openrouter",
		RouteKind:   protocol.RouteKindBYOK,
		Name:        "OpenRouter Test",
		BaseURL:     "https://openrouter.ai/api/v1",
		APIKey:      "sk-secret-test-key-9999",
		Models:      []string{"anthropic/claude-sonnet-4"},
		Enabled:     true,
	})
	if err != nil {
		t.Fatalf("CreateProviderConfig: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteProviderConfig(context.Background(), prov.ID) })
	if !prov.HasAPIKey || prov.APIKeyHint == "" {
		t.Fatalf("expected HasAPIKey=true and hint, got %+v", prov)
	}
	rawJSON, _ := json.Marshal(prov)
	if strings.Contains(string(rawJSON), "sk-secret-test-key-9999") {
		t.Fatalf("API key leaked into JSON: %s", string(rawJSON))
	}

	// Quotas upsert & list
	acct := "test-" + uuid.NewString()[:8]
	q, err := store.UpsertQuota(ctx, protocol.QuotaStatus{
		WorkspaceID:  db.DefaultWorkspaceID,
		TargetID:     db.DefaultLocalTargetID,
		NodeID:       db.DefaultLocalNodeID,
		Provider:     "codex",
		Source:       protocol.QuotaSourceMagpie,
		AccountLabel: acct,
		PlanTier:     "plus",
		AuthState:    protocol.AuthStateSubscription,
		Balance:      "100 credits",
		Windows:      []protocol.QuotaWindow{{ID: "5h", Label: "5 hours", UsedPercent: 42.5, LeftPercent: 57.5}},
	})
	if err != nil || len(q.Windows) != 1 || q.Windows[0].UsedPercent != 42.5 {
		t.Fatalf("UpsertQuota: %+v err=%v", q, err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM subscription_quotas WHERE id = $1`, q.ID)
	})

	// MCP Server CRUD
	mcp, err := store.CreateMCPServer(ctx, protocol.MCPServer{
		WorkspaceID: db.DefaultWorkspaceID,
		ProjectID:   proj.ID,
		Name:        "filesystem",
		Transport:   "stdio",
		Command:     "npx",
		Args:        []string{"-y", "@modelcontextprotocol/server-filesystem"},
		Enabled:     true,
	})
	if err != nil {
		t.Fatalf("CreateMCPServer: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteMCPServer(context.Background(), mcp.ID) })
}

func TestThreadAtomicAppendEventConcurrency(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()

	thread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     db.DefaultWorkspaceID,
		TargetID:        db.DefaultLocalTargetID,
		CreatedByUserID: db.DefaultUserID,
		Title:           "Concurrency Test Thread",
		Harness:         protocol.HarnessClaudeCode,
		ModelKey:        "claude-opus-5-5",
		RouteID:         "subscription:claude",
		Effort:          protocol.EffortHigh,
	})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), thread.ID) })

	turn, err := store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID:    thread.ID,
		UserID:      db.DefaultUserID,
		UserMessage: "hello world",
		Harness:     protocol.HarnessClaudeCode,
		ModelKey:    "claude-opus-5-5",
		RouteID:     "subscription:claude",
		Status:      protocol.TurnStatusRunning,
	})
	if err != nil {
		t.Fatalf("CreateTurn: %v", err)
	}

	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	seqs := make(chan int64, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ev, err := store.AppendEvent(ctx, thread.ID, turn.ID, "text_delta", protocol.StreamEvent{
				Type:   "text_delta",
				TurnID: turn.ID,
				Delta:  "chunk",
			})
			if err != nil {
				errs <- err
				return
			}
			seqs <- ev.Seq
		}()
	}
	wg.Wait()
	close(errs)
	close(seqs)

	for err := range errs {
		t.Fatalf("concurrent AppendEvent failed: %v", err)
	}

	seen := make(map[int64]bool, workers)
	for seq := range seqs {
		if seen[seq] {
			t.Fatalf("duplicate seq assigned: %d", seq)
		}
		seen[seq] = true
	}
	for s := int64(1); s <= workers; s++ {
		if !seen[s] {
			t.Fatalf("missing seq %d", s)
		}
	}

	replayed, err := store.ListEventsAfterSeq(ctx, thread.ID, 5, 100)
	if err != nil {
		t.Fatalf("ListEventsAfterSeq: %v", err)
	}
	if len(replayed) != workers-5 {
		t.Fatalf("expected %d replayed events, got %d", workers-5, len(replayed))
	}
	if replayed[0].Seq != 6 || replayed[len(replayed)-1].Seq != workers {
		t.Fatalf("unexpected replay bounds: first=%d last=%d", replayed[0].Seq, replayed[len(replayed)-1].Seq)
	}

	// Upsert block + usage + GetThreadDetail
	block, err := store.UpsertBlock(ctx, protocol.ChatBlock{
		ThreadID: thread.ID,
		TurnID:   turn.ID,
		Kind:     protocol.BlockKindText,
		Content:  "initial",
		Seq:      1,
	})
	if err != nil {
		t.Fatalf("UpsertBlock insert: %v", err)
	}
	block.Content = "final answer"
	if _, err := store.UpsertBlock(ctx, block); err != nil {
		t.Fatalf("UpsertBlock update: %v", err)
	}

	if _, err := store.InsertTurnUsage(ctx, protocol.TurnUsage{
		TurnID:       turn.ID,
		ThreadID:     thread.ID,
		Provider:     "anthropic",
		ModelKey:     "claude-opus-5-5",
		InputTokens:  1200,
		OutputTokens: 350,
		CostUSD:      0.012,
	}); err != nil {
		t.Fatalf("InsertTurnUsage: %v", err)
	}

	detail, err := store.GetThreadDetail(ctx, thread.ID)
	if err != nil {
		t.Fatalf("GetThreadDetail: %v", err)
	}
	if detail.LatestSeq != workers {
		t.Fatalf("expected detail.LatestSeq=%d, got %d", workers, detail.LatestSeq)
	}
	if detail.Thread.LastUsage == nil || detail.Thread.LastUsage.InputTokens != 1200 || detail.Thread.TotalCostUSD < 0.011 {
		t.Fatalf("unexpected accumulated thread usage: %+v", detail.Thread)
	}
	if len(detail.Turns) != 1 || detail.Turns[0].Usage == nil || detail.Turns[0].Usage.OutputTokens != 350 {
		t.Fatalf("expected turn with attached usage, got %+v", detail.Turns)
	}
	if len(detail.Blocks) != 1 || detail.Blocks[0].Content != "final answer" {
		t.Fatalf("expected updated block, got %+v", detail.Blocks)
	}

	// Add a second turn + block + usage + steer event, then verify DeleteTurnsFrom(2) cleans turn 2 while keeping turn 1.
	turn2, err := store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID:    thread.ID,
		UserID:      db.DefaultUserID,
		UserMessage: "second message",
		Harness:     protocol.HarnessClaudeCode,
		ModelKey:    "claude-opus-5-5",
		RouteID:     "subscription:claude",
		Status:      protocol.TurnStatusCompleted,
	})
	if err != nil {
		t.Fatalf("CreateTurn 2: %v", err)
	}
	if _, err := store.UpsertBlock(ctx, protocol.ChatBlock{
		ThreadID: thread.ID,
		TurnID:   turn2.ID,
		Kind:     protocol.BlockKindText,
		Content:  "turn 2 answer",
		Seq:      99,
	}); err != nil {
		t.Fatalf("UpsertBlock turn2: %v", err)
	}
	if _, err := store.AppendEvent(ctx, thread.ID, turn2.ID, "turn_steered", protocol.StreamEvent{
		Type:      "turn_steered",
		TurnID:    turn2.ID,
		SteerID:   "steer-db-1",
		Text:      "steer turn 2",
		SteerText: "steer turn 2",
		Attachments: []protocol.TurnAttachment{
			{ID: "att-1", Kind: "image", Name: "shot.png", DataURL: "data:image/png;base64,AA=="},
		},
	}); err != nil {
		t.Fatalf("AppendEvent turn_steered: %v", err)
	}
	if _, err := store.InsertTurnUsage(ctx, protocol.TurnUsage{
		TurnID:       turn2.ID,
		ThreadID:     thread.ID,
		Provider:     "anthropic",
		ModelKey:     "claude-opus-5-5",
		InputTokens:  500,
		OutputTokens: 100,
		CostUSD:      0.005,
	}); err != nil {
		t.Fatalf("InsertTurnUsage turn2: %v", err)
	}

	detailBeforeDelete, err := store.GetThreadDetail(ctx, thread.ID)
	if err != nil {
		t.Fatalf("GetThreadDetail before delete: %v", err)
	}
	if len(detailBeforeDelete.Turns) != 2 || len(detailBeforeDelete.Turns[1].Steers) != 1 || detailBeforeDelete.Turns[1].Steers[0] != "steer turn 2" {
		t.Fatalf("expected turn 2 steer hydrated, got %+v", detailBeforeDelete.Turns)
	}
	var sawSteerBlock bool
	for _, b := range detailBeforeDelete.Blocks {
		if b.Kind == protocol.BlockKindSteer && b.SteerID == "steer-db-1" && b.Text == "steer turn 2" && len(b.Attachments) == 1 {
			sawSteerBlock = true
			break
		}
	}
	if !sawSteerBlock {
		t.Fatalf("expected synthesized chronological BlockKindSteer with attachment, got %+v", detailBeforeDelete.Blocks)
	}

	if err := store.DeleteTurnsFrom(ctx, thread.ID, 2); err != nil {
		t.Fatalf("DeleteTurnsFrom(2): %v", err)
	}
	detailAfterDelete, err := store.GetThreadDetail(ctx, thread.ID)
	if err != nil {
		t.Fatalf("GetThreadDetail after delete: %v", err)
	}
	if len(detailAfterDelete.Turns) != 1 || detailAfterDelete.Turns[0].ID != turn.ID {
		t.Fatalf("expected only turn 1 to remain, got %+v", detailAfterDelete.Turns)
	}
	if len(detailAfterDelete.Blocks) != 1 || detailAfterDelete.Blocks[0].TurnID != turn.ID {
		t.Fatalf("expected only turn 1 blocks to remain, got %+v", detailAfterDelete.Blocks)
	}
	if detailAfterDelete.Thread.MessageCount != 1 || detailAfterDelete.Thread.LastTurnID != turn.ID {
		t.Fatalf("expected reconciled thread counters, got %+v", detailAfterDelete.Thread)
	}
}

func TestMigration003CaptainsPermissionsAndUsageAnalytics(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()

	// Verify 003 migration applied and default permission_mode is bypassPermissions.
	var hasMig bool
	if err := store.Pool().QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = '003_captains_and_permissions.sql')`).Scan(&hasMig); err != nil || !hasMig {
		t.Fatalf("expected migration 003_captains_and_permissions.sql applied, hasMig=%v err=%v", hasMig, err)
	}

	// Create a Captain thread without specifying PermissionMode -> defaults to bypassPermissions.
	captain, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:        db.DefaultWorkspaceID,
		TargetID:           db.DefaultLocalTargetID,
		CreatedByUserID:    db.DefaultUserID,
		Title:              "Release Captain",
		Harness:            protocol.HarnessClaudeCode,
		ModelKey:           "claude-opus-5-5",
		IsCaptain:          true,
		CaptainDescription: "Coordinates backend and frontend releases",
		CaptainAvatar:      &protocol.CaptainAvatar{Kind: "emoji", Value: "🧭", Background: "#1e293b"},
	})
	if err != nil {
		t.Fatalf("CreateThread captain failed: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), captain.ID) })

	if captain.PermissionMode != "bypassPermissions" {
		t.Fatalf("expected default permissionMode=bypassPermissions, got %q", captain.PermissionMode)
	}
	if !captain.IsCaptain || captain.CaptainDescription != "Coordinates backend and frontend releases" || captain.CaptainAvatar == nil || captain.CaptainAvatar.Value != "🧭" {
		t.Fatalf("unexpected hydrated captain fields: %+v", captain)
	}

	// Create a crew thread and assign/release it via SetThreadCaptain.
	crew, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     db.DefaultWorkspaceID,
		TargetID:        db.DefaultLocalTargetID,
		CreatedByUserID: db.DefaultUserID,
		Title:           "Crew Worker",
		Harness:         protocol.HarnessCodex,
		ModelKey:        "gpt-6.2-sol",
		CaptainID:       captain.ID,
	})
	if err != nil {
		t.Fatalf("CreateThread crew failed: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), crew.ID) })

	if crew.PermissionMode != "bypassPermissions" || crew.CaptainID != captain.ID {
		t.Fatalf("unexpected crew thread: %+v", crew)
	}

	onlyCaptains := true
	caps, err := store.ListThreads(ctx, db.ThreadFilter{WorkspaceID: db.DefaultWorkspaceID, IsCaptain: &onlyCaptains})
	if err != nil {
		t.Fatalf("ListThreads captains failed: %v", err)
	}
	foundCaptain := false
	for _, c := range caps {
		if c.ID == captain.ID {
			foundCaptain = true
		}
		if !c.IsCaptain {
			t.Fatalf("expected only captain threads, got non-captain %+v", c)
		}
	}
	if !foundCaptain {
		t.Fatalf("created captain %s not found in IsCaptain filter", captain.ID)
	}

	crewList, err := store.ListThreads(ctx, db.ThreadFilter{WorkspaceID: db.DefaultWorkspaceID, CaptainID: captain.ID})
	if err != nil || len(crewList) != 1 || crewList[0].ID != crew.ID {
		t.Fatalf("expected 1 crew member for captain, got %+v (err=%v)", crewList, err)
	}

	// Seed turns + turn_usage across two harnesses and verify QueryUsageAnalytics.
	t1, err := store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID:    captain.ID,
		UserID:      db.DefaultUserID,
		UserMessage: "Plan release",
		Harness:     protocol.HarnessClaudeCode,
		ModelKey:    "claude-opus-5-5",
		Status:      protocol.TurnStatusCompleted,
	})
	if err != nil {
		t.Fatalf("CreateTurn t1: %v", err)
	}
	dur1 := int64(1400)
	_, _ = store.UpdateTurnStatus(ctx, t1.ID, protocol.TurnStatusCompleted, "", "", &dur1)
	if _, err := store.InsertTurnUsage(ctx, protocol.TurnUsage{
		TurnID:           t1.ID,
		ThreadID:         captain.ID,
		Provider:         "anthropic",
		ModelKey:         "claude-opus-5-5",
		InputTokens:      2000,
		OutputTokens:     500,
		CacheReadTokens:  800,
		CacheWriteTokens: 200,
		ReasoningTokens:  100,
		CostUSD:          0.045,
	}); err != nil {
		t.Fatalf("InsertTurnUsage t1: %v", err)
	}

	t2, err := store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID:    crew.ID,
		UserID:      db.DefaultUserID,
		UserMessage: "Run tests",
		Harness:     protocol.HarnessCodex,
		ModelKey:    "gpt-6.2-sol",
		Status:      protocol.TurnStatusCompleted,
	})
	if err != nil {
		t.Fatalf("CreateTurn t2: %v", err)
	}
	dur2 := int64(900)
	_, _ = store.UpdateTurnStatus(ctx, t2.ID, protocol.TurnStatusCompleted, "", "", &dur2)
	if _, err := store.InsertTurnUsage(ctx, protocol.TurnUsage{
		TurnID:          t2.ID,
		ThreadID:        crew.ID,
		Provider:        "openai",
		ModelKey:        "gpt-6.2-sol",
		InputTokens:     1000,
		OutputTokens:    400,
		ReasoningTokens: 50,
		CostUSD:         0.015,
	}); err != nil {
		t.Fatalf("InsertTurnUsage t2: %v", err)
	}

	now := time.Now().UTC()
	from := now.Add(-2 * time.Hour)
	to := now.Add(time.Minute)

	allAnalytics, err := store.QueryUsageAnalytics(ctx, db.DefaultWorkspaceID, &from, &to, "", 25)
	if err != nil {
		t.Fatalf("QueryUsageAnalytics all failed: %v", err)
	}
	if allAnalytics.Totals.TurnCount < 2 || allAnalytics.Totals.ThreadCount < 2 || allAnalytics.Totals.TotalTokens < 5050 {
		t.Fatalf("unexpected usage totals: %+v", allAnalytics.Totals)
	}
	if len(allAnalytics.ByHarness) < 2 || len(allAnalytics.ByModel) < 2 || len(allAnalytics.Daily) == 0 || len(allAnalytics.Turns) < 2 {
		t.Fatalf("expected non-empty breakdown/daily/turns: byHarness=%d byModel=%d daily=%d turns=%d",
			len(allAnalytics.ByHarness), len(allAnalytics.ByModel), len(allAnalytics.Daily), len(allAnalytics.Turns))
	}

	codexOnly, err := store.QueryUsageAnalytics(ctx, db.DefaultWorkspaceID, &from, &to, string(protocol.HarnessCodex), 10)
	if err != nil {
		t.Fatalf("QueryUsageAnalytics codex failed: %v", err)
	}
	if len(codexOnly.ByHarness) != 1 || codexOnly.ByHarness[0].Key != "codex" || codexOnly.ByHarness[0].Label != "Codex" {
		t.Fatalf("expected codex-only harness breakdown, got %+v", codexOnly.ByHarness)
	}
	if len(codexOnly.Turns) == 0 || codexOnly.Turns[0].Harness != "codex" || codexOnly.Turns[0].ThreadTitle != "Crew Worker" {
		t.Fatalf("unexpected codex turn rows: %+v", codexOnly.Turns)
	}
}

func TestProjectSortOrderIsStableAndReorderable(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatalf("SeedLocalDefaults: %v", err)
	}
	// Isolated workspace so other test projects never affect the expected order.
	created, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "Sort Test", Slug: "sort-" + uuid.NewString()[:8]})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	ws := created.ID

	var ids []string
	for _, name := range []string{"alpha", "bravo", "charlie"} {
		p, err := store.CreateProject(ctx, protocol.Project{WorkspaceID: ws, TargetID: db.DefaultLocalTargetID, Name: name, Cwd: "/tmp/" + name})
		if err != nil {
			t.Fatalf("CreateProject %s: %v", name, err)
		}
		t.Cleanup(func() { _ = store.DeleteProject(context.Background(), p.ID) })
		ids = append(ids, p.ID)
	}

	names := func() []string {
		t.Helper()
		list, err := store.ListProjects(ctx, ws, true)
		if err != nil {
			t.Fatalf("ListProjects: %v", err)
		}
		out := make([]string, 0, len(list))
		for _, p := range list {
			out = append(out, p.Name)
		}
		return out
	}
	if got := strings.Join(names(), ","); got != "alpha,bravo,charlie" {
		t.Fatalf("new projects should append in creation order, got %s", got)
	}

	// Touching a project (updated_at) must not move it.
	first, _ := store.GetProject(ctx, ids[0])
	first.Description = "touched"
	if _, err := store.UpdateProject(ctx, first); err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}
	if got := strings.Join(names(), ","); got != "alpha,bravo,charlie" {
		t.Fatalf("update must not reorder, got %s", got)
	}

	if err := store.ReorderProjects(ctx, ws, []string{ids[2], ids[0]}); err != nil {
		t.Fatalf("ReorderProjects: %v", err)
	}
	if got := strings.Join(names(), ","); got != "charlie,alpha,bravo" {
		t.Fatalf("expected charlie,alpha,bravo after reorder, got %s", got)
	}
}
