package api

import (
	"context"
	"log"
	"net/http"
	"slices"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// A folder on one computer stays there (TON-534). Only when that computer was removed from ton618, its person puts the project on
// another one of their own (TON-577). The project, its issues and its threads stay, and nothing of the old folder is copied.

// mayChooseComputer: a computer that is only offline keeps its project. A folder project that others see keeps none either:
// the new folder would open to them.
func (s *Server) mayChooseComputer(r *http.Request, proj protocol.Project) bool {
	return proj.WithoutComputer() && proj.OnlyUserID != "" && proj.OnlyUserID == s.callerUserID(r)
}

// putFolderOnComputer makes path on tgt the folder of the project. It asks for what a new project of a folder needs: a computer
// that the person owns and that is online, and a Git repository there.
func (s *Server) putFolderOnComputer(w http.ResponseWriter, r *http.Request, proj protocol.Project, tgt protocol.ExecutionTarget, path string) {
	ctx := r.Context()
	if !s.personsOwnComputer(ctx, tgt, proj.OnlyUserID) {
		writeError(w, http.StatusConflict, errCodeOwnComputer, notYourComputer)
		return
	}
	exec, ok := s.projectFolderExecAuthorized(w, tgt)
	if !ok {
		return
	}
	folder, ok := verifyPrimaryGitFolderForCreate(ctx, w, exec, path)
	if !ok {
		return
	}
	branch := branchOfFolder(ctx, exec, folder, proj.DefaultBranch)
	moved, err := s.db.EditCheckedProject(ctx, proj.ID, nil, func(now *protocol.Project) error {
		if !now.WithoutComputer() || now.OnlyUserID != proj.OnlyUserID {
			return db.ErrConflict // its computer is back, or it was put on another one meanwhile
		}
		now.TargetID, now.Cwd, now.DefaultBranch = tgt.ID, folder, branch
		return nil
	})
	if err != nil {
		handleDBError(w, err, "project not found")
		return
	}
	// Recorded there before: the project's own folder counts now. Left behind, it is skipped (projectLocationsFor).
	if err := s.db.DeleteProjectCheckout(ctx, moved.ID, tgt.ID); err != nil {
		log.Printf("project %s: forget its earlier folder on %s: %s", moved.ID, tgt.ID, errkind.Of(err))
	}
	s.broadcastProjectsUpdated(moved)
	writeJSON(w, http.StatusOK, s.withProjectLocationsOne(r, moved))
}

// branchOfFolder is the default branch for a project in dir: saved when the repository has it, else the one that is checked out.
func branchOfFolder(ctx context.Context, exec target.ExecutionTarget, dir, saved string) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	list, err := exec.ListBranches(ctx, dir)
	switch {
	case err != nil || list == nil || saved != "" && slices.Contains(list.Branches, saved):
		return saved
	case list.Current != "" && list.Current != "HEAD":
		return list.Current
	case len(list.Branches) > 0:
		return list.Branches[0]
	}
	return saved
}
