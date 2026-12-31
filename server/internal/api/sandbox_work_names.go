package api

import (
	"errors"
	"maps"
	"net/http"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// What is unsaved in a sandbox, by name, and why, is for the person whose sandbox it is. Everybody else who may look at it,
// also an admin, learns only the state: that something is unsaved (TON-640). Every answer and live update goes through here.

// ownsSandbox reports whether p is the person of a sandbox of ownerID. One without a person belongs to the local owner.
func (s *Server) ownsSandbox(p auth.Principal, ownerID string) bool {
	id := s.principalUserID(p)
	return id != "" && (id == ownerID || ownerID == "" && p.Kind == auth.PrincipalLocalOwner)
}

// workState reports whether a sandbox's error is about the work in it, and not about its start or its service.
func workState(reason string) bool {
	switch reason {
	case protocol.CloudStateNotPushed, protocol.CloudStateLeftOut, protocol.CloudStateWaits, protocol.CloudStateUnproven:
		return true
	}
	return false
}

// withoutWork takes the names of files and the reason out of a sandbox.
func withoutWork(v protocol.CloudSandbox) protocol.CloudSandbox {
	if workState(v.StateReason) {
		v.Error = ""
	}
	if v.FilesCount > 0 && v.Pushed == db.CloudPushedAll {
		v.StateReason = protocol.CloudStateLeftOut // some are only there
	}
	v.Files, v.FilesCount, v.SaveReason = nil, 0, ""
	return v
}

// workNames are the keys of an event that hold names of files. Beside each, "<key>_count" has the number of all.
var workNames = []string{"not_saved", "emptied"}

// eventView is an event for a reader. mine: they are the person of its sandbox.
func eventView(e db.CloudEventRow, mine bool) protocol.CloudSandboxEvent {
	out := sandbox.EventView(e)
	about := false
	switch e.Type {
	case protocol.CloudEventWIPPushed, protocol.CloudEventWIPFailed, protocol.CloudEventDiskCopied, protocol.CloudEventCopyFailed:
		about = !mine
	}
	out.Data = maps.Clone(out.Data)
	for _, key := range workNames {
		names, ok := out.Data[key].([]any)
		if !ok {
			continue
		}
		if _, counted := out.Data[key+"_count"]; !counted {
			out.Data[key+"_count"] = len(names)
		}
		out.Data[key] = names[:min(len(names), protocol.MaxCloudFileNames)] // an older event can have more
		if !mine {
			delete(out.Data, key)
			delete(out.Data, key+"_count")
		}
	}
	if about {
		delete(out.Data, "error")
		delete(out.Data, "doubts")
	}
	return out
}

// sendByOwner sends a change of a sandbox to people who may see all of it: with the names and the reason only to its person.
func (s *Server) sendByOwner(sb protocol.CloudSandbox, ids []string, send func(*protocol.CloudSandbox, []string)) {
	var owner, others []string
	for _, id := range ids {
		if id == sb.OwnerUserID || sb.OwnerUserID == "" && s.cfg.AuthMode != "jwt" && id == s.userID {
			owner = append(owner, id)
		} else {
			others = append(others, id)
		}
	}
	rest := withoutWork(sb)
	send(&sb, owner)
	send(&rest, others)
}

// wakeProblem is why a thread's sandbox didn't wake. What is unsaved in a shared one is only named to its person.
func (s *Server) wakeProblem(r *http.Request, err error) string {
	var ge *sandbox.GateError
	if !errors.As(err, &ge) || ge.ForEverybody() == ge.Error() {
		return err.Error()
	}
	now, member, perr := s.principalNow(r.Context(), auth.FromContext(r.Context())) // the save before it takes minutes
	row, rerr := s.db.GetCloudSandbox(r.Context(), ge.SandboxID)
	if perr == nil && member && rerr == nil && s.ownsSandbox(now, row.OwnerUserID) && s.seesInFullNow(r.Context(), s.cloudCallerOf(r), now, row.ID) {
		return err.Error()
	}
	return ge.ForEverybody()
}
