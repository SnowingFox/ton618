package api

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Workstream tracking issue status (TON-342) is kept by one boring reconciler:
//   - Hooks (thread snapshots, archive/restore, PR links, asks) only mark a room dirty in memory
//     and signal. No database work and no lookups on the hot path. A crew thread marks its
//     captain only when the in-memory room index knows that captain is a Workstream; the index
//     holds every room the sweep reads and every room created on this server.
//   - ONE goroutine under the server lifetime drains the set sequentially (one DB connection at
//     a time). An id is cleared BEFORE it is processed, so a trigger during processing re-marks
//     it. Each drain pass handles only the ids due when it starts.
//   - A room whose tracker stayed locked (or whose sync failed) gets a retry deadline with
//     backoff (1s, 2s, 4s… up to the sweep period). Marks before that deadline only record that
//     it is dirty; they never reset the backoff, so a hot room cannot monopolise the loop.
//   - The periodic sweep runs on its own schedule, whether or not work is queued: it reads pages
//     of rooms with their facts in ONE read-only statement per page, indexes every room and
//     queues only those whose desired status differs. The boot pass is the first sweep.
//   - Per room: one transaction, tracker row lock with a short lock_timeout, then one statement
//     for room, crew, PR and history facts (db.SyncWorkstreamIssueStatus). Timeout: back off.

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
	// rooms is the in-memory index of known Workstream room ids (every room the sweep reads,
	// rooms created here, rooms seen in snapshots); crew snapshots consult it without a query.
	rooms map[string]bool
	wake  chan struct{}
	// busyStreak counts consecutive busy/failed syncs per room; retryAt is the earliest time a
	// room in backoff may be processed again.
	busyStreak map[string]int
	retryAt    map[string]time.Time
	// processed counts room syncs (tests); maxConns tracks the reconciler's concurrent DB use.
	processed  int
	inFlight   int
	maxConns   int
	sweepPages int
	sweeps     int
	now        func() time.Time
}

func newWorkstreamReconciler() *workstreamReconciler {
	return &workstreamReconciler{
		dirty: map[string]bool{}, rooms: map[string]bool{},
		busyStreak: map[string]int{}, retryAt: map[string]time.Time{},
		wake: make(chan struct{}, 1), now: time.Now,
	}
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
	r.signal()
}

func (r *workstreamReconciler) signal() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// knowWorkstreamRooms adds room ids to the in-memory index without queueing them.
func (s *Server) knowWorkstreamRooms(ids ...string) {
	r := s.workstreamRec()
	r.mu.Lock()
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" {
			r.rooms[id] = true
		}
	}
	r.mu.Unlock()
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
	} // unknown captain: not a Workstream the sweep has seen; the next sweep covers it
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

// takeBatch pops the dirty ids that are due now, clearing each BEFORE it is processed. A room
// still in backoff stays dirty (marks never reset its deadline) and waits for a later batch.
func (r *workstreamReconciler) takeBatch() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	fresh := make([]string, 0, len(r.order))
	var retried, waiting []string
	for _, id := range r.order {
		if !r.dirty[id] {
			continue
		}
		if at, ok := r.retryAt[id]; ok && now.Before(at) {
			waiting = append(waiting, id)
			continue
		}
		delete(r.dirty, id)
		if r.busyStreak[id] > 0 {
			retried = append(retried, id) // rooms that were busy go last
		} else {
			fresh = append(fresh, id)
		}
	}
	r.order = append(r.order[:0], waiting...)
	return append(fresh, retried...)
}

// nextDue reports whether any dirty room is due now and, if not, when the earliest one is.
func (r *workstreamReconciler) nextDue() (due bool, at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	for _, id := range r.order {
		if !r.dirty[id] {
			continue
		}
		t, inBackoff := r.retryAt[id]
		if !inBackoff || !now.Before(t) {
			return true, time.Time{}
		}
		if at.IsZero() || t.Before(at) {
			at = t
		}
	}
	return false, at
}

// runWorkstreamReconciler is the single reconciler loop. The sweep runs on its own deadline
// even while rooms are queued; between sweeps it drains one batch of due rooms at a time and
// otherwise sleeps until a mark, the earliest retry deadline or the next sweep.
func (s *Server) runWorkstreamReconciler(ctx context.Context) {
	if s.db == nil {
		return
	}
	r := s.workstreamRec()
	nextSweep := r.now() // the boot pass is the first sweep
	for ctx.Err() == nil {
		if !r.now().Before(nextSweep) {
			s.sweepWorkstreams(ctx)
			nextSweep = r.now().Add(workstreamSweepEvery)
		}
		s.drainWorkstreamBatch(ctx)
		due, retryAt := r.nextDue()
		if due {
			continue // more due work; the sweep deadline is checked first on the next turn
		}
		wait := time.Until(nextSweep)
		if !retryAt.IsZero() && time.Until(retryAt) < wait {
			wait = time.Until(retryAt)
		}
		if wait < 0 {
			wait = 0
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-r.wake:
		case <-timer.C:
		}
		timer.Stop()
	}
}

// drainWorkstreamBatch processes the rooms due when it starts, one at a time. A room whose
// tracker stayed locked past the lock timeout, or whose sync failed, is kept dirty with a retry
// deadline (1s, 2s, 4s… up to the sweep period); success clears its backoff.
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
			delete(r.retryAt, id)
			r.mu.Unlock()
			continue
		}
		r.busyStreak[id]++
		delay := workstreamRetryAfterBusy << min(r.busyStreak[id]-1, 5)
		if delay > workstreamSweepEvery {
			delay = workstreamSweepEvery
		}
		r.retryAt[id] = r.now().Add(delay)
		if !r.dirty[id] {
			r.dirty[id] = true
			r.order = append(r.order, id)
		}
		r.mu.Unlock()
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
			log.Printf("workstream %s: reconcile tracking issue status: %s", id, errkind.Of(err))
		}
		return true // transient: retry with backoff, and the sweep covers it regardless
	}
	if updated != nil {
		s.broadcastIssueEventContext(syncCtx, "issue.updated", updated.ID, updated)
	}
	return false
}

// sweepWorkstreams reads the inventory page by page (one read-only statement each), indexes
// every room it reads and queues only the rooms whose desired status differs.
func (s *Server) sweepWorkstreams(ctx context.Context) {
	r := s.workstreamRec()
	r.mu.Lock()
	r.sweeps++
	r.mu.Unlock()
	cursor := ""
	for ctx.Err() == nil {
		pageCtx, cancel := context.WithTimeout(ctx, workstreamSyncTimeout)
		rooms, changed, next, err := s.db.WorkstreamSweepPage(pageCtx, cursor, workstreamSweepPageSize)
		cancel()
		r.mu.Lock()
		r.sweepPages++
		r.mu.Unlock()
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("workstream status sweep: %s", errkind.Of(err))
			}
			return // the next sweep starts over
		}
		s.knowWorkstreamRooms(rooms...)
		for _, id := range changed {
			s.markWorkstreamDirty(id)
		}
		if next == "" {
			return
		}
		cursor = next
	}
}
