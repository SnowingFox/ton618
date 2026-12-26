package api

import (
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// mayShowPicture: somebody who may only read a thread gets the pictures in its folders and those that its messages name by
// their path (TON-509). Agents write pictures to /tmp and the like. Who may write in the thread, or owns the computer, gets
// every picture.
func (s *Server) mayShowPicture(r *http.Request, th protocol.Thread, tgt protocol.ExecutionTarget, exec target.ExecutionTarget, file target.Place, asked string) error {
	ctx := r.Context()
	if s.canWriteThread(ctx, writerPrincipal(r), th) || s.usesWholeComputer(r, tgt) {
		return nil
	}
	folders, err := s.foldersOfThread(ctx, th, tgt)
	if err != nil {
		return err
	}
	if _, err = target.FindFolder(ctx, exec.ExecOnce, path.Dir(file.Path), target.AllowedFolders{Folders: folders}); err == nil {
		return nil
	}
	named, err := s.db.ThreadNames(ctx, th.ID, picturePaths(r.URL.Query().Get("path"), asked))
	if err == nil && !named {
		err = target.ErrNoSuchPlace
	}
	return err
}

// picturePaths are the ways a message can write the path that the page asks for: as it is, or with %20 and the like.
func picturePaths(paths ...string) []string {
	var out []string
	for _, p := range paths {
		if p = strings.TrimPrefix(strings.TrimSpace(p), "file://"); p != "" {
			out = append(out, p, (&url.URL{Path: p}).EscapedPath())
		}
	}
	return out
}
