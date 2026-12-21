package api

import (
	"context"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Workstream tracking issue status (TON-342): every trigger (thread status snapshots from the
// turn coordinator, archive/restore, PR links, ask answers) funnels into scheduleWorkstreamSync.
// Work is filtered in memory first, coalesced per room (one run in flight, a rerun if triggered
// meanwhile), bounded globally, and tied to the server lifetime.

const (
	workstreamStatusSyncTimeout = 5 * time.Second
	// workstreamSyncWorkers bounds concurrent syncs so a burst never drains the DB pool.
	workstreamSyncWorkers = 2
	// workstreamSyncRetry is the delay before retrying a sync that found its tracker locked.
	workstreamSyncRetry = 250 * time.Millisecond
)

// workstreamSyncer coalesces per-room sync requests.
type workstreamSyncer struct {
	mu      sync.Mutex
	ctx     context.Context
	pending map[string]bool // room id → rerun requested while a run is in flight
	running map[string]bool
	// lookingUp single-flights the captain-kind lookup per captain id.
	lookingUp map[string]bool
	slots     chan struct{}
	// rooms caches whether a captain id is a Workstream room (ids never change kind back).
	rooms sync.Map // id → bool
	// lookups and runs count room lookups and sync queries (tests assert the hot path is cheap).
	lookups, runs atomic.Int64
}

func (s *Server) workstreamSync() *workstreamSyncer {
	s.wsSyncOnce.Do(func() {
		s.wsSync = &workstreamSyncer{
			ctx:       context.Background(),
			pending:   map[string]bool{},
			running:   map[string]bool{},
			lookingUp: map[string]bool{},
			slots:     make(chan struct{}, workstreamSyncWorkers),
		}
	})
	return s.wsSync
}

// StartWorkstreamStatusSync ties scheduled syncs to the server lifetime (start it under watchCtx).
func (s *Server) StartWorkstreamStatusSync(ctx context.Context) {
	w := s.workstreamSync()
	w.mu.Lock()
	w.ctx = ctx
	w.mu.Unlock()
}

// syncWorkstreamIssueFor schedules a sync for the Workstream th belongs to: th itself when it is
// one, or the captain of a crew thread when that captain is a Workstream. Ordinary threads and
// ordinary captains cost no query: only crew of a captain is checked, and the answer is cached.
func (s *Server) syncWorkstreamIssueFor(th protocol.Thread) {
	if s.db == nil {
		return
	}
	switch {
	case protocol.IsWorkstream(th):
		s.scheduleWorkstreamSync(th.ID)
	case th.CrewOfCaptain && strings.TrimSpace(th.CaptainID) != "" && strings.TrimSpace(th.ParentThreadID) == "":
		s.syncIfWorkstreamCaptain(strings.TrimSpace(th.CaptainID))
	}
}

// syncIfWorkstreamCaptain schedules a sync when captain is a Workstream room. The answer is
// cached and concurrent misses share one lookup, so a burst of crew snapshots costs one query.
func (s *Server) syncIfWorkstreamCaptain(captain string) {
	w := s.workstreamSync()
	if known, ok := w.rooms.Load(captain); ok {
		if known.(bool) {
			s.scheduleWorkstreamSync(captain)
		}
		return
	}
	w.mu.Lock()
	if w.lookingUp[captain] {
		w.mu.Unlock()
		return // the in-flight lookup schedules the sync when the captain is a room
	}
	w.lookingUp[captain] = true
	w.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(w.lifetime(), workstreamStatusSyncTimeout)
		defer cancel()
		w.lookups.Add(1)
		isRoom, err := s.db.IsWorkstreamRoom(ctx, captain)
		if err == nil {
			w.rooms.Store(captain, isRoom)
		}
		w.mu.Lock()
		delete(w.lookingUp, captain)
		w.mu.Unlock()
		if err == nil && isRoom {
			s.scheduleWorkstreamSync(captain)
		}
	}()
}

// syncWorkstreamIssueForIssue schedules a sync for the Workstream that owns iss (its tracking
// issue or one of its crew issues), for example after a PR was linked.
func (s *Server) syncWorkstreamIssueForIssue(iss protocol.Issue) {
	if s.db == nil {
		return
	}
	if id := strings.TrimSpace(iss.WorkstreamID); id != "" {
		s.scheduleWorkstreamSync(id)
		return
	}
	if captain := strings.TrimSpace(iss.CaptainID); captain != "" {
		s.syncWorkstreamIssueFor(protocol.Thread{ID: "issue:" + iss.ID, CaptainID: captain, CrewOfCaptain: true})
	}
}

func (w *workstreamSyncer) lifetime() context.Context {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.ctx
}

// scheduleWorkstreamSync runs one sync per room at a time; triggers during a run collapse into
// a single rerun afterwards (latest state wins).
func (s *Server) scheduleWorkstreamSync(workstreamID string) {
	w := s.workstreamSync()
	w.mu.Lock()
	if w.running[workstreamID] {
		w.pending[workstreamID] = true
		w.mu.Unlock()
		return
	}
	w.running[workstreamID] = true
	ctx := w.ctx
	w.mu.Unlock()
	go s.runWorkstreamSyncLoop(ctx, workstreamID)
}

func (s *Server) runWorkstreamSyncLoop(ctx context.Context, workstreamID string) {
	w := s.workstreamSync()
	defer func() {
		w.mu.Lock()
		delete(w.running, workstreamID)
		delete(w.pending, workstreamID)
		w.mu.Unlock()
	}()
	for attempt := 0; ctx.Err() == nil; attempt++ {
		select {
		case w.slots <- struct{}{}:
		case <-ctx.Done():
			return
		}
		busy := s.syncWorkstreamIssue(ctx, workstreamID, false)
		<-w.slots
		w.mu.Lock()
		again := w.pending[workstreamID]
		delete(w.pending, workstreamID)
		w.mu.Unlock()
		if busy && attempt < 8 {
			again = true // the tracker was locked by another writer: try again shortly
			select {
			case <-time.After(workstreamSyncRetry << min(attempt, 4)):
			case <-ctx.Done():
				return
			}
		}
		if !again {
			return
		}
	}
}

// syncWorkstreamIssue applies one sync and broadcasts a change. It reports whether the tracker
// was busy (locked by another writer) so the caller can retry.
func (s *Server) syncWorkstreamIssue(ctx context.Context, workstreamID string, wait bool) (busy bool) {
	if !s.workstreamTrackingAvailable() {
		return false // the boot pass covers rooms touched before the listener handoff
	}
	ctx, cancel := context.WithTimeout(ctx, workstreamStatusSyncTimeout)
	defer cancel()
	run := s.db.SyncWorkstreamIssueStatus
	if wait {
		run = s.db.SyncWorkstreamIssueStatusWait
	}
	s.workstreamSync().runs.Add(1)
	updated, err := run(ctx, workstreamID)
	if db.IsWorkstreamSyncBusy(err) {
		return true
	}
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("workstream %s: sync tracking issue status: %v", workstreamID, err)
		}
		return false
	}
	if updated != nil {
		s.broadcastIssueEventContext(ctx, "issue.updated", updated.ID, updated)
	}
	return false
}

// runWorkstreamStatusPass brings every Workstream's tracking issue status in line once per
// boot (legacy rooms stuck in Todo, archived rooms still open). It repeats harmlessly.
func (s *Server) runWorkstreamStatusPass(ctx context.Context) {
	after := ""
	for ctx.Err() == nil {
		pageCtx, cancel := context.WithTimeout(ctx, workstreamStatusSyncTimeout)
		ids, err := s.db.WorkstreamIDsPage(pageCtx, after, 32)
		cancel()
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("workstream status pass: %v", err)
			}
			return
		}
		if len(ids) == 0 {
			return
		}
		for _, id := range ids {
			if ctx.Err() != nil {
				return
			}
			s.syncWorkstreamIssue(ctx, id, true)
		}
		after = ids[len(ids)-1]
	}
}
