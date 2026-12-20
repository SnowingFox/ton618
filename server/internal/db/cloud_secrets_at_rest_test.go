package db_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func rawCloudService(t *testing.T, store *db.DB, id string) (plain, hint string, enc []byte) {
	t.Helper()
	if err := store.Pool().QueryRow(context.Background(),
		`SELECT api_key, api_key_hint, api_key_enc FROM cloud_services WHERE id = $1`, id).Scan(&plain, &hint, &enc); err != nil {
		t.Fatalf("raw cloud_services %s: %v", id, err)
	}
	return
}

func rawCloudSandbox(t *testing.T, store *db.DB, id string) (plain string, enc []byte) {
	t.Helper()
	if err := store.Pool().QueryRow(context.Background(),
		`SELECT access_token, access_token_enc FROM cloud_sandboxes WHERE id = $1`, id).Scan(&plain, &enc); err != nil {
		t.Fatalf("raw cloud_sandboxes %s: %v", id, err)
	}
	return
}

// TON-304: SealCloudSecrets and UnsealCloudSecrets seal/unseal cloud_services.api_key and
// cloud_sandboxes.access_token idempotently and fail closed on wrong key / AAD mismatch.
func TestCloudSecretsSealAndUnsealAtRest(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]
	const apiKey = "e2b_SEAL_CLOUD_TEST_secret_1234"
	const sbxTok = "envd_SEAL_CLOUD_TEST_token_5678"

	// 1. Write plaintext rows with sealing disabled.
	svcID := "svc_seal_" + suffix
	sbxID := "sbx_seal_" + suffix
	if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: "seal-" + suffix, Provider: "e2b", Enabled: true, Priority: 1, Source: "db", APIKey: apiKey,
	}, false); err != nil {
		t.Fatalf("UpsertCloudService: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteCloudService(context.Background(), svcID) })

	sbxRow, err := store.CreateCloudSandbox(ctx, db.CloudSandboxRow{
		ID: sbxID, RequestID: "req_seal_" + suffix, WorkspaceID: db.DefaultWorkspaceID,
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

	if plain, _, enc := rawCloudService(t, store, svcID); plain != apiKey || enc != nil {
		t.Fatalf("expected plaintext service before sealing, got plain=%q enc=%v", plain, enc != nil)
	}
	if plain, enc := rawCloudSandbox(t, store, sbxID); plain != sbxTok || enc != nil {
		t.Fatalf("expected plaintext sandbox before sealing, got plain=%q enc=%v", plain, enc != nil)
	}

	// 2. Enable sealer and seal plaintext cloud secrets.
	store.SetSecretSealer(testBox(t, "ton304-cloud-key"))
	ns, nb, err := store.SealCloudSecrets(ctx)
	if err != nil || ns < 1 || nb < 1 {
		t.Fatalf("SealCloudSecrets = (%d, %d, %v), want >=1 each", ns, nb, err)
	}
	if plain, hint, enc := rawCloudService(t, store, svcID); plain != "" || hint == "" || len(enc) == 0 || bytes.Contains(enc, []byte("SEAL_CLOUD_TEST")) {
		t.Fatalf("service not sealed: plain=%q hint=%q encLen=%d", plain, hint, len(enc))
	}
	if plain, enc := rawCloudSandbox(t, store, sbxID); plain != "" || len(enc) == 0 || bytes.Contains(enc, []byte("SEAL_CLOUD_TEST")) {
		t.Fatalf("sandbox not sealed: plain=%q encLen=%d", plain, len(enc))
	}

	// Idempotent second pass.
	if ns2, nb2, err := store.SealCloudSecrets(ctx); err != nil || ns2 != 0 || nb2 != 0 {
		t.Fatalf("second SealCloudSecrets = (%d, %d, %v), want (0, 0, nil)", ns2, nb2, err)
	}

	// Reads open sealed secrets transparently.
	if gotSvc, err := store.GetCloudService(ctx, svcID); err != nil || gotSvc.APIKey != apiKey {
		t.Fatalf("GetCloudService after seal = %+v, %v", gotSvc, err)
	}
	if gotSbx, err := store.GetCloudSandbox(ctx, sbxID); err != nil || gotSbx.AccessToken != sbxTok {
		t.Fatalf("GetCloudSandbox after seal = %+v, %v", gotSbx, err)
	}

	// 3. Unseal fails closed with wrong key (leaves ciphertext intact).
	store.SetSecretSealer(testBox(t, "ton304-wrong-key"))
	if _, _, err := store.UnsealCloudSecrets(ctx); err == nil {
		t.Fatal("UnsealCloudSecrets with wrong key must fail closed")
	}
	if plain, _, enc := rawCloudService(t, store, svcID); plain != "" || len(enc) == 0 {
		t.Fatalf("failed unseal corrupted service row: plain=%q encLen=%d", plain, len(enc))
	}

	// 4. Unseal with correct key restores plaintext and clears ciphertext.
	store.SetSecretSealer(testBox(t, "ton304-cloud-key"))
	us, ub, err := store.UnsealCloudSecrets(ctx)
	if err != nil || us < 1 || ub < 1 {
		t.Fatalf("UnsealCloudSecrets = (%d, %d, %v), want >=1 each", us, ub, err)
	}
	if plain, _, enc := rawCloudService(t, store, svcID); plain != apiKey || enc != nil {
		t.Fatalf("service after unseal: plain=%q enc=%v", plain, enc != nil)
	}
	if plain, enc := rawCloudSandbox(t, store, sbxID); plain != sbxTok || enc != nil {
		t.Fatalf("sandbox after unseal: plain=%q enc=%v", plain, enc != nil)
	}

	// Re-seal works again.
	if ns3, nb3, err := store.SealCloudSecrets(ctx); err != nil || ns3 < 1 || nb3 < 1 {
		t.Fatalf("re-seal = (%d, %d, %v), want >=1 each", ns3, nb3, err)
	}
}
