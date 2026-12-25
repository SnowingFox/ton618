package sandbox

import (
	"context"
	"slices"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// holdsMemory reports whether a sandbox counts against the limits of its service, as the admission counts it.
func holdsMemory(r db.CloudSandboxRow) bool {
	return !r.State.Terminal() && r.State != protocol.CloudSandboxPaused && r.State != protocol.CloudSandboxKilling
}

// MemoryView is what a person's own sandboxes use, over all their workspaces, and the rows behind it: the caller decides
// which threads may be named. account adds the provider account's numbers, which only the operator may see.
func (s *Service) MemoryView(ctx context.Context, userID string, account bool) (protocol.CloudMemory, []db.CloudSandboxRow, error) {
	out := protocol.CloudMemory{AllowedMB: s.limitsFor(userID).PersonMemoryMB, AllowedRunning: s.MostRunning(userID), Sandboxes: []protocol.CloudMemoryUse{}}
	rows, err := s.db.ListLiveCloudSandboxes(ctx)
	if err != nil {
		return out, nil, err
	}
	if account {
		out.Service = s.accountMemory(rows)
	}
	rows = slices.DeleteFunc(rows, func(r db.CloudSandboxRow) bool {
		return userID == "" || r.OwnerUserID != userID || r.Kind != string(protocol.CloudSandboxKindThread) || r.State == protocol.CloudSandboxKilling
	})
	slices.SortStableFunc(rows, func(a, b db.CloudSandboxRow) int { return stateSince(b).Compare(stateSince(a)) })
	for _, r := range rows {
		if r.RunsForPerson() {
			out.UsedMB += r.MemoryMB
			out.Running++
		}
		out.Sandboxes = append(out.Sandboxes, protocol.CloudMemoryUse{ID: r.ID, ThreadID: r.ThreadID, ThreadCode: r.ThreadCode, ThreadTitle: r.ThreadTitle,
			WorkspaceID: r.WorkspaceID, Size: r.Size, MemoryMB: r.MemoryMB, State: r.ShownState(), Working: r.BusyHolder != "" || s.Busy(r.ID),
			Since: rfc(stateSince(r)), KeepUntil: s.View(r).KeepUntil,
			Used: r.UseCount > 0, UseCount: r.UseCount, Failure: r.SaveFailure, SavesFirst: s.savesFirst(r)})
	}
	return out, rows, nil
}

// stateSince is since when a sandbox works, is idle or rests: a turn stores the time when it begins and when it ends.
func stateSince(r db.CloudSandboxRow) time.Time {
	switch {
	case r.State == protocol.CloudSandboxPaused && r.PausedAt != nil:
		return *r.PausedAt
	case r.LastActiveAt != nil && (r.LastRunningAt == nil || r.LastActiveAt.After(*r.LastRunningAt)):
		return *r.LastActiveAt
	case r.LastRunningAt != nil:
		return *r.LastRunningAt
	}
	return r.RequestedAt
}

// accountMemory is the account of the service that spends from a balance, or nil.
func (s *Service) accountMemory(rows []db.CloudSandboxRow) *protocol.CloudAccountMemory {
	for _, e := range s.entries() {
		if _, ok := e.driver.(BalanceReader); !ok {
			continue
		}
		s.mu.Lock()
		b := e.balance
		s.mu.Unlock()
		out := &protocol.CloudAccountMemory{Name: ProviderLabel(e.row.Provider), AllowedMB: b.MemoryMB, BalanceMicros: int64(b.USD * 1e6)}
		if !b.At.IsZero() {
			out.ReadAt = rfc(b.At)
		}
		for _, r := range rows {
			if r.ServiceID == e.row.ID && holdsMemory(r) {
				out.UsedMB += r.MemoryMB
			}
		}
		return out
	}
	return nil
}
