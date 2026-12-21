package db_test

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestMigration068PromotesLegacyWorkstreamLarkConnectors(t *testing.T) {
	d := openTestDB(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]

	ws := protocol.Workspace{ID: "ws-068-" + suffix, Name: "Mig 068", Slug: "mig-068-" + suffix}
	if _, err := d.Pool().Exec(ctx, `INSERT INTO workspaces (id, name, slug) VALUES ($1, $2, $3)`, ws.ID, ws.Name, ws.Slug); err != nil {
		t.Fatalf("insert workspace: %v", err)
	}
	t.Cleanup(func() { _, _ = d.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID) })

	tgt, err := d.CreateTarget(ctx, protocol.ExecutionTarget{WorkspaceID: ws.ID, Name: "Local", Kind: "local", DefaultCwd: "/tmp"})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}

	ws1, err := d.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: tgt.ID, Title: "Billing",
		Harness: protocol.HarnessClaudeCode, IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
	})
	if err != nil {
		t.Fatal(err)
	}
	ws2, err := d.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: tgt.ID, Title: "Infra",
		Harness: protocol.HarnessClaudeCode, IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
	})
	if err != nil {
		t.Fatal(err)
	}
	personal, err := d.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: tgt.ID, Title: "Personal",
		Harness: protocol.HarnessClaudeCode, IsCaptain: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Simulate TON-229 rows: two per-workstream Lark connectors sharing an appId, plus a personal captain bot.
	c1ID := "c1-068-" + suffix
	c2ID := "c2-068-" + suffix
	cpID := "cp-068-" + suffix
	if _, err := d.Pool().Exec(ctx, `
		INSERT INTO connectors (id, workspace_id, kind, scope, name, bot_id, config, enabled, status)
		VALUES
			($1, $4, 'lark', 'bot', 'Billing Bot', $5, '{"appId":"cli_shared","appSecret":"s1","domain":"lark","boundGroupId":"oc_bill","boundGroupName":"Billing Group"}', TRUE, 'running'),
			($2, $4, 'lark', 'bot', 'Infra Bot',   $6, '{"appId":"cli_shared","appSecret":"s1","domain":"lark","boundGroupId":"oc_infra","boundGroupName":"Infra Group"}', TRUE, 'running'),
			($3, $4, 'lark', 'bot', 'Personal',    $7, '{"appId":"cli_pers","appSecret":"s2","domain":"feishu"}', TRUE, 'running')
	`, c1ID, c2ID, cpID, ws.ID, ws1.ID, ws2.ID, personal.ID); err != nil {
		t.Fatalf("seed legacy connectors: %v", err)
	}

	// Seed a linked account on duplicate connector c2 to verify 068 preserves linked accounts when deduplicating.
	user, err := d.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Name: "Ana", Email: "ana-068-" + suffix + "@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.LinkConnectorIdentity(ctx, c2ID, "ou_ana_068", "Ana", user.ID); err != nil {
		t.Fatal(err)
	}

	sqlBytes, err := os.ReadFile("migrations/068_workspace_workstream_lark_bot.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Pool().Exec(ctx, string(sqlBytes)); err != nil {
		t.Fatalf("apply 068: %v", err)
	}

	// Winner promoted to workspace-level workstreams bot; duplicate same-app connector removed.
	wsBot, err := d.GetWorkstreamsLarkConnector(ctx, ws.ID)
	if err != nil {
		t.Fatalf("GetWorkstreamsLarkConnector: %v", err)
	}
	if wsBot.ID != c1ID || wsBot.Scope != protocol.ConnectorScopeWorkstreams || wsBot.BotID != "" {
		t.Fatalf("unexpected promoted bot: %+v", wsBot)
	}
	if wsBot.Lark != nil && (wsBot.Lark.BoundGroupID != "" || wsBot.Lark.BoundGroupName != "") {
		t.Fatalf("expected legacy boundGroup fields stripped from workspace bot config: %+v", wsBot.Lark)
	}
	if _, err := d.GetConnector(ctx, c2ID); err == nil {
		t.Fatalf("expected duplicate same-app connector %s deleted", c2ID)
	}
	if ci, err := d.GetConnectorIdentity(ctx, c1ID, "ou_ana_068"); err != nil || ci.UserID != user.ID {
		t.Fatalf("expected linked account preserved on promoted workspace bot: %+v, %v", ci, err)
	}

	// Both workstreams preserved their 1:1 group bindings under the single workspace bot.
	b1, err := d.GetChatBindingByThread(ctx, ws1.ID)
	if err != nil || b1.ConnectorID != c1ID || b1.ExternalChatID != "oc_bill" || b1.ExternalChatName != "Billing Group" {
		t.Fatalf("ws1 binding = %+v, %v", b1, err)
	}
	b2, err := d.GetChatBindingByThread(ctx, ws2.ID)
	if err != nil || b2.ConnectorID != c1ID || b2.ExternalChatID != "oc_infra" || b2.ExternalChatName != "Infra Group" {
		t.Fatalf("ws2 binding = %+v, %v", b2, err)
	}

	// Personal captain connector untouched.
	persConn, err := d.GetConnector(ctx, cpID)
	if err != nil || persConn.Scope != protocol.ConnectorScopeBot || persConn.BotID != personal.ID {
		t.Fatalf("personal captain connector changed: %+v, %v", persConn, err)
	}

	// Idempotent replay.
	if _, err := d.Pool().Exec(ctx, string(sqlBytes)); err != nil {
		t.Fatalf("re-apply 068: %v", err)
	}
}

func TestMigration068PreservesDifferentAppAndDuplicateGroupConflicts(t *testing.T) {
	d := openTestDB(t)
	ctx := context.Background()
	sqlBytes, err := os.ReadFile("migrations/068_workspace_workstream_lark_bot.sql")
	if err != nil {
		t.Fatal(err)
	}

	// Subcase A: two legacy connectors with DIFFERENT Lark apps in the same workspace.
	// Neither chat_bindings row may be deleted.
	{
		suffix := uuid.NewString()[:8]
		wsID := "ws-068-diff-" + suffix
		if _, err := d.Pool().Exec(ctx, `INSERT INTO workspaces (id, name, slug) VALUES ($1, $2, $3)`, wsID, "Diff "+suffix, "diff-"+suffix); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = d.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsID) })
		tgt, err := d.CreateTarget(ctx, protocol.ExecutionTarget{WorkspaceID: wsID, Name: "Local", Kind: "local", DefaultCwd: "/tmp"})
		if err != nil {
			t.Fatal(err)
		}
		ws1, err := d.CreateThread(ctx, protocol.Thread{WorkspaceID: wsID, TargetID: tgt.ID, Title: "Pay", Harness: protocol.HarnessClaudeCode, IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream})
		if err != nil {
			t.Fatal(err)
		}
		ws2, err := d.CreateThread(ctx, protocol.Thread{WorkspaceID: wsID, TargetID: tgt.ID, Title: "Ops", Harness: protocol.HarnessClaudeCode, IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream})
		if err != nil {
			t.Fatal(err)
		}
		c1ID, c2ID := "c1-diff-"+suffix, "c2-diff-"+suffix
		if _, err := d.Pool().Exec(ctx, `
			INSERT INTO connectors (id, workspace_id, kind, scope, name, bot_id, config, enabled, status, created_at)
			VALUES
				($1, $3, 'lark', 'bot', 'Bot A', $4, '{"appId":"cli_app_a","appSecret":"s1","domain":"lark","boundGroupId":"oc_pay","boundGroupName":"Pay"}', TRUE, 'running', NOW() - INTERVAL '2 minutes'),
				($2, $3, 'lark', 'bot', 'Bot B', $5, '{"appId":"cli_app_b","appSecret":"s2","domain":"lark","boundGroupId":"oc_ops","boundGroupName":"Ops"}', TRUE, 'running', NOW() - INTERVAL '1 minute')
		`, c1ID, c2ID, wsID, ws1.ID, ws2.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Pool().Exec(ctx, string(sqlBytes)); err != nil {
			t.Fatalf("apply 068 diff-app: %v", err)
		}
		b1, err := d.GetChatBindingByThread(ctx, ws1.ID)
		if err != nil || b1.ConnectorID != c1ID || b1.ExternalChatID != "oc_pay" {
			t.Fatalf("winner binding lost/corrupted: %+v, %v", b1, err)
		}
		b2, err := d.GetChatBindingByThread(ctx, ws2.ID)
		if err != nil || b2.ConnectorID != c2ID || b2.ExternalChatID != "oc_ops" {
			t.Fatalf("different-app binding must be preserved, got %+v, %v", b2, err)
		}
		c2, err := d.GetConnector(ctx, c2ID)
		if err != nil || c2.Enabled || c2.Status != protocol.ConnectorStatusDisabled || c2.LastError == "" {
			t.Fatalf("different-app extra connector should be preserved disabled with conflict error: %+v, %v", c2, err)
		}
	}

	// Subcase B: two legacy connectors with the SAME Lark app binding the SAME external_chat_id.
	// The colliding binding and its extra connector must NOT be silently cascaded/deleted.
	{
		suffix := uuid.NewString()[:8]
		wsID := "ws-068-dup-" + suffix
		if _, err := d.Pool().Exec(ctx, `INSERT INTO workspaces (id, name, slug) VALUES ($1, $2, $3)`, wsID, "Dup "+suffix, "dup-"+suffix); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = d.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsID) })
		tgt, err := d.CreateTarget(ctx, protocol.ExecutionTarget{WorkspaceID: wsID, Name: "Local", Kind: "local", DefaultCwd: "/tmp"})
		if err != nil {
			t.Fatal(err)
		}
		ws1, err := d.CreateThread(ctx, protocol.Thread{WorkspaceID: wsID, TargetID: tgt.ID, Title: "WS1", Harness: protocol.HarnessClaudeCode, IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream})
		if err != nil {
			t.Fatal(err)
		}
		ws2, err := d.CreateThread(ctx, protocol.Thread{WorkspaceID: wsID, TargetID: tgt.ID, Title: "WS2", Harness: protocol.HarnessClaudeCode, IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream})
		if err != nil {
			t.Fatal(err)
		}
		c1ID, c2ID := "c1-dup-"+suffix, "c2-dup-"+suffix
		if _, err := d.Pool().Exec(ctx, `
			INSERT INTO connectors (id, workspace_id, kind, scope, name, bot_id, config, enabled, status, created_at)
			VALUES
				($1, $3, 'lark', 'bot', 'Bot 1', $4, '{"appId":"cli_same","appSecret":"s1","domain":"lark","boundGroupId":"oc_shared","boundGroupName":"Shared"}', TRUE, 'running', NOW() - INTERVAL '2 minutes'),
				($2, $3, 'lark', 'bot', 'Bot 2', $5, '{"appId":"cli_same","appSecret":"s1","domain":"lark","boundGroupId":"oc_shared","boundGroupName":"Shared"}', TRUE, 'running', NOW() - INTERVAL '1 minute')
		`, c1ID, c2ID, wsID, ws1.ID, ws2.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Pool().Exec(ctx, string(sqlBytes)); err != nil {
			t.Fatalf("apply 068 dup-group: %v", err)
		}
		b1, err := d.GetChatBindingByThread(ctx, ws1.ID)
		if err != nil || b1.ConnectorID != c1ID || b1.ExternalChatID != "oc_shared" {
			t.Fatalf("winner binding wrong: %+v, %v", b1, err)
		}
		b2, err := d.GetChatBindingByThread(ctx, ws2.ID)
		if err != nil || b2.ConnectorID != c2ID || b2.ExternalChatID != "oc_shared" {
			t.Fatalf("colliding same-app binding must be preserved, got %+v, %v", b2, err)
		}
		c2, err := d.GetConnector(ctx, c2ID)
		if err != nil || c2.Enabled || c2.Status != protocol.ConnectorStatusDisabled || c2.LastError == "" {
			t.Fatalf("colliding extra connector should be preserved disabled with conflict error: %+v, %v", c2, err)
		}
	}
}

func TestMigration069TurnReactionsPerMessageSafeAndIdempotent(t *testing.T) {
	d := openTestDB(t)
	ctx := context.Background()
	mig067, err := os.ReadFile("migrations/067_turn_reactions.sql")
	if err != nil {
		t.Fatal(err)
	}
	mig069, err := os.ReadFile("migrations/069_turn_reactions_per_message.sql")
	if err != nil {
		t.Fatal(err)
	}

	// Run inside a rolled-back isolated schema seeded from 067 so re-applying 069 never
	// reverts later migrations (such as 076/077 bot reactions) on the shared test database.
	tx, err := d.Pool().Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	schema := "mig069_" + uuid.NewString()[:8]
	if _, err := tx.Exec(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	if _, err := tx.Exec(ctx, `SET LOCAL search_path TO `+schema); err != nil {
		t.Fatalf("set search_path: %v", err)
	}
	if _, err := tx.Exec(ctx, `
		CREATE TABLE turns (id TEXT PRIMARY KEY);
		CREATE TABLE threads (id TEXT PRIMARY KEY);
		CREATE TABLE users (id TEXT PRIMARY KEY);
	`); err != nil {
		t.Fatalf("seed stub tables: %v", err)
	}
	if _, err := tx.Exec(ctx, string(mig067)); err != nil {
		t.Fatalf("apply 067: %v", err)
	}
	if _, err := tx.Exec(ctx, string(mig069)); err != nil {
		t.Fatalf("apply 069: %v", err)
	}
	if _, err := tx.Exec(ctx, string(mig069)); err != nil {
		t.Fatalf("re-apply 069: %v", err)
	}
}
