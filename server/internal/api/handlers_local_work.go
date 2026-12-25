package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// localWorkWait is how long a person waits for the offer. A device that needs longer can still hand the work over.
const localWorkWait = 20 * time.Second

// localWorkSource is the device and folder a thread's local work is on: the thread's own device, else the project's. Not ok
// when there is none, or the caller may not use the device. The offer and the handoff both ask here. live is nil when offline.
func (s *Server) localWorkSource(ctx context.Context, thread protocol.Thread, proj protocol.Project) (tgt protocol.ExecutionTarget, live target.ExecutionTarget, path string, ok bool) {
	id := strings.TrimSpace(thread.TargetID)
	if id == "" || isCloudTargetID(id) {
		id = strings.TrimSpace(proj.TargetID)
	}
	if id == "" || isCloudTargetID(id) {
		return tgt, nil, "", false
	}
	tgt, err := s.db.GetTarget(ctx, id)
	if err != nil || tgt.MachineID != "" || !s.targetUsableBy(ctx, auth.FromContext(ctx), tgt) {
		return tgt, nil, "", false
	}
	// The folder the thread's turns use there, never the device's default folder (TON-367).
	thread.ProjectID, thread.TargetID = proj.ID, id
	if _, l, err := s.execTargetFor(ctx, id); err == nil {
		live = l
	}
	folder, err := s.folderRules().ThreadFolder(ctx, thread, tgt, live)
	return tgt, live, folder.Cwd, err == nil && folder.Cwd != ""
}

// GET /api/projects/{id}/local-work
// For people only: an agent never starts a handoff, so it gets no offer either.
func (s *Server) handleGetProjectLocalWork(w http.ResponseWriter, r *http.Request) {
	if auth.FromContext(r.Context()).Kind == auth.PrincipalTurn {
		writeError(w, http.StatusForbidden, "forbidden", "local work is offered to people")
		return
	}
	proj, ok := s.loadAccessibleProject(w, r, strings.TrimSpace(chi.URLParam(r, "id")))
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), localWorkWait)
	defer cancel()
	writeJSON(w, http.StatusOK, s.projectLocalWork(ctx, proj))
}

func (s *Server) projectLocalWork(ctx context.Context, proj protocol.Project) protocol.ProjectLocalWork {
	tgt, live, path, ok := s.localWorkSource(ctx, protocol.Thread{WorkspaceID: proj.WorkspaceID}, proj)
	if !ok {
		return protocol.ProjectLocalWork{}
	}
	out := protocol.ProjectLocalWork{DeviceID: tgt.ID, DeviceName: strings.TrimSpace(tgt.Name), Online: live != nil, Mode: "folder"}
	if strings.TrimSpace(proj.RepoURL) != "" {
		out.Mode = "git"
	}
	if live == nil || out.Mode == "folder" {
		return out
	}
	head, err := target.Git(live).GitHead(ctx, path)
	if err != nil {
		log.Printf("local work: project %s: read the branch: %s", proj.ID, errkind.Of(err))
		return out
	}
	out.Branch = head.Branch
	if head.Detached {
		out.Refused = "no branch is checked out there"
		return out
	}
	rt, _ := s.resolveTargetNode(tgt)
	device, can := rt.(node.CloudSyncRuntime)
	if !can {
		return out
	}
	sum, err := cloudsync.LookAtGit(ctx, device.CloudSync, cloudsync.Request{Dir: path, Default: strings.TrimSpace(proj.DefaultBranch), Limits: cloudsync.Policy()})
	if err != nil {
		if out.Refused = cloudsync.Refusal(err); out.Refused == "" {
			log.Printf("local work: project %s: ask the device: %s", proj.ID, errkind.Of(err))
		}
		return out
	}
	out.Empty, out.Changes = sum.Empty, toProtocolSummary(sum)
	return out
}

// startWithout reads the optional body of a retry, {"without": "code" | "local_work"}: the person starts the thread without
// what is missing (TON-372). Only a person decides that. It answers the request when it returns false.
func (s *Server) startWithout(w http.ResponseWriter, r *http.Request, threadID string) bool {
	var in struct {
		Without string `json:"without"`
	}
	if err := decodeJSON(r, &in); err != nil { // an empty body is a plain Retry
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return false
	}
	if in.Without == "" {
		return true
	}
	if auth.FromContext(r.Context()).Kind == auth.PrincipalTurn {
		writeError(w, http.StatusForbidden, "forbidden", "a person decides to start without the code")
		return false
	}
	if err := s.coordinator.StartWithout(r.Context(), threadID, in.Without); errors.Is(err, turn.ErrNothingToRetry) {
		writeError(w, http.StatusConflict, "nothing_to_retry", "the thread doesn't wait for this any more")
		return false
	} else if err != nil {
		handleDBError(w, err, "couldn't keep the choice")
		return false
	}
	return true
}
