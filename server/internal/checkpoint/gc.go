package checkpoint

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// Retention timings (docs/machines/PLAN.md "Checkpoint storage (R2)").
const (
	// DeletedThreadGrace keeps the checkpoints of a deleted thread this long (an undo window).
	DeletedThreadGrace = 7 * 24 * time.Hour
	// SupersededGrace is how old a superseded or failed checkpoint must be before retention
	// deletes an object its commit left behind (normally deleted right after the commit).
	SupersededGrace = time.Hour
	// OrphanGrace keeps unreferenced objects this long (a capture between its upload and its
	// commit, a server that crashed in between).
	OrphanGrace = 48 * time.Hour
	// OrphanSweepEvery bounds the orphan sweep (it lists the whole ckpt/ prefix).
	OrphanSweepEvery = 24 * time.Hour

	retentionBatch = 500
	// EventCheckpointExpired is a thread checkpoint whose object retention deleted.
	EventCheckpointExpired = "checkpoint.expired"
	// EventCheckpointOrphanDeleted is a stored object no checkpoint row referenced.
	EventCheckpointOrphanDeleted = "checkpoint.orphan_deleted"
)

// RunRetention implements machines.CheckpointRetention. One pass:
//
//  1. Expires the checkpoints of cloud threads inactive for ttl, and of threads deleted more
//     than DeletedThreadGrace ago: deletes the object (v2) or manifest (v1), marks the row
//     expired and clears threads.checkpoint_expires_at.
//  2. Deletes the objects superseded and failed checkpoints left behind (older than
//     SupersededGrace) and clears their keys.
//  3. At most every OrphanSweepEvery: lists ckpt/ and deletes objects no row references that
//     are older than OrphanGrace (from the store's object time, else the time in the key).
//
// v1 content-addressed blobs (blobs/sha256/...) may be shared between checkpoints and are
// never deleted here.
func (s *Service) RunRetention(ctx context.Context, now time.Time, ttl time.Duration) machines.CheckpointRetentionResult {
	var res machines.CheckpointRetentionResult
	if ttl <= 0 {
		ttl = s.ttl
	}
	ctx, end := s.tracer.StartSpan(ctx, "checkpoint.retention")
	errf := func(format string, args ...any) {
		if len(res.Errors) < 20 {
			res.Errors = append(res.Errors, fmt.Sprintf(format, args...))
		}
	}

	expired, err := s.store.ExpiredThreadCheckpoints(ctx, now.Add(-ttl), now.Add(-DeletedThreadGrace), retentionBatch)
	if err != nil {
		errf("list expired checkpoints: %v", err)
	}
	cleared := map[string]bool{}
	for _, cp := range expired {
		if ctx.Err() != nil {
			break
		}
		if err := s.deleteStored(ctx, cp); err != nil {
			errf("delete checkpoint %s: %v", cp.ID, err)
			continue
		}
		if err := s.store.MarkCheckpointExpired(ctx, cp.ID, now); err != nil {
			errf("expire checkpoint %s: %v", cp.ID, err)
			continue
		}
		res.Expired++
		if cp.ThreadID != "" && !cleared[cp.ThreadID] {
			cleared[cp.ThreadID] = true
			if err := s.store.SetThreadCheckpointExpiry(ctx, cp.ThreadID, nil); err != nil {
				errf("clear checkpoint expiry of %s: %v", cp.ThreadID, err)
			}
		}
		s.sink.Event(telemetry.Event{
			ID: uuid.NewString(), Type: EventCheckpointExpired, Source: "checkpoint", Time: now,
			MachineID: cp.MachineID, ThreadID: cp.ThreadID, Severity: "info",
			Data: map[string]any{"checkpointId": cp.ID, "status": cp.Status, "sizeBytes": cp.SizeBytes,
				"ttlSeconds": int64(ttl / time.Second), "createdAt": cp.CreatedAt},
		})
	}

	stale, err := s.store.SupersededCheckpoints(ctx, now.Add(-SupersededGrace), retentionBatch)
	if err != nil {
		errf("list superseded checkpoints: %v", err)
	}
	for _, cp := range stale {
		if ctx.Err() != nil {
			break
		}
		if err := s.deleteStored(ctx, cp); err != nil {
			errf("delete superseded checkpoint %s: %v", cp.ID, err)
			continue
		}
		if err := s.store.ClearCheckpointObject(ctx, cp.ID); err != nil {
			errf("clear checkpoint %s: %v", cp.ID, err)
			continue
		}
		res.Superseded++
	}

	if s.sweepDue(now) {
		res.Swept = true
		n, err := s.sweepOrphans(ctx, now)
		res.Orphans = n
		if err != nil {
			errf("orphan sweep: %v", err)
		} else {
			s.sweepMu.Lock()
			s.lastSweep = now
			s.sweepMu.Unlock()
		}
	}

	var spanErr error
	if len(res.Errors) > 0 {
		spanErr = fmt.Errorf("%s", res.Errors[0])
	}
	end(spanErr, map[string]any{"expired": res.Expired, "superseded": res.Superseded, "orphans": res.Orphans, "swept": res.Swept})
	return res
}

func (s *Service) sweepDue(now time.Time) bool {
	s.sweepMu.Lock()
	defer s.sweepMu.Unlock()
	return s.lastSweep.IsZero() || now.Sub(s.lastSweep) >= OrphanSweepEvery
}

// sweepOrphans deletes objects under ckpt/ that no checkpoint row references and that are
// older than OrphanGrace.
func (s *Service) sweepOrphans(ctx context.Context, now time.Time) (int, error) {
	live, err := s.store.LiveCheckpointKeys(ctx)
	if err != nil {
		return 0, err
	}
	var objs []blobstore.ObjectInfo
	if il, ok := s.blobs.(blobstore.InfoLister); ok {
		objs, err = il.ListInfo(ctx, ObjectPrefix)
	} else {
		var keys []string
		keys, err = s.blobs.List(ctx, ObjectPrefix)
		for _, k := range keys {
			objs = append(objs, blobstore.ObjectInfo{Key: k})
		}
	}
	if err != nil {
		return 0, err
	}
	deleted := 0
	for _, o := range objs {
		if ctx.Err() != nil {
			return deleted, ctx.Err()
		}
		if _, ok := live[o.Key]; ok {
			continue
		}
		at := o.ModTime
		if kt, ok := ObjectKeyTime(o.Key); ok && (at.IsZero() || kt.After(at)) {
			at = kt
		}
		if at.IsZero() || now.Sub(at) < OrphanGrace {
			continue
		}
		if err := s.blobs.Delete(ctx, o.Key); err != nil {
			return deleted, err
		}
		deleted++
		s.sink.Event(telemetry.Event{
			ID: uuid.NewString(), Type: EventCheckpointOrphanDeleted, Source: "checkpoint", Time: now, Severity: "info",
			Data: map[string]any{"key": o.Key, "sizeBytes": o.Size},
		})
	}
	return deleted, nil
}
