package api

import (
	"context"
	"errors"
	"log"
	"net/http"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// waitsForReader is what waits in the thread for the caller uid: what other people set off in their captain (TON-499), and
// what a message that they write there would leave behind (TON-541).
func (s *Server) waitsForReader(r *http.Request, th protocol.Thread, uid string) ([]protocol.WaitsForOwner, error) {
	ctx := r.Context()
	notes, err := s.db.WaitingNotes(ctx, th.ID, turn.TurnActingUser(th, uid))
	if err != nil || len(notes) == 0 {
		return nil, err // as a rule: one look into an index
	}
	owner := th.IsCaptain && !protocol.IsWorkstream(th) && th.CreatedByUserID == uid
	var stays func(db.NoteFacts) bool
	if cause := s.cause(r); s.coordinator != nil && cause.Directly && s.canWriteThread(ctx, auth.FromContext(ctx), th) {
		stays = s.coordinator.StaysBehind(ctx, th, uid, cause)
	}
	var out []protocol.WaitsForOwner
	for _, n := range notes {
		if n.Shown.ReadNow = stays != nil && stays(n.NoteFacts); n.Shown.ReadNow || owner && n.ForOwner {
			out = append(out, n.Shown)
		}
	}
	return out, nil
}

// turnIntent is what a request sends its message as. Only a person can decide to read what waits for them, not an agent that
// calls for them.
func (s *Server) turnIntent(r *http.Request, raw string) protocol.TurnIntent {
	intent := protocol.NormalizeTurnIntent(raw)
	if intent == protocol.TurnIntentReadWaiting && !s.cause(r).Directly {
		return ""
	}
	return intent
}

// hostNeedsPerson is the coordinator's turn.HostNeedsPerson: the repositories of the thread's project, those of its folders
// included.
func (s *Server) hostNeedsPerson(ctx context.Context, th protocol.Thread) bool {
	if th.ProjectID == "" {
		return false
	}
	proj, err := s.db.GetProject(ctx, th.ProjectID)
	if errors.Is(err, db.ErrNotFound) {
		return false
	}
	folders, ferr := s.db.ListProjectFolders(ctx, []string{th.ProjectID})
	if err = errors.Join(err, ferr); err != nil {
		log.Printf("thread %s: its Git hosts can't be looked up: %s", th.ID, errkind.Of(err))
		return true
	}
	urls := []string{proj.RepoURL}
	for _, f := range folders[th.ProjectID] {
		urls = append(urls, f.RepoURL)
	}
	hosts := s.gitHostRegistry()
	for _, u := range urls {
		if ref, err := githost.ParseURL(u); err == nil && hosts.Can(ref).NeedsPerson {
			return true
		}
	}
	return false
}
