package billing

import (
	"context"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// cloudPeriodThreads is how many threads CloudPeriod names.
const cloudPeriodThreads = 20

// cloudPeriod is what the workspace's sandboxes used in the account's period, for the reader of q.
func (l *Ledger) cloudPeriod(ctx context.Context, workspaceID string, q SummaryQuery, a db.BillingAccount, p db.BillingPlan) (*protocol.CloudPeriod, error) {
	rows, err := l.store.CloudUsageByThread(ctx, workspaceID, a.PeriodStart, a.PeriodEnd)
	if err != nil {
		return nil, err
	}
	var named map[string]ReportThread
	if q.Threads != nil {
		ids := make([]string, len(rows))
		for i, r := range rows {
			ids[i] = r.ThreadID
		}
		if named, err = q.Threads(ctx, ids); err != nil {
			return nil, err
		}
	}
	out := &protocol.CloudPeriod{From: a.PeriodStart.UTC().Format(time.RFC3339), To: a.PeriodEnd.UTC().Format(time.RFC3339), Threads: []protocol.CloudPeriodThread{}}
	var rest protocol.CloudPeriodThread
	for _, r := range rows {
		out.Seconds += r.Seconds
		out.UnitSeconds += r.UnitSeconds
		out.FreeUnitSeconds += r.FreeUnitSeconds
		out.PlanUnitSeconds += r.PlanUnitSeconds
		th, ok := named[r.ThreadID]
		if !ok || !th.ShowsCost || len(out.Threads) == cloudPeriodThreads {
			rest.Seconds += r.Seconds
			rest.UnitSeconds += r.UnitSeconds
			continue
		}
		out.Threads = append(out.Threads, protocol.CloudPeriodThread{ThreadID: r.ThreadID, ThreadCode: th.Code, ThreadTitle: th.Title, Seconds: r.Seconds, UnitSeconds: r.UnitSeconds})
	}
	if q.Threads != nil && rest.UnitSeconds > 0 {
		out.Threads = append(out.Threads, rest)
	}
	out.PaidUnitSeconds = out.UnitSeconds - out.FreeUnitSeconds - out.PlanUnitSeconds
	if remainingMinutes(a, p) <= 0 {
		free, err := l.CloudFree(ctx, q.ViewerUserID)
		if err != nil {
			return nil, err
		}
		if free != nil {
			out.Free = &protocol.CloudFreePeriod{UsedMinutes: free.Minutes - free.Left, AllowedMinutes: free.Minutes, StartsAgainAt: free.ResetsAt.Format(time.RFC3339)}
		}
	}
	return out, nil
}
