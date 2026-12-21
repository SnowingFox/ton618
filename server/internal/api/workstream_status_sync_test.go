package api

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-342: one reconciler keeps tracking issue statuses in step. Hooks only mark rooms dirty
// in memory; a single goroutine drains them (one DB connection), and a periodic sweep catches
// anything missed.

func waitTrackingStatus(t *testing.T, f *sharingFixture, issueID string, want protocol.IssueStatus) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		iss, err := f.store.GetIssue(f.ctx, f.teamWS.ID, issueID)
		if err == nil && iss.Status == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("tracking issue status = %s (%v), want %s", iss.Status, err, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// startReconciler runs the reconciler for a test with a short sweep period.
func startReconciler(t *testing.T, f *sharingFixture, sweep time.Duration) context.CancelFunc {
	t.Helper()
	prev := workstreamSweepEvery
	workstreamSweepEvery = sweep
	ctx, cancel := context.WithCancel(f.ctx)
	done := make(chan struct{})
	go func() { defer close(done); f.srv.runWorkstreamReconciler(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-done
		workstreamSweepEvery = prev
	})
	return cancel
}

func TestWorkstreamStatusTriggers(t *testing.T) {
	f := newSharingFixture(t)
	ws := f.teamWS.ID
	room := privateRoom(t, f, f.editor.ID)
	issueID := room.Issue.ID

	// A legacy room that worked before this server: the first sweep (boot pass) moves it on.
	if _, err := f.store.Pool().Exec(f.ctx, `UPDATE threads SET message_count = 3 WHERE id = $1`, room.ID); err != nil {
		t.Fatal(err)
	}
	startReconciler(t, f, time.Hour)
	waitTrackingStatus(t, f, issueID, protocol.IssueStatusInProgress)

	// A PR on a crew issue with everyone idle: in review (PR link hook).
	crew, err := f.store.CreateThread(f.ctx, protocol.Thread{WorkspaceID: ws, TargetID: "tgt-" + ws, CreatedByUserID: f.creator.ID,
		Title: "crew", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CaptainID: room.ID, Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := f.store.CreateIssue(f.ctx, protocol.Issue{WorkspaceID: ws, Title: "Ship it", CaptainID: room.ID, AssignedThreadID: crew.ID, Status: protocol.IssueStatusInProgress})
	if err != nil {
		t.Fatal(err)
	}
	if r := f.do(f.creatorTok, ws, "POST", "/api/issues/"+child.ID+"/links", map[string]any{
		"kind": "pr", "prUrl": "https://github.com/acme/app/pull/9",
	}); r.Code != 201 {
		t.Fatalf("link PR: %d %s", r.Code, r.Body)
	}
	waitTrackingStatus(t, f, issueID, protocol.IssueStatusInReview)

	// Archive through the API cancels it; restore brings review back.
	if r := f.do(f.creatorTok, ws, "PATCH", "/api/captains/"+room.ID, map[string]any{"archived": true}); r.Code != 200 {
		t.Fatalf("archive: %d %s", r.Code, r.Body)
	}
	waitTrackingStatus(t, f, issueID, protocol.IssueStatusCancelled)
	if r := f.do(f.creatorTok, ws, "PATCH", "/api/threads/"+room.ID, map[string]any{"archived": false}); r.Code != 200 {
		t.Fatalf("restore: %d %s", r.Code, r.Body)
	}
	waitTrackingStatus(t, f, issueID, protocol.IssueStatusInReview)
}

// The hot path does no database work: ordinary threads, ordinary captains and crew of 48
// distinct cold captains mark nothing and open no connections (the reviewer's cold-lookup case).
func TestWorkstreamHooksNeverTouchTheDB(t *testing.T) {
	f := newSharingFixture(t)
	r := f.srv.workstreamRec()
	before := f.store.Pool().Stat().AcquireCount()
	for i := 0; i < 48; i++ {
		captain := "cold-captain-" + string(rune('a'+i%26)) + string(rune('a'+i/26))
		f.srv.syncWorkstreamIssueFor(protocol.Thread{ID: "crew-" + captain, CaptainID: captain, CrewOfCaptain: true})
		f.srv.syncWorkstreamIssueFor(protocol.Thread{ID: "solo"})
		f.srv.syncWorkstreamIssueFor(protocol.Thread{ID: captain, IsCaptain: true})
	}
	if got := f.store.Pool().Stat().AcquireCount() - before; got != 0 {
		t.Fatalf("hooks acquired %d DB connections", got)
	}
	r.mu.Lock()
	dirty := len(r.dirty)
	r.mu.Unlock()
	if dirty != 0 {
		t.Fatalf("ordinary and cold-captain snapshots marked %d rooms dirty", dirty)
	}
	// A known room's crew marks the room (in-memory index, still no query).
	f.srv.markWorkstreamDirty("known-room")
	r.takeBatch()
	f.srv.syncWorkstreamIssueFor(protocol.Thread{ID: "crew-x", CaptainID: "known-room", CrewOfCaptain: true})
	r.mu.Lock()
	marked := r.dirty["known-room"]
	r.mu.Unlock()
	if !marked {
		t.Fatal("crew of a known Workstream room did not mark it dirty")
	}
	if got := f.store.Pool().Stat().AcquireCount() - before; got != 0 {
		t.Fatalf("hooks acquired %d DB connections", got)
	}
}

// One reconciler, one connection: a burst over many rooms never runs two syncs at once.
func TestWorkstreamReconcilerUsesOneConnection(t *testing.T) {
	f := newSharingFixture(t)
	var rooms []protocol.WorkstreamDetail
	for i := 0; i < 6; i++ {
		rooms = append(rooms, privateRoom(t, f))
	}
	startReconciler(t, f, time.Hour)
	for i := 0; i < 200; i++ {
		f.srv.markWorkstreamDirty(rooms[i%len(rooms)].ID)
	}
	r := f.srv.workstreamRec()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		idle := len(r.dirty) == 0 && r.inFlight == 0
		r.mu.Unlock()
		if idle {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	r.mu.Lock()
	maxConns, processed := r.maxConns, r.processed
	r.mu.Unlock()
	if maxConns != 1 {
		t.Fatalf("reconciler ran %d syncs at once, want 1", maxConns)
	}
	if processed > len(rooms)*3 {
		t.Fatalf("200 marks over %d rooms ran %d syncs (no coalescing)", len(rooms), processed)
	}
}

// A trigger that arrives while its room is being processed is kept (the id is cleared BEFORE
// processing), so the change it reports is reconciled in the next batch (the reviewer's L4).
func TestWorkstreamTriggerDuringProcessingIsKept(t *testing.T) {
	f := newSharingFixture(t)
	room := privateRoom(t, f)
	r := f.srv.workstreamRec()
	f.srv.markWorkstreamDirty(room.ID)
	batch := r.takeBatch()
	if len(batch) != 1 || batch[0] != room.ID {
		t.Fatalf("batch = %v", batch)
	}
	// While "processing", a new trigger arrives.
	f.srv.markWorkstreamDirty(room.ID)
	if again := r.takeBatch(); len(again) != 1 || again[0] != room.ID {
		t.Fatalf("trigger during processing was lost: %v", again)
	}
}

// Review v3 M7: two trackers held on the first page must not starve a room on a later page.
// The held rooms requeue for later batches while the sweep keeps paging.
func TestWorkstreamBusyRoomsDoNotStarveLaterPages(t *testing.T) {
	f := newSharingFixture(t)
	prevPage := workstreamSweepPageSize
	workstreamSweepPageSize = 4
	t.Cleanup(func() { workstreamSweepPageSize = prevPage })

	var rooms []protocol.WorkstreamDetail
	for i := 0; i < 14; i++ {
		rooms = append(rooms, privateRoom(t, f))
	}
	// Sort by id: the sweep pages in id order.
	for i := range rooms {
		for j := i + 1; j < len(rooms); j++ {
			if rooms[j].ID < rooms[i].ID {
				rooms[i], rooms[j] = rooms[j], rooms[i]
			}
		}
	}
	for _, room := range rooms {
		if _, err := f.store.Pool().Exec(f.ctx, `UPDATE threads SET message_count = 1 WHERE id = $1`, room.ID); err != nil {
			t.Fatal(err)
		}
	}
	hold := func(issueID string) {
		tx, err := f.store.Pool().Begin(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(f.ctx, `SELECT 1 FROM issues WHERE id = $1 FOR UPDATE`, issueID); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	}
	hold(rooms[1].Issue.ID) // two trackers on page 1 stay locked for the whole test
	hold(rooms[2].Issue.ID)

	startReconciler(t, f, time.Hour)
	last := rooms[len(rooms)-1] // on the last page
	start := time.Now()
	deadline := start.Add(8 * time.Second)
	for {
		iss, _ := f.store.GetIssue(f.ctx, f.teamWS.ID, last.Issue.ID)
		if iss.Status == protocol.IssueStatusInProgress {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("later-page room starved behind two locked trackers (status %s)", iss.Status)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Logf("later-page room reconciled after %s with two trackers held", time.Since(start).Round(time.Millisecond))
	for _, i := range []int{1, 2} {
		if iss, _ := f.store.GetIssue(f.ctx, f.teamWS.ID, rooms[i].Issue.ID); iss.Status != protocol.IssueStatusTodo {
			t.Fatalf("locked tracker %d changed while held: %s", i, iss.Status)
		}
	}
}

// A quiet room whose sync timed out on a held tracker is reconciled later by the sweep, with
// no further trigger (the reviewer's M5 starvation case), and never dropped after N attempts.
func TestWorkstreamQuietRoomRecoversAfterBusyTracker(t *testing.T) {
	f := newSharingFixture(t)
	room := privateRoom(t, f)
	if _, err := f.store.Pool().Exec(f.ctx, `UPDATE threads SET message_count = 2 WHERE id = $1`, room.ID); err != nil {
		t.Fatal(err)
	}
	blocker, err := f.store.Pool().Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := blocker.Exec(f.ctx, `SELECT 1 FROM issues WHERE id = $1 FOR UPDATE`, room.Issue.ID); err != nil {
		t.Fatal(err)
	}
	var released atomic.Bool
	time.AfterFunc(5*time.Second, func() { released.Store(true); _ = blocker.Rollback(context.Background()) })
	startReconciler(t, f, 500*time.Millisecond) // boot sweep hits the lock and times out
	time.Sleep(4 * time.Second)
	if iss, _ := f.store.GetIssue(f.ctx, f.teamWS.ID, room.Issue.ID); iss.Status != protocol.IssueStatusTodo {
		t.Fatalf("status moved while the tracker was locked: %s", iss.Status)
	}
	waitTrackingStatus(t, f, room.Issue.ID, protocol.IssueStatusInProgress)
	if !released.Load() {
		t.Fatal("reconciled before the lock was released")
	}
}

// L1: a legacy room the backfill creates a tracker for gets its status without another trigger.
func TestWorkstreamBackfillSyncsNewTracker(t *testing.T) {
	f := newSharingFixture(t)
	ws := f.teamWS.ID
	legacy, err := f.store.CreateThread(f.ctx, protocol.Thread{
		WorkspaceID: ws, CreatedByUserID: f.creator.ID, Visibility: "private", Title: "Quiet legacy",
		TargetID: "tgt-" + ws, IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream, Status: protocol.ThreadStatusIdle,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Pool().Exec(f.ctx, `UPDATE threads SET message_count = 5 WHERE id = $1`, legacy.ID); err != nil {
		t.Fatal(err)
	}
	startReconciler(t, f, time.Hour)
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	go f.srv.runWorkstreamIssueBackfill(ctx)
	deadline := time.Now().Add(8 * time.Second)
	for {
		code, err := f.store.WorkstreamIssueCode(f.ctx, ws, legacy.ID)
		if err == nil && code != "" {
			iss, gErr := f.store.GetIssue(f.ctx, ws, code)
			if gErr == nil && iss.Status == protocol.IssueStatusInProgress {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("backfilled legacy room never left Todo (code=%q err=%v)", code, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Review v4 M8: a Workstream that was idle at boot is in the room index, so a short crew run
// between sweeps (running, then idle again) moves its tracker to In progress at once.
func TestWorkstreamShortCrewRunBetweenSweeps(t *testing.T) {
	f := newSharingFixture(t)
	ws := f.teamWS.ID
	room := privateRoom(t, f)
	// Forget what creation taught the index: only the boot sweep may teach it now.
	r := f.srv.workstreamRec()
	r.mu.Lock()
	delete(r.rooms, room.ID)
	r.mu.Unlock()

	startReconciler(t, f, time.Hour) // boot sweep, then no further sweep during the test
	deadline := time.Now().Add(3 * time.Second)
	for {
		r.mu.Lock()
		known, sweeps := r.rooms[room.ID], r.sweeps
		r.mu.Unlock()
		if known && sweeps >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the boot sweep did not index the unchanged room")
		}
		time.Sleep(10 * time.Millisecond)
	}
	crew, err := f.store.CreateThread(f.ctx, protocol.Thread{WorkspaceID: ws, TargetID: "tgt-" + ws, CreatedByUserID: f.creator.ID,
		Title: "crew", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CaptainID: room.ID, Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	// The crew runs for a moment and finishes; the snapshots are what the coordinator sends.
	if err := f.store.UpdateThreadStatus(f.ctx, crew.ID, protocol.ThreadStatusRunning); err != nil {
		t.Fatal(err)
	}
	running, _ := f.store.GetThread(f.ctx, crew.ID)
	f.srv.syncWorkstreamIssueFor(running)
	waitTrackingStatus(t, f, room.Issue.ID, protocol.IssueStatusInProgress)
	if err := f.store.UpdateThreadStatus(f.ctx, crew.ID, protocol.ThreadStatusIdle); err != nil {
		t.Fatal(err)
	}
	idle, _ := f.store.GetThread(f.ctx, crew.ID)
	f.srv.syncWorkstreamIssueFor(idle)
	time.Sleep(300 * time.Millisecond)
	if iss, _ := f.store.GetIssue(f.ctx, ws, room.Issue.ID); iss.Status != protocol.IssueStatusInProgress {
		t.Fatalf("status after the crew finished = %s", iss.Status)
	}
}

// Review v4 M7: one locked room hammered with marks neither bypasses its backoff nor holds back
// the periodic sweep; an unrelated change only the sweep can see is still reconciled.
func TestWorkstreamSweepRunsUnderSustainedMarks(t *testing.T) {
	f := newSharingFixture(t)
	hot := privateRoom(t, f)
	quiet := privateRoom(t, f)
	tx, err := f.store.Pool().Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	if _, err := tx.Exec(f.ctx, `SELECT 1 FROM issues WHERE id = $1 FOR UPDATE`, hot.Issue.ID); err != nil {
		t.Fatal(err)
	}
	startReconciler(t, f, 2*time.Second)
	// Hammer the locked room with marks every 150 ms.
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() {
		tick := time.NewTicker(150 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				f.srv.markWorkstreamDirty(hot.ID)
			}
		}
	}()
	time.Sleep(500 * time.Millisecond) // past the boot sweep
	// A change no trigger reports: only a later sweep can find it.
	if _, err := f.store.Pool().Exec(f.ctx, `UPDATE threads SET message_count = 2 WHERE id = $1`, quiet.ID); err != nil {
		t.Fatal(err)
	}
	waitTrackingStatus(t, f, quiet.Issue.ID, protocol.IssueStatusInProgress)
	r := f.srv.workstreamRec()
	r.mu.Lock()
	sweeps, attempts := r.sweeps, r.processed
	r.mu.Unlock()
	if sweeps < 2 {
		t.Fatalf("only %d sweeps ran under sustained marks", sweeps)
	}
	// Backoff holds: far fewer attempts than marks (one per lock timeout + backoff, not per mark).
	if attempts > 12 {
		t.Fatalf("%d sync attempts: marks bypassed the backoff", attempts)
	}
	t.Logf("quiet room reconciled with %d sweeps and %d attempts while the hot room stayed locked", sweeps, attempts)
}

// Review v5: after a lock timeout, a crew turn that starts AND finishes entirely inside the
// room's retry delay must still move the tracker to In progress (work is derived from durable
// turn rows, not only "busy right now"). Covers a short run inside the 1s delay and a 2s run
// inside the 4s delay.
func TestWorkstreamCrewTurnInsideRetryDelay(t *testing.T) {
	for _, tc := range []struct {
		name        string
		priorBusy   int           // consecutive busy syncs before the run (sets the delay)
		run         time.Duration // how long the crew turn lasts
		waitTimeout time.Duration
	}{
		{"short run inside the 1s delay", 0, 200 * time.Millisecond, 8 * time.Second},
		{"2s run inside the 4s delay", 2, 2 * time.Second, 12 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSharingFixture(t)
			ws := f.teamWS.ID
			room := privateRoom(t, f)
			crew, err := f.store.CreateThread(f.ctx, protocol.Thread{WorkspaceID: ws, TargetID: "tgt-" + ws, CreatedByUserID: f.creator.ID,
				Title: "crew", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CaptainID: room.ID, Visibility: "private"})
			if err != nil {
				t.Fatal(err)
			}
			r := f.srv.workstreamRec()
			r.mu.Lock()
			r.busyStreak[room.ID] = tc.priorBusy
			r.mu.Unlock()

			// The tracker is locked when the reconciler first tries the room: it times out (2s)
			// and backs off.
			tx, err := f.store.Pool().Begin(f.ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(f.ctx, `SELECT 1 FROM issues WHERE id = $1 FOR UPDATE`, room.Issue.ID); err != nil {
				t.Fatal(err)
			}
			startReconciler(t, f, time.Hour)
			f.srv.markWorkstreamDirty(room.ID)
			deadline := time.Now().Add(5 * time.Second)
			for {
				r.mu.Lock()
				_, backingOff := r.retryAt[room.ID]
				r.mu.Unlock()
				if backingOff {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the room never entered backoff")
				}
				time.Sleep(10 * time.Millisecond)
			}
			_ = tx.Rollback(context.Background())

			// Inside the retry delay: the crew turn starts and finishes (snapshots are marks).
			startTurnRow(t, f, crew.ID)
			_ = f.store.UpdateThreadStatus(f.ctx, crew.ID, protocol.ThreadStatusRunning)
			running, _ := f.store.GetThread(f.ctx, crew.ID)
			f.srv.syncWorkstreamIssueFor(running)
			time.Sleep(tc.run)
			_ = f.store.UpdateThreadStatus(f.ctx, crew.ID, protocol.ThreadStatusIdle)
			idle, _ := f.store.GetThread(f.ctx, crew.ID)
			f.srv.syncWorkstreamIssueFor(idle)

			deadline = time.Now().Add(tc.waitTimeout)
			for {
				iss, _ := f.store.GetIssue(f.ctx, ws, room.Issue.ID)
				if iss.Status == protocol.IssueStatusInProgress {
					return
				}
				if time.Now().After(deadline) {
					t.Fatalf("crew turn inside the retry delay was never observed (status %s)", iss.Status)
				}
				time.Sleep(20 * time.Millisecond)
			}
		})
	}
}

// startTurnRow records a turn for threadID the way the coordinator does (turn row + counters).
func startTurnRow(t *testing.T, f *sharingFixture, threadID string) {
	t.Helper()
	if _, err := f.store.CreateTurn(f.ctx, protocol.TurnRecord{ID: uuid.NewString(), ThreadID: threadID,
		UserMessage: "go", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusRunning}); err != nil {
		t.Fatal(err)
	}
}
