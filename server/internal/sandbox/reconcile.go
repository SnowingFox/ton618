package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func jsonUnmarshal(raw json.RawMessage, v any) error {
	if len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, v)
}

// meter bills running time from metered_at to at.
func (s *Service) meter(ctx context.Context, r db.CloudSandboxRow, at time.Time) {
	from := r.MeteredAt
	if from == nil {
		from = r.LastRunningAt
	}
	if from == nil || !at.After(*from) || r.Kind == string(protocol.CloudSandboxKindTest) {
		return
	}
	secs := int64(at.Sub(*from) / time.Second)
	if secs <= 0 {
		return
	}
	micros := s.cfg.CostMicros(secs, r.VCPU, r.MemoryMB)
	to := from.Add(time.Duration(secs) * time.Second)
	if err := s.db.MeterCloudSandbox(ctx, r.ID, secs, micros, to); err != nil {
		s.logSandbox(r, "meter: %v", err)
		return
	}
	if err := s.billing.RecordSandboxUsage(ctx, SandboxUsage{WorkspaceID: r.WorkspaceID, OwnerUserID: r.OwnerUserID, SandboxID: r.ID, ThreadID: r.ThreadID, RequestID: r.RequestID,
		Seconds: secs, VCPU: r.VCPU, MemoryMB: r.MemoryMB, Micros: micros, From: *from, To: to,
		IdempotencyKey: fmt.Sprintf("sandbox:%s:%d", r.ID, to.Unix())}); err != nil {
		s.logSandbox(r, "bill: %v", err)
	}
}

// Reconcile runs one pass: meter running sandboxes, apply the idle/retention/max-run policy
// where the provider doesn't, sync state with providers, kill orphans, re-drive stuck rows,
// delete replaced snapshots and expire unused ones.
func (s *Service) Reconcile(ctx context.Context) {
	if s.db == nil {
		return
	}
	if !s.lookedAtOldSaves(ctx) {
		return // nothing ends on a result that may be old
	}
	now := s.now()
	rows, err := s.db.ListLiveCloudSandboxes(ctx)
	if err != nil {
		s.logf("cloud: reconcile list: %v", err)
		return
	}
	for _, r := range rows {
		s.reconcileOne(ctx, r, now)
	}
	s.sweepOrphans(ctx, now)
	s.reconcileSnapshots(ctx, now)
	s.pruneEventData(ctx, now)
}

// EventDataPruner is optionally implemented by Store (satisfied by *db.DB) to empty old
// cloud_sandbox_events JSONB payloads in bounded batches (TON-304).
type EventDataPruner interface {
	PruneCloudSandboxEventDataBatch(ctx context.Context, before time.Time, limit int) (int64, error)
}

const (
	eventPruneEvery          = time.Hour
	eventPruneBatchesPerPass = 5
)

// pruneEventData periodically empties cloud_sandbox_events.data older than cfg.EventDataRetains
// in bounded batches so the event payload column cannot grow without bound.
func (s *Service) pruneEventData(ctx context.Context, now time.Time) {
	if s.cfg.EventDataRetains <= 0 {
		return
	}
	pruner, ok := s.db.(EventDataPruner)
	if !ok {
		return
	}
	s.mu.Lock()
	if !s.lastEventPrune.IsZero() && now.Sub(s.lastEventPrune) < eventPruneEvery {
		s.mu.Unlock()
		return
	}
	s.lastEventPrune = now
	s.mu.Unlock()

	cutoff := now.Add(-s.cfg.EventDataRetains)
	var total int64
	for i := 0; i < eventPruneBatchesPerPass; i++ {
		if ctx.Err() != nil {
			break
		}
		n, err := pruner.PruneCloudSandboxEventDataBatch(ctx, cutoff, db.DefaultCloudEventPruneBatch)
		total += n
		if err != nil {
			s.logf("cloud: prune sandbox event data: %v", err)
			break
		}
		if n < db.DefaultCloudEventPruneBatch {
			break
		}
	}
	if total > 0 {
		s.logf("cloud: pruned event data on %d sandbox event(s) older than %s", total, cutoff.UTC().Format(time.RFC3339))
	}
}

// reconcileOne applies the policy to one row of the pass. The row may be minutes old by then, and a
// turn or a person may have changed the sandbox: whatever ends or pauses it does so only at the
// version it looked at. When that conflicts, the next pass looks again.
func (s *Service) reconcileOne(ctx context.Context, r db.CloudSandboxRow, now time.Time) {
	e := s.entry(r.ServiceID)
	switch r.State {
	case protocol.CloudSandboxRequested, protocol.CloudSandboxCreating:
		return // its server is at it, or the sweep settles it from the service's list
	case protocol.CloudSandboxKilling:
		s.settleEnding(ctx, r)
		return
	}
	if e == nil || e.driver == nil || !s.reachable(e, now) {
		if !r.Unavailable {
			_, _ = s.forceTransition(ctx, r.ID, "", db.CloudSandboxPatch{Unavailable: boolp(true)},
				&db.CloudEventRow{Type: protocol.CloudEventUnavailable, Data: map[string]any{"error": s.serviceProblem(e)}})
		}
		return
	}
	if r.Unavailable {
		r, _ = s.forceTransition(ctx, r.ID, "", db.CloudSandboxPatch{Unavailable: boolp(false)}, &db.CloudEventRow{Type: protocol.CloudEventAvailable})
	}

	if underway(r) {
		if !r.OpOpen { // else its server is at it
			if err := s.settleOperation(ctx, e, r); err != nil && !errors.Is(err, db.ErrCloudStateConflict) {
				s.logSandbox(r, "settle a %s sandbox: %v", r.State, err)
			}
		}
		return
	}

	// Meter the running time so far, and tell viewers (run time and cost on the footer).
	if r.State == protocol.CloudSandboxRunning {
		before := r.CostMicros
		s.meter(ctx, r, now)
		if fresh, err := s.db.GetCloudSandbox(ctx, r.ID); err == nil {
			r = fresh
			if r.CostMicros != before {
				s.emit(r)
			}
		}
	}

	// What does the provider say?
	info, err := e.driver.Info(ctx, CallMeta{RequestID: r.RequestID}, r.ProviderRef)
	if err != nil {
		s.recordCallFailure(ctx, e, err)
		return
	}
	switch info.State {
	case ProviderGone:
		reason := protocol.CloudEndLost
		if until := r.ProviderUntil; r.State == protocol.CloudSandboxPaused && until != nil && until.Sub(now) <= s.lastSaveWindow() && r.SaveOutcome == db.CloudSaveSaved {
			reason = protocol.CloudEndRetention // a provider with a timer of its own removed it at its date, and all was saved
		}
		_, _ = s.markGone(ctx, r, r.StateVersion, reason, "", nil)
		return
	case ProviderPaused, ProviderStopped:
		if r.State == protocol.CloudSandboxRunning {
			_, _ = s.markPaused(ctx, r.ID, r.StateVersion, info, Actor{Kind: protocol.CloudActorProvider}, "idle", r.RequestID, "")
			return
		}
	}
	if r.State == protocol.CloudSandboxPaused {
		s.restPaused(ctx, r, info)
		return
	}
	busy := r.BusyHolder != "" || s.Busy(r.ID)
	_, over, tooLong := s.ranTooLong(ctx, r, now)
	if tooLong && busy && over < endTurnsGrace && s.canPause(r) {
		return // the servers that run its turns end them now (endLongTurns)
	}
	// The provider's own timeout trails ExpiresAt by idleGrace, so ton618 acts first, with time to save.
	idle := !busy && r.ExpiresAt != nil && now.After(*r.ExpiresAt)
	if !tooLong && !idle {
		return
	}
	if r.ThreadID != "" && !r.Spare && r.Kind == string(protocol.CloudSandboxKindThread) && !busy {
		unlock, err := s.tryLockThreads(ctx, r)
		if err != nil {
			return // a turn is starting
		}
		defer unlock()
		if s.Busy(r.ID) {
			return
		}
	}
	if !busy && r.KeepUntil != nil && !s.now().Before(*r.KeepUntil) {
		// Whatever a save found, this one ran on after it. It ends only right after another save (lastSave).
		if err := s.MayChange(ctx, r); err != nil {
			return
		}
		if r, err = s.db.GetCloudSandbox(ctx, r.ID); err != nil || r.State != protocol.CloudSandboxRunning || r.BusyHolder != "" {
			return
		}
	}
	switch {
	case s.lastSaveDue(r):
		s.lastSave(ctx, r)
	case tooLong:
		s.rest(ctx, r, protocol.CloudEndMaxRun)
	default:
		s.rest(ctx, r, protocol.CloudEndIdle)
	}
}

// restPaused looks after a paused sandbox: what the provider says about its own timer, the last save, and the date.
func (s *Service) restPaused(ctx context.Context, r db.CloudSandboxRow, info Info) {
	until := s.providerUntil(r, info)
	if (until == nil) != (r.ProviderUntil == nil) || (until != nil && until.Sub(*r.ProviderUntil).Abs() > time.Minute) {
		r.ProviderUntil = until
		patch := db.CloudSandboxPatch{ProviderUntil: timepp(until)}
		if d := shownDate(r); !d.IsZero() {
			patch.ExpiresAt = timepp(&d)
		}
		out, err := s.transition(ctx, r, "", patch, nil)
		if err != nil {
			return
		}
		r = out
	}
	policy := Actor{Kind: protocol.CloudActorPolicy}
	if r.UseCount == 0 {
		if r.ExpiresAt == nil || s.now().After(*r.ExpiresAt) || r.Spare {
			_, _ = s.endAt(ctx, r.ID, r.StateVersion, db.CloudPermitUnused, db.CloudDiskUse{}, policy, protocol.CloudEndRetention)
		}
		return
	}
	if s.pastDate(r) && r.SaveOutcome != db.CloudSaveNoResult {
		// What a save found says what the remote had then. It can have lost the branch since, so only a save right before the
		// end permits it (TON-467).
		if err := s.MayChange(ctx, r); err != nil {
			return
		}
		cur, err := s.db.GetCloudSandbox(ctx, r.ID)
		if err != nil || cur.State != protocol.CloudSandboxPaused {
			return
		}
		r = cur
	}
	if s.lastSaveDue(r) {
		if unlock, err := s.tryLockThreads(ctx, r); err == nil {
			defer unlock()
			s.lastSave(ctx, r)
		}
	}
}

func (s *Service) pastDate(r db.CloudSandboxRow) bool {
	return r.UseCount > 0 && !r.Spare && r.KeepUntil != nil && !s.now().Before(*r.KeepUntil)
}

// endPastDate ends a used sandbox whose date has passed, right after the save that found r, when the database permits it. Without a result of its last save, a
// proof or a warning it stays. A spare one has no date: it stays until an operator decides.
func (s *Service) endPastDate(ctx context.Context, r db.CloudSandboxRow) bool {
	if !s.pastDate(r) ||
		(r.SaveOutcome != db.CloudSaveSaved && (r.SaveOutcome != db.CloudSaveRefused || r.WarnedAt == nil)) {
		return false
	}
	_, err := s.endAt(ctx, r.ID, r.StateVersion, db.CloudPermitDate, db.CloudDiskUse{}, Actor{Kind: protocol.CloudActorPolicy}, protocol.CloudEndRetention)
	return !errors.Is(err, db.ErrCloudNoPermit)
}

// ---------------------------------------------------------------------------
// Snapshots (git-keyed)
// ---------------------------------------------------------------------------

// SnapshotView renders a snapshot row.
func (s *Service) SnapshotView(c db.CloudSnapshotRow) protocol.CloudSnapshot {
	v := protocol.CloudSnapshot{ID: c.ID, Repo: c.Repo, Branch: c.Branch, IsDefaultBranch: c.IsDefaultBranch, Status: protocol.CloudSnapshotStatus(c.Status),
		SourceCommit: c.SourceCommit, OtherRepoCommits: c.OtherRepoCommits, SizeBytes: c.SnapshotBytes, SnapshotAt: rfcPtr(c.SnapshotAt),
		LastUsedAt: rfcPtr(c.LastUsedAt), Provider: c.Provider, ServiceID: c.ServiceID, ServiceName: c.ServiceName, Size: c.Size,
		Trigger: c.Trigger, BuildSandboxID: c.BuildSandboxID, BuildStartedAt: rfcPtr(c.BuildStartedAt), BuildFinishedAt: rfcPtr(c.BuildFinishedAt),
		Error: c.Error, HasSnapshot: c.SnapshotRef != "", BuildSteps: c.BuildSteps, BuildRequestID: c.BuildRequestID,
		Name: SnapshotName(c.WorkspaceID, c.Repo, c.Branch)}
	base := c.LastUsedAt
	if base == nil {
		base = c.SnapshotAt
	}
	if base != nil && c.SnapshotRef != "" {
		v.ExpiresAt = base.Add(s.cfg.SnapshotExpireAfter).UTC().Format(time.RFC3339)
	}
	if v.ServiceName == "" {
		if e := s.entry(c.ServiceID); e != nil {
			v.ServiceName = e.row.Name
		}
	}
	return v
}

// snapshotChanged broadcasts a snapshot to every project on its repo.
func (s *Service) snapshotChanged(ctx context.Context, id string, deleted bool) {
	if s.onSnapshot == nil {
		return
	}
	c, err := s.db.GetCloudSnapshot(ctx, id)
	if err != nil {
		return
	}
	s.emitSnapshot(ctx, c, deleted)
}

func (s *Service) emitSnapshot(ctx context.Context, c db.CloudSnapshotRow, deleted bool) {
	if s.onSnapshot == nil {
		return
	}
	ids, _ := s.db.ProjectIDsForRepo(ctx, c.WorkspaceID, c.Repo)
	s.onSnapshot(s.SnapshotView(c), ids, deleted)
}

// reconcileSnapshots retries replaced-snapshot deletes and expires unused snapshots.
func (s *Service) reconcileSnapshots(ctx context.Context, now time.Time) {
	// Pending deletes on live rows (a rebuild replaced the ref).
	if rows, err := s.db.ListCloudSnapshotsWithPendingDeletes(ctx); err == nil {
		for _, c := range rows {
			var keep []db.CloudSnapshotDelete
			for _, d := range c.PendingDeletes {
				if err := s.deleteSnapshotAt(ctx, d.ServiceID, d.Ref); err != nil {
					d.Attempts++
					d.LastError = err.Error()
					keep = append(keep, d)
					s.logf("cloud: delete replaced snapshot %s on %s (attempt %d): %v", d.Ref, d.ServiceID, d.Attempts, err)
				}
			}
			if len(keep) != len(c.PendingDeletes) || len(keep) > 0 {
				_ = s.db.SetCloudSnapshotPendingDeletes(ctx, c.ID, c.PendingDeletes, keep)
			}
		}
	}
	// Expire snapshots unused for SnapshotExpireAfter: remove the row, then delete at the service.
	if s.cfg.SnapshotExpireAfter > 0 {
		if rows, err := s.db.ListExpiredCloudSnapshots(ctx, now.Add(-s.cfg.SnapshotExpireAfter)); err == nil {
			for _, c := range rows {
				row, err := s.db.ExpireCloudSnapshot(ctx, c.ID)
				if err != nil {
					continue
				}
				s.logf("cloud: snapshot %s expired: unused since %s", c.ID, rfcPtr(firstTime(c.LastUsedAt, c.SnapshotAt, &c.CreatedAt)))
				if c.BuildSandboxID != "" {
					_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: c.BuildSandboxID, Type: protocol.CloudEventSnapshotExpired, ActorKind: protocol.CloudActorPolicy,
						ServiceID: c.ServiceID, Data: map[string]any{"snapshot_id": c.ID, "snapshot_ref": c.SnapshotRef, "repo": c.Repo, "branch": c.Branch}})
				}
				s.emitSnapshot(ctx, row, true)
			}
		}
	}
	s.deleteOrphanSnapshots(ctx)
}

// deleteOrphanSnapshots deletes refs owed a delete after their row went (expired, or released
// with the last project on its repository: TON-212) at their services. Every reconcile pass
// retries what is left until the service confirms; a ref a rebuilt row holds again is no longer
// owed.
func (s *Service) deleteOrphanSnapshots(ctx context.Context) {
	dels, err := s.db.ListOrphanSnapshotDeletes(ctx, 100)
	if err != nil {
		return
	}
	for _, d := range dels {
		if ctx.Err() != nil {
			return
		}
		err := s.deleteSnapshotAt(ctx, d.ServiceID, d.Ref)
		if err != nil {
			s.logf("cloud: delete snapshot %s on %s (attempt %d): %v", d.Ref, d.ServiceID, d.Attempts+1, err)
		}
		_ = s.db.ResolveOrphanSnapshotDelete(ctx, d.ID, err == nil, errString(err))
	}
}

// DeleteReleasedSnapshots makes a first attempt at the queued snapshot deletes now, in the
// background, instead of waiting for the next reconcile pass (a project was just deleted or moved
// to another repository, TON-212). Concurrent triggers coalesce into one worker that re-checks
// the queue if another release arrives mid-pass. Best effort: whatever fails stays queued for
// the reconciler.
func (s *Service) DeleteReleasedSnapshots() {
	if s == nil || s.db == nil {
		return
	}
	// StopLoops takes mu before waiting; never register work after that point.
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loopsStopped {
		return
	}
	s.deleteDirty = true
	if s.deletingSnaps {
		return
	}
	s.deletingSnaps = true
	delCtx := s.loopCtx
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			s.mu.Lock()
			if !s.deleteDirty {
				s.deletingSnaps = false
				s.mu.Unlock()
				return
			}
			s.deleteDirty = false
			s.mu.Unlock()
			if delCtx.Err() != nil {
				s.mu.Lock()
				s.deletingSnaps = false
				s.mu.Unlock()
				return
			}
			s.runReleasedSnapshotDeletes(delCtx)
		}
	}()
}

func (s *Service) runReleasedSnapshotDeletes(baseCtx context.Context) {
	ctx, cancel := context.WithTimeout(baseCtx, 2*time.Minute)
	defer cancel()
	// One pass at a time across servers: the reconcile lock (always runs without one, in tests).
	// If another pass currently holds the lock, wait briefly for it rather than dropping the kick.
	l, ok := s.db.(ReconcileLocker)
	if !ok {
		s.deleteOrphanSnapshots(ctx)
		return
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		ran, err := l.WithCloudReconcileLock(ctx, s.deleteOrphanSnapshots)
		if err != nil {
			if ctx.Err() == nil {
				s.logf("cloud: snapshot deletes: %v", err)
			}
			return
		}
		if ran || time.Now().After(deadline) {
			return
		}
		t := time.NewTimer(100 * time.Millisecond)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

func firstTime(ts ...*time.Time) *time.Time {
	for _, t := range ts {
		if t != nil && !t.IsZero() {
			return t
		}
	}
	return nil
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// A missing service or driver is not a confirmed provider delete. Keep the obligation until
// the service recovers. A ref still owned by any branch is not ours to delete.
func (s *Service) deleteSnapshotAt(ctx context.Context, serviceID, ref string) error {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil
	}
	owned, shared, err := s.db.CloudSnapshotRefUsage(ctx, serviceID, ref)
	if err != nil || owned {
		return err
	}
	e := s.entry(serviceID)
	if e == nil {
		// If the service row itself was deleted from the DB, nothing remains to contact.
		// Otherwise LoadServices has not loaded it yet (or DB failed): retain the obligation.
		if _, err := s.db.GetCloudService(ctx, serviceID); errors.Is(err, db.ErrNotFound) {
			return nil
		}
		return errors.New("snapshot service unavailable")
	}
	if e.driver == nil || !s.reachable(e, s.now()) {
		return errors.New(s.serviceProblem(e))
	}
	sn, ok := e.driver.(Snapshotter)
	if !ok {
		return ErrUnsupported
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	meta := CallMeta{RequestID: NewRequestID()}
	if templates, ok := sn.(interface {
		DeleteReleasedSnapshot(context.Context, CallMeta, string, bool) error
	}); ok {
		return templates.DeleteReleasedSnapshot(cctx, meta, ref, shared)
	}
	return sn.DeleteSnapshot(cctx, meta, ref)
}
