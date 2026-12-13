package db_test

import (
	"context"
	"os"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestMigration029MovesOrDisablesNonCaptainConnectors replays 029 against rows an older server
// could have left: a Lark connector on a crew thread (moved to its captain), a second one on
// another crew thread of the same captain (disabled: the captain already has a Lark bot) and
// one on a plain thread (disabled).
func TestMigration029MovesOrDisablesNonCaptainConnectors(t *testing.T) {
	d := openTestDB(t)
	ctx := context.Background()
	mk := func(th protocol.Thread) protocol.Thread {
		th.WorkspaceID, th.TargetID, th.Harness = db.DefaultWorkspaceID, db.DefaultLocalTargetID, protocol.HarnessClaudeCode
		out, err := d.CreateThread(ctx, th)
		if err != nil {
			t.Fatalf("create thread: %v", err)
		}
		t.Cleanup(func() { _ = d.DeleteThread(context.Background(), out.ID) })
		return out
	}
	captain := mk(protocol.Thread{Title: "Cap", IsCaptain: true})
	crew1 := mk(protocol.Thread{Title: "Crew 1", CaptainID: captain.ID})
	crew2 := mk(protocol.Thread{Title: "Crew 2", CaptainID: captain.ID})
	plain := mk(protocol.Thread{Title: "Plain"})

	insert := func(id, botID string) {
		if _, err := d.Pool().Exec(ctx, `INSERT INTO connectors (id, workspace_id, kind, name, bot_id, config, enabled)
			VALUES ($1, $2, 'lark', 'L', $3, '{"appId":"cli","appSecret":"s","domain":"feishu"}', TRUE)`, id, db.DefaultWorkspaceID, botID); err != nil {
			t.Fatalf("insert connector: %v", err)
		}
		t.Cleanup(func() { _ = d.DeleteConnector(context.Background(), id) })
	}
	insert("conn-029-a", crew1.ID)
	insert("conn-029-b", crew2.ID)
	insert("conn-029-c", plain.ID)
	conv, err := d.UpsertExternalConversation(ctx, protocol.ExternalConversation{ConnectorID: "conn-029-a", ExternalKey: "lark:oc_1", ThreadID: crew1.ID})
	if err != nil {
		t.Fatalf("upsert conversation: %v", err)
	}

	sql, err := os.ReadFile("migrations/029_connectors_captain_only.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Pool().Exec(ctx, string(sql)); err != nil {
		t.Fatalf("run 029: %v", err)
	}

	var moved, disabled int
	for _, id := range []string{"conn-029-a", "conn-029-b", "conn-029-c"} {
		c, err := d.GetConnector(ctx, id)
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		switch {
		case c.BotID == captain.ID && c.Enabled:
			moved++
		case !c.Enabled && c.LastError != "":
			disabled++
		default:
			t.Fatalf("connector %s neither moved nor disabled: bot=%s enabled=%v", id, c.BotID, c.Enabled)
		}
	}
	if moved != 1 || disabled != 2 {
		t.Fatalf("moved=%d disabled=%d, want 1 and 2", moved, disabled)
	}
	if c, _ := d.GetConnector(ctx, "conn-029-c"); c.Enabled || c.BotID != plain.ID {
		t.Fatalf("plain-thread connector should be disabled in place: %+v", c)
	}
	if c, _ := d.GetConnector(ctx, "conn-029-a"); c.BotID == captain.ID {
		got, _ := d.GetExternalConversation(ctx, conv.ID)
		if got.ThreadID != captain.ID {
			t.Fatalf("conversation not moved to the captain: %s", got.ThreadID)
		}
	}
	// Idempotent: a second run changes nothing.
	if _, err := d.Pool().Exec(ctx, string(sql)); err != nil {
		t.Fatalf("rerun 029: %v", err)
	}
}
