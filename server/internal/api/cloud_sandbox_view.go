package api

import (
	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// sandboxView is a sandbox as p may see it. An admin sees that one of somebody's own project runs
// and can stop it, but not which project or thread it is.
func (s *Server) sandboxView(p auth.Principal, row db.CloudSandboxRow, full bool) protocol.CloudSandbox {
	v := s.cloud.View(row)
	switch {
	case !s.maySeeOnly(p, row.ProjectOnlyUserID):
		return hiddenSandbox(v)
	case !full:
		return stateOnly(v)
	}
	return v
}

// hiddenSandbox is all that others learn about a sandbox of somebody's own project: that it runs, how
// big it is and since when. Its id is what stops it.
func hiddenSandbox(v protocol.CloudSandbox) protocol.CloudSandbox {
	return protocol.CloudSandbox{ID: v.ID, Kind: v.Kind, State: v.State, Display: v.Display, Busy: v.Busy, Size: v.Size, ProviderLabel: v.ProviderLabel,
		ServiceName: v.ServiceName, Unavailable: v.Unavailable, RequestedAt: v.RequestedAt, StartedAt: v.StartedAt, PausedAt: v.PausedAt,
		ExpiresAt: v.ExpiresAt, EndedAt: v.EndedAt, EndReason: v.EndReason}
}

// stateOnly strips what a thread viewer who is not the owner may not see.
func stateOnly(v protocol.CloudSandbox) protocol.CloudSandbox {
	return protocol.CloudSandbox{ID: v.ID, Kind: v.Kind, ThreadID: v.ThreadID, Thread: v.Thread, State: v.State, Display: v.Display,
		Busy: v.Busy, StartedFrom: v.StartedFrom, ProviderLabel: v.ProviderLabel, ServiceName: v.ServiceName, Size: v.Size,
		RequestID: v.RequestID, Unavailable: v.Unavailable, RequestedAt: v.RequestedAt, StartedAt: v.StartedAt, EndedAt: v.EndedAt,
		EndReason: v.EndReason, ExpiresAt: v.ExpiresAt, PausedAt: v.PausedAt}
}
