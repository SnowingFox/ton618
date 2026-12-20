package main

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// TON-304: `seal-secrets` / `unseal-secrets` CLI runner covers cloud_services.api_key and
// cloud_sandboxes.access_token alongside provider, MCP, and connector secrets.
func TestRunSecretsStoreIncludesCloudSecrets(t *testing.T) {
	dsn := testdb.DSN(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	store, err := db.Open(ctx, dsn)
	if err != nil {
		t.Skipf("postgres unreachable: %v", err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatalf("SeedLocalDefaults: %v", err)
	}

	suffix := uuid.NewString()[:8]
	svcID := "svc_cli_" + suffix
	sbxID := "sbx_cli_" + suffix
	const apiKey = "e2b_cli_secret_key_9999"
	const sbxTok = "envd_cli_secret_tok_8888"

	// Insert plaintext rows before enabling sealer.
	if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: "cli-" + suffix, Provider: "e2b", Enabled: true, Priority: 1, Source: "db", APIKey: apiKey,
	}, false); err != nil {
		t.Fatalf("UpsertCloudService: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteCloudService(context.Background(), svcID) })
	sbxRow, err := store.CreateCloudSandbox(ctx, db.CloudSandboxRow{
		ID: sbxID, RequestID: "req_cli_" + suffix, WorkspaceID: db.DefaultWorkspaceID,
		Kind: "thread", Size: "large",
	}, db.CloudEventRow{Type: protocol.CloudEventRequested})
	if err != nil {
		t.Fatalf("CreateCloudSandbox: %v", err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE id = $1`, sbxID)
	})
	tokCopy := sbxTok
	if _, err := store.TransitionCloudSandbox(ctx, sbxID, sbxRow.StateVersion, protocol.CloudSandboxRunning,
		db.CloudSandboxPatch{AccessToken: &tokCopy}, nil); err != nil {
		t.Fatalf("TransitionCloudSandbox (plaintext token): %v", err)
	}

	box, err := grants.NewSecretBox(grants.ParseSecretKey("cli-test-secret-key"))
	if err != nil {
		t.Fatal(err)
	}
	store.SetSecretSealer(box)

	sealed, err := runSecretsStore(ctx, "seal-secrets", store)
	if err != nil {
		t.Fatalf("runSecretsStore(seal-secrets): %v", err)
	}
	if sealed.cloudServices < 1 || sealed.cloudSandboxes < 1 {
		t.Fatalf("seal-secrets counts = %+v, want cloudServices>=1 cloudSandboxes>=1", sealed)
	}

	unsealed, err := runSecretsStore(ctx, "unseal-secrets", store)
	if err != nil {
		t.Fatalf("runSecretsStore(unseal-secrets): %v", err)
	}
	if unsealed.cloudServices < 1 || unsealed.cloudSandboxes < 1 {
		t.Fatalf("unseal-secrets counts = %+v, want cloudServices>=1 cloudSandboxes>=1", unsealed)
	}

	var plainKey, plainTok string
	if err := store.Pool().QueryRow(ctx, `SELECT api_key FROM cloud_services WHERE id = $1`, svcID).Scan(&plainKey); err != nil || plainKey != apiKey {
		t.Fatalf("cloud service api_key after unseal = %q (%v), want %q", plainKey, err, apiKey)
	}
	if err := store.Pool().QueryRow(ctx, `SELECT access_token FROM cloud_sandboxes WHERE id = $1`, sbxID).Scan(&plainTok); err != nil || plainTok != sbxTok {
		t.Fatalf("cloud sandbox access_token after unseal = %q (%v), want %q", plainTok, err, sbxTok)
	}
}
