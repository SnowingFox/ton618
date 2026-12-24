package api

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// refusedForSharedWork answers a deletion that was refused because work is only on a disk that several threads share: nobody
// would get at it any more (TON-430). It names the threads that the caller can open and counts the others. false: err is
// something else, or nil, and nothing was answered.
func (s *Server) refusedForSharedWork(w http.ResponseWriter, r *http.Request, err error) bool {
	var unsaved *db.SharedWorkUnsavedError
	if !errors.As(err, &unsaved) {
		return false
	}
	p := auth.FromContext(r.Context())
	names, hidden := []protocol.CloudThreadRef{}, len(unsaved.Threads)
	if threads, lerr := s.db.ListThreadsByIDs(r.Context(), unsaved.Threads); lerr == nil {
		for _, id := range unsaved.Threads {
			for _, th := range threads {
				if th.ID == id && s.canAccessThread(p, th) {
					names, hidden = append(names, protocol.CloudThreadRef{ID: th.ID, Code: th.Code, Title: th.Title}), hidden-1
				}
			}
		}
	}
	whose := fmt.Sprintf("%d threads", hidden)
	if hidden == 1 {
		whose = "a thread"
	}
	if len(names) > 0 {
		whose = firstNonEmpty(names[0].Code, names[0].Title, "a thread")
		switch more := len(names) + hidden - 1; {
		case more == 1:
			whose += " and 1 more thread"
		case more > 1:
			whose += fmt.Sprintf(" and %d more threads", more)
		}
	}
	message := "Nothing was deleted: work of " + whose + " is only in a cloud sandbox that several threads share. Save it now, or end that sandbox first"
	writeJSON(w, http.StatusConflict, map[string]any{"code": "shared_sandbox_unsaved", "error": message, "message": message,
		"details": map[string]any{"sandbox": unsaved.Disk.ID, "threads": names, "hidden": hidden}})
	return true
}
