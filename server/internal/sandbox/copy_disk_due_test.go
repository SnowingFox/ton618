package sandbox_test

import (
	"context"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// Which sandboxes are started for a copy. Each start costs their person time, so none happens for nothing.
func TestWhichDisksWaitForACopy(t *testing.T) {
	for name, tc := range map[string]struct {
		change string // $1 is the sandbox
		copies int32
	}{
		"used and asleep":               {`SELECT $1::text`, 1},
		"never used":                    {`UPDATE cloud_sandboxes SET use_count = 0 WHERE id = $1`, 0},
		"no thread uses it any more":    {`UPDATE cloud_sandboxes SET spare = TRUE WHERE id = $1`, 0},
		"its service doesn't answer":    {`UPDATE cloud_sandboxes SET unavailable = TRUE WHERE id = $1`, 0},
		"shortly before its date":       {`UPDATE cloud_sandboxes SET last_used_at = NOW() - keep_for + INTERVAL '30 minutes' WHERE id = $1`, 0},
		"a thread there was deleted":    {`INSERT INTO cloud_sandbox_members (sandbox_id, thread_id, left_at, deleted_at) VALUES ($1, 'gone', NOW(), NOW())`, 0},
		"work is published from it now": {`UPDATE cloud_sandboxes SET publish_until = NOW() + INTERVAL '1 minute' WHERE id = $1`, 0},
		"it runs":                       {`UPDATE cloud_sandboxes SET state = 'running' WHERE id = $1`, 0},
	} {
		t.Run(name, func(t *testing.T) {
			e, c, r := newCopyEnv(t)
			e.sql(tc.change, r.ID)
			before := e.get(r.ID)
			e.svc.CopyDisks(context.Background())
			if after := e.get(r.ID); c.begun.Load() != tc.copies || tc.copies == 0 && after.OpSeq != before.OpSeq {
				t.Errorf("%d copies, want %d; operation %d, was %d", c.begun.Load(), tc.copies, after.OpSeq, before.OpSeq)
			}
		})
	}
}

// Without the switch nothing is started, whatever waits.
func TestNoCopiesWithoutACopier(t *testing.T) {
	e, _, r := newCopyEnv(t)
	e.svc.SetDiskCopier(nil)
	e.svc.CopyDisks(context.Background())
	if got := e.get(r.ID); got.OpSeq != r.OpSeq || got.CopyOp != 0 {
		t.Errorf("%+v", db.CloudSandboxRow{OpSeq: got.OpSeq, CopyOp: got.CopyOp})
	}
}
