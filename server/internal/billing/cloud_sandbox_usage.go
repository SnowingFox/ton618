package billing

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	usageThreads      = 50  // named ones
	usageMemoryPoints = 100 // of the chart
)

// SandboxUsage is what the reader's own sandboxes in the workspace used in the range of q. It is nil without a person who
// reads, and when Cloud is off for them.
func (l *Ledger) SandboxUsage(ctx context.Context, workspaceID string, q SummaryQuery) (*protocol.CloudSandboxUsage, error) {
	if q.ViewerUserID == "" || q.Threads == nil || !l.cloud.on(q.ViewerUserID) {
		return nil, nil
	}
	acct, _, err := l.current(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	in, err := ResolveSummaryQuery(SummaryQuery{From: q.From, To: q.To, Location: q.Location}, acct.PeriodStart, l.now().UTC())
	if err != nil {
		return nil, err
	}
	rows, err := l.store.CloudSandboxDays(ctx, workspaceID, q.ViewerUserID, in.From, in.To, in.Location.String())
	if err != nil {
		return nil, err
	}
	changes, err := l.store.CloudMemoryChanges(ctx, workspaceID, q.ViewerUserID, in.From, in.To)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ThreadID
	}
	slices.Sort(ids)
	named, err := q.Threads(ctx, slices.Compact(ids))
	if err != nil {
		return nil, err
	}
	out := buildSandboxUsage(in, rows, named)
	out.PeakMemoryMB, out.Memory = memoryOverTime(in.From, in.To, changes)
	out.Started, err = l.store.CountOwnCloudSandboxesStarted(ctx, workspaceID, q.ViewerUserID, in.From, in.To)
	return out, err
}

func buildSandboxUsage(in SummaryInput, rows []db.CloudSandboxDay, names map[string]ReportThread) *protocol.CloudSandboxUsage {
	out := &protocol.CloudSandboxUsage{From: in.From.Format(time.RFC3339), To: in.To.Format(time.RFC3339), TimeZone: in.Location.String(),
		Days: []protocol.CloudUsageOfDay{}, Threads: []protocol.CloudUsageOfThread{}, Sizes: []protocol.CloudUsageOfSize{}}
	type size struct{ vcpu, mb int }
	type thread struct {
		protocol.CloudUsageOfThread
		boxes map[string]bool
		last  time.Time
	}
	days, dayBoxes := map[string]int{}, map[[2]string]bool{}
	sizes, sizeBoxes := map[size]*protocol.CloudUsageOfSize{}, map[size]map[string]bool{}
	threads := map[string]*thread{}
	first, last := in.From.In(in.Location), in.To.Add(-time.Nanosecond).In(in.Location)
	for d := time.Date(first.Year(), first.Month(), first.Day(), 12, 0, 0, 0, in.Location); ; d = d.AddDate(0, 0, 1) {
		date := d.Format(time.DateOnly)
		if date > last.Format(time.DateOnly) {
			break
		}
		days[date] = len(out.Days)
		out.Days = append(out.Days, protocol.CloudUsageOfDay{Date: date})
	}
	for _, r := range rows {
		out.Seconds += r.Seconds
		out.UnitSeconds += r.UnitSeconds
		out.FreeUnitSeconds += r.FreeUnitSeconds
		out.PlanUnitSeconds += r.PlanUnitSeconds
		out.Micros += r.Micros
		if i, ok := days[r.Date]; ok {
			out.Days[i].Seconds += r.Seconds
			if k := [2]string{r.Date, r.SandboxID}; !dayBoxes[k] {
				dayBoxes[k] = true
				out.Days[i].Sandboxes++
			}
		}
		sz := size{r.VCPU, r.MemoryMB}
		if sizes[sz] == nil {
			sizes[sz], sizeBoxes[sz] = &protocol.CloudUsageOfSize{VCPU: r.VCPU, MemoryMB: r.MemoryMB}, map[string]bool{}
		}
		sizes[sz].Seconds += r.Seconds
		sizeBoxes[sz][r.SandboxID] = true
		id, name := r.ThreadID, names[r.ThreadID]
		if !name.ShowsCost {
			id, name = "", ReportThread{}
		}
		th := threads[id]
		if th == nil {
			th = &thread{CloudUsageOfThread: protocol.CloudUsageOfThread{ThreadID: id, ThreadCode: name.Code, ThreadTitle: name.Title}, boxes: map[string]bool{}}
			threads[id] = th
		}
		th.Seconds += r.Seconds
		th.UnitSeconds += r.UnitSeconds
		th.Micros += r.Micros
		th.boxes[r.SandboxID] = true
		if r.Last.After(th.last) {
			th.last, th.LastSandboxID = r.Last, r.SandboxID
		}
	}
	out.PaidUnitSeconds = out.UnitSeconds - out.FreeUnitSeconds - out.PlanUnitSeconds
	for sz, s := range sizes {
		s.Sandboxes = len(sizeBoxes[sz])
		out.Sizes = append(out.Sizes, *s)
	}
	slices.SortFunc(out.Sizes, func(a, b protocol.CloudUsageOfSize) int {
		return cmp.Or(cmp.Compare(b.Seconds, a.Seconds), cmp.Compare(a.MemoryMB, b.MemoryMB), cmp.Compare(a.VCPU, b.VCPU))
	})
	rest := threads[""]
	delete(threads, "")
	named := make([]*thread, 0, len(threads))
	for _, th := range threads {
		named = append(named, th)
	}
	slices.SortFunc(named, func(a, b *thread) int {
		return cmp.Or(cmp.Compare(b.UnitSeconds, a.UnitSeconds), cmp.Compare(a.ThreadID, b.ThreadID))
	})
	for i, th := range named {
		if i < usageThreads {
			th.Sandboxes = len(th.boxes)
			out.Threads = append(out.Threads, th.CloudUsageOfThread)
			continue
		}
		if rest == nil {
			rest = &thread{boxes: map[string]bool{}}
		}
		rest.Seconds += th.Seconds
		rest.UnitSeconds += th.UnitSeconds
		rest.Micros += th.Micros
		for id := range th.boxes {
			rest.boxes[id] = true
		}
	}
	if rest != nil {
		out.Threads = append(out.Threads, protocol.CloudUsageOfThread{Seconds: rest.Seconds, UnitSeconds: rest.UnitSeconds, Micros: rest.Micros, Sandboxes: len(rest.boxes)})
	}
	return out
}

// memoryOverTime cuts [from, to) into equal parts, and says for each the most that ran at once in it.
func memoryOverTime(from, to time.Time, changes []db.CloudMemoryChange) (peak int, points []protocol.CloudMemoryAt) {
	points = []protocol.CloudMemoryAt{}
	if len(changes) == 0 {
		return 0, points
	}
	step := to.Sub(from) / usageMemoryPoints
	now, next := 0, 0
	for i := range usageMemoryPoints {
		start := from.Add(time.Duration(i) * step)
		end := start.Add(step)
		if i == usageMemoryPoints-1 {
			end = to
		}
		for ; next < len(changes) && !changes[next].At.After(start); next++ {
			now += changes[next].MB
		}
		most := now
		for ; next < len(changes) && changes[next].At.Before(end); next++ {
			now += changes[next].MB
			most = max(most, now)
		}
		peak = max(peak, most)
		points = append(points, protocol.CloudMemoryAt{At: start.Format(time.RFC3339), UsedMB: most})
	}
	return peak, points
}
