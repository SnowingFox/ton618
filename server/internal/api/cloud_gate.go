package api

import (
	"context"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/selfupdate"
)

// Cloud for named people (TON-418, sandbox/gate.go): what everybody else gets from the routes and events.

// cloudFor returns the cloud service, or nil when the caller may not use Cloud: then a route answers as if it were off.
func (s *Server) cloudFor(ctx context.Context) *sandbox.Service {
	if !s.cloud.Allows(s.principalUserID(auth.FromContext(ctx))) {
		return nil
	}
	return s.cloud
}

// cloudOn is cloudEnabled for the caller.
func (s *Server) cloudOn(ctx context.Context) bool { return s.cloudEnabled() && s.cloudFor(ctx) != nil }

// cloudMembers are the people of a workspace who may use Cloud.
func (s *Server) cloudMembers(ctx context.Context, workspaceID string) []string {
	out := []string{}
	members, _ := s.db.ListWorkspaceMembers(ctx, workspaceID)
	for _, m := range members {
		if s.cloud.Allows(m.UserID) {
			out = append(out, m.UserID)
		}
	}
	return out
}

// hiddenFrom reports whether a cloud event is not for this person. Without a service there is no list to look at.
func (s *Server) hiddenFrom(userID string) bool { return s.cloud != nil && !s.cloud.Allows(userID) }

func (s *Server) dropWithoutCloud(people map[string]bool) {
	maps.DeleteFunc(people, func(id string, _ bool) bool { return s.hiddenFrom(id) })
}

// onlyWithCloud takes everybody who may not use Cloud off an event's audience.
func (s *Server) onlyWithCloud(ctx context.Context, ev *protocol.WorkspaceEvent) {
	switch {
	case s.cloud == nil || s.cloud.AllowsEverybody():
	case ev.OnlyUserIDs == nil:
		ev.OnlyUserIDs = s.cloudMembers(ctx, ev.WorkspaceID)
	default:
		ev.OnlyUserIDs = slices.DeleteFunc(slices.Clone(ev.OnlyUserIDs), s.hiddenFrom)
	}
}

// broadcastWithCloud sends an event for one person, or for the whole workspace, to those who may use Cloud.
func (s *Server) broadcastWithCloud(ev protocol.WorkspaceEvent) {
	if ev.OnlyUserID != "" {
		if s.hiddenFrom(ev.OnlyUserID) {
			return
		}
	} else if s.onlyWithCloud(context.Background(), &ev); ev.OnlyUserIDs != nil && len(ev.OnlyUserIDs) == 0 {
		return
	}
	s.realtimeHub.BroadcastWorkspaceEvent(ev)
}

// GET /api/cloud/agent/ton618-daemon?arch=amd64|arm64 (public): the linux agent a sandbox
// downloads when its template has none. The server's own build when it hosts one, else a
// redirect to the release; X-Checksum-Sha256 carries the expected digest when known.
func (s *Server) handleCloudAgentDownload(w http.ResponseWriter, r *http.Request) {
	arch := strings.TrimSpace(r.URL.Query().Get("arch"))
	if arch == "" {
		arch = "amd64"
	}
	if !selfupdate.SupportedPlatform("linux", arch) {
		writeError(w, http.StatusBadRequest, "validation_error", "arch must be amd64 or arm64")
		return
	}
	if ddir := s.cfg.SandboxAgentDir(); ddir != "" {
		if rel, ok := selfupdate.FromDir(ddir, "", "linux", arch); ok && rel.AssetName != "" {
			if rel.SHA256 != "" {
				w.Header().Set("X-Checksum-Sha256", rel.SHA256)
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			http.ServeFile(w, r, filepath.Join(ddir, rel.AssetName))
			return
		}
	}
	rel, err := s.daemonRelease(r.Context(), s.serverURL(r), "linux", arch)
	if err != nil || rel.URL == "" {
		writeError(w, http.StatusNotFound, "no_agent_build", "this server has no linux agent build to offer")
		return
	}
	if rel.SHA256 != "" {
		w.Header().Set("X-Checksum-Sha256", rel.SHA256)
	}
	http.Redirect(w, r, rel.URL, http.StatusFound)
}
