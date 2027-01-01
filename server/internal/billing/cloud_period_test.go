package billing_test

import (
	"context"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// Without a person who reads, cloudPeriod has the sums and no list by thread (TON-426).
func TestCloudPeriodWithoutReader(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	if err := db.SeedLocalDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	ws := newWorkspaceAt(t, db)
	person := "usr-review-" + ws
	if _, err := db.Pool().Exec(ctx, "INSERT INTO users(id,workspace_id,email,name) VALUES ($1,$2,$1||'@example.invalid',$1)", person, ws); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Pool().Exec(ctx, "DELETE FROM users WHERE id=$1", person) })
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	l := newLedger(db, billing.Options{Now: func() time.Time { return now }})
	l.SetCloudEnabled(sandbox.ParseOnlyUsers("*").Allows)
	cb := billing.NewCloudBilling(l)
	for _, scope := range []string{"workspace", "private"} {
		th, err := db.CreateThread(ctx, protocol.Thread{WorkspaceID: ws, Title: scope, Harness: protocol.HarnessCodex, CreatedByUserID: person, Visibility: scope})
		if err != nil {
			t.Fatal(err)
		}
		if err = cb.RecordSandboxUsage(ctx, sandbox.SandboxUsage{WorkspaceID: ws, SandboxID: "box-" + scope + ws, ThreadID: th.ID, Seconds: 60, VCPU: 2, MemoryMB: 4096, Micros: 42, From: now.Add(-time.Minute), To: now}); err != nil {
			t.Fatal(err)
		}
	}
	summary, err := l.UsageSummary(ctx, ws, billing.SummaryQuery{From: now.Add(-time.Hour), To: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	out := summary.CloudPeriod
	if out == nil || out.Seconds != 120 || len(out.Threads) != 0 {
		t.Fatalf("%+v, want 120 seconds and no thread", out)
	}
}
