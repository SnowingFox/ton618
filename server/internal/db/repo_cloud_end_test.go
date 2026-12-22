package db_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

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
		t.Cleanup(func() {
			_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE id = $1`, id)
		})
		r, err := store.TransitionCloudSandbox(ctx, id, -1, protocol.CloudSandboxRunning, db.CloudSandboxPatch{ProviderRef: ref("p-" + id)}, nil)
		if err != nil || r.UseCount != 0 {
			t.Fatalf("new sandbox = %+v, %v, want it unused", r, err)
		}
		return r
	}
	end := func(r db.CloudSandboxRow, permit db.CloudEndPermit) (db.CloudSandboxRow, error) {
		return store.PermitCloudSandboxEnd(ctx, r.ID, r.StateVersion, permit, db.CloudDiskUse{Ref: r.ProviderRef, Use: r.UseCount}, db.CloudSandboxPatch{}, nil)
	}

	if got, err := end(running(), db.CloudPermitUnused); err != nil || got.State != protocol.CloudSandboxKilling || got.EndPermit != db.CloudPermitUnused || got.EndPermitRef != got.ProviderRef {
		t.Fatalf("an unused one = %+v, %v", got, err)
	}

	// Used between the decision and the end: refused, whatever was decided.
	r := running()
	used, err := store.UseCloudSandbox(ctx, r.ID, "")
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
	if _, err := store.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET last_used_at = NOW() - INTERVAL '8 days', save_use = use_count, save_outcome = 'saved' WHERE id = $1`, r.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := end(used, db.CloudPermitDate); err != nil || got.State != protocol.CloudSandboxKilling {
		t.Fatalf("after its date = %+v, %v", got, err)
	}
	if _, err := store.UseCloudSandbox(ctx, r.ID, ""); !errors.Is(err, db.ErrConflict) {
		t.Fatalf("a use after killing = %v, want it refused", err)
	}

	for permit, want := range map[db.CloudEndPermit]protocol.CloudSandboxState{db.CloudPermitPerson: protocol.CloudSandboxKilling, db.CloudPermitGone: protocol.CloudSandboxKilled} {
		r, err := store.UseCloudSandbox(ctx, running().ID, "")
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
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE id = $1`, id)
	})
	r, err := store.GetCloudSandbox(ctx, id)
	if err != nil || r.UseCount != 1 {
		t.Fatalf("use count %d, %v", r.UseCount, err)
	}
	if _, err := store.PermitCloudSandboxEnd(ctx, id, r.StateVersion, db.CloudPermitUnused, db.CloudDiskUse{}, db.CloudSandboxPatch{}, nil); !errors.Is(err, db.ErrCloudNoPermit) {
		t.Fatalf("ending it as unused = %v", err)
	}
}

// At the date the disk goes only when its last save has a result: it worked, or it was refused because of the work
// itself and the person has known for three days. Anything else keeps it, however late it is.
func TestCloudDateNeedsAResultAndAWarning(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	for name, tc := range map[string]struct {
		set  string
		want bool
	}{
		"saved":                          {"save_outcome = 'saved'", true},
		"saved, before the date":         {"save_outcome = 'saved', last_used_at = NOW()", false},
		"saved, then used again":         {"save_outcome = 'saved', save_use = use_count - 1", false},
		"no try had a result":            {"save_outcome = '', save_tries = 3, save_failed_at = NOW() - INTERVAL '20 days', warned_at = NOW() - INTERVAL '20 days'", false},
		"refused, never warned":          {"save_outcome = 'refused', save_failed_at = NOW() - INTERVAL '20 days'", false},
		"refused, warned two days ago":   {"save_outcome = 'refused', save_failed_at = NOW() - INTERVAL '20 days', warned_at = NOW() - INTERVAL '2 days'", false},
		"refused, warned four days ago":  {"save_outcome = 'refused', save_failed_at = NOW() - INTERVAL '20 days', warned_at = NOW() - INTERVAL '4 days'", true},
		"refused, but the date is ahead": {"save_outcome = 'refused', save_failed_at = NOW() - INTERVAL '4 days', warned_at = NOW() - INTERVAL '4 days'", false},
		"a turn still runs":              {"save_outcome = 'saved', busy_holder = 'trn'", false},
	} {
		t.Run(name, func(t *testing.T) {
			id := "sbx_date_" + strings.NewReplacer(" ", "_", ",", "").Replace(name)
			// Written like a row from before, in one step: the guard is for changes.
			if _, err := store.Pool().Exec(ctx, `INSERT INTO cloud_sandboxes (id, request_id, workspace_id, state, provider_ref, use_count, save_use) VALUES ($1, $1, $2, 'running', $1, 2, 2)`, id, db.DefaultWorkspaceID); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE id = $1`, id)
			})
			set := tc.set
			if !strings.Contains(set, "last_used_at") {
				set += ", last_used_at = NOW() - INTERVAL '20 days'"
			}
			if _, err := store.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET `+set+` WHERE id = $1`, id); err != nil {
				t.Fatal(err)
			}
			got, err := store.PermitCloudSandboxEnd(ctx, id, -1, db.CloudPermitDate, db.CloudDiskUse{}, db.CloudSandboxPatch{}, nil)
			if (err == nil) != tc.want || (err != nil && !errors.Is(err, db.ErrCloudNoPermit)) {
				t.Fatalf("permit = %s, %v, want allowed %v", got.State, err, tc.want)
			}
		})
	}
}

// A person decides about the disk and the use they saw.
func TestCloudPersonPermitIsForOneDiskAndUse(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	const id = "sbx_person"
	if _, err := store.Pool().Exec(ctx, `INSERT INTO cloud_sandboxes (id, request_id, workspace_id, state, provider_ref, use_count) VALUES ($1, $1, $2, 'running', 'p-new', 1)`, id, db.DefaultWorkspaceID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE id = $1`, id)
	})
	for _, seen := range []db.CloudDiskUse{{}, {Ref: "p-old", Use: 1}, {Ref: "p-new", Use: 2}} {
		if _, err := store.PermitCloudSandboxEnd(ctx, id, -1, db.CloudPermitPerson, seen, db.CloudSandboxPatch{}, nil); !errors.Is(err, db.ErrCloudNoPermit) {
			t.Fatalf("decided about %+v = %v, want it refused", seen, err)
		}
	}
	if got, err := store.PermitCloudSandboxEnd(ctx, id, -1, db.CloudPermitPerson, db.CloudDiskUse{Ref: "p-new", Use: 1}, db.CloudSandboxPatch{}, nil); err != nil || !got.Spare {
		t.Fatalf("decided about this one = %+v, %v", got, err)
	}
}

// A permit that is left from before says nothing about later work, or about another disk.
func TestCloudOldPermitAllowsNothingNew(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	const id = "sbx_old_permit"
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE id = $1`, id)
	})
	for name, tc := range map[string]struct {
		ref  string
		use  int64
		want bool
	}{"another use": {"p", 1, false}, "another disk": {"p-old", 2, false}, "this one": {"p", 2, true}} {
		if _, err := store.Pool().Exec(ctx, `DELETE FROM cloud_sandboxes WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Pool().Exec(ctx, `INSERT INTO cloud_sandboxes (id, request_id, workspace_id, state, provider_ref, use_count, end_permit, end_permit_ref, end_permit_use)
			VALUES ($1, $1, $2, 'paused', 'p', 2, 'person', $3, $4)`, id, db.DefaultWorkspaceID, tc.ref, tc.use); err != nil {
			t.Fatal(err)
		}
		if _, err := store.TransitionCloudSandbox(ctx, id, -1, protocol.CloudSandboxKilling, db.CloudSandboxPatch{}, nil); (err == nil) != tc.want || (err != nil && !errors.Is(err, db.ErrCloudNoPermit)) {
			t.Errorf("a permit for %s: %v, want allowed %v", name, err, tc.want)
		}
	}
}

// A first use whose transaction is still open when its thread is deleted: the deletion waits for it, and is refused.
func TestCloudDeletionWaitsForAnOpenUse(t *testing.T) {
	store := openTestDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, Title: "open use", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	const id = "sbx_open_use"
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE id = $1`, id)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM threads WHERE id = $1`, th.ID)
	})
	if _, err := store.Pool().Exec(ctx, `INSERT INTO cloud_sandboxes (id, request_id, workspace_id, thread_id, kind, state, provider_ref, use_count) VALUES ($1, $1, $2, $3, 'thread', 'running', $1, 0)`,
		id, db.DefaultWorkspaceID, th.ID); err != nil {
		t.Fatal(err)
	}
	use, err := store.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = use.Rollback(context.Background()) }()
	if _, err := use.Exec(ctx, `UPDATE cloud_sandboxes SET use_count = 1, last_used_at = clock_timestamp() WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	deleted := make(chan error, 1)
	go func() {
		_, err := store.DeleteThreadTree(ctx, th.ID, nil)
		deleted <- err
	}()
	for waiting := false; !waiting; time.Sleep(10 * time.Millisecond) {
		if err := use.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database() AND pg_backend_pid() = ANY(pg_blocking_pids(pid)))`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
	}
	if err := use.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var inUse *db.CloudDisksInUse
	if err := <-deleted; !errors.As(err, &inUse) || len(inUse.Disks) != 1 || inUse.Disks[0] != (db.CloudDiskUse{Ref: id, Use: 1}) {
		t.Fatalf("the deletion = %v, want it refused for the first use", err)
	}
	if r, err := store.GetCloudSandbox(ctx, id); err != nil || r.State != protocol.CloudSandboxRunning || r.EndPermit != "" {
		t.Fatalf("the sandbox = %s %q, %v", r.State, r.EndPermit, err)
	}
}

// Saves are counted for one use, one at a time. An old result says nothing about new work.
func TestCloudSavesBelongToOneUse(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	const id = "sbx_saves"
	if _, err := store.Pool().Exec(ctx, `INSERT INTO cloud_sandboxes (id, request_id, workspace_id, state, provider_ref, use_count) VALUES ($1, $1, $2, 'running', 'p', 1)`, id, db.DefaultWorkspaceID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE id = $1`, id)
	})
	begin := func(use int64, last, want bool) {
		t.Helper()
		if _, ok, err := store.BeginCloudSave(ctx, id, -1, use, last, time.Minute); err != nil || ok != want {
			t.Fatalf("save of use %d (last %v) began: %v, %v, want %v", use, last, ok, err, want)
		}
	}
	finish := func(r db.CloudSaveResult) db.CloudSandboxRow {
		t.Helper()
		got, err := store.FinishCloudSave(ctx, id, r)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	begin(1, false, true)
	begin(1, false, false) // the first one still runs
	first := finish(db.CloudSaveResult{Use: 1, Why: "no network"})
	if first.SaveFailedAt == nil || first.KeepUntil == nil || !first.KeepUntil.Equal(first.SaveFailedAt.Add(7*24*time.Hour)) || first.StateReason != protocol.CloudStateNotPushed {
		t.Fatalf("after a failure: %+v", first)
	}
	begin(1, false, true)
	finish(db.CloudSaveResult{Use: 1, Why: "no network"})
	begin(1, false, true)
	if got := finish(db.CloudSaveResult{Use: 1, Why: "no network"}); got.SaveTries != 3 || !got.KeepUntil.Equal(*first.KeepUntil) {
		t.Fatalf("after three: %d tries, date %v, first %v", got.SaveTries, got.KeepUntil, first.KeepUntil)
	}
	begin(1, false, false)
	begin(1, true, true) // the last one has no result, so it may begin again
	finish(db.CloudSaveResult{Use: 1, Why: "the service is down"})
	begin(1, true, true)

	if err := store.CloudPersonWarned(ctx, id); err != nil {
		t.Fatal(err)
	}

	used, err := store.UseCloudSandbox(ctx, id, "")
	if err != nil || used.SaveTries != 0 || !used.KeepUntil.Equal(*first.KeepUntil) {
		t.Fatalf("a new use: %d tries, date %v, %v", used.SaveTries, used.KeepUntil, err)
	}
	if got := finish(db.CloudSaveResult{Use: 1, Outcome: db.CloudSaveSaved, Complete: true}); got.SaveFailedAt == nil || got.WarnedAt == nil || got.StateReason == "" {
		t.Fatalf("a save of the use before cleared the failure: %+v", got)
	}
	begin(2, false, true)
	if got := finish(db.CloudSaveResult{Use: 2, Outcome: db.CloudSaveSaved, Complete: true}); got.SaveFailedAt != nil || got.WarnedAt != nil || got.StateReason != "" || got.SaveOutcome != db.CloudSaveSaved || !got.KeepUntil.Equal(got.LastUsedAt.Add(7*24*time.Hour)) {
		t.Fatalf("a complete save: %+v", got)
	}
}
