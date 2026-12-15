package db_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func rawConnectorConfig(t *testing.T, store *db.DB, id string) string {
	t.Helper()
	var cfg string
	if err := store.Pool().QueryRow(context.Background(), `SELECT config::text FROM connectors WHERE id = $1`, id).Scan(&cfg); err != nil {
		t.Fatalf("raw connector %s: %v", id, err)
	}
	return cfg
}

// TON-21: a Lark connector's AppSecret is sealed in connectors.config (bound to the row), a
// plaintext row from before is sealed by SealConnectorSecrets, a different key can't open it,
// and unseal restores the plaintext for a rollback.
func TestLarkAppSecretSealedAtRest(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	const secret = "LARK-SEAL-TEST-app-secret"
	suffix := uuid.NewString()[:8]
	bot, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Title: "Seal bot " + suffix, Harness: protocol.HarnessClaudeCode, IsCaptain: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = store.Pool().Exec(bg, `DELETE FROM connectors WHERE bot_id = $1`, bot.ID)
		_ = store.DeleteThread(bg, bot.ID)
		store.SetSecretSealer(nil)
	})
	newConn := func(name string) protocol.Connector {
		c, err := store.CreateConnector(ctx, protocol.Connector{WorkspaceID: db.DefaultWorkspaceID, Kind: protocol.ConnectorKindLark,
			Name: name + " " + suffix, BotID: bot.ID, Lark: &protocol.LarkConnectorConfig{AppID: "cli_" + name + suffix, AppSecret: secret, Domain: "feishu"}})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	// 1. Written without a sealer (as before): plaintext in the row.
	store.SetSecretSealer(nil)
	legacy := newConn("legacy")
	if raw := rawConnectorConfig(t, store, legacy.ID); !strings.Contains(raw, secret) {
		t.Fatalf("legacy row should hold the plaintext: %s", raw)
	}

	// 2. With a sealer: new rows never hold the plaintext, and still read back.
	store.SetSecretSealer(testBox(t, "seal-key-A"))
	sealed := newConn("sealed")
	if raw := rawConnectorConfig(t, store, sealed.ID); strings.Contains(raw, secret) || !strings.Contains(raw, "appSecretEnc") {
		t.Fatalf("sealed row: %s", raw)
	}
	if got, _ := store.GetConnector(ctx, sealed.ID); got.Lark == nil || got.Lark.AppSecret != secret {
		t.Fatalf("sealed secret did not read back: %+v", got.Lark)
	}
	// Plaintext legacy rows still read, and the startup pass seals them (idempotently).
	if got, _ := store.GetConnector(ctx, legacy.ID); got.Lark.AppSecret != secret {
		t.Fatal("legacy plaintext should still read")
	}
	n, err := store.SealConnectorSecrets(ctx)
	if err != nil || n < 1 {
		t.Fatalf("seal pass: %d %v", n, err)
	}
	if raw := rawConnectorConfig(t, store, legacy.ID); strings.Contains(raw, secret) {
		t.Fatalf("legacy row still plaintext after the seal pass: %s", raw)
	}
	if n, _ := store.SealConnectorSecrets(ctx); n != 0 {
		t.Fatalf("second seal pass rewrote %d rows", n)
	}
	if got, _ := store.GetConnector(ctx, legacy.ID); got.Lark.AppSecret != secret {
		t.Fatal("legacy row lost its secret after sealing")
	}
	// An edit (access policy) keeps the secret sealed and intact.
	upd, _ := store.GetConnector(ctx, sealed.ID)
	upd.Lark.Access = &protocol.LarkAccessPolicy{Mode: protocol.LarkAccessMembers}
	if _, err := store.UpdateConnector(ctx, upd); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.GetConnector(ctx, sealed.ID); got.Lark.AppSecret != secret || strings.Contains(rawConnectorConfig(t, store, sealed.ID), secret) {
		t.Fatal("update broke the sealed secret")
	}
	// The masked view never carries it.
	if got, _ := store.GetConnector(ctx, sealed.ID); got.Masked().Lark.AppSecret != "" || !got.Masked().Lark.AppSecretSet {
		t.Fatal("masked view leaked the secret or lost appSecretSet")
	}

	// 3. Another server key (or a value copied to another row) doesn't open.
	store.SetSecretSealer(testBox(t, "seal-key-B"))
	if got, _ := store.GetConnector(ctx, sealed.ID); got.Lark.AppSecret != "" {
		t.Fatal("a different key opened the sealed secret")
	}
	store.SetSecretSealer(testBox(t, "seal-key-A"))
	var enc string
	_ = store.Pool().QueryRow(ctx, `SELECT config->>'appSecretEnc' FROM connectors WHERE id = $1`, sealed.ID).Scan(&enc)
	if _, err := store.Pool().Exec(ctx, `UPDATE connectors SET config = jsonb_set(config, '{appSecretEnc}', to_jsonb($2::text)) WHERE id = $1`, legacy.ID, enc); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.GetConnector(ctx, legacy.ID); got.Lark.AppSecret != "" {
		t.Fatal("a sealed value copied to another row opened")
	}

	// 4. Unseal (before a rollback) writes the plaintext back.
	if _, err := store.UnsealConnectorSecrets(ctx); err == nil {
		t.Fatal("unseal should report the row it can't open")
	}
	_, _ = store.Pool().Exec(ctx, `DELETE FROM connectors WHERE id = $1`, legacy.ID)
	if _, err := store.UnsealConnectorSecrets(ctx); err != nil {
		t.Fatalf("unseal: %v", err)
	}
	if raw := rawConnectorConfig(t, store, sealed.ID); !strings.Contains(raw, secret) || strings.Contains(raw, "appSecretEnc") {
		t.Fatalf("unsealed row: %s", raw)
	}
}

// TON-133 L6: the legacy "allowed without linking" list is cleared at startup.
func TestDropLegacyLarkAllowedUsers(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]
	bot, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Title: "Allow bot " + suffix, Harness: protocol.HarnessClaudeCode, IsCaptain: true})
	if err != nil {
		t.Fatal(err)
	}
	c, err := store.CreateConnector(ctx, protocol.Connector{WorkspaceID: db.DefaultWorkspaceID, Kind: protocol.ConnectorKindLark,
		Name: "Allow " + suffix, BotID: bot.ID, Lark: &protocol.LarkConnectorConfig{AppID: "cli_allow" + suffix, AppSecret: "s", AllowedUsers: []string{"ou_a", "b@example.com"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = store.Pool().Exec(bg, `DELETE FROM connectors WHERE id = $1`, c.ID)
		_ = store.DeleteThread(bg, bot.ID)
	})
	nc, ne, err := store.DropLegacyLarkAllowedUsers(ctx)
	if err != nil || nc < 1 || ne < 2 {
		t.Fatalf("drop: %d connectors, %d entries, %v", nc, ne, err)
	}
	if got, _ := store.GetConnector(ctx, c.ID); len(got.Lark.AllowedUsers) != 0 || got.Lark.AppSecret != "s" {
		t.Fatalf("after drop: %+v", got.Lark)
	}
	if nc, _, _ := store.DropLegacyLarkAllowedUsers(ctx); nc != 0 {
		t.Fatal("second drop changed rows")
	}
}
