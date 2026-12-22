package api

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// A shell or a desktop opens on a sandbox only once the thread's files are in it (TON-362).

// cloudFilesForShell waits for the sandbox's files, telling the terminal. ok is false when it
// already closed the socket with the reason. Opening the shell again after a failure tries again.
func (s *Server) cloudFilesForShell(ctx context.Context, sc *shellWSConn, row db.CloudSandboxRow, userID string) (db.CloudSandboxRow, bool) {
	if row = s.cloud.EnsureFilesFor(ctx, row, userID); row.FilesState != protocol.CloudFilesReady {
		_ = sc.writeJSON(shellControlMsg{Type: "status", Stage: "restoring", Message: "Restoring files"})
		ready, err := s.cloud.WaitFiles(ctx, row.ID)
		if err != nil {
			if ctx.Err() == nil {
				_ = sc.writeJSON(shellControlMsg{Type: "error", Code: "files_not_restored", Message: err.Error()})
				sc.writeClose(websocket.CloseNormalClosure, "files not restored")
			}
			return row, false
		}
		row = ready
	}
	s.cloud.MarkUsed(ctx, row.ID)
	return row, true
}

// noteShellClosed marks what was typed until now as not saved yet.
func (s *Server) noteShellClosed(sandboxID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s.cloud.MarkUsed(ctx, sandboxID)
}

// shellCwdIn is where a shell opens: the project instead of the bare workspace.
func shellCwdIn(row db.CloudSandboxRow, cwd string) string {
	if cwd == "/workspace" && row.CheckoutPath != "" {
		return row.CheckoutPath
	}
	return cwd
}

// missingFilesNotice is said where the person looks for the files: "web has no git remote (its
// folder is on ...)". Empty when nothing is missing.
func missingFilesNotice(row db.CloudSandboxRow) []byte {
	if row.FilesError == "" {
		return nil
	}
	return []byte("\x1b[2m" + strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, row.FilesError) + "\x1b[0m\r\n")
}

// sanitizeShellCwd cleans a requested cwd (default "/workspace", must be absolute and clean).
func sanitizeShellCwd(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "/workspace"
	}
	if strings.ContainsAny(raw, "\x00\r\n") || !strings.HasPrefix(raw, "/") {
		return "/workspace"
	}
	return path.Clean(raw)
}

// cloudFilesForDesktop wakes a paused sandbox and waits for its files before the desktop opens on it
// (TON-362). While they are still on their way it answers 409 files_restoring, and the client asks
// again once the sandbox's filesState moved on; 409 files_not_restored carries the reason.
func (s *Server) cloudFilesForDesktop(w http.ResponseWriter, r *http.Request, row *db.CloudSandboxRow, userID string) bool {
	switch row.State {
	case protocol.CloudSandboxPaused, protocol.CloudSandboxPausing:
		woke, err := s.cloud.ResumeForInteractive(r.Context(), row.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: userID})
		if err != nil {
			writeError(w, http.StatusBadGateway, "desktop_start_failed", err.Error())
			return false
		}
		*row = woke
	case protocol.CloudSandboxRunning:
		*row = s.cloud.EnsureFilesFor(r.Context(), *row, userID)
	default:
		return true // EnsureDesktop says what state it is in
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	ready, err := s.cloud.WaitFiles(ctx, row.ID)
	switch {
	case err == nil:
		*row = ready
		s.cloud.MarkUsed(r.Context(), row.ID)
		return true
	case errors.Is(err, sandbox.ErrFilesRestoring):
		writeError(w, http.StatusConflict, "files_restoring", "Restoring files")
	case errors.Is(err, sandbox.ErrFilesNotRestored):
		writeError(w, http.StatusConflict, "files_not_restored", err.Error())
	default:
		writeError(w, http.StatusConflict, "sandbox_not_running", err.Error())
	}
	return false
}
