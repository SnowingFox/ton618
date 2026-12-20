package sandbox_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// TON-304: sandbox.Service.Reconcile schedules batched PruneCloudSandboxEventData pruning against
// cfg.EventDataRetains, clearing old JSONB payloads while leaving recent events untouched.
func TestReconcilePrunesOldSandboxEventData(t *testing.T) {
	e := newEnv(t, func(c *sandbox.Config) {
		c.EventDataRetains = 24 * time.Hour
	}, "primary")
	ctx := context.Background()
	suffix := uuid.NewString()[:8]
	sbxID := "sbx_recprune_" + suffix

	if _, err := e.store.CreateCloudSandbox(ctx, db.CloudSandboxRow{
		ID: sbxID, RequestID: "req_recprune_" + suffix, WorkspaceID: e.ws, Kind: "thread", Size: "large",
	}, db.CloudEventRow{Type: protocol.CloudEventRequested}); err != nil {
		t.Fatalf("CreateCloudSandbox: %v", err)
	}
	t.Cleanup(func() {
		_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE id = $1`, sbxID)
	})

	now := time.Now().UTC()
	if err := e.store.AppendCloudSandboxEvent(ctx, db.CloudEventRow{
		SandboxID: sbxID, Type: protocol.CloudEventCreateAttemptFailed,
		Data: map[string]any{"error": "ancient"}, At: now.Add(-48 * time.Hour),
	}); err != nil {
		t.Fatalf("append old event: %v", err)
	}
	if err := e.store.AppendCloudSandboxEvent(ctx, db.CloudEventRow{
		SandboxID: sbxID, Type: protocol.CloudEventCreateAttemptFailed,
		Data: map[string]any{"error": "fresh"}, At: now.Add(-time.Hour),
	}); err != nil {
		t.Fatalf("append recent event: %v", err)
	}

	e.svc.Reconcile(ctx)

	evs, err := e.store.ListCloudSandboxEvents(ctx, sbxID, 0, 50)
	if err != nil {
		t.Fatalf("ListCloudSandboxEvents: %v", err)
	}
	sawOldPruned := false
	sawFreshKept := false
	for _, ev := range evs {
		if ev.Type != protocol.CloudEventCreateAttemptFailed {
			continue
		}
		if ev.At.Before(now.Add(-24 * time.Hour)) {
			if len(ev.Data) != 0 {
				t.Fatalf("old event data was not pruned: %+v", ev.Data)
			}
			sawOldPruned = true
		} else {
			if ev.Data["error"] != "fresh" {
				t.Fatalf("recent event data was altered: %+v", ev.Data)
			}
			sawFreshKept = true
		}
	}
	if !sawOldPruned || !sawFreshKept {
		t.Fatalf("expected both old pruned (%v) and fresh kept (%v)", sawOldPruned, sawFreshKept)
	}
}
