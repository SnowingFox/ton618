package sandbox

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A captain can let a new crew thread work in the sandbox of another one (TON-430). It decides for each task. The workspace
// says how many may share one. When it can't be, the crew gets a sandbox of its own, and the captain hears why.
const (
	// MaxCrewPerSandbox is the most that a workspace can allow.
	MaxCrewPerSandbox = 5
	// crewPerSandboxUnset is what holds while nobody has set it.
	crewPerSandboxUnset = 3
	// shareMemoryPct: above it a sandbox has no room for another crew. They run out of memory together.
	shareMemoryPct = 60
	// shareMetricsAge is how old the memory numbers may be. The provider measures about once a minute.
	shareMetricsAge = 5 * time.Minute
)

// ErrCrewPerSandbox is a number outside of what a workspace can set.
var ErrCrewPerSandbox = fmt.Errorf("crew per sandbox is a number from 1 (never share) to %d", MaxCrewPerSandbox)

// ErrSharingOff: the server's operator has not switched it on (Config.ShareCrew).
var ErrSharingOff = errors.New("sharing a sandbox is not switched on for this server")

// SharesCrew reports whether crew threads can share a sandbox on this server.
func (s *Service) SharesCrew() bool { return s != nil && s.cfg.ShareCrew }

// CrewPerSandbox is how many crew threads may work in one sandbox of a workspace, and whether somebody has set it.
func (s *Service) CrewPerSandbox(ctx context.Context, workspaceID string) (limit int, set bool, err error) {
	n, err := s.db.GetWorkspaceCrewPerSandbox(ctx, workspaceID)
	if err != nil {
		return 1, false, err
	}
	if n < 1 {
		return crewPerSandboxUnset, false, nil
	}
	return min(n, MaxCrewPerSandbox), true, nil
}

// SetCrewPerSandbox sets it for a workspace. 0 = back to unset. Threads that share one now go on.
func (s *Service) SetCrewPerSandbox(ctx context.Context, workspaceID string, n int) error {
	if !s.cfg.ShareCrew {
		return ErrSharingOff
	}
	if n < 0 || n > MaxCrewPerSandbox {
		return ErrCrewPerSandbox
	}
	return s.db.SetWorkspaceCrewPerSandbox(ctx, workspaceID, n)
}

// NotSharedError is why a crew gets a sandbox of its own although its captain asked for a shared one. Why is for the captain.
type NotSharedError struct{ Why string }

func (e *NotSharedError) Error() string { return e.Why }

func notShared(why string) error { return &NotSharedError{Why: why} }

// ShareWithCrew lets a new crew thread work in the sandbox of another crew thread of the same captain: that of with, or with
// "" the one with the most free memory. A *NotSharedError says why it can't be.
func (s *Service) ShareWithCrew(ctx context.Context, crew protocol.Thread, with string) (db.CloudSandboxRow, error) {
	none := db.CloudSandboxRow{}
	if !s.cfg.ShareCrew {
		return none, notShared("sharing a sandbox is not switched on for this server")
	}
	limit, _, err := s.CrewPerSandbox(ctx, crew.WorkspaceID)
	if err != nil {
		return none, err
	}
	if limit <= 1 {
		return none, notShared("this workspace gives every crew a sandbox of its own")
	}
	rows, err := s.db.SandboxesOfCrew(ctx, crew.CaptainID, crew.ID, with)
	if err != nil {
		return none, err
	}
	if len(rows) == 0 {
		return none, notShared("no other crew has a running sandbox to share")
	}
	why := ""
	best, bestPct := none, float64(shareMemoryPct)
	for _, r := range rows {
		pct, no := s.roomToShare(ctx, r)
		if no != "" {
			why = no
			continue
		}
		if best.ID == "" || pct < bestPct {
			best, bestPct = r, pct
		}
	}
	if best.ID == "" {
		return none, notShared(why)
	}
	switch err := s.db.JoinCloudSandbox(ctx, best.ID, crew.ID, limit); {
	case errors.Is(err, db.ErrCloudNotShared):
		return none, notShared(fmt.Sprintf("the sandbox already has %d crew, or its threads are for other people, another project or another captain", limit))
	case err != nil:
		return none, err
	}
	if r, err := s.db.GetCloudSandbox(ctx, best.ID); err == nil {
		best = r
	}
	s.logSandbox(best, "another crew thread works in it now, at %.0f%% of its memory", bestPct)
	s.emit(best)
	return best, nil
}

// roomToShare is how much of r's memory is in use, in percent, or why nobody else may work there. Without a fresh number
// nobody knows, so the answer is no.
func (s *Service) roomToShare(ctx context.Context, r db.CloudSandboxRow) (pct float64, no string) {
	switch {
	case r.State != protocol.CloudSandboxRunning:
		return 0, "the sandbox is not running"
	case r.SettingsVersion < db.CloudSettingsNow:
		return 0, "the sandbox was created before sandboxes could be shared, so a new one is needed"
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ms, err := s.Metrics(cctx, r, 2*shareMetricsAge)
	if err != nil || len(ms) == 0 {
		return 0, "nothing says yet how much memory the sandbox uses"
	}
	last := ms[len(ms)-1]
	at, err := time.Parse(time.RFC3339, last.At)
	if err != nil || s.now().Sub(at) > shareMetricsAge || last.MemTotal <= 0 {
		return 0, "nothing says yet how much memory the sandbox uses"
	}
	if pct = 100 * float64(last.MemUsed) / float64(last.MemTotal); pct > shareMemoryPct {
		return 0, fmt.Sprintf("the sandbox already uses %.0f%% of its memory", pct)
	}
	return pct, ""
}
