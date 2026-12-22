package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// A cloud thread's files are saved before anything takes its sandbox away (TON-362): the thread
// moves to a device, its project is deleted, or a person ends the sandbox.

const errCodeCloudNotSaved = "cloud_work_not_saved"

// saveBeforeLeavingCloud saves a cloud thread's sandbox before the thread moves to a device: once
// it moved, nothing would look for files that are only in the sandbox. It writes the error and
// returns false when they could not be saved; the thread then stays where it is.
func (s *Server) saveBeforeLeavingCloud(w http.ResponseWriter, r *http.Request, before, after protocol.Thread) bool {
	if s.cloud == nil || !isCloudTargetID(before.TargetID) || isCloudTargetID(after.TargetID) || strings.TrimSpace(before.ParentThreadID) != "" {
		return true
	}
	ctx, cancel := context.WithTimeout(r.Context(), 85*time.Second)
	defer cancel()
	err := s.cloud.SaveThread(ctx, before.ID)
	switch {
	case err == nil:
		return true
	case ctx.Err() != nil:
		writeError(w, http.StatusConflict, errCodeCloudNotSaved, "Saving the sandbox's files is taking a while. The thread is still in the cloud: try again in a minute.")
	default:
		writeError(w, http.StatusConflict, errCodeCloudNotSaved, notSavedMessage(err)+". The thread is still in the cloud: try again, or end the sandbox to delete them.")
	}
	return false
}

func notSavedMessage(err error) string {
	msg := err.Error()
	return strings.ToUpper(msg[:1]) + msg[1:]
}

// saveProjectSandboxes saves the project's cloud sandboxes while its repository can still be pushed
// to. What can't be saved now stays in its sandbox, which goes on without the project.
func (s *Server) saveProjectSandboxes(ctx context.Context, projectID string) {
	if s.cloud == nil {
		return
	}
	rows, err := s.db.ListLiveCloudSandboxes(ctx)
	if err != nil {
		return
	}
	sctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var wg sync.WaitGroup
	for _, row := range rows {
		if row.ProjectID != projectID || row.ThreadID == "" {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.cloud.SaveThread(sctx, row.ThreadID); err != nil {
				log.Printf("cloud: thread %s: save before its project is deleted: %v", row.ThreadID, err)
			}
		}()
	}
	wg.Wait()
}

// noteCloudUse marks a thread's running sandbox as worked in when a request changes something in it.
func (s *Server) noteCloudUse(r *http.Request, ownerThreadID string) {
	if s.cloud == nil || r.Method == http.MethodGet || r.Method == http.MethodHead {
		return
	}
	if row, err := s.db.GetLiveThreadSandbox(r.Context(), ownerThreadID); err == nil && row.State == protocol.CloudSandboxRunning {
		s.cloud.MarkUsed(r.Context(), row.ID)
	}
}

var errBadEndRequest = errors.New("invalid request body")

// endOrDiscardSandbox ends a sandbox after saving its files. {"discard": true} ends it without: the
// person was told they can't be saved.
func (s *Server) endOrDiscardSandbox(ctx context.Context, r *http.Request, id string, actor sandbox.Actor) (db.CloudSandboxRow, error) {
	var in struct {
		Discard bool `json:"discard"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &in); err != nil {
			return db.CloudSandboxRow{}, fmt.Errorf("%w: %v", errBadEndRequest, err)
		}
	}
	if in.Discard {
		return s.cloud.Discard(ctx, id, actor)
	}
	return s.cloud.Kill(ctx, id, actor, protocol.CloudEndRequest)
}

// savingContext is the context of a sandbox action. Pause and End save files first: a browser or
// proxy that gives up on the request must not stop that halfway (the sandbox's updates arrive over
// the socket).
func savingContext(ctx context.Context, action string) (context.Context, context.CancelFunc) {
	if action == "pause" || action == "kill" {
		return context.WithTimeout(context.WithoutCancel(ctx), 6*time.Minute)
	}
	return context.WithCancel(ctx)
}

// cloudActionError is the code and message of a refused sandbox action.
func cloudActionError(err error) (code, msg string) {
	if errors.Is(err, sandbox.ErrNotSaved) {
		return errCodeCloudNotSaved, notSavedMessage(err) + "."
	}
	return "cloud_action_failed", err.Error()
}

// stateOnly strips what a thread viewer who is not the owner may not see.
func stateOnly(v protocol.CloudSandbox) protocol.CloudSandbox {
	return protocol.CloudSandbox{ID: v.ID, Kind: v.Kind, ThreadID: v.ThreadID, Thread: v.Thread, State: v.State, Display: v.Display,
		Busy: v.Busy, StartedFrom: v.StartedFrom, ProviderLabel: v.ProviderLabel, ServiceName: v.ServiceName, Size: v.Size,
		RequestID: v.RequestID, Unavailable: v.Unavailable, RequestedAt: v.RequestedAt, StartedAt: v.StartedAt, EndedAt: v.EndedAt,
		EndReason: v.EndReason, ExpiresAt: v.ExpiresAt, PausedAt: v.PausedAt, FilesState: v.FilesState, FilesError: v.FilesError,
		SaveState: v.SaveState, SaveError: v.SaveError, SavedAt: v.SavedAt, Unsaved: v.Unsaved, KeptUntil: v.KeptUntil}
}

// threadGitContextFor is threadGitContext for a request that changes the checkout.
func (s *Server) threadGitContextFor(r *http.Request, threadID string) (protocol.Thread, protocol.ExecutionTarget, target.GitTarget, string, error) {
	s.noteCloudUse(r, threadID)
	return s.threadGitContext(r.Context(), threadID)
}
