package sandbox

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// lastRun is the time that r can have run since its last start, up to at. PausedAt stays on the row until a wake got
// through, so nothing after it was a run. Nor is what a copy of the disk started: nobody asked for that, so nobody pays for it,
// until a person takes the sandbox over (CopyOp is 0 then).
func lastRun(r db.CloudSandboxRow, at time.Time) (from, to time.Time) {
	if r.CopyOp != 0 {
		return at, at
	}
	if r.PausedAt != nil && at.After(*r.PausedAt) {
		at = *r.PausedAt
	}
	if r.LastRunningAt == nil || at.Before(*r.LastRunningAt) {
		return at, at
	}
	return *r.LastRunningAt, at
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

// stretch is what is to be billed of r from metered_at to at: never more than the last run, whatever led here (TON-487).
// Seconds is 0 when that is nothing, also when nobody knows since when it runs.
func (s *Service) stretch(r db.CloudSandboxRow, at time.Time) SandboxUsage {
	if r.Kind == string(protocol.CloudSandboxKindTest) || r.MeteredAt == nil {
		return SandboxUsage{}
	}
	from, to := lastRun(r, at)
	if r.MeteredAt.After(from) {
		from = *r.MeteredAt
	}
	secs := int64(to.Sub(from) / time.Second)
	if secs <= 0 {
		return SandboxUsage{}
	}
	to = from.Add(time.Duration(secs) * time.Second)
	return SandboxUsage{WorkspaceID: r.WorkspaceID, OwnerUserID: r.OwnerUserID, SandboxID: r.ID, ThreadID: r.ThreadID, RequestID: r.RequestID,
		Seconds: secs, VCPU: r.VCPU, MemoryMB: r.MemoryMB, Micros: s.cfg.CostMicros(secs, r.VCPU, r.MemoryMB), From: from, To: to,
		IdempotencyKey: fmt.Sprintf("sandbox:%s:%d", r.ID, to.Unix())}
}

// meter bills r up to at. Every stretch counts once: when somebody else has metered since r was read, or a call is under way
// that may wake r, nothing happens. It reports whether the cost has changed.
func (s *Service) meter(ctx context.Context, r db.CloudSandboxRow, at time.Time) bool {
	u := s.stretch(r, at)
	if u.Seconds == 0 {
		return false
	}
	ours, err := s.db.MeterCloudSandbox(ctx, r.ID, r.MeteredAt, u.Seconds, u.Micros, u.To)
	if err != nil {
		s.logSandbox(r, "meter: %v", err)
	}
	if !ours {
		return false
	}
	s.bill(ctx, r, u)
	return u.Micros != 0
}

func (s *Service) bill(ctx context.Context, r db.CloudSandboxRow, u SandboxUsage) {
	if s.onOwnService(r) {
		return // its workspace pays the provider
	}
	if err := s.billing.RecordSandboxUsage(ctx, u); err != nil {
		s.logSandbox(r, "bill: %v", err)
	}
}

// meterBeforeWake is for a call that wakes r in case it sleeps. Even a look right before it can't tell, because r can fall
// asleep before the call arrives, and the call can take minutes. So the bill ends here, and from here on no server knows
// since when r runs. The next stretch begins with a good answer, or else when a pass sees it run. answered has to be called
// with what came back. Without it, because this server died, passes begin again after CloudWakeClaim. After an error the call
// must not be made: the other servers don't know about it.
func (s *Service) meterBeforeWake(ctx context.Context, r db.CloudSandboxRow) (answered func(error), err error) {
	if cur, err := s.db.GetCloudSandbox(ctx, r.ID); err == nil {
		r = cur
	}
	if r.State != protocol.CloudSandboxRunning {
		return func(error) {}, nil
	}
	wake, u := uuid.NewString(), s.stretch(r, s.ranUntil(ctx, r, s.now()))
	billed, err := s.db.BeginCloudWake(ctx, r.ID, wake, r.MeteredAt, u.Seconds, u.Micros, u.To)
	if err != nil {
		return nil, err
	}
	if billed {
		s.bill(ctx, r, u)
	}
	return func(err error) {
		ectx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second) // whoever asked may be gone
		defer cancel()
		if err := s.db.EndCloudWake(ectx, r.ID, wake, err == nil, s.now()); err != nil {
			s.logSandbox(r, "meter: %v", err)
		}
	}, nil
}

// meterRunning meters r, which its provider says is running, and tells viewers (run time and cost on the footer).
func (s *Service) meterRunning(ctx context.Context, r db.CloudSandboxRow, now time.Time) {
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
