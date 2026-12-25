package sandbox_test

import (
	"context"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// The last pause of a copy has no answer, so it can still come. A turn that needs the sandbox settles that first (TH-2784).
func TestATurnAfterTheLostPauseOfACopy(t *testing.T) {
	ctx := context.Background()
	for name, lost := range map[string]int{"one answer is lost": 1, "the next one too": 2} {
		t.Run(name, func(t *testing.T) {
			e, c, r := newCopyEnv(t)
			svc, h := e.sweeper(e.store)
			svc.SetDiskCopier(c)
			d := e.drivers[r.ServiceID]
			h.pauseAnswer = noAnswer
			svc.CopyDisks(ctx)
			if left := e.get(r.ID); !left.CopyLeft() || c.begun.Load() != 1 || len(e.copies(r.ID)) != 0 || d.State(r.ProviderRef) != sandbox.ProviderRunning {
				t.Fatalf("setup: %+v", left)
			}
			other, seen := e.sweeper(e.store)
			if lost > 1 {
				seen.pauseAnswer = noAnswer
			}
			before := sandbox.ProviderState("no start")
			seen.onConnect = func() { before = d.State(r.ProviderRef) }
			st, err := other.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: e.thread.ID, TurnID: "turn-after-copy"})
			if err != nil {
				t.Fatal(err)
			}
			if before != sandbox.ProviderPaused || st.Row.ID != r.ID || e.get(r.ID).CopyOp != 0 {
				t.Errorf("the turn started it while it was %s; mark %d", before, e.get(r.ID).CopyOp)
			}
		})
	}
}

// A claim that runs out while its server waits for the row is lost, whatever the time was when it began to wait (TH-2784).
func TestTheClaimOfACopyRunsOutWhileItWaits(t *testing.T) {
	for _, op := range []string{"last", "keep"} {
		t.Run(op, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			e, _, r := newCopyEnv(t)
			out, err := e.store.AdmitCloudCopy(ctx, r, db.CloudServiceAdmission{ServiceID: r.ServiceID}, db.CloudLimits{}, e.cfg.CopyLimits)
			if err != nil || out.RefusedCode != "" {
				t.Fatal(err, out.RefusedCode)
			}
			call := e.store.LastClaimOfCopy
			if op == "keep" {
				call = e.store.KeepCloudCopy
			}
			if ours, err := call(ctx, r.ID, out.Row.OpSeq); err != nil || !ours {
				t.Fatalf("while it holds: %v, %v", ours, err)
			}
			e.sql(`UPDATE cloud_sandboxes SET op_until = clock_timestamp() + INTERVAL '1.5 seconds' WHERE id = $1`, r.ID)
			tx, err := e.store.Pool().Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(context.Background()) }()
			var pid int
			if err := tx.QueryRow(ctx, `SELECT pg_backend_pid() FROM cloud_sandboxes WHERE id = $1 FOR UPDATE`, r.ID).Scan(&pid); err != nil {
				t.Fatal(err)
			}
			type answer struct {
				ours bool
				err  error
			}
			done := make(chan answer, 1)
			go func() { ours, err := call(ctx, r.ID, out.Row.OpSeq); done <- answer{ours, err} }()
			waited := false
			for open := true; open; time.Sleep(20 * time.Millisecond) {
				var waits bool
				if err := e.store.Pool().QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid))), op_until > clock_timestamp() FROM cloud_sandboxes WHERE id = $2`, pid, r.ID).Scan(&waits, &open); err != nil {
					t.Fatal(err)
				}
				waited = waited || waits && open
			}
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if a := <-done; a.err != nil || a.ours || !waited {
				t.Errorf("it waited: %v; still ours: %v, %v", waited, a.ours, a.err)
			}
		})
	}
}
