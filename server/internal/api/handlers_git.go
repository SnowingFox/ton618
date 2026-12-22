package api

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// errNodeOffline means the node hosting a target is not connected. It is never papered over
// by running the command somewhere else.
var errNodeOffline = node.ErrNodeUnavailable

// execTargetFor resolves a persisted target to its live ExecutionTarget on its own node.
func (s *Server) execTargetFor(ctx context.Context, targetID string) (protocol.ExecutionTarget, target.ExecutionTarget, error) {
	if strings.TrimSpace(targetID) == "" {
		targetID = db.DefaultLocalTargetID
	}
	tgtCfg, err := s.db.GetTarget(ctx, targetID)
	if err != nil {
		return protocol.ExecutionTarget{}, nil, err
	}
	if tgtCfg.MachineID != "" && s.machineAsleep(ctx, tgtCfg.ID) {
		return tgtCfg, nil, errMachineAsleep
	}
	if tgtCfg.Kind == protocol.TargetKindCloud {
		// The workspace cloud target has no node of its own: callers that know the thread use
		// execTargetForThread (its live sandbox).
		threadID, _ := ctx.Value(cloudThreadKey{}).(string)
		return s.cloudExecTarget(ctx, tgtCfg, threadID)
	}
	rt, err := node.ResolveTargetNode(s.nodeLookup(), tgtCfg)
	if err != nil {
		return tgtCfg, nil, err
	}
	execTarget, err := rt.Target(tgtCfg)
	if err != nil {
		return tgtCfg, nil, err
	}
	return tgtCfg, execTarget, nil
}

// writeTargetResolveError maps execTargetFor errors to HTTP responses.
func writeTargetResolveError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "target not found")
	case errors.Is(err, errMachineAsleep):
		writeMachineAsleep(w)
	case errors.Is(err, errSandboxNotRunning):
		writeSandboxNotRunning(w)
	case errors.Is(err, errNodeOffline):
		writeError(w, http.StatusServiceUnavailable, "node_unavailable", err.Error())
	default:
		writeError(w, http.StatusBadRequest, "target_error", err.Error())
	}
}

// writeGitError maps GitOps errors to HTTP responses, keeping git's own message.
func writeGitError(w http.ResponseWriter, err error) {
	var ge *target.GitError
	switch {
	case errors.Is(err, target.ErrNotGitRepo):
		writeError(w, http.StatusUnprocessableEntity, "not_git_repo", "not a git repository (plain folders have no branches or worktrees)")
	case errors.Is(err, target.ErrInvalidBranch):
		writeError(w, http.StatusBadRequest, "invalid_branch", err.Error())
	case errors.Is(err, target.ErrBranchExists):
		writeError(w, http.StatusConflict, "branch_exists", err.Error())
	case errors.Is(err, target.ErrWorktreeNotFound):
		writeError(w, http.StatusNotFound, "worktree_not_found", err.Error())
	case errors.Is(err, target.ErrMainWorktree):
		writeError(w, http.StatusConflict, "main_worktree", err.Error())
	case errors.As(err, &ge):
		writeError(w, http.StatusConflict, "git_failed", ge.Error())
	case errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusGatewayTimeout, "git_timeout", "git command timed out on the target")
	default:
		writeError(w, http.StatusBadGateway, "git_failed", err.Error())
	}
}

// targetGitContext resolves {id} + cwd (query or JSON body) into a git-capable target.
func (s *Server) targetGitContext(w http.ResponseWriter, r *http.Request, cwd string) (protocol.ExecutionTarget, target.GitTarget, string, bool) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	tgtCfg, execTarget, err := s.execTargetFor(s.withCloudThread(r), id)
	if err != nil {
		writeTargetResolveError(w, err)
		return tgtCfg, nil, "", false
	}
	// Targets belong to a workspace: never run git (status, diff, branch delete…) on another
	// workspace's target.
	if ws := s.callerWorkspaceID(r); ws != "" && tgtCfg.WorkspaceID != "" && tgtCfg.WorkspaceID != ws {
		writeError(w, http.StatusNotFound, "not_found", "target not found")
		return tgtCfg, nil, "", false
	}
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		cwd = strings.TrimSpace(tgtCfg.DefaultCwd)
	}
	if cwd == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "cwd is required")
		return tgtCfg, nil, "", false
	}
	return tgtCfg, target.Git(execTarget), cwd, true
}

func (s *Server) handleGetTargetHead(w http.ResponseWriter, r *http.Request) {
	_, gt, cwd, ok := s.targetGitContext(w, r, r.URL.Query().Get("cwd"))
	if !ok {
		return
	}
	head, err := gt.GitHead(r.Context(), cwd)
	if err != nil {
		writeGitError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, head)
}

func (s *Server) handleListTargetWorktrees(w http.ResponseWriter, r *http.Request) {
	_, gt, cwd, ok := s.targetGitContext(w, r, r.URL.Query().Get("cwd"))
	if !ok {
		return
	}
	list, err := gt.ListWorktrees(r.Context(), cwd)
	if err != nil {
		writeGitError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateTargetBranch(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Cwd  string `json:"cwd"`
		Name string `json:"name"`
		Base string `json:"base"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	tgtCfg, gt, cwd, ok := s.targetGitContext(w, r, in.Cwd)
	if !ok {
		return
	}
	name := strings.TrimSpace(in.Name)
	if err := gt.CreateBranch(r.Context(), cwd, name, strings.TrimSpace(in.Base)); err != nil {
		writeGitError(w, err)
		return
	}
	head, err := gt.GitHead(r.Context(), cwd)
	if err != nil {
		writeGitError(w, err)
		return
	}
	s.broadcastGitChanged(tgtCfg.WorkspaceID, tgtCfg.ID, cwd, head, nil)
	writeJSON(w, http.StatusCreated, head)
}

// handleDeleteTargetBranch deletes a local branch (`git branch -d`, `-D` with force) in the
// repository containing cwd. It refuses a branch that is checked out in the main checkout or in
// a linked worktree (remove that worktree first) and reports an unmerged branch as
// branch_not_merged so the client can offer force.
func (s *Server) handleDeleteTargetBranch(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Cwd   string `json:"cwd"`
		Name  string `json:"name"`
		Force bool   `json:"force"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(in.Cwd) == "" {
		in.Cwd = r.URL.Query().Get("cwd")
	}
	if strings.TrimSpace(in.Name) == "" {
		in.Name = r.URL.Query().Get("name")
	}
	tgtCfg, gt, cwd, ok := s.targetGitContext(w, r, in.Cwd)
	if !ok {
		return
	}
	name := strings.TrimSpace(in.Name)
	if err := target.ValidateBranchName(name); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_branch", "invalid branch name")
		return
	}
	base := cwd
	if wtList, err := gt.ListWorktrees(r.Context(), cwd); err == nil && wtList != nil && wtList.IsRepo {
		if wtList.MainWorktree != "" {
			base = wtList.MainWorktree
		}
		for _, item := range wtList.Worktrees {
			if item.Branch != name {
				continue
			}
			if item.IsMain {
				writeError(w, http.StatusConflict, "branch_checked_out", "the main checkout is on this branch; switch it to another branch first")
			} else {
				writeError(w, http.StatusConflict, "branch_checked_out", "a worktree is on this branch ("+item.Path+"); remove the worktree first")
			}
			return
		}
	}
	if err := gt.DeleteBranch(r.Context(), base, name, in.Force); err != nil {
		var ge *target.GitError
		if errors.As(err, &ge) && strings.Contains(ge.Stderr, "not fully merged") {
			writeError(w, http.StatusConflict, "branch_not_merged", "the branch has commits that are not merged; delete it with force to discard them")
			return
		}
		writeGitError(w, err)
		return
	}
	s.broadcastGitChanged(tgtCfg.WorkspaceID, tgtCfg.ID, cwd, nil, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleCreateTargetWorktree(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Cwd       string `json:"cwd"`
		Branch    string `json:"branch"`
		Base      string `json:"base"`
		NewBranch bool   `json:"newBranch"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(in.Cwd) == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "cwd is required")
		return
	}
	tgtCfg, gt, cwd, ok := s.targetGitContext(w, r, in.Cwd)
	if !ok {
		return
	}
	wt, created, err := gt.CreateWorktree(r.Context(), cwd, strings.TrimSpace(in.Branch), strings.TrimSpace(in.Base), in.NewBranch)
	if err != nil {
		writeGitError(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
		if base := strings.TrimSpace(in.Base); base != "" {
			recordStackParent(r.Context(), gt, wt.Path, strings.TrimSpace(in.Branch), base)
		}
		s.broadcastGitChanged(tgtCfg.WorkspaceID, tgtCfg.ID, cwd, nil, nil)
	}
	writeJSON(w, status, wt)
}

// recordStackParent records base as the stacked-diff parent of branch (git config
// branch.<branch>.ton-parent) when base names a local or origin branch other than trunk. Errors are ignored:
// the worktree is usable without the metadata.
func recordStackParent(ctx context.Context, gt target.GitTarget, cwd, branch, base string) {
	sg, ok := gt.(interface {
		BranchExists(ctx context.Context, cwd, name string) (bool, error)
		SetBranchParent(ctx context.Context, cwd, branch, parent string) error
		RemoteBranchExists(ctx context.Context, cwd, name string) (bool, error)
	})
	if !ok {
		return
	}
	parent := target.NormalizeParentBranch(base)
	if parent == "" || parent == branch || target.IsTrunkBranchName(parent) {
		return // a branch made from trunk is not a stacked layer
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	local, _ := sg.BranchExists(ctx, cwd, parent)
	if !local {
		if remote, _ := sg.RemoteBranchExists(ctx, cwd, parent); !remote {
			return
		}
	}
	_ = sg.SetBranchParent(ctx, cwd, branch, parent)
}

func (s *Server) handleRemoveTargetWorktree(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Cwd          string `json:"cwd"`
		Path         string `json:"path"`
		Force        bool   `json:"force"`
		DeleteBranch bool   `json:"deleteBranch"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(in.Cwd) == "" {
		in.Cwd = r.URL.Query().Get("cwd")
	}
	if strings.TrimSpace(in.Path) == "" {
		in.Path = r.URL.Query().Get("path")
	}
	tgtCfg, gt, cwd, ok := s.targetGitContext(w, r, in.Cwd)
	if !ok {
		return
	}
	wtPath := strings.TrimSpace(in.Path)
	if wtPath == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "path is required")
		return
	}
	// Never pull a checkout out from under a running agent.
	if busy := s.threadsRunningIn(r.Context(), tgtCfg.ID, wtPath); len(busy) > 0 && !in.Force {
		writeError(w, http.StatusConflict, "worktree_in_use", "a running thread works in this worktree; stop it first or pass force")
		return
	}

	// Capture the worktree's branch and main checkout before removing it so we can optionally
	// delete the branch and gently fall affected threads back to the main checkout.
	var removedBranch, mainCheckout, mainBranch string
	if wtList, err := gt.ListWorktrees(r.Context(), cwd); err == nil && wtList != nil && wtList.IsRepo {
		mainCheckout = wtList.MainWorktree
		cleanTarget := path.Clean(wtPath)
		for _, item := range wtList.Worktrees {
			if item.IsMain && item.Branch != "" {
				mainBranch = item.Branch
			}
			if path.Clean(item.Path) == cleanTarget {
				removedBranch = item.Branch
			}
		}
	}

	if err := gt.RemoveWorktree(r.Context(), cwd, wtPath, in.Force); err != nil {
		writeGitError(w, err)
		return
	}

	if in.DeleteBranch && removedBranch != "" && removedBranch != mainBranch {
		branchBase := mainCheckout
		if branchBase == "" {
			branchBase = cwd
		}
		_ = gt.DeleteBranch(r.Context(), branchBase, removedBranch, in.Force)
	}

	// Any idle thread that pointed into the deleted worktree falls back to the main checkout
	// instead of keeping a dangling path.
	if mainCheckout != "" && s.db != nil {
		if affectedIDs, err := s.db.ListThreadIDsInDir(r.Context(), tgtCfg.WorkspaceID, tgtCfg.ID, path.Clean(wtPath)); err == nil {
			for _, tid := range affectedIDs {
				thr, getErr := s.db.GetThread(r.Context(), tid)
				if getErr != nil {
					continue
				}
				thr.WorktreePath = ""
				if pathWithin(thr.Cwd, wtPath) {
					thr.Cwd = mainCheckout
				}
				if mainBranch != "" {
					thr.Branch = mainBranch
				}
				if updated, updErr := s.db.UpdateThread(r.Context(), thr); updErr == nil {
					s.broadcastThreadUpdated(updated)
				}
			}
		}
	}

	s.broadcastGitChanged(tgtCfg.WorkspaceID, tgtCfg.ID, cwd, nil, nil)
	w.WriteHeader(http.StatusNoContent)
}

// threadsRunningIn returns ids of threads with an active turn whose effective cwd is inside dir.
func (s *Server) threadsRunningIn(ctx context.Context, targetID, dir string) []string {
	if s.coordinator == nil {
		return nil
	}
	ws := s.workspaceID
	if tgt, err := s.db.GetTarget(ctx, targetID); err == nil && tgt.WorkspaceID != "" {
		ws = tgt.WorkspaceID
	}
	ids, err := s.db.ListThreadIDsInDir(ctx, ws, targetID, path.Clean(strings.TrimSpace(dir)))
	if err != nil {
		return nil
	}
	var out []string
	for _, id := range ids {
		if s.coordinator.IsTurnActive(id) {
			out = append(out, id)
		}
	}
	return out
}

// threadEffectiveCwd mirrors the coordinator: worktree, then thread cwd, then fallback.
func threadEffectiveCwd(t protocol.Thread, fallback string) string {
	if wt := strings.TrimSpace(t.WorktreePath); wt != "" {
		return wt
	}
	if c := strings.TrimSpace(t.Cwd); c != "" {
		return c
	}
	return strings.TrimSpace(fallback)
}

func pathWithin(p, dir string) bool {
	p, dir = strings.TrimSpace(p), strings.TrimSpace(dir)
	if p == "" || dir == "" {
		return false
	}
	p, dir = path.Clean(p), path.Clean(dir)
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

func (s *Server) broadcastGitChanged(workspaceID, targetID, cwd string, head *protocol.GitHeadInfo, threadIDs []string) {
	if s.realtimeHub == nil || workspaceID == "" {
		return
	}
	s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
		WorkspaceID: workspaceID,
		Type:        "git.changed",
		TargetID:    targetID,
		Cwd:         cwd,
		Head:        head,
		ThreadIDs:   threadIDs,
	})
}

func (s *Server) broadcastThreadUpdated(t protocol.Thread) {
	if s.realtimeHub == nil {
		return
	}
	cp := t
	s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
		Type:     "thread.updated",
		ThreadID: t.ID,
		Thread:   &cp,
	})
}

// --- Thread-level git -------------------------------------------------------

// threadGitContext resolves a thread's target and effective cwd (worktree > cwd > project folder there; target default without a project).
func (s *Server) threadGitContext(ctx context.Context, threadID string) (protocol.Thread, protocol.ExecutionTarget, target.GitTarget, string, error) {
	thread, err := s.db.GetThread(ctx, threadID)
	if err != nil {
		return protocol.Thread{}, protocol.ExecutionTarget{}, nil, "", err
	}
	tgtCfg, execTarget, err := s.execTargetForThread(ctx, thread)
	if err != nil {
		return thread, tgtCfg, nil, "", err
	}
	if isCloudTargetID(thread.TargetID) {
		cwd := firstNonEmptyString(strings.TrimSpace(thread.WorktreePath), strings.TrimSpace(thread.Cwd))
		if strings.TrimSpace(thread.ParentThreadID) != "" {
			if parent, ok := s.sideThreadParent(ctx, thread); ok {
				cwd = firstNonEmptyString(strings.TrimSpace(parent.WorktreePath), strings.TrimSpace(parent.Cwd), cwd)
			}
		}
		if cwd == "" {
			cwd = protocol.MachineWorkspaceRoot
		}
		return thread, tgtCfg, target.Git(execTarget), cwd, nil
	}
	return thread, tgtCfg, target.Git(execTarget), threadEffectiveCwd(thread, s.threadFolderFallback(ctx, thread, tgtCfg)), nil
}

func (s *Server) handleGetThreadGit(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadRunnableThread(w, r, id); !ok {
		return
	}
	thread, _, gt, cwd, err := s.threadGitContext(r.Context(), id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "thread not found")
			return
		}
		writeTargetResolveError(w, err)
		return
	}
	info := protocol.ThreadGitInfo{
		ThreadID:     thread.ID,
		TargetID:     thread.TargetID,
		ProjectID:    thread.ProjectID,
		Cwd:          thread.Cwd,
		WorktreePath: thread.WorktreePath,
		EffectiveCwd: cwd,
		Branch:       thread.Branch,
	}
	if cwd == "" {
		writeJSON(w, http.StatusOK, info)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	head, err := gt.GitHead(ctx, cwd)
	if err != nil {
		writeGitError(w, err)
		return
	}
	info.Head = head
	if head.IsRepo {
		if sum, err := gt.GitStatusSummary(ctx, cwd); err == nil {
			info.Status = sum
		}
	}
	writeJSON(w, http.StatusOK, info)
}

// handleSetThreadWorktree points a thread at a branch, either in an isolated worktree or
// by switching its current checkout in place, and persists cwd/branch/worktreePath.
func (s *Server) handleSetThreadWorktree(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	existing, ok := s.loadWritableRunnableThread(w, r, id)
	if !ok {
		return
	}
	if strings.TrimSpace(existing.ParentThreadID) != "" {
		writeError(w, http.StatusBadRequest, "side_thread_locked", "a side thread runs where its parent thread runs")
		return
	}
	var in struct {
		Branch    string `json:"branch"`
		Base      string `json:"base"`
		NewBranch bool   `json:"newBranch"`
		Mode      string `json:"mode"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	mode := strings.TrimSpace(in.Mode)
	if mode == "" {
		mode = "worktree"
	}
	if mode != "worktree" && mode != "checkout" {
		writeError(w, http.StatusBadRequest, "validation_error", `mode must be "worktree" or "checkout"`)
		return
	}
	branch := strings.TrimSpace(in.Branch)
	if err := target.ValidateBranchName(branch); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_branch", "a valid branch name is required")
		return
	}

	ctx := r.Context()
	thread, tgtCfg, gt, cwd, err := s.threadGitContext(ctx, id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "thread not found")
			return
		}
		writeTargetResolveError(w, err)
		return
	}
	if strings.TrimSpace(thread.ParentThreadID) != "" {
		writeError(w, http.StatusBadRequest, "side_thread_locked", "a side thread runs where its parent thread runs")
		return
	}
	if !s.requireProjectOnTarget(w, r, thread) {
		return
	}
	if cwd == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "thread has no working directory")
		return
	}
	if mode == "checkout" && s.hasActiveTurnOrSideTurn(ctx, thread) {
		// Switching the checkout under a running agent (main or side) would change files mid-turn.
		writeError(w, http.StatusConflict, "thread_running", "thread is running; switch branches after the turn ends (or use a new worktree)")
		return
	}

	head, err := gt.GitHead(ctx, cwd)
	if err != nil {
		writeGitError(w, err)
		return
	}
	if !head.IsRepo {
		writeGitError(w, target.ErrNotGitRepo)
		return
	}

	result := protocol.ThreadWorktreeResult{Mode: mode}
	switch mode {
	case "worktree":
		wt, created, err := gt.CreateWorktree(ctx, cwd, branch, strings.TrimSpace(in.Base), in.NewBranch)
		if err != nil {
			writeGitError(w, err)
			return
		}
		result.Worktree, result.Created = wt, created
		if created && strings.TrimSpace(in.Base) != "" {
			recordStackParent(ctx, gt, wt.Path, branch, strings.TrimSpace(in.Base))
		}
		thread = repointThread(thread, head.RepoRoot, wt.Path, branch, wt.IsMain)

	case "checkout":
		list, err := gt.ListWorktrees(ctx, cwd)
		if err != nil {
			writeGitError(w, err)
			return
		}
		var existing *protocol.WorktreeInfo
		for i := range list.Worktrees {
			if list.Worktrees[i].Branch == branch {
				existing = &list.Worktrees[i]
				break
			}
		}
		switch {
		case existing != nil && !in.NewBranch:
			// Git won't check one branch out twice: run the thread where the branch already lives.
			result.Worktree = existing
			thread = repointThread(thread, head.RepoRoot, existing.Path, branch, existing.IsMain)
		default:
			create := in.NewBranch
			if !create {
				exists, err := gt.BranchExists(ctx, cwd, branch)
				if err != nil {
					writeGitError(w, err)
					return
				}
				create = !exists
			}
			if err := gt.SwitchBranch(ctx, head.WorktreeRoot, branch, strings.TrimSpace(in.Base), create); err != nil {
				writeGitError(w, err)
				return
			}
			result.Created = create
			if create && strings.TrimSpace(in.Base) != "" {
				recordStackParent(ctx, gt, head.WorktreeRoot, branch, strings.TrimSpace(in.Base))
			}
			thread.Branch = branch
		}
	}

	if newHead, err := gt.GitHead(ctx, threadEffectiveCwd(thread, cwd)); err == nil {
		result.Head = newHead
	}
	if s.coordinator != nil && s.coordinator.IsTurnActive(thread.ID) && thread.Status == protocol.ThreadStatusIdle {
		thread.Status = protocol.ThreadStatusRunning
	}
	updated, err := s.db.UpdateThread(ctx, thread)
	if err != nil {
		handleDBError(w, err, "thread not found")
		return
	}
	result.Thread = updated
	s.broadcastThreadUpdated(updated)
	s.broadcastGitChanged(tgtCfg.WorkspaceID, tgtCfg.ID, threadEffectiveCwd(updated, cwd), result.Head, []string{updated.ID})
	writeJSON(w, http.StatusOK, result)
}

// repointThread moves a thread into checkout wtPath on branch. The primary checkout is the
// thread's plain cwd (no worktreePath); a linked worktree keeps cwd at the repo root.
func repointThread(t protocol.Thread, repoRoot, wtPath, branch string, isMain bool) protocol.Thread {
	t.Branch = branch
	if isMain {
		t.Cwd = wtPath
		t.WorktreePath = ""
		return t
	}
	if strings.TrimSpace(t.Cwd) == "" || pathWithin(t.Cwd, strings.TrimSpace(t.WorktreePath)) {
		t.Cwd = repoRoot
	}
	t.WorktreePath = wtPath
	return t
}

// validateThreadRepoint applies cwd/branch/worktreePath edits from PATCH /threads/{id} after
// checking them on the thread's target: directories must exist, a worktreePath must be a
// checkout of the same repository, and an omitted branch follows the new checkout's HEAD.
// Returns a non-zero status on validation failure.
func (s *Server) validateThreadRepoint(ctx context.Context, t protocol.Thread, cwd, branch, worktreePath *string) (protocol.Thread, int, string, string) {
	_, execTarget, err := s.execTargetForThread(ctx, t)
	if err != nil {
		if errors.Is(err, errNodeOffline) || errors.Is(err, errSandboxNotRunning) {
			return t, http.StatusServiceUnavailable, "node_unavailable", err.Error()
		}
		return t, http.StatusBadRequest, "target_error", err.Error()
	}
	gt := target.Git(execTarget)
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	if cwd != nil {
		c := strings.TrimSpace(*cwd)
		if c == "" {
			return t, http.StatusBadRequest, "validation_error", "cwd cannot be empty"
		}
		if !strings.HasPrefix(c, "/") && !strings.HasPrefix(c, "~") {
			return t, http.StatusBadRequest, "validation_error", "cwd must be an absolute path"
		}
		res, err := execTarget.ExecOnce(ctx, target.ExecRequest{Command: "[ -d " + shellExpandHomeExpr(c) + " ]", Shell: true, Timeout: 5 * time.Second})
		if err != nil || res == nil || res.ExitCode != 0 {
			return t, http.StatusUnprocessableEntity, "cwd_not_found", "cwd does not exist on the target: " + c
		}
		t.Cwd = c
	}
	if worktreePath != nil {
		wp := strings.TrimSpace(*worktreePath)
		if wp == "" {
			t.WorktreePath = ""
		} else {
			wh, err := gt.GitHead(ctx, wp)
			if err != nil {
				return t, http.StatusBadGateway, "git_failed", err.Error()
			}
			if !wh.IsRepo {
				return t, http.StatusUnprocessableEntity, "not_git_repo", "worktreePath is not a git checkout: " + wp
			}
			if base := strings.TrimSpace(t.Cwd); base != "" {
				if ch, err := gt.GitHead(ctx, base); err == nil && ch.IsRepo && path.Clean(ch.CommonDir) != path.Clean(wh.CommonDir) {
					return t, http.StatusUnprocessableEntity, "worktree_mismatch", "worktreePath belongs to a different repository than the thread's cwd"
				}
			}
			t.WorktreePath = wh.WorktreeRoot
			if branch == nil {
				t.Branch = wh.Branch
			}
		}
	}
	if branch != nil {
		b := strings.TrimSpace(*branch)
		if b != "" {
			if err := target.ValidateBranchName(b); err != nil {
				return t, http.StatusBadRequest, "invalid_branch", err.Error()
			}
		}
		t.Branch = b
	} else if cwd != nil && worktreePath == nil && strings.TrimSpace(t.WorktreePath) == "" {
		if h, err := gt.GitHead(ctx, t.Cwd); err == nil {
			t.Branch = h.Branch
		}
	}
	return t, 0, "", ""
}
