package db

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

func TestMigration139ConnectorManagedAgents(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, testdb.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	// 1. Both concurrent indexes from migration 140 exist and are valid.
	for _, want := range []struct {
		name string
		frag string
	}{
		{"idx_threads_connector_agents", "captain_kind = 'connector'"},
		{"idx_external_conversations_archived_bot_id", "(archived_bot_id)"},
	} {
		var valid bool
		var indexDef string
		if err := d.pool.QueryRow(ctx, `
			SELECT i.indisvalid, pg_get_indexdef(i.indexrelid)
			FROM pg_index i
			WHERE i.indexrelid = to_regclass($1)
		`, want.name).Scan(&valid, &indexDef); err != nil {
			t.Fatalf("%s missing: %v", want.name, err)
		}
		if !valid || !strings.Contains(indexDef, want.frag) {
			t.Fatalf("unexpected index %s: valid=%v def=%q", want.name, valid, indexDef)
		}
	}

	// 2. normalizeCaptainKind keeps "connector" on captains and drops it on plain threads.
	ws, err := d.CreateWorkspace(ctx, protocol.Workspace{
		Name: "Mig139 " + uuid.NewString()[:8],
		Slug: "mig139-" + uuid.NewString()[:8],
	})
	if err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	t.Cleanup(func() { _, _ = d.pool.Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID) })

	if _, err := d.UpsertNode(ctx, protocol.NodeInfo{
		ID:          "node-" + ws.ID,
		WorkspaceID: ws.ID,
		Name:        "Dev Machine",
	}); err != nil {
		t.Fatalf("upsert node: %v", err)
	}
	tgt, err := d.CreateTarget(ctx, protocol.ExecutionTarget{
		WorkspaceID: ws.ID,
		NodeID:      "node-" + ws.ID,
		Name:        "Dev Machine",
		Kind:        protocol.TargetKindLocal,
		DefaultCwd:  "/tmp",
	})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}

	regularCap, err := d.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: tgt.ID, Title: "Regular Captain",
		Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle,
		IsCaptain: true,
	})
	if err != nil {
		t.Fatalf("create regular captain: %v", err)
	}
	connAgent, err := d.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: tgt.ID, Title: "Managed Connector Agent",
		Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle,
		IsCaptain: true, CaptainKind: protocol.CaptainKindConnector,
	})
	if err != nil {
		t.Fatalf("create connector agent: %v", err)
	}
	if connAgent.CaptainKind != protocol.CaptainKindConnector || !protocol.IsConnectorAgent(connAgent) {
		t.Fatalf("expected captainKind=connector, got %q", connAgent.CaptainKind)
	}
	plainWithKind, err := d.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: tgt.ID, Title: "Plain Thread",
		Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle,
		IsCaptain: false, CaptainKind: protocol.CaptainKindConnector,
	})
	if err != nil {
		t.Fatalf("create plain thread: %v", err)
	}
	if plainWithKind.CaptainKind != "" {
		t.Fatalf("non-captain thread kept captain_kind=%q", plainWithKind.CaptainKind)
	}

	// Historical integration thread + turn + issue attached to the regular captain.
	histThread, err := d.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: tgt.ID, Title: "Feishu · Ops Room",
		Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle,
		IntegrationBotID: regularCap.ID,
	})
	if err != nil {
		t.Fatalf("create historical integration thread: %v", err)
	}
	histTurn, err := d.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID:    histThread.ID,
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.TurnStatusCompleted,
		UserMessage: "Historical question from chat",
	})
	if err != nil {
		t.Fatalf("create historical turn: %v", err)
	}

	// Seed three connectors:
	//  a) legacy bot-scoped connector on regular captain (MUST be retired by migration 139)
	//  b) bot-scoped connector on managed connector agent (MUST survive)
	//  c) workspace-scoped workstreams Lark bot (MUST survive)
	legacyConn, err := d.CreateConnector(ctx, protocol.Connector{
		WorkspaceID: ws.ID, Kind: protocol.ConnectorKindLark, Scope: protocol.ConnectorScopeBot,
		Name: "Legacy Lark", BotID: regularCap.ID, Enabled: true,
		Lark: &protocol.LarkConnectorConfig{AppID: "cli_legacy", AppSecret: "sec", Domain: "feishu"},
	})
	if err != nil {
		t.Fatalf("create legacy connector: %v", err)
	}
	legacyConv, err := d.UpsertExternalConversation(ctx, protocol.ExternalConversation{
		ConnectorID: legacyConn.ID, ExternalKey: "lark:oc_legacy", ThreadID: histThread.ID,
		Meta: protocol.ExternalConversationMeta{ChatID: "oc_legacy", ChatType: "group"},
	})
	if err != nil {
		t.Fatalf("upsert legacy conversation: %v", err)
	}
	histIssue, err := d.CreateIssue(ctx, protocol.Issue{
		WorkspaceID: ws.ID,
		CaptainID:   regularCap.ID,
		Title:       "Historical issue from chat",
		Status:      protocol.IssueStatusTodo,
		Priority:    protocol.IssuePriorityNormal,
	})
	if err != nil {
		t.Fatalf("create historical issue: %v", err)
	}
	if err := d.SetIssueOriginConversation(ctx, histIssue.ID, legacyConv.ID); err != nil {
		t.Fatalf("set issue origin conversation: %v", err)
	}

	managedConn, err := d.CreateConnector(ctx, protocol.Connector{
		WorkspaceID: ws.ID, Kind: protocol.ConnectorKindLark, Scope: protocol.ConnectorScopeBot,
		Name: "Managed Lark", BotID: connAgent.ID, Enabled: true,
		Lark: &protocol.LarkConnectorConfig{AppID: "cli_managed", AppSecret: "sec", Domain: "feishu"},
	})
	if err != nil {
		t.Fatalf("create managed connector: %v", err)
	}
	if _, err := d.UpsertExternalConversation(ctx, protocol.ExternalConversation{
		ConnectorID: managedConn.ID, ExternalKey: "lark:oc_managed_1",
		Meta: protocol.ExternalConversationMeta{ChatID: "oc_managed_1", ChatType: "p2p"},
	}); err != nil {
		t.Fatalf("upsert managed conversation 1: %v", err)
	}
	if _, err := d.UpsertExternalConversation(ctx, protocol.ExternalConversation{
		ConnectorID: managedConn.ID, ExternalKey: "lark:oc_managed_2",
		Meta: protocol.ExternalConversationMeta{ChatID: "oc_managed_2", ChatType: "group"},
	}); err != nil {
		t.Fatalf("upsert managed conversation 2: %v", err)
	}

	wsBotConn, err := d.CreateConnector(ctx, protocol.Connector{
		WorkspaceID: ws.ID, Kind: protocol.ConnectorKindLark, Scope: protocol.ConnectorScopeWorkstreams,
		Name: "Workstreams Lark", Enabled: true,
		Lark: &protocol.LarkConnectorConfig{AppID: "cli_ws", AppSecret: "sec", Domain: "feishu"},
	})
	if err != nil {
		t.Fatalf("create workstreams connector: %v", err)
	}

	// A paused legacy conversation logs an inbound message without creating a turn.
	paused := true
	if _, err := d.UpdateConversationFlags(ctx, legacyConv.ID, nil, &paused, false); err != nil {
		t.Fatalf("pause legacy conversation: %v", err)
	}
	const pausedLine = "Inbound message logged while paused"
	if _, err := d.AddConversationMessage(ctx, protocol.ConversationMessage{
		ConversationID: legacyConv.ID, Direction: "in", SenderKind: "external", Text: pausedLine,
	}); err != nil {
		t.Fatalf("add paused message: %v", err)
	}

	// Re-run migrations 139 and 140 twice to verify both behavior and idempotency.
	for run := 1; run <= 2; run++ {
		if _, err := d.pool.Exec(ctx, `DELETE FROM schema_migrations WHERE version IN ('139_connector_managed_agents.sql', '140_connector_managed_agents_indexes.sql')`); err != nil {
			t.Fatalf("run %d clear schema_migrations: %v", run, err)
		}
		if err := d.Migrate(ctx); err != nil {
			t.Fatalf("run %d Migrate: %v", run, err)
		}
	}

	// Legacy regular-captain connector must be gone.
	if _, err := d.GetConnector(ctx, legacyConn.ID); err != ErrNotFound {
		t.Fatalf("legacy connector still exists: err=%v", err)
	}
	// Managed connector and Workstreams connector must survive untouched.
	if _, err := d.GetConnector(ctx, managedConn.ID); err != nil {
		t.Fatalf("managed connector lost: %v", err)
	}
	if _, err := d.GetConnector(ctx, wsBotConn.ID); err != nil {
		t.Fatalf("workstreams connector lost: %v", err)
	}

	// Historical transcripts (regular captain, integration thread, turn, issue, and paused chat log) must stay intact.
	if _, err := d.GetThread(ctx, regularCap.ID); err != nil {
		t.Fatalf("regular captain deleted: %v", err)
	}
	if _, err := d.GetThread(ctx, histThread.ID); err != nil {
		t.Fatalf("historical integration thread deleted: %v", err)
	}
	if gotTurn, err := d.GetTurn(ctx, histTurn.ID); err != nil || gotTurn.UserMessage != "Historical question from chat" {
		t.Fatalf("historical turn lost: %+v (%v)", gotTurn, err)
	}
	if gotIssue, err := d.GetIssue(ctx, ws.ID, histIssue.ID); err != nil || gotIssue.Title != "Historical issue from chat" {
		t.Fatalf("historical issue lost: %+v (%v)", gotIssue, err)
	}
	var archivedBotID *string
	var archivedConnID *string
	if err := d.pool.QueryRow(ctx, `SELECT connector_id, archived_bot_id FROM external_conversations WHERE id = $1`, legacyConv.ID).Scan(&archivedConnID, &archivedBotID); err != nil {
		t.Fatalf("archived external_conversation missing: %v", err)
	}
	if archivedConnID != nil || archivedBotID == nil || *archivedBotID != regularCap.ID {
		t.Fatalf("unexpected archived conversation columns: connector_id=%v archived_bot_id=%v", archivedConnID, archivedBotID)
	}
	msgs, err := d.ListConversationMessages(ctx, legacyConv.ID, 10)
	if err != nil || len(msgs) != 1 || msgs[0].Text != pausedLine {
		t.Fatalf("paused conversation log lost: len=%d err=%v", len(msgs), err)
	}

	// Batch conversation counts report 2 for managedConn and nothing for retired legacyConn.
	counts, err := d.CountExternalConversationsByConnector(ctx, ws.ID)
	if err != nil {
		t.Fatalf("CountExternalConversationsByConnector: %v", err)
	}
	if counts[managedConn.ID] != 2 || counts[legacyConn.ID] != 0 {
		t.Fatalf("unexpected counts: %+v", counts)
	}
}
