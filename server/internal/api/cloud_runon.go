package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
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
	// In the background: an archived thread's work is saved first, and the request that ended it
	// doesn't wait on that. A sandbox that can't be saved is kept, paused, and the thread says so.
	go s.cloud.EndThread(context.WithoutCancel(ctx), threadID, reason)
}

// errSandboxNotRunning: a cloud thread's sandbox is paused, ended or not started; target routes
// answer without resuming it (a message resumes or starts one).
var errSandboxNotRunning = errors.New("this thread's cloud sandbox is not running; send a message to start it")

// cloudNotReady is errSandboxNotRunning for a running sandbox whose files are still being restored,
// or couldn't be: browsing it would show an empty folder as if it were the project.
type cloudNotReady struct{ msg string }

func (e cloudNotReady) Error() string        { return e.msg }
func (e cloudNotReady) Is(target error) bool { return target == errSandboxNotRunning }

func cloudReady(row db.CloudSandboxRow) error {
	switch {
	case row.State != protocol.CloudSandboxRunning:
		return errSandboxNotRunning
	case row.FilesState == protocol.CloudFilesRestoring:
		return cloudNotReady{"Restoring files. Try again in a moment."}
	case row.FilesState == protocol.CloudFilesFailed:
		return cloudNotReady{(&sandbox.FilesError{Reason: row.FilesError}).Error()}
	}
	return nil
}

// cloudExecTarget resolves a cloud thread's live, running sandbox to its agent's target.
func (s *Server) cloudExecTarget(ctx context.Context, tgtCfg protocol.ExecutionTarget, threadID string) (protocol.ExecutionTarget, target.ExecutionTarget, error) {
	if s.cloud == nil || strings.TrimSpace(threadID) == "" {
		return tgtCfg, nil, errSandboxNotRunning
	}
	row, err := s.db.GetLiveThreadSandbox(ctx, threadID)
	if err != nil || row.WorkspaceID != tgtCfg.WorkspaceID {
		return tgtCfg, nil, errSandboxNotRunning
	}
	if err := cloudReady(row); err != nil {
		return tgtCfg, nil, err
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

// execTargetForThread is execTargetFor for a thread: a cloud thread (or its side thread) resolves
// to the owner thread's sandbox.
func (s *Server) execTargetForThread(ctx context.Context, t protocol.Thread) (protocol.ExecutionTarget, target.ExecutionTarget, error) {
	if isCloudTargetID(t.TargetID) {
		tgtCfg, err := s.db.GetTarget(ctx, t.TargetID)
		if err != nil {
			return protocol.ExecutionTarget{}, nil, err
		}
		ownerID := t.ID
		if strings.TrimSpace(t.ParentThreadID) != "" {
			parent, ok := s.sideThreadParent(ctx, t)
			if !ok {
				return tgtCfg, nil, errSandboxNotRunning
			}
			ownerID = parent.ID
		}
		return s.cloudExecTarget(ctx, tgtCfg, ownerID)
	}
	return s.execTargetFor(ctx, t.TargetID)
}

func writeSandboxNotRunning(w http.ResponseWriter, err error) {
	if err == nil {
		err = errSandboxNotRunning
	}
	writeError(w, http.StatusConflict, "sandbox_not_running", err.Error())
}

// cloudNotReadyReason says why targetRuntimeFor found no sandbox for a cloud target request.
func (s *Server) cloudNotReadyReason(r *http.Request) error {
	if id := cloudThreadOf(s.withCloudThread(r)); id != "" {
		if row, err := s.db.GetLiveThreadSandbox(r.Context(), id); err == nil {
			return cloudReady(row)
		}
	}
	return errSandboxNotRunning
}

// cloudThreadKey carries the thread a target route on the cloud target is for (?threadId=).
type cloudThreadKey struct{}

// withCloudThread returns the request context carrying ?threadId= for cloud target routes, after
// checking the caller may use that thread's sandbox: read access for reads, write access for
// anything else; a turn token only its own thread. Otherwise no thread = "not running".
func (s *Server) withCloudThread(r *http.Request) context.Context {
	ctx := r.Context()
	if s.db == nil {
		return ctx
	}
	p := auth.FromContext(ctx)
	allowed := func(th protocol.Thread) bool {
		if p.Kind == auth.PrincipalTurn && th.ID != p.ThreadID {
			return false
		}
		if !s.canAccessThread(p, th) {
			return false
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !s.canWriteThread(ctx, writerPrincipal(r), th) {
			return false
		}
		return true
	}
	if tid := strings.TrimSpace(r.URL.Query().Get("threadId")); tid != "" {
		if th, err := s.db.GetThread(ctx, tid); err == nil && allowed(th) {
			ownerID := th.ID
			if strings.TrimSpace(th.ParentThreadID) != "" {
				// Side threads are strictly read-only: never route mutating target requests via a side thread.
				if r.Method != http.MethodGet && r.Method != http.MethodHead {
					return ctx
				}
				parent, ok := s.sideThreadParent(ctx, th)
				if !ok {
					return ctx
				}
				ownerID = parent.ID
			}
			s.noteCloudUse(r, ownerID)
			return context.WithValue(ctx, cloudThreadKey{}, ownerID)
		}
		return ctx
	}
	// No ?threadId=: the thread whose worktree (or cwd) is the directory asked about. Every
	// cloud thread works on its own branch, so its worktree path names it.
	cwd := strings.TrimSpace(r.URL.Query().Get("cwd"))
	if cwd == "" {
		var body struct {
			Cwd string `json:"cwd"`
		}
		if r.Body != nil && r.Method != http.MethodGet {
			if raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20)); err == nil {
				_ = json.Unmarshal(raw, &body)
				r.Body = io.NopCloser(bytes.NewReader(raw))
			}
		}
		cwd = body.Cwd
	}
	threads, err := s.db.CloudThreadsAtCwd(ctx, s.callerWorkspaceID(r), cwd)
	if err != nil {
		return ctx
	}
	for _, th := range threads {
		if allowed(th) {
			s.noteCloudUse(r, th.ID)
			return context.WithValue(ctx, cloudThreadKey{}, th.ID)
		}
	}
	return ctx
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
			size = firstNonEmptyString(s.cloud.WorkspaceDefaultSize(ctx, proj.WorkspaceID), s.cloud.Config().DefaultSize)
		}
	}
	wsID, repoURL := proj.WorkspaceID, proj.RepoURL
	info.InputsHash = func(ctx context.Context, branch string) string {
		lock, ok := s.lockfileBlobs(ctx, wsID, repoURL, branch)
		if !ok {
			return "" // unknown: callers treat it as "can't tell" (no skip, no branch snapshot)
		}
		return sandbox.InputsHash(envVersion, template, size, lock)
	}
	return info
}

// lockfileBlobs returns the blob SHAs of the repo's lockfiles at branch (path → sha), read from
// GitHub's tree API with the workspace's App token. Cached per (repo, branch) for a minute.
func (s *Server) lockfileBlobs(ctx context.Context, workspaceID, repoURL, branch string) (map[string]string, bool) {
	slug := githubapp.RepoSlugFromURL(repoURL)
	branch = strings.TrimSpace(branch)
	if slug == "" || branch == "" {
		return nil, false
	}
	key := workspaceID + "\x00" + slug + "\x00" + branch
	if v, ok := lockfileCache.get(key); ok {
		return v, true
	}
	auth := s.cloneAuthFor(ctx, workspaceID, repoURL)
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, "https://api.github.com/repos/"+slug+"/git/trees/"+url.PathEscape(branch)+"?recursive=1", nil)
	if err != nil {
		return nil, false
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if auth.Token != "" {
		req.Header.Set("Authorization", "Bearer "+auth.Token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false
	}
	var tree struct {
		Tree []struct {
			Path string `json:"path"`
			Type string `json:"type"`
			SHA  string `json:"sha"`
		} `json:"tree"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&tree); err != nil {
		return nil, false
	}
	want := map[string]bool{}
	for _, n := range sandbox.LockfileNames {
		want[n] = true
	}
	out := map[string]string{}
	for _, e := range tree.Tree {
		if e.Type != "blob" {
			continue
		}
		base := e.Path
		if i := strings.LastIndex(base, "/"); i >= 0 {
			base = base[i+1:]
		}
		// Lockfiles at any depth up to three levels (monorepo packages), and the setup file.
		if want[e.Path] || (want[base] && strings.Count(e.Path, "/") <= 3) {
			out[e.Path] = e.SHA
		}
	}
	lockfileCache.put(key, out)
	return out, true
}

// lockfileCache keeps lockfile blob maps for a minute (a turn start asks twice: default branch
// and thread branch).
var lockfileCache = &ttlCache{ttl: time.Minute, m: map[string]ttlEntry{}}

type ttlEntry struct {
	v  map[string]string
	at time.Time
}

type ttlCache struct {
	mu  sync.Mutex
	ttl time.Duration
	m   map[string]ttlEntry
}

func (c *ttlCache) get(k string) (map[string]string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[k]
	if !ok || time.Since(e.at) > c.ttl {
		return nil, false
	}
	return e.v, true
}

func (c *ttlCache) put(k string, v map[string]string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.m) > 512 {
		c.m = map[string]ttlEntry{}
	}
	c.m[k] = ttlEntry{v: v, at: time.Now()}
}

func cloudThreadOf(ctx context.Context) string {
	id, _ := ctx.Value(cloudThreadKey{}).(string)
	return id
}

// targetRuntimeFor resolves the node and the target config to run tgtCfg's commands on for a
// request: the workspace cloud target resolves the running sandbox of ?threadId= (its config
// re-pointed at the sandbox's node, kind local); every other target its own node.
func (s *Server) targetRuntimeFor(r *http.Request, tgtCfg protocol.ExecutionTarget) (node.NodeRuntime, protocol.ExecutionTarget, bool) {
	if tgtCfg.Kind != protocol.TargetKindCloud {
		rt, ok := s.resolveTargetNode(tgtCfg)
		return rt, tgtCfg, ok
	}
	threadID := cloudThreadOf(s.withCloudThread(r))
	if s.cloud == nil || threadID == "" {
		return nil, tgtCfg, false
	}
	row, err := s.db.GetLiveThreadSandbox(r.Context(), threadID)
	if err != nil || cloudReady(row) != nil || row.WorkspaceID != tgtCfg.WorkspaceID {
		return nil, tgtCfg, false
	}
	nodeID := sandbox.NodeIDFor(row.ID)
	rt, err := node.ResolveNode(s.nodeLookup(), nodeID)
	if err != nil {
		return nil, tgtCfg, false
	}
	cfg := tgtCfg
	cfg.NodeID, cfg.Kind = nodeID, protocol.TargetKindLocal
	return rt, cfg, true
}

// cloudThreadBranch is the branch a cloud thread works on: its own when it names one other than
// the project's default branch, else a new "ton618/<title-slug>-<random>" branch (created from
// the default branch by the first turn).
func (s *Server) cloudThreadBranch(ctx context.Context, projectID, branch, title string) string {
	branch = strings.TrimSpace(branch)
	def := "main"
	if projectID != "" && s.db != nil {
		if p, err := s.db.GetProject(ctx, projectID); err == nil && strings.TrimSpace(p.DefaultBranch) != "" {
			def = strings.TrimSpace(p.DefaultBranch)
		}
	}
	if branch != "" && branch != def {
		return branch
	}
	slug := slugifyBranchSegment(title, 32)
	if slug == "" || slug == "new-thread" {
		slug = "cloud"
	}
	return "ton618/" + slug + "-" + strings.ToLower(sandbox.NewRequestID()[4:10])
}
