package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	includeArchived := strings.EqualFold(r.URL.Query().Get("archived"), "true")
	items, err := s.db.ListProjects(r.Context(), s.workspaceID, includeArchived)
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
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	name := strings.TrimSpace(in.Name)
	cwd := strings.TrimSpace(in.Cwd)
	repoURL := strings.TrimSpace(in.RepoURL)
	defaultBranch := strings.TrimSpace(in.DefaultBranch)
	targetID := strings.TrimSpace(in.TargetID)
	if targetID == "" {
		targetID = db.DefaultLocalTargetID
	}

	if name == "" && repoURL != "" {
		name = target.RepoNameFromURL(repoURL)
	}
	if name == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "name is required")
		return
	}
	if cwd == "" && repoURL != "" {
		cwd = "~/dev/" + target.RepoNameFromURL(repoURL)
	}
	if cwd == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "cwd is required")
		return
	}

	ctx := r.Context()
	var execTarget target.ExecutionTarget
	if tgtCfg, err := s.db.GetTarget(ctx, targetID); err == nil {
		if rt, ok := s.resolveNodeRuntime(tgtCfg.NodeID); ok {
			if built, buildErr := rt.Target(tgtCfg); buildErr == nil {
				execTarget = built
			}
		}
	}

	if repoURL != "" {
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
				writeError(w, http.StatusServiceUnavailable, "target_unavailable", "execution target is unavailable for cloning")
				return
			}
			clonedPath, err := target.CloneRepo(ctx, execTarget, repoURL, cwd, defaultBranch)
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
		WorkspaceID:     s.workspaceID,
		TargetID:        targetID,
		Name:            name,
		Slug:            strings.TrimSpace(in.Slug),
		Description:     strings.TrimSpace(in.Description),
		Cwd:             cwd,
		DefaultBranch:   defaultBranch,
		DefaultHarness:  in.DefaultHarness,
		DefaultModelKey: strings.TrimSpace(in.DefaultModelKey),
		DefaultRouteID:  strings.TrimSpace(in.DefaultRouteID),
		SetupScript:     in.SetupScript,
		Instructions:    in.Instructions,
		Color:           strings.TrimSpace(in.Color),
	})
	if err != nil {
		handleDBError(w, err, "create project failed")
		return
	}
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
	if err != nil {
		handleDBError(w, err, "project not found")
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
		Archived        *bool               `json:"archived"`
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
		existing.TargetID = strings.TrimSpace(*in.TargetID)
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
	if in.Archived != nil {
		existing.Archived = *in.Archived
	}

	updated, err := s.db.UpdateProject(r.Context(), existing)
	if err != nil {
		handleDBError(w, err, "project not found")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if err := s.db.DeleteProject(r.Context(), id); err != nil {
		handleDBError(w, err, "project not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
