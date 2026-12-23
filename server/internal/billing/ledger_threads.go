package billing

import (
	"context"
	"maps"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// otherThreads is the line of a report by thread for everything that its reader gets no name for.
const otherThreads = "Other threads"

// namedThreads are those of ids that the reader of a report may open. None without a reader.
func namedThreads(ctx context.Context, threads ThreadsForReader, ids []string) (map[string]ReportThread, error) {
	if threads == nil || len(ids) == 0 {
		return nil, nil
	}
	return threads(ctx, ids)
}

// forReader takes out of the entries what names a thread that their reader may not open. The amounts stay. Sandbox time
// needs more than that: they have to see it on the thread itself. What a model cost is there for everybody who opens it.
func forReader(ctx context.Context, threads ThreadsForReader, entries []LedgerEntry) ([]LedgerEntry, error) {
	seen := map[string]bool{}
	for _, e := range entries {
		if e.ThreadID != "" {
			seen[e.ThreadID] = true
		}
	}
	ids := make([]string, 0, len(seen))
	for id := range seen {
		ids = append(ids, id)
	}
	named, err := namedThreads(ctx, threads, ids)
	if err != nil {
		return nil, err
	}
	for i := range entries {
		e := &entries[i]
		th, ok := named[e.ThreadID]
		if ok && (e.EntryType != EntrySandboxTime || th.ShowsCost) {
			continue
		}
		if e.EntryType == EntrySandboxTime && e.ThreadID != "" {
			// The sandbox belongs to the thread, and the text has the thread's code between its first and its last part.
			e.MachineID = ""
			e.Quantity = maps.Clone(e.Quantity)
			delete(e.Quantity, "sandboxId")
			delete(e.Quantity, "requestId")
			if parts := strings.Split(e.Description, " · "); len(parts) > 2 {
				e.Description = parts[0] + " · " + parts[len(parts)-1]
			}
		}
		e.ThreadID, e.TurnID = "", ""
	}
	return entries, nil
}

// byThread names the rows of a report by thread for its reader, and adds up all others in one line at the end. Without a
// reader there is no line at all.
func byThread(ctx context.Context, threads ThreadsForReader, rows []db.BillingUsageRow) ([]db.BillingUsageRow, map[string]string, error) {
	if threads == nil {
		return nil, nil, nil
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		if r.Key != "" {
			ids = append(ids, r.Key)
		}
	}
	named, err := namedThreads(ctx, threads, ids)
	if err != nil {
		return nil, nil, err
	}
	out, labels := make([]db.BillingUsageRow, 0, len(rows)), map[string]string{"": otherThreads}
	var rest db.BillingUsageRow
	for _, r := range rows {
		if th, ok := named[r.Key]; ok {
			out, labels[r.Key] = append(out, r), th.Title
			continue
		}
		rest.MachineMinutes += r.MachineMinutes
		rest.AwakeSeconds += r.AwakeSeconds
		rest.MachineMicros += r.MachineMicros
		rest.ModelMicros += r.ModelMicros
		rest.InputTokens += r.InputTokens
		rest.OutputTokens += r.OutputTokens
		rest.BYOKTokens += r.BYOKTokens
	}
	if len(out) < len(rows) {
		out = append(out, rest)
	}
	return out, labels, nil
}
