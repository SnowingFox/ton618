package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

type driveRetireGateKey struct {
	srv      *Server
	threadID string
}

// serverDriveRetireGates provides per-Server, per-thread mutual exclusion when s.coordinator is
// nil (e.g. API tests wiring only sandbox.Service without a turn.Coordinator), preventing concurrent
// retirements on the same thread without adding fields to router.go (YM-253-1).
var serverDriveRetireGates sync.Map

func threadEffectiveDriveCaptain(t protocol.Thread) string {
	switch {
	case t.IsCaptain:
		return t.ID
	case strings.TrimSpace(t.IntegrationBotID) != "":
		return strings.TrimSpace(t.IntegrationBotID)
	case strings.TrimSpace(t.CaptainID) != "":
		return strings.TrimSpace(t.CaptainID)
	default:
		return ""
	}
}

func driveThreadAuthorLabel(t protocol.Thread) string {
	if code := strings.TrimSpace(t.Code); code != "" {
		return code
	}
	if title := strings.TrimSpace(t.Title); title != "" {
		return title
	}
	return t.ID
}

// acquireThreadDriveRetireLock atomically marks th (or its parent thread, for side threads) as
// retiring so no new turn/rewind can start on th or any of its side threads while Drive mirror
// retirement and the subsequent DB captain/visibility update run, then re-checks active turn /
// live cloud sandbox lease state while holding that exclusion (YM-253-1).
func (s *Server) acquireThreadDriveRetireLock(ctx context.Context, th protocol.Thread) (func(), bool) {
	ownerID := strings.TrimSpace(th.ParentThreadID)
	if ownerID == "" {
		ownerID = strings.TrimSpace(th.ID)
	}
	if ownerID == "" {
		return func() {}, true
	}

	var releaseGate func()
	if s.coordinator != nil {
		rel, ok := s.coordinator.AcquireThreadIdle(ownerID)
		if !ok {
			return nil, false
		}
		releaseGate = rel
	} else {
		key := driveRetireGateKey{srv: s, threadID: ownerID}
		if _, loaded := serverDriveRetireGates.LoadOrStore(key, struct{}{}); loaded {
			return nil, false
		}
		var once sync.Once
		releaseGate = func() {
			once.Do(func() { serverDriveRetireGates.Delete(key) })
		}
	}

	// Re-check active turn / side turn / cloud sandbox lease while holding the exclusion so a turn
	// that started just before AcquireThreadIdle (or holds a live sandbox lease) is caught cleanly.
	if s.hasActiveTurnOrSideTurn(ctx, th) {
		releaseGate()
		return nil, false
	}
	return releaseGate, true
}

// requireRetireThreadDriveMirror acquires a per-thread turn/retirement exclusion lock, verifies the
// thread is idle, and flushes/retires a running cloud sandbox's `/workspace/.drive` mirror before
// changing a thread's captain binding (TON-277, YM-253-1).
//   - Returns a non-nil release func on success; callers MUST `defer release()` so the exclusion
//     stays held until after the Postgres captain-binding update commits.
//   - Returns nil after writing 409 `thread_running` if the thread (or a side thread / sandbox) is
//     busy or already retiring, or 502 `drive_flush_failed` if the flush fails.
func (s *Server) requireRetireThreadDriveMirror(w http.ResponseWriter, ctx context.Context, before protocol.Thread, nextCaptainID string) func() {
	prevCap := threadEffectiveDriveCaptain(before)
	nextCap := strings.TrimSpace(nextCaptainID)
	if prevCap == nextCap {
		return func() {}
	}
	release, ok := s.acquireThreadDriveRetireLock(ctx, before)
	if !ok {
		writeError(w, http.StatusConflict, "thread_running", "wait for the current turn to finish before changing this thread's captain binding")
		return nil
	}
	if err := s.flushAndRetireThreadDriveMirror(ctx, before, nextCaptainID); err != nil {
		release()
		writeError(w, http.StatusBadGateway, "drive_flush_failed", "couldn't flush unsaved Drive files from the running cloud sandbox; local files were preserved, please retry")
		return nil
	}
	return release
}

// flushAndRetireThreadDriveMirror flushes `/workspace/.drive` in a running cloud sandbox to the
// thread's PREVIOUS captain (when permitted) and clears the mirror ONLY after a complete flush.
func (s *Server) flushAndRetireThreadDriveMirror(ctx context.Context, before protocol.Thread, nextCaptainID string) error {
	prevCap := threadEffectiveDriveCaptain(before)
	nextCap := strings.TrimSpace(nextCaptainID)
	if prevCap == nextCap {
		return nil
	}
	if s.drive == nil || s.db == nil || !isCloudTargetID(before.TargetID) {
		return nil
	}
	tgtCfg, err := s.db.GetTarget(ctx, before.TargetID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil
		}
		return err
	}
	if left, err := s.leavesSharedSandbox(ctx, before); err != nil || left {
		return err
	}
	_, execTarget, err := s.cloudExecTarget(withServerWork(ctx), tgtCfg, before.ID)
	if err != nil {
		if errors.Is(err, errSandboxNotRunning) {
			return nil
		}
		return err
	}
	if execTarget == nil {
		return nil
	}
	flushCap := ""
	if prevCap != "" {
		prevBot, bErr := s.db.GetThread(ctx, prevCap)
		if bErr != nil && !errors.Is(bErr, db.ErrNotFound) {
			return bErr
		}
		if bErr == nil && prevBot.IsCaptain && drive.CanShareCaptainDrive(before, prevBot) {
			flushCap = prevCap
		}
	}
	driveDir := s.resolveLiveCloudDriveDir(ctx, execTarget, before)
	flushCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := s.drive.RetireSandboxDrive(flushCtx, execTarget, driveDir, before.WorkspaceID, flushCap, before.ID, driveThreadAuthorLabel(before)); err != nil {
		log.Printf("drive: retire sandbox mirror for thread %s (prev=%s next=%s): %s", before.ID, prevCap, nextCap, errkind.Of(err))
		return err
	}
	return nil
}

// acquireDisallowedCrewDriveLocks acquires per-thread turn/retirement exclusion locks (in sorted
// thread-ID order) for every cloud crew/integration thread that will lose Drive sharing access once
// afterCap's tightened visibility/editors commit (YM-253-1, YM-253-2). If any affected cloud crew
// thread currently has an active turn, all acquired locks are released and 409 `crew_turn_active`
// is written so active crew work is never raced or lost.
func (s *Server) acquireDisallowedCrewDriveLocks(w http.ResponseWriter, ctx context.Context, afterCap protocol.Thread) (func(), []protocol.Thread, bool) {
	if s.drive == nil || s.db == nil || !afterCap.IsCaptain || afterCap.Visibility != "private" {
		return func() {}, nil, true
	}
	bound := s.listCaptainBoundThreads(ctx, afterCap.WorkspaceID, afterCap.ID)
	affected := make([]protocol.Thread, 0, len(bound))
	for _, crew := range bound {
		if !isCloudTargetID(crew.TargetID) || drive.CanShareCaptainDrive(crew, afterCap) {
			continue
		}
		affected = append(affected, crew)
	}
	if len(affected) == 0 {
		return func() {}, nil, true
	}
	sort.Slice(affected, func(i, j int) bool { return affected[i].ID < affected[j].ID })

	releases := make([]func(), 0, len(affected))
	releaseAll := func() {
		for i := len(releases) - 1; i >= 0; i-- {
			releases[i]()
		}
	}
	for _, crew := range affected {
		rel, ok := s.acquireThreadDriveRetireLock(ctx, crew)
		if !ok {
			releaseAll()
			writeError(w, http.StatusConflict, "crew_turn_active", "wait for active crew turns to finish before restricting this captain's sharing")
			return nil, nil, false
		}
		releases = append(releases, rel)
	}
	var once sync.Once
	return func() { once.Do(releaseAll) }, affected, true
}

// retireDisallowedCrewDriveMirrors retires `/workspace/.drive` on running cloud crew/integration
// sandboxes listed in affected (whose exclusion locks are held by the caller, TON-274, YM-253-2).
// Previously allowed sandboxes flush unsaved local work to afterCap before clearing; if flushing
// fails, ClearDisallowedSandboxDrive moves unsaved local files into a sibling `.drive-unsaved-*`
// quarantine directory before purging clean mirrored private Drive files and `.ton618-sync.json`.
func (s *Server) retireDisallowedCrewDriveMirrors(ctx context.Context, beforeCap, afterCap protocol.Thread, affected []protocol.Thread) {
	if s.drive == nil || s.db == nil || len(affected) == 0 {
		return
	}
	for _, crew := range affected {
		s.retireOneDisallowedCrewDriveMirror(ctx, beforeCap, afterCap, crew)
	}
}

func (s *Server) retireOneDisallowedCrewDriveMirror(ctx context.Context, beforeCap, afterCap, crew protocol.Thread) {
	retireCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()

	tgtCfg, err := s.db.GetTarget(retireCtx, crew.TargetID)
	if err != nil {
		if !errors.Is(err, db.ErrNotFound) {
			log.Printf("drive: visibility tighten lookup target for crew %s: %s", crew.ID, errkind.Of(err))
		}
		return
	}
	_, execTarget, err := s.cloudExecTarget(withServerWork(retireCtx), tgtCfg, crew.ID)
	if err != nil {
		if !errors.Is(err, errSandboxNotRunning) {
			log.Printf("drive: visibility tighten exec target for crew %s: %s", crew.ID, errkind.Of(err))
		}
		return
	}
	if execTarget == nil {
		return
	}
	driveDir := s.resolveLiveCloudDriveDir(retireCtx, execTarget, crew)
	if drive.CanShareCaptainDrive(crew, beforeCap) {
		if err := s.drive.RetireSandboxDrive(retireCtx, execTarget, driveDir, crew.WorkspaceID, afterCap.ID, crew.ID, driveThreadAuthorLabel(crew)); err == nil {
			return
		} else {
			log.Printf("drive: visibility tighten flush+retire crew %s (captain %s) failed, quarantining unsaved files and purging mirror: %s", crew.ID, afterCap.ID, errkind.Of(err))
		}
	}
	if _, err := s.drive.ClearDisallowedSandboxDrive(retireCtx, execTarget, driveDir, true); err != nil {
		log.Printf("drive: visibility tighten quarantine+purge crew %s (captain %s): %s", crew.ID, afterCap.ID, errkind.Of(err))
	}
}

func (s *Server) listCaptainBoundThreads(ctx context.Context, workspaceID, captainID string) []protocol.Thread {
	const pageSize = 500
	seen := make(map[string]struct{})
	var out []protocol.Thread
	collect := func(filter db.ThreadFilter) {
		for offset := 0; ; offset += pageSize {
			f := filter
			f.WorkspaceID = workspaceID
			f.AllVisibility = true
			f.IncludeArchived = true
			f.Limit = pageSize
			f.Offset = offset
			batch, err := s.db.ListThreads(ctx, f)
			if err != nil {
				log.Printf("drive: list threads bound to captain %s: %s", captainID, errkind.Of(err))
				return
			}
			for _, th := range batch {
				if _, ok := seen[th.ID]; ok {
					continue
				}
				seen[th.ID] = struct{}{}
				out = append(out, th)
			}
			if len(batch) < pageSize {
				return
			}
		}
	}
	collect(db.ThreadFilter{CaptainID: captainID})
	collect(db.ThreadFilter{IntegrationBotID: captainID})
	return out
}

func (s *Server) resolveLiveCloudDriveDir(ctx context.Context, execTarget target.ExecutionTarget, t protocol.Thread) string {
	qRoot := target.ShellQuote(protocol.MachineWorkspaceRoot)
	cwdHint := strings.TrimSpace(t.WorktreePath)
	if cwdHint == "" {
		cwdHint = strings.TrimSpace(t.Cwd)
	}
	qCwd := target.ShellQuote(cwdHint)
	script := `if [ -d ` + qRoot + ` ] && [ -w ` + qRoot + ` ]; then cd ` + qRoot + ` && pwd -P; elif [ -n ` + qCwd + ` ] && [ -d ` + qCwd + ` ]; then cd ` + qCwd + ` && pwd -P; else cd "$HOME" && pwd -P; fi`
	res, err := execTarget.ExecOnce(ctx, target.ExecRequest{
		Command: script,
		Shell:   true,
		Timeout: 10 * time.Second,
	})
	root := protocol.MachineWorkspaceRoot
	if err == nil && res != nil && res.ExitCode == 0 {
		if out := strings.TrimSpace(res.Stdout); out != "" {
			root = out
		}
	}
	return path.Join(root, drive.SandboxDriveDirName)
}
