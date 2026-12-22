package db_test

import (
	"context"
	"errors"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A sandbox that was used ends only with a permit for exactly this disk and use.
func TestCloudSandboxEndNeedsAPermit(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ref := func(s string) *string { return &s }
	n := 0
	running := func() db.CloudSandboxRow {
		t.Helper()
		n++
		id := "sbx_permit_" + t.Name() + string(rune('a'+n))
		if _, err := store.CreateCloudSandbox(ctx, db.CloudSandboxRow{ID: id, RequestID: "req_" + id, WorkspaceID: db.DefaultWorkspaceID, State: protocol.CloudSandboxCreating}, db.CloudEventRow{}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE id = $1`, id) })
		r, err := store.TransitionCloudSandbox(ctx, id, -1, protocol.CloudSandboxRunning, db.CloudSandboxPatch{ProviderRef: ref("p-" + id)}, nil)
		if err != nil || r.UseCount != 0 {
			t.Fatalf("new sandbox = %+v, %v, want it unused", r, err)
		}
		return r
	}
	end := func(r db.CloudSandboxRow, permit db.CloudEndPermit) (db.CloudSandboxRow, error) {
		return store.PermitCloudSandboxEnd(ctx, r.ID, r.StateVersion, permit, db.CloudSandboxPatch{}, nil)
	}

	if got, err := end(running(), db.CloudPermitUnused); err != nil || got.State != protocol.CloudSandboxKilling || got.EndPermit != db.CloudPermitUnused || got.EndPermitRef != got.ProviderRef {
		t.Fatalf("an unused one = %+v, %v", got, err)
	}

	// Used between the decision and the end: refused, whatever was decided.
	r := running()
	used, err := store.MarkCloudSandboxUsed(ctx, r.ID)
	if err != nil || used.UseCount != 1 {
		t.Fatal(used.UseCount, err)
	}
	if _, err := end(r, db.CloudPermitUnused); !errors.Is(err, db.ErrCloudStateConflict) {
		t.Fatalf("decided before the use = %v, want a conflict", err)
	}
	for _, permit := range []db.CloudEndPermit{db.CloudPermitUnused, db.CloudPermitDate, "", "pushed"} {
		if _, err := end(used, permit); !errors.Is(err, db.ErrCloudNoPermit) {
			t.Errorf("a used one with permit %q = %v, want it refused", permit, err)
		}
	}
	// An older server writes the state without a permit.
	for _, state := range []protocol.CloudSandboxState{protocol.CloudSandboxKilling, protocol.CloudSandboxKilled, protocol.CloudSandboxFailed} {
		if _, err := store.TransitionCloudSandbox(ctx, r.ID, -1, state, db.CloudSandboxPatch{}, nil); !errors.Is(err, db.ErrCloudNoPermit) {
			t.Errorf("%s without a permit = %v, want it refused", state, err)
		}
	}
	if got, _ := store.GetCloudSandbox(ctx, r.ID); got.State != protocol.CloudSandboxRunning || got.EndPermit != "" {
		t.Fatalf("after the refusals = %s %q", got.State, got.EndPermit)
	}
	if _, err := store.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET keep_until = NOW() - INTERVAL '1 second' WHERE id = $1`, r.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := end(used, db.CloudPermitDate); err != nil || got.State != protocol.CloudSandboxKilling {
		t.Fatalf("after its date = %+v, %v", got, err)
	}
	if _, err := store.MarkCloudSandboxUsed(ctx, r.ID); !errors.Is(err, db.ErrConflict) {
		t.Fatalf("a use after killing = %v, want it refused", err)
	}

	for permit, want := range map[db.CloudEndPermit]protocol.CloudSandboxState{db.CloudPermitPerson: protocol.CloudSandboxKilling, db.CloudPermitGone: protocol.CloudSandboxKilled} {
		r, err := store.MarkCloudSandboxUsed(ctx, running().ID)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := end(r, permit); err != nil || got.State != want {
			t.Errorf("permit %s = %s, %v, want %s", permit, got.State, err, want)
		}
	}
}

// Rows that are there before the upgrade, or that an older server adds, count as used.
func TestRowsOfOlderServersCountAsUsed(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	const id = "sbx_old_row"
	if _, err := store.Pool().Exec(ctx, `INSERT INTO cloud_sandboxes (id, request_id, workspace_id, state, provider_ref) VALUES ($1, $1, $2, 'running', 'p-old')`, id, db.DefaultWorkspaceID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE id = $1`, id) })
	r, err := store.GetCloudSandbox(ctx, id)
	if err != nil || r.UseCount != 1 {
		t.Fatalf("use count %d, %v", r.UseCount, err)
	}
	if _, err := store.PermitCloudSandboxEnd(ctx, id, r.StateVersion, db.CloudPermitUnused, db.CloudSandboxPatch{}, nil); !errors.Is(err, db.ErrCloudNoPermit) {
		t.Fatalf("ending it as unused = %v", err)
	}
}
