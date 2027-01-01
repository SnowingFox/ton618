package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// errPersonEndsIt: the work in a sandbox can't be saved first, and only a person in the app may delete it.
var errPersonEndsIt = errors.New("only a person can end a sandbox with work that isn't saved")

// endSandboxOnRequest ends a sandbox for the person who asked. The body is what they decided about. When its
// work can't be saved, the sandbox is paused instead, and the error (sandbox.KeptError) tells them why and until when.
func (s *Server) endSandboxOnRequest(r *http.Request, id string, actor sandbox.Actor) (db.CloudSandboxRow, error) {
	var seen protocol.CloudEndSeen // a body that can't be read decides about nothing
	_ = decodeJSON(r, &seen)
	inApp := decidesInApp(r)
	decided := sandbox.Seen{Disk: seenDisk(id, seen.CloudDiskUse), NoSave: seen.NoSave && inApp}
	out, err := s.cloud.Kill(r.Context(), id, decided, actor, protocol.CloudEndRequest)
	if seen.NoSave && !inApp && endsUnsavedWork(decided, err) {
		return out, errPersonEndsIt
	}
	var kept *sandbox.KeptError
	if err == nil {
		s.flushSandboxShellSessions(id, "sandbox_ended")
	} else if errors.As(err, &kept) && out.State == protocol.CloudSandboxPaused {
		s.flushSandboxShellSessions(id, "paused")
	}
	return out, err
}

// seenDisk is what somebody saw of the sandbox that the address names.
func seenDisk(id string, seen protocol.CloudDiskUse) db.CloudDiskUse {
	seen.ID = id
	return db.CloudDiskUse(seen)
}

// writeDisksInUse answers a request that would delete work the person has not decided about: 409 with the exact
// sandboxes, their use counts and what is not saved. The same request with these in it is their decision (TON-362).
func writeDisksInUse(w http.ResponseWriter, message string, disks []db.CloudDiskUse) {
	list := make([]protocol.CloudDiskUse, 0, len(disks))
	for _, d := range disks {
		list = append(list, protocol.CloudDiskUse(d))
	}
	writeJSON(w, http.StatusConflict, map[string]any{"code": "sandbox_has_work", "error": message, "message": message, "details": map[string]any{"disks": list}})
}

// writeCloudActionError answers a pause, wake, extension or end that did not work. names: the caller may read what is in the
// sandbox. The reason of a failed save can name files.
func writeCloudActionError(w http.ResponseWriter, err error, names bool) {
	var used *sandbox.DisksInUseError
	if errors.As(err, &used) {
		writeDisksInUse(w, "The sandbox has changed since you looked. Look at it again before you end it", used.Disks)
		return
	}
	status := http.StatusConflict
	var ge *sandbox.GateError
	var kept *sandbox.KeptError
	isKept := errors.As(err, &kept) // also when it was kept because it can't be woken
	if !isKept && errors.As(err, &ge) && (ge.Code == protocol.CloudErrUnavailable || ge.Code == protocol.CloudErrFull) {
		status = http.StatusServiceUnavailable
	}
	writeError(w, status, "cloud_action_failed", cloudActionProblem(err, names))
}

// cloudActionProblem is the text of such an error for a caller. names: they may read what is unsaved in the sandbox, and why.
func cloudActionProblem(err error, names bool) string {
	var kept *sandbox.KeptError
	if errors.As(err, &kept) && !names {
		return "Not everything in it is saved. " + kept.How
	}
	return err.Error()
}

// confirmedDisks reads ?disks=<sandbox id>:<use>:<failure>,… of a deletion.
func confirmedDisks(r *http.Request) []db.CloudDiskUse {
	var out []db.CloudDiskUse
	for _, part := range strings.Split(r.URL.Query().Get("disks"), ",") {
		var d db.CloudDiskUse
		f := strings.Split(strings.TrimSpace(part), ":")
		if len(f) != 3 {
			continue
		}
		use, uerr := strconv.ParseInt(f[1], 10, 64)
		failure, ferr := strconv.ParseInt(f[2], 10, 64)
		if d = (db.CloudDiskUse{ID: f[0], Use: use, Failure: failure}); uerr == nil && ferr == nil {
			out = append(out, d)
		}
	}
	return out
}

// deleteThreadAndSandboxes deletes a thread or a captain with everything that goes with it, and then stops what still runs
// there. A refused deletion changes nothing. It has answered the request when it returns false. undelivered
// counts the messages that waited in its crew.
func (s *Server) deleteThreadAndSandboxes(w http.ResponseWriter, r *http.Request, th protocol.Thread, missing string) (undelivered int, ok bool) {
	if !s.mayDeleteThread(w, r, th, missing) {
		return 0, false
	}
	var gone db.ThreadDeletion
	mayStill := func(ctx context.Context, p auth.Principal) (bool, error) {
		now, err := s.db.GetThread(ctx, th.ID)
		if errors.Is(err, db.ErrNotFound) {
			return false, nil
		}
		return err == nil && s.canDeleteThread(p, now), err
	}
	problem, err := s.deleteAfterSaving(r, mayStill, func(proofs []db.CloudSaveProof) (err error) {
		gone, err = s.db.DeleteThreadTree(r.Context(), th.ID, confirmedDisks(r), proofs...)
		return err
	})
	var used *db.CloudDisksInUse
	if s.refusedForSharedWork(w, r, problem, err) {
		return 0, false
	} else if errors.As(err, &used) {
		writeDisksInUse(w, "Its cloud sandbox would be deleted too, with all work that isn't pushed. Nothing was deleted", used.Disks)
		return 0, false
	} else if err != nil {
		handleDBError(w, err, missing)
		return 0, false
	}
	return s.afterThreadDeletion(context.WithoutCancel(r.Context()), th, gone), true // it is deleted, whether or not somebody waits for the answer
}

// afterThreadDeletion tells everybody that th is deleted, and stops and cleans up what it left. undelivered: see
// deleteThreadAndSandboxes.
func (s *Server) afterThreadDeletion(ctx context.Context, th protocol.Thread, gone db.ThreadDeletion) (undelivered int) {
	// What runs now is taken before anybody hears of it: a crew thread can be restored and run again at once.
	var running []turn.RunningTurn
	if s.coordinator != nil {
		running = s.coordinator.RunningTurns(slices.Concat(gone.Threads, crewIDs(gone.Crew), gone.CrewSides))
	}
	if ev := (protocol.WorkspaceEvent{WorkspaceID: th.WorkspaceID, Type: "thread.deleted", ThreadID: th.ID}); s.realtimeHub != nil && ev.ScopeToThread(th) {
		s.realtimeHub.BroadcastWorkspaceEvent(ev)
	}
	for _, c := range gone.Crew { // a captain's crew would otherwise fall into the owner's thread list
		undelivered += s.settleArchived(ctx, c.ID)
		s.broadcastThreadUpdated(c)
	}
	for _, id := range gone.Connectors {
		s.reloadConnector(id)
	}
	s.cleanupOrphanDriveBlobs(ctx, gone.DriveBlobKeys)
	go s.cloud.CopiesDeleted(ctx)
	// The person doesn't wait for the turns: an agent can take seconds to end. A server that stops now cuts the turns itself,
	// nothing goes on in a deleted or an archived thread, the stored permits end the sandboxes, and the idle rule those of
	// the crew.
	go func() {
		for _, id := range gone.Threads {
			s.recheckCloudWSThread(id)
		}
		ended := stopRunning(ctx, running)
		if s.cloud != nil && len(gone.Sandboxes) > 0 {
			s.cloud.EndDeletedThreads(ctx, gone.Sandboxes)
		}
		for _, used := range gone.CrewSandboxes {
			if ended { // else something may still work in one of them, and the idle rule looks later
				s.cloud.RestUnused(ctx, used)
			}
		}
	}()
	return undelivered
}

func crewIDs(crew []protocol.Thread) []string {
	ids := make([]string, len(crew))
	for i, c := range crew {
		ids[i] = c.ID
	}
	return ids
}

// stopRunning ends these turns with their background work, and says whether all have ended. All at once: an agent that
// doesn't end when asked is killed only after target.DefaultGracePeriod.
func stopRunning(ctx context.Context, running []turn.RunningTurn) bool {
	var left atomic.Int32
	var wg sync.WaitGroup
	slots := make(chan struct{}, 16)
	for _, t := range running {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			if err := t.StopAll(ctx); err != nil && !errors.Is(err, turn.ErrNoActiveTurn) {
				log.Printf("thread %s: stop what runs there after its deletion: %s", t.ThreadID, errkind.Of(err))
			}
			idle, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			if t.Wait(idle) != nil {
				left.Add(1)
			}
		})
	}
	wg.Wait()
	return left.Load() == 0
}
