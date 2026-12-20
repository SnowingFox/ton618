package db_test

import (
	"bytes"
	"context"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func testBox(t *testing.T, seed string) *grants.SecretBox {
	t.Helper()
	box, err := grants.NewSecretBox(grants.ParseSecretKey(seed))
	if err != nil {
		t.Fatal(err)
	}
	return box
}

// rawProvider reads the stored columns of a provider row as they are in Postgres.
func rawProvider(t *testing.T, store *db.DB, id string) (apiKey, headers string, enc []byte) {
	t.Helper()
	if err := store.Pool().QueryRow(context.Background(),
		`SELECT api_key, headers::text, secrets_enc FROM provider_configs WHERE id = $1`, id).Scan(&apiKey, &headers, &enc); err != nil {
		t.Fatalf("raw provider %s: %v", id, err)
	}
	return
}

func rawMCP(t *testing.T, store *db.DB, id string) (env, headers string, enc []byte) {
	t.Helper()
	if err := store.Pool().QueryRow(context.Background(),
		`SELECT env::text, headers::text, secrets_enc FROM mcp_servers WHERE id = $1`, id).Scan(&env, &headers, &enc); err != nil {
		t.Fatalf("raw mcp %s: %v", id, err)
	}
	return
}

// TON-108: provider api_key/headers and MCP env/headers are sealed at rest, plaintext rows
// are re-sealed idempotently, edits keep working, and unseal restores plaintext for rollback.
func TestProviderAndMCPSecretsSealedAtRest(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	const key = "sk-SEAL-TEST-0123456789abcdef"
	hdrs := map[string]string{"Authorization": "Bearer hdr-SEAL-TEST-secret"}

	// 1. Rows written without a sealer (as before this change) are plaintext.
	legacy, err := store.CreateProviderConfig(ctx, protocol.ProviderConfig{Name: "legacy " + uuid.NewString()[:6], BaseURL: "https://api.example.com/v1", APIKey: key, Headers: hdrs})
	if err != nil {
		t.Fatal(err)
	}
	legacyMCP, err := store.CreateMCPServer(ctx, protocol.MCPServer{Name: "legacy-mcp-" + uuid.NewString()[:6], Command: "npx", Env: map[string]string{"LINEAR_API_KEY": "lin-SEAL-TEST"}, Headers: hdrs})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = store.DeleteProviderConfig(context.Background(), legacy.ID)
		_ = store.DeleteMCPServer(context.Background(), legacyMCP.ID)
	})
	if k, _, enc := rawProvider(t, store, legacy.ID); k != key || enc != nil {
		t.Fatalf("legacy row should be plaintext, got key=%q enc=%v", k, enc != nil)
	}

	// 2. Turn sealing on and run the startup pass: plaintext moves into secrets_enc.
	store.SetSecretSealer(testBox(t, "ton108-test-key"))
	np, nm, err := store.SealSecretsAtRest(ctx)
	if err != nil || np < 1 || nm < 1 {
		t.Fatalf("SealSecretsAtRest = %d, %d, %v", np, nm, err)
	}
	k, h, enc := rawProvider(t, store, legacy.ID)
	if k != "" || h != "{}" || len(enc) == 0 || bytes.Contains(enc, []byte("SEAL-TEST")) {
		t.Fatalf("provider not sealed: key=%q headers=%s enc=%d bytes", k, h, len(enc))
	}
	e, mh, menc := rawMCP(t, store, legacyMCP.ID)
	if e != "{}" || mh != "{}" || len(menc) == 0 {
		t.Fatalf("mcp not sealed: env=%s headers=%s", e, mh)
	}
	// Idempotent: a second pass finds nothing to do.
	if np, nm, err := store.SealSecretsAtRest(ctx); err != nil || np != 0 || nm != 0 {
		t.Fatalf("second SealSecretsAtRest = %d, %d, %v", np, nm, err)
	}

	// 3. Reads open the sealed values for server-side use.
	got, err := store.GetProviderConfig(ctx, legacy.ID)
	if err != nil || got.APIKey != key || got.Headers["Authorization"] != hdrs["Authorization"] || !got.HasAPIKey {
		t.Fatalf("GetProviderConfig after sealing = %+v, %v", got, err)
	}
	gotMCP, err := store.GetMCPServer(ctx, legacyMCP.ID)
	if err != nil || gotMCP.Env["LINEAR_API_KEY"] != "lin-SEAL-TEST" || gotMCP.Headers["Authorization"] != hdrs["Authorization"] {
		t.Fatalf("GetMCPServer after sealing = %+v, %v", gotMCP, err)
	}

	// 4. An update without a new key keeps the sealed key and re-seals the new headers.
	got.APIKey = ""
	got.Headers = map[string]string{"X-New": "new-SEAL-value"}
	got.Name = "renamed"
	upd, err := store.UpdateProviderConfig(ctx, got, false)
	if err != nil || upd.APIKey != key || upd.Headers["X-New"] != "new-SEAL-value" || len(upd.Headers) != 1 {
		t.Fatalf("update keeping the key = %+v, %v", upd, err)
	}
	if k, h, _ := rawProvider(t, store, legacy.ID); k != "" || h != "{}" {
		t.Fatalf("update wrote plaintext: key=%q headers=%s", k, h)
	}
	// Clearing the key drops it from the sealed value too.
	upd.APIKey = ""
	cleared, err := store.UpdateProviderConfig(ctx, upd, true)
	if err != nil || cleared.APIKey != "" || cleared.HasAPIKey || cleared.APIKeyHint != "" {
		t.Fatalf("clear key = %+v, %v", cleared, err)
	}

	// 5. New rows are sealed from the start; list returns them opened.
	fresh, err := store.CreateProviderConfig(ctx, protocol.ProviderConfig{Name: "fresh " + uuid.NewString()[:6], BaseURL: "https://x.example.com", APIKey: key})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteProviderConfig(context.Background(), fresh.ID) })
	if k, _, enc := rawProvider(t, store, fresh.ID); k != "" || len(enc) == 0 {
		t.Fatalf("new row not sealed: key=%q", k)
	}
	if fresh.APIKey != key || fresh.APIKeyHint == "" {
		t.Fatalf("create should return the opened key and hint: %+v", fresh)
	}

	// 6. A value sealed for one row doesn't open on another (AAD = row id).
	_, _, freshEnc := rawProvider(t, store, fresh.ID)
	if _, err := store.Pool().Exec(ctx, `UPDATE provider_configs SET secrets_enc = $2 WHERE id = $1`, legacy.ID, freshEnc); err != nil {
		t.Fatal(err)
	}
	if moved, err := store.GetProviderConfig(ctx, legacy.ID); err != nil || moved.APIKey != "" {
		t.Fatalf("a sealed value copied to another row must not open: key=%q err=%v", moved.APIKey, err)
	}

	// 7. Unseal writes plaintext back for a rollback (the older binary reads only plaintext);
	// the next start seals it again.
	if _, _, err := store.UnsealSecretsAtRest(ctx); err == nil {
		t.Fatal("unseal must stop on a row that can't be opened rather than drop its secret")
	}
	if _, err := store.Pool().Exec(ctx, `UPDATE provider_configs SET secrets_enc = NULL WHERE id = $1`, legacy.ID); err != nil {
		t.Fatal(err)
	}
	// Rows are independent: the failed pass may already have unsealed some of them.
	if _, _, err = store.UnsealSecretsAtRest(ctx); err != nil {
		t.Fatalf("UnsealSecretsAtRest: %v", err)
	}
	if k, _, enc := rawProvider(t, store, fresh.ID); k != key || enc != nil {
		t.Fatalf("unsealed row should be plaintext again: key=%q enc=%v", k, enc != nil)
	}
	if e, _, enc := rawMCP(t, store, legacyMCP.ID); e == "{}" || enc != nil {
		t.Fatalf("unsealed mcp row should be plaintext again: env=%s", e)
	}
	if np, _, err := store.SealSecretsAtRest(ctx); err != nil || np < 1 {
		t.Fatalf("re-seal after unseal = %d, %v", np, err)
	}

	// 8. A server with the wrong key treats sealed secrets as missing (never crashes, never
	// returns ciphertext), and the reseal pass leaves those rows alone.
	store.SetSecretSealer(testBox(t, "another-key"))
	if wrong, err := store.GetProviderConfig(ctx, fresh.ID); err != nil || wrong.APIKey != "" || wrong.HasAPIKey {
		t.Fatalf("wrong key: %+v, %v", wrong, err)
	}
	store.SetSecretSealer(testBox(t, "ton108-test-key"))
}

type hookSealer struct {
	base   db.SecretSealer
	mu     sync.Mutex
	onOpen func(aad string)
}

func (h *hookSealer) Seal(plain, aad []byte) ([]byte, error) {
	return h.base.Seal(plain, aad)
}

func (h *hookSealer) Open(sealed, aad []byte) ([]byte, error) {
	h.mu.Lock()
	fn := h.onOpen
	h.mu.Unlock()
	if fn != nil {
		fn(string(aad))
	}
	return h.base.Open(sealed, aad)
}

// YM-1: UnsealSecretsAtRest must compare-and-swap against the snapshotted secrets_enc and plaintext
// columns so a concurrent API edit between snapshot and update cannot be overwritten with stale
// secrets or have its newer secrets_enc cleared.
func TestUnsealSecretsAtRestDoesNotOverwriteConcurrentEdit(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	box := testBox(t, "ym1-concurrent-unseal-key")
	store.SetSecretSealer(box)

	prov, err := store.CreateProviderConfig(ctx, protocol.ProviderConfig{
		Name:    "ym1-prov-" + uuid.NewString()[:6],
		BaseURL: "https://api.example.com/v1",
		APIKey:  "sk-YM1-V1-0123456789",
		Headers: map[string]string{"Authorization": "Bearer v1"},
	})
	if err != nil {
		t.Fatalf("CreateProviderConfig: %v", err)
	}
	mcp, err := store.CreateMCPServer(ctx, protocol.MCPServer{
		Name:    "ym1-mcp-" + uuid.NewString()[:6],
		Command: "npx",
		Env:     map[string]string{"MCP_SECRET": "mcp-v1"},
		Headers: map[string]string{"X-MCP": "hdr-v1"},
	})
	if err != nil {
		t.Fatalf("CreateMCPServer: %v", err)
	}
	t.Cleanup(func() {
		_ = store.DeleteProviderConfig(context.Background(), prov.ID)
		_ = store.DeleteMCPServer(context.Background(), mcp.ID)
	})

	provAAD := "provider_config:" + prov.ID
	mcpAAD := "mcp_server:" + mcp.ID
	var (
		editedProv bool
		editedMCP  bool
		editErr    error
	)
	hs := &hookSealer{base: box}
	hs.onOpen = func(aad string) {
		switch aad {
		case provAAD:
			if editedProv {
				return
			}
			editedProv = true
			// Concurrent API edit lands after UnsealSecretsAtRest snapshotted v1 and before UPDATE.
			next := prov
			next.APIKey = "sk-YM1-V2-9876543210"
			next.Headers = map[string]string{"Authorization": "Bearer v2"}
			if _, uerr := store.UpdateProviderConfig(ctx, next, false); uerr != nil && editErr == nil {
				editErr = uerr
			}
		case mcpAAD:
			if editedMCP {
				return
			}
			editedMCP = true
			next := mcp
			next.Env = map[string]string{"MCP_SECRET": "mcp-v2"}
			next.Headers = map[string]string{"X-MCP": "hdr-v2"}
			if _, uerr := store.UpdateMCPServer(ctx, next); uerr != nil && editErr == nil {
				editErr = uerr
			}
		}
	}
	store.SetSecretSealer(hs)

	np, nm, err := store.UnsealSecretsAtRest(ctx)
	if err != nil {
		t.Fatalf("UnsealSecretsAtRest: %v", err)
	}
	if editErr != nil {
		t.Fatalf("concurrent edit failed: %v", editErr)
	}
	if !editedProv || !editedMCP {
		t.Fatalf("expected both concurrent hooks to fire: prov=%v mcp=%v", editedProv, editedMCP)
	}
	if np != 0 || nm != 0 {
		t.Fatalf("UnsealSecretsAtRest reported unsealing conflicted rows: providers=%d mcps=%d, want 0/0", np, nm)
	}

	// Both rows MUST still hold their newer sealed v2 ciphertext intact (not clobbered with v1 or cleared).
	if k, h, enc := rawProvider(t, store, prov.ID); k != "" || h != "{}" || len(enc) == 0 {
		t.Fatalf("provider row clobbered on conflict: api_key=%q headers=%s encLen=%d", k, h, len(enc))
	}
	if e, h, enc := rawMCP(t, store, mcp.ID); e != "{}" || h != "{}" || len(enc) == 0 {
		t.Fatalf("mcp row clobbered on conflict: env=%s headers=%s encLen=%d", e, h, len(enc))
	}

	store.SetSecretSealer(box)
	gotProv, err := store.GetProviderConfig(ctx, prov.ID)
	if err != nil || gotProv.APIKey != "sk-YM1-V2-9876543210" || gotProv.Headers["Authorization"] != "Bearer v2" {
		t.Fatalf("provider v2 lost: %+v (%v)", gotProv, err)
	}
	gotMCP, err := store.GetMCPServer(ctx, mcp.ID)
	if err != nil || gotMCP.Env["MCP_SECRET"] != "mcp-v2" || gotMCP.Headers["X-MCP"] != "hdr-v2" {
		t.Fatalf("mcp v2 lost: %+v (%v)", gotMCP, err)
	}

	// A follow-up pass without concurrent edits unseals v2 cleanly.
	np2, nm2, err := store.UnsealSecretsAtRest(ctx)
	if err != nil || np2 < 1 || nm2 < 1 {
		t.Fatalf("second UnsealSecretsAtRest = (%d, %d, %v), want >=1 each", np2, nm2, err)
	}
	if k, _, enc := rawProvider(t, store, prov.ID); k != "sk-YM1-V2-9876543210" || enc != nil {
		t.Fatalf("provider after clean unseal: key=%q enc=%v", k, enc != nil)
	}
	if e, _, enc := rawMCP(t, store, mcp.ID); !bytes.Contains([]byte(e), []byte("mcp-v2")) || enc != nil {
		t.Fatalf("mcp after clean unseal: env=%s enc=%v", e, enc != nil)
	}
}
