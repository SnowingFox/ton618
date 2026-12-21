package api

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Workstream tracking issue status (TON-342) is kept by one boring reconciler:
//   - Hooks (thread snapshots, archive/restore, PR links, asks) only mark a room dirty in memory
//     and signal. No database work and no lookups on the hot path. A crew thread marks its
//     captain only when the thread in hand already says the captain is a Workstream room
//     (CaptainKind of a known room, or the in-memory room index); anything else is left to the sweep.
//   - ONE goroutine under the server lifetime drains the set sequentially (one DB connection at
//     a time). An id is cleared BEFORE it is processed, so a trigger during processing re-marks it.
//     Each drain pass handles only the ids dirty when it starts; a room re-marked meanwhile (or
//     requeued after a lock timeout) waits for the next pass, so busy rooms never starve others.
//   - A periodic sweep reads pages of rooms with their facts in ONE read-only statement per page
//     and marks only the rooms whose desired status differs, so unchanged rooms cost nothing
//     beyond the paged read; nothing missed (a lock timeout, an error, a cold crew snapshot, a
//     boot timeout) is dropped for good. The boot pass is the first sweep.
//   - Per room: one transaction, tracker row lock with a short lock_timeout, then one statement
//     for room, crew, PR and history facts (db.SyncWorkstreamIssueStatus). Timeout: re-mark and move on.

const (
	workstreamSyncTimeout    = 5 * time.Second
	workstreamRetryAfterBusy = time.Second
)

// workstreamSweepEvery is how often the reconciler re-checks every Workstream (tests shorten it).
var workstreamSweepEvery = 30 * time.Second

// workstreamSweepPageSize is the number of rooms one sweep statement reads.
var workstreamSweepPageSize = 256

type workstreamReconciler struct {
	mu    sync.Mutex
	dirty map[string]bool
	order []string // FIFO of dirty ids (an id appears at most once while dirty)
	// rooms is the in-memory index of known Workstream room ids (learned from snapshots, syncs
	// and sweeps); crew snapshots consult it without a query.
	rooms map[string]bool
	wake  chan struct{}
	// busyStreak counts consecutive busy/failed syncs per room (retry backoff).
	busyStreak map[string]int
	// processed counts room syncs (tests); maxConns tracks the reconciler's concurrent DB use.
	processed  int
	inFlight   int
	maxConns   int
	sweepPages int
}

func newWorkstreamReconciler() *workstreamReconciler {
	return &workstreamReconciler{dirty: map[string]bool{}, rooms: map[string]bool{}, busyStreak: map[string]int{}, wake: make(chan struct{}, 1)}
}

func (s *Server) workstreamRec() *workstreamReconciler {
	s.wsRecOnce.Do(func() { s.wsRec = newWorkstreamReconciler() })
	return s.wsRec
}

// markWorkstreamDirty marks a room for reconciliation and wakes the reconciler (never blocks).
func (s *Server) markWorkstreamDirty(id string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	r := s.workstreamRec()
	r.mu.Lock()
	r.rooms[id] = true
	if !r.dirty[id] {
		r.dirty[id] = true
		r.order = append(r.order, id)
	}
	r.mu.Unlock()
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// syncWorkstreamIssueFor is the hot-path hook: in-memory checks only, then mark dirty.
func (s *Server) syncWorkstreamIssueFor(th protocol.Thread) {
	if s.db == nil {
		return
	}
	if protocol.IsWorkstream(th) {
		s.markWorkstreamDirty(th.ID)
		return
	}
	captain := strings.TrimSpace(th.CaptainID)
	if captain == "" || !th.CrewOfCaptain || strings.TrimSpace(th.ParentThreadID) != "" {
		return
	}
	r := s.workstreamRec()
	r.mu.Lock()
	known := r.rooms[captain]
	r.mu.Unlock()
	if known {
		s.markWorkstreamDirty(captain)
	} // unknown captain: the periodic sweep reconciles it
}

// syncWorkstreamIssueForIssue marks the room that owns iss (its tracker or a crew issue).
func (s *Server) syncWorkstreamIssueForIssue(iss protocol.Issue) {
	if s.db == nil {
		return
	}
	if id := strings.TrimSpace(iss.WorkstreamID); id != "" {
		s.markWorkstreamDirty(id)
		return
	}
	if captain := strings.TrimSpace(iss.CaptainID); captain != "" {
		s.syncWorkstreamIssueFor(protocol.Thread{CaptainID: captain, CrewOfCaptain: true})
	}
}

// takeBatch pops every id dirty right now, clearing each BEFORE it is processed. Ids marked
// after this call (a trigger during processing, a busy requeue) wait for the next batch.
func (r *workstreamReconciler) takeBatch() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	fresh := make([]string, 0, len(r.order))
	var retried []string
	for _, id := range r.order {
		if !r.dirty[id] {
			continue
		}
		delete(r.dirty, id)
		if r.busyStreak[id] > 0 {
			retried = append(retried, id) // rooms that were busy go last
		} else {
			fresh = append(fresh, id)
		}
	}
	r.order = r.order[:0]
	return append(fresh, retried...)
}

// runWorkstreamReconciler is the single reconciler loop. A sweep pages through the whole
// inventory with one read-only statement per page (cheap: unchanged rooms are only read), so a
// busy room can never hold the inventory back; then each iteration drains ONE bounded batch of
// dirty rooms, fresh rooms before retried ones.
func (s *Server) runWorkstreamReconciler(ctx context.Context) {
	if s.db == nil {
		return
	}
	r := s.workstreamRec()
	sweep := time.NewTicker(workstreamSweepEvery)
	defer sweep.Stop()
	sweeping := true // the boot pass is the first sweep
	for ctx.Err() == nil {
		if sweeping {
			s.sweepWorkstreams(ctx)
			sweeping = false
		}
		s.drainWorkstreamBatch(ctx)
		r.mu.Lock()
		pending := len(r.order) > 0
		r.mu.Unlock()
		if pending {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
		case <-sweep.C:
			sweeping = true
		}
	}
}

// drainWorkstreamBatch processes the rooms dirty when it starts, one at a time. A room whose
// tracker stayed locked past the lock timeout, or whose sync failed, is re-marked for a later
// batch after a per-room backoff (1s, 2s, 4s… up to the sweep period, reset on success), so a
// held tracker never taxes every batch. The sweep would find it anyway.
func (s *Server) drainWorkstreamBatch(ctx context.Context) {
	r := s.workstreamRec()
	for _, id := range r.takeBatch() {
		if ctx.Err() != nil {
			return
		}
		retry := s.reconcileWorkstream(ctx, id)
		r.mu.Lock()
		if !retry {
			delete(r.busyStreak, id)
			r.mu.Unlock()
			continue
		}
		r.busyStreak[id]++
		delay := workstreamRetryAfterBusy << min(r.busyStreak[id]-1, 5)
		if delay > workstreamSweepEvery {
			delay = workstreamSweepEvery
		}
		r.mu.Unlock()
		time.AfterFunc(delay, func() {
			if ctx.Err() == nil {
				s.markWorkstreamDirty(id)
			}
		})
	}
}

// reconcileWorkstream applies one room sync; it reports whether the room must be retried.
func (s *Server) reconcileWorkstream(ctx context.Context, id string) (retry bool) {
	r := s.workstreamRec()
	r.mu.Lock()
	r.inFlight++
	if r.inFlight > r.maxConns {
		r.maxConns = r.inFlight
	}
	r.processed++
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.inFlight--
		r.mu.Unlock()
	}()
	syncCtx, cancel := context.WithTimeout(ctx, workstreamSyncTimeout)
	defer cancel()
	updated, err := s.db.SyncWorkstreamIssueStatus(syncCtx, id)
	if db.IsWorkstreamSyncBusy(err) {
		return true
	}
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("workstream %s: reconcile tracking issue status: %v", id, err)
		}
		return true // transient: retry, and the sweep covers it regardless
	}
	if updated != nil {
		s.broadcastIssueEventContext(syncCtx, "issue.updated", updated.ID, updated)
	}
	return false
}

// sweepWorkstreams reads the inventory page by page (one read-only statement each) and marks
// only the rooms whose desired status differs from the stored one.
func (s *Server) sweepWorkstreams(ctx context.Context) {
	r := s.workstreamRec()
	cursor := ""
	for ctx.Err() == nil {
		pageCtx, cancel := context.WithTimeout(ctx, workstreamSyncTimeout)
		changed, next, err := s.db.WorkstreamSweepPage(pageCtx, cursor, workstreamSweepPageSize)
		cancel()
		r.mu.Lock()
		r.sweepPages++
		r.mu.Unlock()
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("workstream status sweep: %v", err)
			}
			return // the next sweep starts over
		}
		for _, id := range changed {
			s.markWorkstreamDirty(id)
		}
		if next == "" {
			return
		}
		cursor = next
	}
}
