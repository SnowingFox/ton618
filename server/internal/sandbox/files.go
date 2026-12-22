package sandbox

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// FilesRestorer puts a thread's project and earlier saved files into its sandbox, through the same
// steps as a turn start (TON-362). It is a no-op when a turn did it first.
type FilesRestorer interface {
	RestoreFiles(ctx context.Context, st *Started, actorUserID string) error
}

// ErrFilesNotRestored: the sandbox runs, but the project's files are not in it.
var ErrFilesNotRestored = errors.New("couldn't restore files")

// ErrFilesRestoring: they are still on their way.
var ErrFilesRestoring = errors.New("restoring files")

const restoreTimeout = 20 * time.Minute

// SetFilesRestorer wires the restorer (nil: sandboxes start as they are).
func (s *Service) SetFilesRestorer(r FilesRestorer) {
	s.mu.Lock()
	s.restorer = r
	s.mu.Unlock()
}

func (s *Service) filesRestorer() FilesRestorer {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.restorer
}

// SetFiles records the state of the sandbox's files: checkout is the project's directory in it
// (ready), detail why they are missing. A sandbox whose files are ready stays ready: a later turn
// that fails to update them must not lock people out of the ones it has.
func (s *Service) SetFiles(ctx context.Context, id, state, checkout, detail string) {
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil || r.State.Terminal() {
		return
	}
	if state != protocol.CloudFilesReady && r.FilesState == protocol.CloudFilesReady {
		return
	}
	if r.FilesState == state && r.FilesError == detail && (state != protocol.CloudFilesReady || r.CheckoutPath == checkout) {
		return
	}
	patch := db.CloudSandboxPatch{FilesState: &state, FilesError: &detail}
	var ev *db.CloudEventRow
	switch state {
	case protocol.CloudFilesReady:
		patch.CheckoutPath = &checkout
		if r.FilesState != protocol.CloudFilesReady {
			ev = &db.CloudEventRow{Type: protocol.CloudEventFilesRestored}
			if detail != "" {
				ev.Data = map[string]any{"detail": detail}
			}
		}
	case protocol.CloudFilesFailed:
		ev = &db.CloudEventRow{Type: protocol.CloudEventRestoreFailed, Data: map[string]any{"error": detail}}
	}
	if _, err := s.forceTransition(ctx, id, "", patch, ev); err != nil {
		s.logSandbox(r, "record files %s: %v", state, err)
	}
}

func (s *Service) isRestoring(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.restoring[id]
}

// EnsureFiles starts restoring a running sandbox's files in the background when they are not there
// yet, and returns the row as it is now. Calls for one sandbox share one restore, and a restore
// waits for a turn that is setting the same sandbox up.
func (s *Service) EnsureFiles(ctx context.Context, st *Started, actorUserID string) db.CloudSandboxRow {
	r := st.Row
	if r.State != protocol.CloudSandboxRunning || r.FilesState == protocol.CloudFilesReady || r.Kind != string(protocol.CloudSandboxKindThread) || r.ThreadID == "" {
		return r
	}
	refresh := func() db.CloudSandboxRow {
		if fresh, err := s.db.GetCloudSandbox(ctx, r.ID); err == nil {
			return fresh
		}
		return r
	}
	s.mu.Lock()
	restorer := s.restorer
	if restorer == nil || s.loopsStopped || s.restoring[r.ID] {
		s.mu.Unlock()
		if restorer == nil {
			s.SetFiles(ctx, r.ID, protocol.CloudFilesReady, "", "")
		}
		return refresh()
	}
	if s.serverWS == "" {
		s.mu.Unlock()
		s.SetFiles(ctx, r.ID, protocol.CloudFilesReady, "", "sandboxes can't reach this server, so nothing was restored")
		return refresh()
	}
	s.restoring[r.ID] = true
	loopCtx := s.loopCtx
	s.wg.Add(1)
	s.mu.Unlock()
	s.SetFiles(ctx, r.ID, protocol.CloudFilesRestoring, "", "")
	go func() {
		defer s.wg.Done()
		defer func() {
			s.mu.Lock()
			delete(s.restoring, r.ID)
			s.mu.Unlock()
		}()
		rctx, cancel := context.WithTimeout(loopCtx, restoreTimeout)
		defer cancel()
		if err := restorer.RestoreFiles(rctx, st, actorUserID); err != nil && loopCtx.Err() == nil {
			s.logSandbox(r, "restore files: %v", err)
			s.SetFiles(context.WithoutCancel(rctx), r.ID, protocol.CloudFilesFailed, "", err.Error())
		}
	}()
	return refresh()
}

// EnsureFilesFor is EnsureFiles for a stored running sandbox (a shell or desktop on a sandbox this
// call did not start).
func (s *Service) EnsureFilesFor(ctx context.Context, r db.CloudSandboxRow, actorUserID string) db.CloudSandboxRow {
	return s.EnsureFiles(ctx, &Started{Row: r, Conn: s.conn(r), NodeID: NodeIDFor(r.ID), Reused: true}, actorUserID)
}

// WaitFiles waits until the sandbox's files are there. It returns ErrFilesNotRestored with the
// reason when the restore failed, and ErrFilesRestoring when ctx ended first.
func (s *Service) WaitFiles(ctx context.Context, id string) (db.CloudSandboxRow, error) {
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	for {
		r, err := s.db.GetCloudSandbox(ctx, id)
		if ctx.Err() != nil {
			return r, ErrFilesRestoring
		}
		if err != nil {
			return r, err
		}
		if r.State != protocol.CloudSandboxRunning {
			return r, errors.Join(db.ErrConflict, errors.New("the sandbox is "+string(r.State)))
		}
		switch r.FilesState {
		case protocol.CloudFilesReady:
			return r, nil
		case protocol.CloudFilesFailed:
			return r, &FilesError{Reason: r.FilesError}
		}
		select {
		case <-ctx.Done():
			return r, ErrFilesRestoring
		case <-t.C:
		}
	}
}

// FilesError is ErrFilesNotRestored with its reason, ready to show.
type FilesError struct{ Reason string }

func (e *FilesError) Error() string {
	switch {
	case e.Reason == "":
		return "Couldn't restore files"
	case strings.HasPrefix(e.Reason, "Couldn't"):
		return e.Reason
	}
	return "Couldn't restore files: " + e.Reason
}
func (e *FilesError) Unwrap() error { return ErrFilesNotRestored }
