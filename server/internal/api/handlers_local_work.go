package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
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
)

// localWorkWait is how long a person waits for the offer. A device that needs longer can still hand the work over.
const localWorkWait = 20 * time.Second

// localWork is where a person's local work is: the project as it was read, the device, the folder and how it would travel.
type localWork struct {
	proj protocol.Project
	tgt  protocol.ExecutionTarget
	live target.ExecutionTarget // nil when the device is offline
	path string
	mode string // of cloud_thread_sync: "git_overlay" | "folder"
}

// source names it for the person uid. It changes with everything that decides what would be sent.
func (l localWork) source(uid string) string {
	h := sha256.New()
	for _, part := range []string{uid, l.proj.ID, l.tgt.ID, l.path, l.mode, strings.TrimSpace(l.proj.RepoURL)} {
		_, _ = fmt.Fprintf(h, "%d:%s", len(part), part)
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// localWorkOf finds a thread's local work: on the thread's own device, else the project's. Not ok when there is none, or the
// caller may not use the device. The offer and the handoff both ask here.
func (s *Server) localWorkOf(ctx context.Context, thread protocol.Thread, proj protocol.Project) (localWork, bool) {
	id := strings.TrimSpace(thread.TargetID)
	if id == "" || isCloudTargetID(id) {
		id = strings.TrimSpace(proj.TargetID)
	}
	if id == "" || isCloudTargetID(id) {
		return localWork{}, false
	}
	tgt, err := s.db.GetTarget(ctx, id)
	if err != nil || tgt.MachineID != "" || !s.targetUsableBy(ctx, auth.FromContext(ctx), tgt) {
		return localWork{}, false
	}
	l := localWork{proj: proj, tgt: tgt, mode: "folder"}
	if strings.TrimSpace(proj.RepoURL) != "" {
		l.mode = "git_overlay"
	}
	// The folder the thread's turns use there, never the device's default folder (TON-367).
	thread.ProjectID, thread.TargetID = proj.ID, id
	if _, live, err := s.execTargetFor(ctx, id); err == nil {
		l.live = live
	}
	folder, err := s.folderRules().ThreadFolder(ctx, thread, tgt, l.live)
	l.path = folder.Cwd
	return l, err == nil && l.path != ""
}

// handsOver returns the device to ask for local work, or why it can't hand any over. update: it can after an update of ton618
// there, and why says how.
func (s *Server) handsOver(tgt protocol.ExecutionTarget) (device node.DeviceCloudSync, why string, update bool) {
	rt, ok := s.resolveTargetNode(tgt)
	if !ok {
		return device, "the device is offline", false
	}
	if device, ok = node.OnDevice(rt); !ok {
		return device, "this kind of device can't hand it over", false
	}
	why = node.CloudSyncUpdate(rt.Info())
	return device, why, why != ""
}

// errCodeLocalWorkUnavailable: the device can't hand its local work over.
const errCodeLocalWorkUnavailable = "local_work_unavailable"

// errCodeLocalWorkChanged: the local work that a person agreed to bring is not the one the project has now.
const errCodeLocalWorkChanged = "local_work_changed"

// askedLocalWork is the local work that a create asks for (carryLocal), looked up before anything is made. It has to be the
// one the person saw when they agreed (source, from GET local-work), else the create is refused and they choose again. Nil
// when nothing is asked, or not for the cloud. It answers the request when it returns false.
func (s *Server) askedLocalWork(w http.ResponseWriter, r *http.Request, carry bool, source string, thread protocol.Thread, targetID string) (*localWork, bool) {
	if !carry || !isCloudTargetID(targetID) || strings.TrimSpace(thread.ProjectID) == "" || auth.FromContext(r.Context()).Kind == auth.PrincipalTurn {
		return nil, true
	}
	proj, err := s.db.GetProject(r.Context(), thread.ProjectID)
	if err != nil {
		handleDBError(w, err, "project not found")
		return nil, false
	}
	l, ok := s.localWorkOf(r.Context(), thread, proj)
	if !ok || source == "" || source != l.source(s.callerUserID(r)) {
		writeError(w, http.StatusConflict, errCodeLocalWorkChanged, "The project's folder, device or Git address has changed. Look at the local work again and switch it on if you still want it")
		return nil, false
	}
	if l.live != nil { // an offline device can be back by the start, which waits for a person when it isn't
		if _, why, update := s.handsOver(l.tgt); why != "" {
			device := firstNonEmpty(strings.TrimSpace(l.tgt.Name), "the device")
			msg := "The local work on " + device + " can't come along: " + why
			if update {
				msg = "ton618 on " + device + " needs an update before local work can come along. " + why
			}
			writeError(w, http.StatusConflict, errCodeLocalWorkUnavailable, msg)
			return nil, false
		}
	}
	return &l, true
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
	writeJSON(w, http.StatusOK, s.projectLocalWork(ctx, proj, s.callerUserID(r)))
}

func (s *Server) projectLocalWork(ctx context.Context, proj protocol.Project, uid string) protocol.ProjectLocalWork {
	l, ok := s.localWorkOf(ctx, protocol.Thread{WorkspaceID: proj.WorkspaceID}, proj)
	if !ok {
		return protocol.ProjectLocalWork{}
	}
	tgt, live, path := l.tgt, l.live, l.path
	out := protocol.ProjectLocalWork{DeviceID: tgt.ID, DeviceName: strings.TrimSpace(tgt.Name), Online: live != nil, Mode: "git", Source: l.source(uid)}
	if l.mode == "folder" {
		out.Mode = "folder"
	}
	if live == nil {
		return out
	}
	device, why, update := s.handsOver(tgt)
	if out.Refused, out.NeedsUpdate = why, update; why != "" || out.Mode == "folder" {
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
