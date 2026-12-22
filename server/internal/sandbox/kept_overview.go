package sandbox

import (
	"context"
	"sort"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// KeptOverview lists what the reconciler keeps and nobody sees in a thread: sandboxes that can't be paused, and
// those at a service that no live record owns (sweepOrphans).
func (s *Service) KeptOverview(ctx context.Context) (protocol.CloudKept, error) {
	out := protocol.CloudKept{CantPause: []protocol.CloudSandbox{}, Leftovers: []protocol.CloudLeftover{}}
	readAt := s.now()
	rows, err := s.db.ListLiveCloudSandboxes(ctx)
	if err != nil {
		return out, err
	}
	owned := map[string]bool{}
	for _, r := range rows {
		owned[r.ServiceID+"\x00"+r.ProviderRef] = true
		if r.State == protocol.CloudSandboxRunning && r.PauseError != "" {
			out.CantPause = append(out.CantPause, s.View(r))
		}
	}
	for _, e := range s.entries() {
		if s.scope == "" || e == nil || e.driver == nil {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		list, err := e.driver.List(cctx, CallMeta{RequestID: NewRequestID()}, s.scope)
		cancel()
		if err != nil {
			out.Problems = append(out.Problems, e.row.Name+": "+err.Error())
			continue
		}
		for _, info := range list {
			if owned[e.row.ID+"\x00"+info.Ref] || info.Metadata["ton618.scope"] != s.scope || info.Metadata["ton618.kind"] == "test" {
				continue
			}
			row, orphan := s.orphaned(ctx, info, readAt)
			if !orphan || mayDeleteOrphan(row, info) {
				continue
			}
			out.Leftovers = append(out.Leftovers, protocol.CloudLeftover{ServiceID: e.row.ID, ServiceName: e.row.Name, ProviderRef: info.Ref,
				State: string(info.State), StartedAt: rfc(info.StartedAt), SandboxID: info.Metadata["ton618.sandbox"]})
		}
	}
	sort.Slice(out.Leftovers, func(i, j int) bool { return out.Leftovers[i].StartedAt > out.Leftovers[j].StartedAt })
	return out, nil
}

// KeepProjectSandboxes saves and pauses the sandboxes of a deleted project. Their threads stay, and so does the
// work. One with a running turn is paused when it is idle.
func (s *Service) KeepProjectSandboxes(ctx context.Context, projectID string) {
	rows, err := s.db.ListLiveCloudSandboxes(ctx)
	if err != nil {
		s.logf("cloud: sandboxes of the deleted project %s: %v", projectID, err)
		return
	}
	for _, r := range rows {
		if projectID == "" || r.ProjectID != projectID || r.ThreadID == "" || r.State != protocol.CloudSandboxRunning || r.BusyHolder != "" || s.Busy(r.ID) {
			continue
		}
		unlock, err := s.tryLockThread(ctx, r.ThreadID)
		if err != nil {
			continue // a turn is starting: it is paused when it is idle
		}
		s.saveThenEnd(ctx, r, protocol.CloudEndIdle)
		unlock()
	}
}
