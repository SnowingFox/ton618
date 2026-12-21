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
//   - A periodic sweep re-marks every open tracker, so nothing missed (a lock timeout, an error,
//     a cold crew snapshot, a boot timeout) is ever dropped for good. The boot pass is the first sweep.
//   - Per room: one transaction, tracker row lock with a short lock_timeout, then one statement
//     for room, crew, PR and history facts (db.SyncWorkstreamIssueStatus). Timeout: re-mark and move on.

const (
	workstreamSyncTimeout    = 5 * time.Second
	workstreamRetryAfterBusy = time.Second
)

// workstreamSweepEvery is how often the reconciler re-checks every Workstream (tests shorten it).
var workstreamSweepEvery = 30 * time.Second

type workstreamReconciler struct {
	mu    sync.Mutex
	dirty map[string]bool
	order []string // FIFO of dirty ids (an id appears at most once while dirty)
	// rooms is the in-memory index of known Workstream room ids (learned from snapshots, syncs
	// and sweeps); crew snapshots consult it without a query.
	rooms map[string]bool
	wake  chan struct{}
	// processed counts room syncs (tests); maxConns tracks the reconciler's concurrent DB use.
	processed int
	inFlight  int
	maxConns  int
}

func newWorkstreamReconciler() *workstreamReconciler {
	return &workstreamReconciler{dirty: map[string]bool{}, rooms: map[string]bool{}, wake: make(chan struct{}, 1)}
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

// next pops the oldest dirty id, clearing it BEFORE processing.
func (r *workstreamReconciler) next() (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for len(r.order) > 0 {
		id := r.order[0]
		r.order = r.order[1:]
		if r.dirty[id] {
			delete(r.dirty, id)
			return id, true
		}
	}
	return "", false
}

// runWorkstreamReconciler is the single reconciler loop: the first sweep (boot pass), then
// drain dirty rooms as they are marked and sweep again every workstreamSweepEvery.
func (s *Server) runWorkstreamReconciler(ctx context.Context) {
	if s.db == nil {
		return
	}
	r := s.workstreamRec()
	s.sweepWorkstreams(ctx)
	sweep := time.NewTicker(workstreamSweepEvery)
	defer sweep.Stop()
	for ctx.Err() == nil {
		s.drainWorkstreams(ctx)
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
		case <-sweep.C:
			s.sweepWorkstreams(ctx)
		}
	}
}

// drainWorkstreams processes dirty rooms one at a time until the set is empty. A room whose
// tracker was busy (lock timeout) or whose sync failed is re-marked after a pause on a timer;
// the periodic sweep covers it regardless, so no room is ever dropped.
func (s *Server) drainWorkstreams(ctx context.Context) {
	r := s.workstreamRec()
	for ctx.Err() == nil {
		id, ok := r.next()
		if !ok {
			return
		}
		if s.reconcileWorkstream(ctx, id) {
			time.AfterFunc(workstreamRetryAfterBusy, func() {
				if ctx.Err() == nil {
					s.markWorkstreamDirty(id)
				}
			})
		}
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

// sweepWorkstreams marks every Workstream room with an open (or archive-cancelled) tracker
// dirty and drains them, so anything a trigger missed is reconciled within one sweep period.
func (s *Server) sweepWorkstreams(ctx context.Context) {
	after := ""
	for ctx.Err() == nil {
		pageCtx, cancel := context.WithTimeout(ctx, workstreamSyncTimeout)
		ids, err := s.db.WorkstreamIDsPage(pageCtx, after, 64)
		cancel()
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("workstream status sweep: %v", err)
			}
			return
		}
		if len(ids) == 0 {
			return
		}
		for _, id := range ids {
			s.markWorkstreamDirty(id)
		}
		s.drainWorkstreams(ctx)
		after = ids[len(ids)-1]
	}
}
