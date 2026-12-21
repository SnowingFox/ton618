package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
)

func TestClaimDeviceSetupKeyReevaluatesExpiryAfterRowLockWait(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()

	id := "sk-m8-" + uuid.NewString()
	hash := "hash-m8-" + uuid.NewString()
	expiresAt := time.Now().UTC().Add(200 * time.Millisecond)
	if _, err := store.CreateDeviceSetupKey(ctx, db.DeviceSetupKeyRow{
		ID:          id,
		KeyHash:     hash,
		WorkspaceID: db.DefaultWorkspaceID,
		UserID:      db.DefaultUserID,
		Access:      "personal",
		Status:      db.SetupKeyPending,
		ExpiresAt:   expiresAt,
	}); err != nil {
		t.Fatalf("CreateDeviceSetupKey: %v", err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM device_setup_keys WHERE id = $1`, id)
	})

	// Hold a row lock across expires_at so the concurrent claim waits until AFTER expiry.
	tx, err := store.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var lockedID string
	if err := tx.QueryRow(ctx, `SELECT id FROM device_setup_keys WHERE id = $1 FOR UPDATE`, id).Scan(&lockedID); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		// clock == nil uses PostgreSQL clock_timestamp() strictly AFTER FOR UPDATE acquires the row.
		_, claimErr := store.ClaimDeviceSetupKey(ctx, hash, db.SetupKeyAlreadyPaired, "device-late", nil)
		done <- claimErr
	}()

	// Wait until the claim is blocked on the row lock AND wall time is past expiresAt.
	time.Sleep(420 * time.Millisecond)
	_ = tx.Rollback(ctx)

	claimErr := <-done
	if !errors.Is(claimErr, db.ErrNotFound) {
		t.Fatalf("M8: claim that waited past expiry must fail with ErrNotFound, got err=%v", claimErr)
	}
}

func TestDeviceSetupKeyTerminalStatusProtectedByCAS(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()

	id := "sk-m9-" + uuid.NewString()
	hash := "hash-m9-" + uuid.NewString()
	if _, err := store.CreateDeviceSetupKey(ctx, db.DeviceSetupKeyRow{
		ID:          id,
		KeyHash:     hash,
		WorkspaceID: db.DefaultWorkspaceID,
		UserID:      db.DefaultUserID,
		Access:      "personal",
		Status:      db.SetupKeyPending,
		ExpiresAt:   time.Now().UTC().Add(10 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM device_setup_keys WHERE id = $1`, id)
	})

	if _, err := store.ClaimDeviceSetupKey(ctx, hash, db.SetupKeyAlreadyPaired, "device-winner", nil); err != nil {
		t.Fatalf("initial claim: %v", err)
	}

	// Late invalidation or failure cleanup must NOT overwrite a committed terminal already_paired row.
	if err := store.InvalidatePendingDeviceSetupKey(ctx, id, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := store.FailClaimedDeviceSetupKey(ctx, id, "device-winner", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetDeviceSetupKeyByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != db.SetupKeyAlreadyPaired || got.NodeID != "device-winner" {
		t.Fatalf("M9: terminal already_paired row was overwritten: status=%q nodeId=%q", got.Status, got.NodeID)
	}

	// Mismatched node_id on a provisional claiming row must NOT fail it either.
	claimID := "sk-m9-claim-" + uuid.NewString()
	claimHash := "hash-m9-claim-" + uuid.NewString()
	if _, err := store.CreateDeviceSetupKey(ctx, db.DeviceSetupKeyRow{
		ID:          claimID,
		KeyHash:     claimHash,
		WorkspaceID: db.DefaultWorkspaceID,
		UserID:      db.DefaultUserID,
		Access:      "personal",
		Status:      db.SetupKeyPending,
		ExpiresAt:   time.Now().UTC().Add(10 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM device_setup_keys WHERE id = $1`, claimID)
	})
	if _, err := store.ClaimDeviceSetupKey(ctx, claimHash, db.SetupKeyClaiming, "device-real", nil); err != nil {
		t.Fatal(err)
	}
	if err := store.FailClaimedDeviceSetupKey(ctx, claimID, "device-other", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if cur, err := store.GetDeviceSetupKeyByID(ctx, claimID); err != nil || cur.Status != db.SetupKeyClaiming || cur.NodeID != "device-real" {
		t.Fatalf("M9: mismatched node_id mutated claiming row: %+v (%v)", cur, err)
	}

	// Finalizing an approval against a setup key NOT in 'claiming' for that node must fail
	// with ErrSetupKeyClaimLost and roll back both device_pairings and nodes.
	pairID := uuid.NewString()
	nodeID := "device-m9-" + uuid.NewString()[:8]
	if _, err := store.CreateDevicePairing(ctx, db.DevicePairing{
		ID:             pairID,
		WorkspaceID:    db.DefaultWorkspaceID,
		Code:           "M9AB-" + pairID[:4],
		PollSecretHash: "sec-hash",
		Hostname:       "m9-host",
		OS:             "darwin",
		Arch:           "arm64",
		RequestedName:  "M9 Mac",
		Kind:           "device",
		ExpiresAt:      time.Now().UTC().Add(5 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM device_pairings WHERE id = $1`, pairID)
		_, _ = store.Pool().Exec(c, `DELETE FROM nodes WHERE id = $1`, nodeID)
	})

	if _, _, err := store.ApproveDevicePairingWithSetupKey(ctx, pairID, time.Now().UTC(), db.PairedDeviceRow{
		NodeID:      nodeID,
		WorkspaceID: db.DefaultWorkspaceID,
		Name:        "M9 Mac",
		Hostname:    "m9-host",
		OS:          "darwin",
		Arch:        "arm64",
		Kind:        "device",
		Access:      "personal",
		OwnerUserID: db.DefaultUserID,
	}, id); !errors.Is(err, db.ErrSetupKeyClaimLost) {
		t.Fatalf("M9: ApproveDevicePairingWithSetupKey err=%v, want ErrSetupKeyClaimLost", err)
	}
	if _, err := store.GetPairedDevice(ctx, nodeID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("M9: rolled-back node should not exist, err=%v", err)
	}
	if p, err := store.GetDevicePairing(ctx, pairID); err != nil || p.Status != db.PairingPending {
		t.Fatalf("M9: rolled-back pairing should remain pending, got %+v (%v)", p, err)
	}
}
