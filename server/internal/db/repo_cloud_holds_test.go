package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-434: a sandbox is free when no live hold is left, whichever server had it and in whatever order they end.
func TestCloudHoldsAreCountedPerHolder(t *testing.T) {
	store, running := cloudHoldStore(t)
	ctx := t.Context()
	take := func(id, server string, n int64) db.CloudHold {
		t.Helper()
		h := db.CloudHold{SandboxID: id, Server: server, Number: n, Holder: server + "-turn"}
		if _, err := store.TakeCloudHold(ctx, h, true); err != nil {
			t.Fatalf("take %+v: %v", h, err)
		}
		return h
	}
	silent := func(h db.CloudHold, since string) {
		t.Helper()
		if _, err := store.Pool().Exec(ctx, `UPDATE cloud_sandbox_holds SET seen_at = clock_timestamp() - $2::interval WHERE sandbox_id = $1 AND server = $3`, h.SandboxID, since, h.Server); err != nil {
			t.Fatal(err)
		}
	}
	claim := func(id string) error {
		_, err := store.ClaimCloudAgent(ctx, id, time.Minute)
		return err
	}
	soon := time.Now().Add(time.Hour)
	at := &soon
	idle := db.CloudSandboxPatch{ExpiresAt: &at}

	for name, oldFirst := range map[string]bool{"the old server ends first": true, "the new server ends first": false} {
		t.Run(name, func(t *testing.T) {
			id := running()
			a, b := take(id, "old", 1), take(id, "new", 1)
			if !oldFirst {
				a, b = b, a
			}
			row, held, err := store.GiveBackCloudHold(ctx, a, idle)
			if err != nil || !held || row.BusyHolder != b.Holder || row.ExpiresAt != nil {
				t.Fatalf("after the first: held %v by %q, expires %v, %v", held, row.BusyHolder, row.ExpiresAt, err)
			}
			if err := claim(id); !errors.Is(err, db.ErrConflict) {
				t.Fatalf("a claim under the other hold: %v", err)
			}
			row, held, err = store.GiveBackCloudHold(ctx, b, idle)
			if err != nil || held || row.BusyHolder != "" || row.ExpiresAt == nil {
				t.Fatalf("after the last: held %v by %q, expires %v, %v", held, row.BusyHolder, row.ExpiresAt, err)
			}
			if err := claim(id); err != nil {
				t.Fatalf("a claim on a free sandbox: %v", err)
			}
			if _, err := store.TakeCloudHold(ctx, a, true); !errors.Is(err, db.ErrConflict) {
				t.Fatalf("a hold during the claim: %v", err)
			}
		})
	}

	t.Run("a dead server", func(t *testing.T) {
		id := running()
		gone := take(id, "gone", 1)
		silent(gone, "25 seconds")
		if err := claim(id); !errors.Is(err, db.ErrConflict) {
			t.Fatalf("it may only be slow: %v", err)
		}
		silent(gone, "31 seconds")
		living := take(id, "next", 1) // clears the dead one and is recorded itself
		if row, err := store.GetCloudSandbox(ctx, id); err != nil || row.BusyHolder != living.Holder {
			t.Fatalf("held by %q, %v", row.BusyHolder, err)
		}
		if err := claim(id); !errors.Is(err, db.ErrConflict) {
			t.Fatalf("a claim under the living hold: %v", err)
		}
		// The database was away for a minute: the holds come back with the next sign of life.
		silent(living, "1 minute")
		if err := store.RenewCloudHolds(ctx, []db.CloudHold{living}); err != nil {
			t.Fatal(err)
		}
		if err := claim(id); !errors.Is(err, db.ErrConflict) {
			t.Fatalf("a claim after the renewal: %v", err)
		}
	})

	t.Run("a pause ends all holds, and none comes back", func(t *testing.T) {
		id := running()
		h := take(id, "old", 1)
		if _, err := store.TransitionCloudSandbox(ctx, id, -1, protocol.CloudSandboxPausing, db.CloudSandboxPatch{EndHolds: true}, nil); err != nil {
			t.Fatal(err)
		}
		if err := store.RenewCloudHolds(ctx, []db.CloudHold{h}); err != nil {
			t.Fatal(err)
		}
		if row, err := store.GetCloudSandbox(ctx, id); err != nil || row.BusyHolder != "" {
			t.Fatalf("held by %q, %v", row.BusyHolder, err)
		}
	})
}

// cloudHoldStore returns a store and a maker of running sandboxes.
func cloudHoldStore(t *testing.T) (*db.DB, func() string) {
	store := openTestDB(t)
	return store, func() string {
		t.Helper()
		id := "sbx_hold_" + uuid.NewString()[:8]
		if _, err := store.CreateCloudSandbox(t.Context(), db.CloudSandboxRow{ID: id, RequestID: "req_" + id, WorkspaceID: db.DefaultWorkspaceID, State: protocol.CloudSandboxCreating}, db.CloudEventRow{}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE id = $1`, id)
		})
		ref := "p-" + id
		if _, err := store.TransitionCloudSandbox(t.Context(), id, -1, protocol.CloudSandboxRunning, db.CloudSandboxPatch{ProviderRef: &ref}, nil); err != nil {
			t.Fatal(err)
		}
		return id
	}
}
