package db_test

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestMigration037ForgetsLinkedAccountNames replays 037: a DM named after the galaxia account its
// sender linked ("Local Owner") loses that name, avatar and meta.sender; its log lines lose the
// copied sender name. A DM with a real Lark name and a group chat are left alone.
func TestMigration037ForgetsLinkedAccountNames(t *testing.T) {
	d := openTestDB(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]
	captain, err := d.CreateThread(ctx, protocol.Thread{Title: "Cap", IsCaptain: true, WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteThread(context.Background(), captain.ID) })
	user, err := d.CreateUser(ctx, protocol.User{Name: "Local Owner " + suffix, Email: "lo-" + suffix + "@example.com", AvatarURL: "https://galaxia.example/lo.png"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Pool().Exec(context.Background(), `DELETE FROM users WHERE id = $1`, user.ID) })
	connID := "conn-037-" + suffix
	if _, err := d.Pool().Exec(ctx, `INSERT INTO connectors (id, workspace_id, kind, name, bot_id, config, enabled)
		VALUES ($1, $2, 'lark', 'L', $3, '{"appId":"cli","appSecret":"s","domain":"feishu"}', TRUE)`, connID, db.DefaultWorkspaceID, captain.ID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteConnector(context.Background(), connID) })
	if err := d.LinkConnectorIdentity(ctx, connID, "ou_lo", "", user.ID); err != nil {
		t.Fatal(err)
	}
	if err := d.LinkConnectorIdentity(ctx, connID, "ou_real", "", user.ID); err != nil {
		t.Fatal(err)
	}

	up := func(key, name, avatar string, meta protocol.ExternalConversationMeta) protocol.ExternalConversation {
		c, err := d.UpsertExternalConversation(ctx, protocol.ExternalConversation{ConnectorID: connID, ExternalKey: key, Meta: meta, DisplayName: name, AvatarURL: avatar})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	copied := up("lark:oc_dm_lo", user.Name, user.AvatarURL, protocol.ExternalConversationMeta{ChatID: "oc_dm_lo", ChatType: "p2p", SenderOpenID: "ou_lo", Sender: user.Name + " (ou_lo)"})
	real := up("lark:oc_dm_real", "Ada Lovelace", "https://lark.example/ada.png", protocol.ExternalConversationMeta{ChatID: "oc_dm_real", ChatType: "p2p", SenderOpenID: "ou_real", Sender: "Ada Lovelace (ou_real)"})
	group := up("lark:oc_grp", user.Name, "", protocol.ExternalConversationMeta{ChatID: "oc_grp", ChatType: "group", SenderOpenID: "ou_lo", Sender: user.Name + " (ou_lo)"})
	msg, err := d.AddConversationMessage(ctx, protocol.ConversationMessage{ConversationID: copied.ID, Direction: "in", SenderKind: "external", SenderID: "ou_lo", SenderName: user.Name, Text: "hi"})
	if err != nil {
		t.Fatal(err)
	}

	sql, err := os.ReadFile("migrations/037_lark_names_from_lark.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Pool().Exec(ctx, string(sql)); err != nil {
		t.Fatalf("apply 037: %v", err)
	}

	got, _ := d.GetExternalConversation(ctx, copied.ID)
	if got.DisplayName != "" || got.AvatarURL != "" || got.Meta.Sender != "ou_lo" {
		t.Fatalf("copied DM kept the linked account: name=%q avatar=%q sender=%q", got.DisplayName, got.AvatarURL, got.Meta.Sender)
	}
	if got.Meta.ChatID != "oc_dm_lo" || got.Meta.SenderOpenID != "ou_lo" {
		t.Fatalf("meta damaged: %+v", got.Meta)
	}
	if r, _ := d.GetExternalConversation(ctx, real.ID); r.DisplayName != "Ada Lovelace" || r.AvatarURL == "" || r.Meta.Sender != "Ada Lovelace (ou_real)" {
		t.Fatalf("real Lark name touched: %+v", r)
	}
	if g, _ := d.GetExternalConversation(ctx, group.ID); g.DisplayName != user.Name {
		t.Fatalf("group chat name touched: %q", g.DisplayName)
	}
	var senderName string
	if err := d.Pool().QueryRow(ctx, `SELECT sender_name FROM external_conversation_messages WHERE id = $1`, msg.ID).Scan(&senderName); err != nil || senderName != "" {
		t.Fatalf("log line kept the linked name: %q err=%v", senderName, err)
	}
	// Idempotent.
	if _, err := d.Pool().Exec(ctx, string(sql)); err != nil {
		t.Fatalf("re-apply 037: %v", err)
	}
}
