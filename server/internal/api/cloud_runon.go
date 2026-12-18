package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Continue in cloud (TON-203): a thread "in the cloud" points at its workspace's cloud target;
// the turn coordinator starts or resumes the thread's sandbox at turn start.

// cloudEnabled reports whether Cloud (sandboxes) is on.
func (s *Server) cloudEnabled() bool { return s.cloud != nil && s.cloud.Enabled() }

// cloudTargetFor returns the caller workspace's cloud target id (creating it on first use).
// It writes the error and returns ok=false when Cloud is off or a turn token may not use it.
func (s *Server) cloudTargetFor(ctx context.Context, w http.ResponseWriter, r *http.Request, wsID string) (string, bool) {
	if !s.cloudEnabled() {
		writeError(w, http.StatusServiceUnavailable, protocol.CloudErrUnavailable, "Cloud is not enabled on this server")
		return "", false
	}
	tgt, err := s.db.EnsureCloudTarget(ctx, wsID)
	if err != nil {
		handleDBError(w, err, "could not prepare the cloud target")
		return "", false
	}
	return tgt.ID, true
}

// isCloudTargetID reports whether id is a workspace cloud target.
func isCloudTargetID(id string) bool { return db.IsCloudTargetID(id) }

// turnMayUseCloud: a turn token may put a thread in the cloud only when its own thread runs
// there (a cloud captain's crew); otherwise only people choose Cloud.
func (s *Server) turnMayUseCloud(ctx context.Context, p auth.Principal) bool {
	if p.Kind != auth.PrincipalTurn {
		return true
	}
	own, err := s.db.GetThread(ctx, p.ThreadID)
	return err == nil && isCloudTargetID(own.TargetID)
}

// endCloudSandbox ends a thread's live sandbox (it moved to a device, was archived or deleted).
func (s *Server) endCloudSandbox(ctx context.Context, threadID, reason string) {
	if s.cloud == nil {
		return
	}
	s.cloud.EndThread(context.WithoutCancel(ctx), threadID, reason)
}

// errSandboxNotRunning: a cloud thread's sandbox is paused, ended or not started; target routes
// answer without resuming it (a message resumes or starts one).
var errSandboxNotRunning = errors.New("this thread's cloud sandbox is not running; send a message to start it")

// cloudExecTarget resolves a cloud thread's live, running sandbox to its agent's target.
func (s *Server) cloudExecTarget(ctx context.Context, tgtCfg protocol.ExecutionTarget, threadID string) (protocol.ExecutionTarget, target.ExecutionTarget, error) {
	if s.cloud == nil || strings.TrimSpace(threadID) == "" {
		return tgtCfg, nil, errSandboxNotRunning
	}
	row, err := s.db.GetLiveThreadSandbox(ctx, threadID)
	if err != nil || row.State != protocol.CloudSandboxRunning || row.WorkspaceID != tgtCfg.WorkspaceID {
		return tgtCfg, nil, errSandboxNotRunning
	}
	nodeID := sandbox.NodeIDFor(row.ID)
	rt, err := node.ResolveNode(s.nodeLookup(), nodeID)
	if err != nil {
		return tgtCfg, nil, errSandboxNotRunning
	}
	cfg := tgtCfg
	cfg.NodeID = nodeID
	execCfg := cfg
	execCfg.Kind = protocol.TargetKindLocal
	et, err := rt.Target(execCfg)
	if err != nil {
		return cfg, nil, err
	}
	return cfg, et, nil
}

// execTargetForThread is execTargetFor for a thread: a cloud thread resolves to its sandbox.
func (s *Server) execTargetForThread(ctx context.Context, t protocol.Thread) (protocol.ExecutionTarget, target.ExecutionTarget, error) {
	if isCloudTargetID(t.TargetID) {
		tgtCfg, err := s.db.GetTarget(ctx, t.TargetID)
		if err != nil {
			return protocol.ExecutionTarget{}, nil, err
		}
		return s.cloudExecTarget(ctx, tgtCfg, t.ID)
	}
	return s.execTargetFor(ctx, t.TargetID)
}

func writeSandboxNotRunning(w http.ResponseWriter) {
	writeError(w, http.StatusConflict, "sandbox_not_running", errSandboxNotRunning.Error())
}

// cloudThreadKey carries the thread a target route on the cloud target is for (?threadId=).
type cloudThreadKey struct{}

// withCloudThread returns the request context carrying ?threadId= for cloud target routes, after
// checking the caller may read that thread (unreadable = no thread = "not running").
func (s *Server) withCloudThread(r *http.Request) context.Context {
	ctx := r.Context()
	tid := strings.TrimSpace(r.URL.Query().Get("threadId"))
	if tid == "" || s.db == nil {
		return ctx
	}
	th, err := s.db.GetThread(ctx, tid)
	if err != nil || !s.canAccessThread(auth.FromContext(ctx), th) {
		return ctx
	}
	return context.WithValue(ctx, cloudThreadKey{}, th.ID)
}

// SetCloud wires the cloud sandbox service (nil = Cloud off).
func (s *Server) SetCloud(svc *sandbox.Service) { s.cloud = svc }

// CloudRepoInfo describes a project's primary repository for snapshot decisions: the
// normalized remote, its default branch, the setup-inputs hash (environment version, template,
// size) and whether "Use cloud snapshots" is on (the environment's prebuild toggle; on for a
// project without an environment yet, and new environments start with it on).
func (s *Server) CloudRepoInfo(ctx context.Context, proj protocol.Project) sandbox.RepoInfo {
	info := sandbox.RepoInfo{
		Repo:          protocol.NormalizeRepoRemote(proj.RepoURL),
		DefaultBranch: strings.TrimSpace(proj.DefaultBranch),
		Enabled:       true,
	}
	if info.DefaultBranch == "" {
		info.DefaultBranch = "main"
	}
	envVersion, size := 0, ""
	if s.db != nil {
		if env, err := s.db.GetEnvironmentByProject(ctx, proj.ID); err == nil {
			envVersion, size = env.CurrentVersion, strings.TrimSpace(env.Spec.Size)
			// "Use cloud snapshots" is the environment's prebuild toggle (on by default).
			info.Enabled = env.Spec.Prebuild.Enabled
		}
	}
	template := ""
	if s.cloud != nil {
		template = s.cloud.Config().Template
		if size == "" {
			size = s.cloud.Config().DefaultSize
		}
	}
	info.InputsHash = func(context.Context, string) string {
		return sandbox.InputsHash(envVersion, template, size, nil)
	}
	return info
}
