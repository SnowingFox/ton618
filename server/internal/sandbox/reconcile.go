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
	if from == nil || !at.After(*from) {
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
	if err := s.billing.RecordSandboxUsage(ctx, SandboxUsage{WorkspaceID: r.WorkspaceID, SandboxID: r.ID, ThreadID: r.ThreadID, RequestID: r.RequestID,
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
	// Stuck in a transient state.
	stuck := now.Sub(r.UpdatedAt) > s.cfg.StuckAfter
	switch r.State {
	case protocol.CloudSandboxRequested, protocol.CloudSandboxCreating:
		if stuck {
			// A create that never finished (process died mid-create). If the provider made it,
			// orphan GC kills it by scope; the row ends as failed.
			end := now
			reason := protocol.CloudEndCreateFailed
			if _, err := s.transition(ctx, r, protocol.CloudSandboxFailed, db.CloudSandboxPatch{EndedAt: &end, EndReason: &reason, Error: strp("create did not finish")},
				&db.CloudEventRow{Type: protocol.CloudEventCreateFailed, Reason: reason, ActorKind: protocol.CloudActorSystem, Data: map[string]any{"error": "create did not finish (re-driven by the reconciler)"}}); err == nil {
				s.teardownNode(ctx, r.ID)
			}
		}
		return
	case protocol.CloudSandboxKilling:
		system := Actor{Kind: protocol.CloudActorSystem}
		reason := firstNonEmpty(r.EndReason, protocol.CloudEndRequest)
		switch {
		case r.ProviderRef == "" || ((e == nil || e.driver == nil) && permitted(r)):
			_, _ = s.markKilled(ctx, r.ID, r.StateVersion, reason, system, r.RequestID, "")
		case e == nil || e.driver == nil || !s.reachable(e, now):
		case permitted(r):
			_, _ = s.endAt(ctx, r.ID, r.StateVersion, r.EndPermit, system, reason)
		case r.UseCount == 0:
			_, _ = s.endAt(ctx, r.ID, r.StateVersion, db.CloudPermitUnused, system, reason)
		default:
			s.recoverUnpermitted(ctx, e, r)
		}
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
	caps := e.driver.Capabilities()
	switch info.State {
	case ProviderGone:
		reason := protocol.CloudEndLost
		// A paused sandbox the provider deleted at its date is its paused retention (the provider's clock
		// starts at its own pause, which may be a little earlier than when we recorded it). Before that, it is lost.
		if r.State == protocol.CloudSandboxPaused && r.ExpiresAt != nil && r.ExpiresAt.Sub(now) <= s.lastSaveWindow() {
			reason = protocol.CloudEndRetention
		} else if r.State == protocol.CloudSandboxRunning && r.BusyHolder == "" && !s.Busy(r.ID) && r.ExpiresAt != nil && !now.Before(*r.ExpiresAt) {
			reason = protocol.CloudEndIdle // the provider ended it at its timeout (onTimeout kill)
		}
		_, _ = s.markGone(ctx, r, r.StateVersion, reason, "", nil)
		return
	case ProviderPaused, ProviderStopped:
		if r.State == protocol.CloudSandboxRunning {
			// The provider paused it on its own (idle timeout, or the heartbeat stopped).
			mode := firstNonEmpty(info.PauseMode, "filesystem")
			if info.State == ProviderPaused && info.PauseMode == "" && caps.MemoryPause {
				mode = "full"
			}
			_, _ = s.markPaused(ctx, r.ID, r.StateVersion, mode, Actor{Kind: protocol.CloudActorProvider}, "idle", r.RequestID, "")
			return
		}
	}

	if s.lastSaveDue(r) {
		s.saveBeforeTheDate(ctx, r)
		return
	}
	switch r.State {
	case protocol.CloudSandboxRunning:
		busy := r.BusyHolder != "" || s.Busy(r.ID)
		// Longest continuous run.
		if s.cfg.MaxRun > 0 && r.LastRunningAt != nil && now.Sub(*r.LastRunningAt) >= s.cfg.MaxRun {
			if caps.Pause && s.cfg.IdleAction == OnTimeoutPause {
				s.pauseByPolicy(ctx, r, protocol.CloudEndMaxRun)
			} else {
				s.saveThenEnd(ctx, r, protocol.CloudEndMaxRun)
			}
			return
		}
		// Idle: providers with a timeout action act on their own; for the others (and as a
		// backstop when the provider missed it), apply it here.
		// The provider's own timeout trails ExpiresAt by idleGrace (release), so ton618 acts at
		// ExpiresAt itself, with time to save work first.
		if !busy && r.ExpiresAt != nil && now.After(*r.ExpiresAt) {
			if s.cfg.IdleAction == OnTimeoutKill || !caps.Pause {
				// Serialize with Ensure via lockThread so a turn cannot attach and race on the
				// git working tree while saveWorkBeforeKill runs WIPScript. Back off immediately
				// if a turn is currently starting on this thread.
				unlockThread := func() {}
				if r.ThreadID != "" && r.Kind == string(protocol.CloudSandboxKindThread) {
					u, lerr := s.tryLockThread(ctx, r.ThreadID)
					if lerr != nil {
						return
					}
					unlockThread = u
				}
				defer unlockThread()
				if s.Busy(r.ID) {
					return
				}
				s.saveThenEnd(ctx, r, protocol.CloudEndIdle)
			} else {
				s.pauseByPolicy(ctx, r, protocol.CloudEndIdle)
			}
		}
	case protocol.CloudSandboxPaused:
		// Its date. A provider with paused retention deletes on its own, later (the Gone branch above
		// records it). A row that an older server paused has no date yet.
		switch {
		case r.KeepUntil == nil && r.PausedAt != nil:
			at := r.PausedAt.Add(s.cfg.PausedRetention)
			_, _ = s.transition(ctx, r, "", db.CloudSandboxPatch{KeepUntil: timepp(&at), ExpiresAt: timepp(&at)}, nil)
		case s.datePassed(r):
			_, _ = s.endAt(ctx, r.ID, r.StateVersion, db.CloudPermitDate, Actor{Kind: protocol.CloudActorPolicy}, protocol.CloudEndRetention)
		}
	}
}

// sweepOrphans looks at provider sandboxes in this server's scope that no live row owns. It deletes one only
// when its row has a permit for it, or when nobody can have used it. The others may have work: they are
// paused and kept, and the provider's own retention removes them. The rows are read
// again after the provider answered: a turn may have started a sandbox since the pass read them (at
// readAt). Each one is also checked against its own row right before the kill, and goes only when
// two passes in a row found it orphaned. A failed read proves nothing.
func (s *Service) sweepOrphans(ctx context.Context, readAt time.Time) {
	if s.scope == "" {
		return
	}
	now := s.now()
	s.mu.Lock()
	before := s.orphansSeen
	s.mu.Unlock()
	seen := map[string]bool{}
	defer func() {
		s.mu.Lock()
		s.orphansSeen = seen
		s.mu.Unlock()
	}()
	for _, e := range s.entries() {
		if e == nil || e.driver == nil || !s.reachable(e, now) {
			continue
		}
		list, err := e.driver.List(ctx, CallMeta{RequestID: NewRequestID()}, s.scope)
		if err != nil {
			continue
		}
		rows, err := s.db.ListLiveCloudSandboxes(ctx)
		if err != nil {
			s.logf("cloud: orphan check on %s: %v", e.row.ID, err)
			continue
		}
		owned := map[string]bool{}
		for _, r := range rows {
			if r.ServiceID == e.row.ID && r.ProviderRef != "" {
				owned[r.ProviderRef] = true
			}
		}
		for _, info := range list {
			if owned[info.Ref] {
				continue
			}
			// Defense in depth (TON-273): never kill a sandbox unless its metadata explicitly
			// carries this server's scope.
			if info.Metadata["ton618.scope"] != s.scope {
				continue
			}
			// An admin connectivity test sandbox (ton618.kind="test") has no DB row: give it
			// StuckAfter before reaping.
			if info.Metadata["ton618.kind"] == "test" && !info.StartedAt.IsZero() && now.Sub(info.StartedAt) < s.cfg.StuckAfter {
				continue
			}
			row, orphan := s.orphaned(ctx, info, readAt)
			if !orphan {
				continue
			}
			key := e.row.ID + "\x00" + info.Ref
			seen[key] = true
			if !before[key] {
				continue
			}
			reqID := info.Metadata["ton618.request"]
			if reqID == "" {
				reqID = NewRequestID()
			}
			if !mayDeleteOrphan(row, info) {
				if info.State == ProviderRunning && e.driver.Capabilities().Pause {
					_, _, err := e.driver.Pause(ctx, CallMeta{RequestID: reqID}, info.Ref)
					s.logf("cloud: orphan %s on %s may have work: paused and kept (sandbox=%s err=%v)", info.Ref, e.row.ID, info.Metadata["ton618.sandbox"], err)
				}
				continue
			}
			if err := s.discardFresh(e, reqID, info.Ref); err != nil {
				s.logf("cloud: orphan %s on %s: kill: %v (request_id=%s)", info.Ref, e.row.ID, err, reqID)
				continue
			}
			s.logf("cloud: killed orphan %s on %s (sandbox=%s request_id=%s)", info.Ref, e.row.ID, info.Metadata["ton618.sandbox"], reqID)
			if id := info.Metadata["ton618.sandbox"]; id != "" {
				_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: id, Type: protocol.CloudEventKilled, Reason: protocol.CloudEndOrphan,
					ActorKind: protocol.CloudActorSystem, ServiceID: e.row.ID, RequestID: reqID, Data: map[string]any{"provider_ref": info.Ref}})
			}
		}
	}
}

// orphaned reports whether the row a provider sandbox was made for proves that nothing uses it now: the
// row is gone, it ended, or it lives in another sandbox (a create that timed out here and went on
// elsewhere). A row that can't be read, was made after the pass read the rows (readAt), or has no
// provider sandbox yet proves nothing. row is nil when there is none.
func (s *Service) orphaned(ctx context.Context, info Info, readAt time.Time) (row *db.CloudSandboxRow, orphan bool) {
	id := info.Metadata["ton618.sandbox"]
	if id == "" {
		return nil, true // not made for a thread or a build
	}
	r, err := s.db.GetCloudSandbox(ctx, id)
	if errors.Is(err, db.ErrNotFound) {
		return nil, true
	}
	if err != nil || !r.RequestedAt.Before(readAt) {
		return nil, false
	}
	return &r, r.State.Terminal() || (r.ProviderRef != "" && r.ProviderRef != info.Ref)
}

// mayDeleteOrphan: a connection test, a create that nobody got (its row names another sandbox or none), a
// sandbox that nobody ever used, or one whose row has a permit.
func mayDeleteOrphan(row *db.CloudSandboxRow, info Info) bool {
	if row == nil {
		return info.Metadata["ton618.kind"] == "test"
	}
	return row.ProviderRef != info.Ref || row.UseCount == 0 || permitted(*row)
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
				s.logf("cloud: snapshot %s (%s@%s) expired: unused since %s", c.ID, c.Repo, c.Branch, rfcPtr(firstTime(c.LastUsedAt, c.SnapshotAt, &c.CreatedAt)))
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
