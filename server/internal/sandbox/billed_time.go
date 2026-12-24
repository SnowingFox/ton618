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
	if r.Kind == string(protocol.CloudSandboxKindTest) || r.MeteredAt == nil { // nobody knows since when it runs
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

// meterBeforeWake is for a call that wakes r in case it sleeps. Even a look right before it can't tell, because r can fall
// asleep before the call arrives, and the call can take minutes. So the bill ends here, and from here on nobody knows since
// when r runs: that is what an empty metered_at says to every server, also after this one died. The next stretch begins with
// a good answer, or when a pass sees it run. answered has to be called with what came back.
func (s *Service) meterBeforeWake(ctx context.Context, r db.CloudSandboxRow) (answered func(error)) {
	if cur, err := s.db.GetCloudSandbox(ctx, r.ID); err == nil {
		r = cur
	}
	if r.State != protocol.CloudSandboxRunning {
		return func(error) {}
	}
	s.countWake(r.ID, 1) // first, so that no pass begins a stretch while the call is under way
	s.meter(ctx, r, s.ranUntil(ctx, r, s.now()))
	if err := s.db.ForgetCloudSandboxMetered(ctx, r.ID); err != nil {
		s.logSandbox(r, "meter: %v", err)
	}
	return func(err error) {
		if err == nil {
			if err := s.db.SetCloudSandboxMetered(ctx, r.ID, s.now()); err != nil {
				s.logSandbox(r, "meter: %v", err)
			}
		}
		s.countWake(r.ID, -1)
	}
}

// countWake counts the calls of this server that may wake a sandbox now.
func (s *Service) countWake(id string, by int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.wakes[id] += by; s.wakes[id] == 0 {
		delete(s.wakes, id)
	}
}

// meterRunning meters r, which its provider says is running, and tells viewers (run time and cost on the footer).
func (s *Service) meterRunning(ctx context.Context, r db.CloudSandboxRow, now time.Time) {
	s.mu.Lock()
	waking := s.wakes[r.ID] > 0
	s.mu.Unlock()
	if waking {
		return // it may have been asleep a moment ago, and the call knows more
	}
	if r.MeteredAt == nil { // it runs, and nobody knows since when: it counts from here on
		if _, err := s.db.MeterCloudSandbox(ctx, r.ID, nil, 0, 0, s.now()); err != nil {
			s.logSandbox(r, "meter: %v", err)
		}
		return
	}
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
