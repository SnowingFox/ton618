package sandbox

import (
	"context"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// lastRun is the time that r can have run since its last start, up to at. PausedAt stays on the row until a wake got
// through, so nothing after it was a run.
func lastRun(r db.CloudSandboxRow, at time.Time) (from, to time.Time) {
	if r.PausedAt != nil && at.After(*r.PausedAt) {
		at = *r.PausedAt
	}
	if r.LastRunningAt == nil || at.Before(*r.LastRunningAt) {
		return at, at
	}
	return *r.LastRunningAt, at
}

// ranFrom is r with the start of a run that its row doesn't have: a copy of the disk, or a wake whose answer got lost.
func ranFrom(r db.CloudSandboxRow, start time.Time) db.CloudSandboxRow {
	r.LastRunningAt, r.PausedAt = &start, nil
	return r
}

// lastSeen is until when r counts as running, when nobody knows whether it ran up to now. A pass meters only what it saw run.
// ExpiresAt moves only when the provider has confirmed that it lets r run until then, and without a pass that counts for
// idleGrace at most. With a timer of its own (Agent37) even that proves nothing, so only what was metered counts.
func (s *Service) lastSeen(r db.CloudSandboxRow, now time.Time) time.Time {
	last := now
	if r.ExpiresAt != nil && r.ExpiresAt.Before(last) {
		last = *r.ExpiresAt
	}
	if r.MeteredAt != nil {
		if longest := r.MeteredAt.Add(s.idleGrace()); longest.Before(last) {
			last = longest
		}
		if r.MeteredAt.After(last) || s.ownTimer(r) {
			last = *r.MeteredAt
		}
	}
	if last.After(now) {
		return now
	}
	return last
}

func (s *Service) ownTimer(r db.CloudSandboxRow) bool {
	e := s.entry(r.ServiceID)
	return e != nil && e.driver != nil && e.driver.Capabilities().OwnTimer
}

// ranUntil is lastSeen before a call that wakes or deletes r: after it, nobody can tell any more that r slept. A provider with
// a timer of its own is asked first. No clear answer in time: only what was metered counts.
func (s *Service) ranUntil(ctx context.Context, r db.CloudSandboxRow, now time.Time) time.Time {
	if e := s.entry(r.ServiceID); s.ownTimer(r) && r.ProviderRef != "" && s.reachable(e, now) {
		actx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		info, err := s.providerInfo(actx, e, r)
		switch {
		case err != nil:
		case info.State == ProviderRunning:
			return now
		case (info.State == ProviderPaused || info.State == ProviderStopped) && info.PausedAt.Before(now):
			return info.PausedAt // when it doesn't say since when, that is before everything, and nothing is billed
		}
	}
	return s.lastSeen(r, now)
}

// meter bills the time from metered_at to at, and never more than the last run, whatever led here (TON-487). Every stretch
// counts once: when somebody else has metered since r was read, nothing happens. It reports whether the cost has changed.
func (s *Service) meter(ctx context.Context, r db.CloudSandboxRow, at time.Time) bool {
	if r.Kind == string(protocol.CloudSandboxKindTest) {
		return false
	}
	if r.MeteredAt == nil { // nobody knows since when it runs: it counts from here on
		if _, err := s.db.MeterCloudSandbox(ctx, r.ID, nil, 0, 0, at); err != nil {
			s.logSandbox(r, "meter: %v", err)
		}
		return false
	}
	from, to := lastRun(r, at)
	if r.MeteredAt.After(from) {
		from = *r.MeteredAt
	}
	secs := int64(to.Sub(from) / time.Second)
	if secs <= 0 {
		return false
	}
	micros := s.cfg.CostMicros(secs, r.VCPU, r.MemoryMB)
	to = from.Add(time.Duration(secs) * time.Second)
	if ours, err := s.db.MeterCloudSandbox(ctx, r.ID, r.MeteredAt, secs, micros, to); err != nil || !ours {
		if err != nil {
			s.logSandbox(r, "meter: %v", err)
		}
		return false
	}
	if err := s.billing.RecordSandboxUsage(ctx, SandboxUsage{WorkspaceID: r.WorkspaceID, OwnerUserID: r.OwnerUserID, SandboxID: r.ID, ThreadID: r.ThreadID, RequestID: r.RequestID,
		Seconds: secs, VCPU: r.VCPU, MemoryMB: r.MemoryMB, Micros: micros, From: from, To: to,
		IdempotencyKey: fmt.Sprintf("sandbox:%s:%d", r.ID, to.Unix())}); err != nil {
		s.logSandbox(r, "bill: %v", err)
	}
	return micros != 0
}

// meterBeforeWake is for a call that wakes r in case its provider has paused it meanwhile. It comes before that call, so that
// a server that dies in between leaves no sleep to be billed. When r can have slept, nobody pays for the time since it was
// last seen: the next stretch begins now, and again with the answer (woken).
func (s *Service) meterBeforeWake(ctx context.Context, r db.CloudSandboxRow) (woken func()) {
	now := s.now()
	seen := s.ranUntil(ctx, r, now)
	if !seen.Before(now) {
		return func() {}
	}
	begin := func() {
		if err := s.db.SetCloudSandboxMetered(ctx, r.ID, s.now()); err != nil {
			s.logSandbox(r, "meter: %v", err)
		}
	}
	s.meter(ctx, r, seen)
	begin()
	return begin
}

// meterRunning meters r, which its provider says is running, and tells viewers (run time and cost on the footer).
func (s *Service) meterRunning(ctx context.Context, r db.CloudSandboxRow, now time.Time) {
	if s.meter(ctx, r, now) {
		if cur, err := s.db.GetCloudSandbox(ctx, r.ID); err == nil {
			s.emit(cur)
		}
	}
}

func runMillis(r db.CloudSandboxRow, at time.Time) int64 {
	from, to := lastRun(r, at)
	return to.Sub(from).Milliseconds()
}
