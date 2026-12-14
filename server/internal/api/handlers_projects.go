package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	includeArchived := strings.EqualFold(r.URL.Query().Get("archived"), "true")
	items, err := s.db.ListProjects(r.Context(), s.callerWorkspaceID(r), includeArchived)
	if err != nil {
		handleDBError(w, err, "list projects failed")
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name            string             `json:"name"`
		Slug            string             `json:"slug"`
		Description     string             `json:"description"`
		TargetID        string             `json:"targetId"`
		Cwd             string             `json:"cwd"`
		RepoURL         string             `json:"repoUrl"`
		Clone           bool               `json:"clone"`
		DefaultBranch   string             `json:"defaultBranch"`
		DefaultHarness  protocol.HarnessID `json:"defaultHarness"`
		DefaultModelKey string             `json:"defaultModelKey"`
		DefaultRouteID  string             `json:"defaultRouteId"`
		SetupScript     string             `json:"setupScript"`
		Instructions    string             `json:"instructions"`
		Color           string             `json:"color"`
		IssuePrefix     string             `json:"issuePrefix"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	var issuePrefix string
	if strings.TrimSpace(in.IssuePrefix) != "" {
		var err error
		issuePrefix, err = db.ValidateIssuePrefix(in.IssuePrefix)
		if err != nil {
			writeError(w, http.StatusBadRequest, "validation_error", err.Error())
			return
		}
	}

	name := strings.TrimSpace(in.Name)
	cwd := strings.TrimSpace(in.Cwd)
	repoURL := strings.TrimSpace(in.RepoURL)
	defaultBranch := strings.TrimSpace(in.DefaultBranch)
	targetID := strings.TrimSpace(in.TargetID)
	ctx := r.Context()
	wsID := s.callerWorkspaceID(r)
	// Cloud-first (TON-74): a GitHub repository with no device ("cloud", or no target at all
	// when cloning from GitHub) is a cloud project. Nothing is cloned now: each cloud machine a
	// thread runs on checks it out under /workspace with the App's short-lived tokens.
	cloud := strings.EqualFold(targetID, "cloud") || (targetID == "" && repoURL != "" && in.Clone)
	if cloud {
		targetID = ""
	} else if targetID == "" {
		targetID = db.DefaultLocalTargetID
	}

	if name == "" && repoURL != "" {
		name = target.RepoNameFromURL(repoURL)
	}
	if name == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "name is required")
		return
	}

	if cloud {
		if repoURL == "" {
			writeError(w, http.StatusBadRequest, "validation_error", "a cloud project needs a GitHub repository")
			return
		}
		slug := githubapp.RepoSlugFromURL(repoURL)
		if slug == "" {
			writeError(w, http.StatusBadRequest, "validation_error", "a cloud project needs a github.com repository")
			return
		}
		if s.appRepoReady(ctx, wsID, slug) {
			if info, err := s.github.RepoInfo(ctx, wsID, slug); err == nil {
				repoURL = "https://github.com/" + info.FullName + ".git"
				if defaultBranch == "" {
					defaultBranch = info.DefaultBranch
				}
			}
		} else if s.github != nil && s.github.Configured(ctx) {
			writeError(w, http.StatusConflict, "github_app_missing",
				"The ton618 GitHub App doesn't cover "+slug+" yet. Connect GitHub, or add the repository to the installation.")
			return
		}
		cwd = ""
	} else {
		if cwd == "" && repoURL != "" {
			// TON-77: ton618's own clones on a device live under ~/.ton618/workbench/<owner>/<repo>.
			cwd = protocol.WorkbenchPathForRepo(repoURL, name)
		}
		if cwd == "" {
			writeError(w, http.StatusBadRequest, "validation_error", "cwd is required")
			return
		}
	}

	var execTarget target.ExecutionTarget
	if !cloud {
		tgtCfg, err := s.db.GetTarget(ctx, targetID)
		// TON-114: canAccessTarget keeps the Local Machine exemption in local mode only; in jwt
		// mode it is the server host and belongs to the server's own workspace.
		if err != nil || !s.canAccessTarget(ctx, auth.FromContext(ctx), tgtCfg) {
			writeError(w, http.StatusNotFound, "not_found", "target not found")
			return
		}
		if rt, ok := s.resolveTargetNode(tgtCfg); ok {
			if built, buildErr := rt.Target(tgtCfg); buildErr == nil {
				execTarget = built
			}
		}
	}

	if !cloud && repoURL != "" {
		shouldClone := in.Clone
		if !shouldClone && execTarget != nil {
			checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			existsRes, checkErr := execTarget.ExecOnce(checkCtx, target.ExecRequest{
				Command: `p=` + shellExpandHomeExpr(cwd) + `; [ -d "$p" ]`,
				Shell:   true,
				Timeout: 5 * time.Second,
			})
			cancel()
			if checkErr == nil && existsRes != nil && existsRes.ExitCode != 0 {
				shouldClone = true
			}
		}
		if shouldClone {
			if execTarget == nil {
				writeError(w, http.StatusServiceUnavailable, "node_unavailable", "Your device is offline. Add the project on a cloud machine instead, or reconnect the device.")
				return
			}
			// The App's one-shot token first (private repos without any login on the device);
			// a repository the App doesn't cover clones with the device's own credentials.
			clonedPath, viaApp, err := s.cloneWithAppToken(ctx, execTarget, wsID, repoURL, cwd, defaultBranch)
			if !viaApp {
				clonedPath, err = target.CloneRepo(ctx, execTarget, repoURL, cwd, defaultBranch)
			}
			if err != nil {
				writeError(w, http.StatusBadGateway, "clone_failed", err.Error())
				return
			}
			cwd = clonedPath
		}
	}

	// Auto-detect defaultBranch from git repository when omitted.
	if defaultBranch == "" && execTarget != nil && cwd != "" {
		branchCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if branchList, err := execTarget.ListBranches(branchCtx, cwd); err == nil && branchList != nil {
			if branchList.Current != "" && branchList.Current != "HEAD" {
				defaultBranch = branchList.Current
			} else if len(branchList.Branches) > 0 {
				defaultBranch = branchList.Branches[0]
			}
		}
		cancel()
	}

	created, err := s.db.CreateProject(ctx, protocol.Project{
		WorkspaceID:     wsID,
		TargetID:        targetID,
		Name:            name,
		Slug:            strings.TrimSpace(in.Slug),
		Description:     strings.TrimSpace(in.Description),
		Cwd:             cwd,
		RepoURL:         repoURL,
		DefaultBranch:   defaultBranch,
		DefaultHarness:  in.DefaultHarness,
		DefaultModelKey: strings.TrimSpace(in.DefaultModelKey),
		DefaultRouteID:  strings.TrimSpace(in.DefaultRouteID),
		SetupScript:     in.SetupScript,
		Instructions:    in.Instructions,
		Color:           strings.TrimSpace(in.Color),
		IssuePrefix:     issuePrefix,
	})
	if err != nil {
		handleDBError(w, err, "create project failed")
		return
	}
	s.broadcastProjectsUpdated(wsID)
	writeJSON(w, http.StatusCreated, created)
}

func shellExpandHomeExpr(p string) string {
	p = strings.TrimSpace(p)
	if p == "~" {
		return `"$HOME"`
	}
	if strings.HasPrefix(p, "~/") {
		rest := strings.TrimPrefix(p, "~/")
		if rest == "" {
			return `"$HOME"`
		}
		return `"$HOME/"` + target.ShellQuote(rest)
	}
	return target.ShellQuote(p)
}

func (s *Server) handleUpdateProject(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	existing, err := s.db.GetProject(r.Context(), id)
	if err != nil || existing.WorkspaceID != s.callerWorkspaceID(r) {
		writeError(w, http.StatusNotFound, "not_found", "project not found")
		return
	}

	var in struct {
		Name            *string             `json:"name"`
		Description     *string             `json:"description"`
		TargetID        *string             `json:"targetId"`
		Cwd             *string             `json:"cwd"`
		DefaultBranch   *string             `json:"defaultBranch"`
		DefaultHarness  *protocol.HarnessID `json:"defaultHarness"`
		DefaultModelKey *string             `json:"defaultModelKey"`
		DefaultRouteID  *string             `json:"defaultRouteId"`
		SetupScript     *string             `json:"setupScript"`
		Instructions    *string             `json:"instructions"`
		Color           *string             `json:"color"`
		IssuePrefix     *string             `json:"issuePrefix"`
		Archived        *bool               `json:"archived"`
		// SortOrder moves the project to this 1-based sidebar position; the others are renumbered.
		SortOrder *int `json:"sortOrder"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	if in.Name != nil {
		existing.Name = strings.TrimSpace(*in.Name)
	}
	if in.Description != nil {
		existing.Description = strings.TrimSpace(*in.Description)
	}
	if in.TargetID != nil {
		next := strings.TrimSpace(*in.TargetID)
		if strings.EqualFold(next, "cloud") || next == "" {
			if strings.TrimSpace(existing.RepoURL) == "" {
				writeError(w, http.StatusBadRequest, "validation_error", "only a project with a repository can move to the cloud")
				return
			}
			next = ""
		}
		if next != "" && next != existing.TargetID && !s.callerMayAccessTarget(r, next) {
			writeError(w, http.StatusNotFound, "not_found", "target not found")
			return
		}
		existing.TargetID = next
	}
	if in.Cwd != nil {
		existing.Cwd = strings.TrimSpace(*in.Cwd)
	}
	if in.DefaultBranch != nil {
		existing.DefaultBranch = strings.TrimSpace(*in.DefaultBranch)
	}
	if in.DefaultHarness != nil {
		existing.DefaultHarness = *in.DefaultHarness
	}
	if in.DefaultModelKey != nil {
		existing.DefaultModelKey = strings.TrimSpace(*in.DefaultModelKey)
	}
	if in.DefaultRouteID != nil {
		existing.DefaultRouteID = strings.TrimSpace(*in.DefaultRouteID)
	}
	if in.SetupScript != nil {
		existing.SetupScript = *in.SetupScript
	}
	if in.Instructions != nil {
		existing.Instructions = *in.Instructions
	}
	if in.Color != nil {
		existing.Color = strings.TrimSpace(*in.Color)
	}
	if in.IssuePrefix != nil {
		raw := strings.TrimSpace(*in.IssuePrefix)
		if raw != "" {
			norm, vErr := db.ValidateIssuePrefix(raw)
			if vErr != nil {
				writeError(w, http.StatusBadRequest, "validation_error", vErr.Error())
				return
			}
			existing.IssuePrefix = norm
		}
	}
	if in.Archived != nil {
		existing.Archived = *in.Archived
	}

	updated, err := s.db.UpdateProject(r.Context(), existing)
	if err != nil {
		handleDBError(w, err, "project not found")
		return
	}
	if in.SortOrder != nil {
		if err := s.moveProjectTo(r.Context(), updated.WorkspaceID, updated.ID, *in.SortOrder); err != nil {
			handleDBError(w, err, "project not found")
			return
		}
		if refreshed, err := s.db.GetProject(r.Context(), updated.ID); err == nil {
			updated = refreshed
		}
	}
	s.broadcastProjectsUpdated(updated.WorkspaceID)
	writeJSON(w, http.StatusOK, updated)
}

// moveProjectTo places projectID at 1-based position (clamped) among the workspace's active
// projects in stable order (what the sidebar shows); archived projects keep their order after them.
func (s *Server) moveProjectTo(ctx context.Context, workspaceID, projectID string, position int) error {
	all, err := s.db.ListProjects(ctx, workspaceID, false)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(all))
	for _, p := range all {
		if p.ID != projectID {
			ids = append(ids, p.ID)
		}
	}
	idx := position - 1
	if idx < 0 {
		idx = 0
	}
	if idx > len(ids) {
		idx = len(ids)
	}
	ids = append(ids[:idx], append([]string{projectID}, ids[idx:]...)...)
	return s.db.ReorderProjects(ctx, workspaceID, ids)
}

func (s *Server) broadcastProjectsUpdated(workspaceID string) {
	if s.realtimeHub == nil {
		return
	}
	s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
		WorkspaceID: workspaceID,
		Type:        "projects.updated",
	})
}

func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	existing, err := s.db.GetProject(r.Context(), id)
	if err != nil || existing.WorkspaceID != s.callerWorkspaceID(r) {
		writeError(w, http.StatusNotFound, "not_found", "project not found")
		return
	}
	if err := s.db.DeleteProject(r.Context(), id); err != nil {
		handleDBError(w, err, "project not found")
		return
	}
	s.broadcastProjectsUpdated(existing.WorkspaceID)
	w.WriteHeader(http.StatusNoContent)
}
