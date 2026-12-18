package sandbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// MaxBuildLogBytes caps a stored build log (the tail is kept).
const MaxBuildLogBytes = 256 << 10

// SetupRunner runs a project's environment setup inside a sandbox (clone + initialize) and the
// secrets scrub before a snapshot. The API layer provides it (it knows projects, environments
// and credentials).
type SetupRunner interface {
	RunSetup(ctx context.Context, st *Started, job SetupJob, log func(string)) (SetupResult, error)
	// Scrub removes injected secrets and session state and verifies they are gone. A snapshot is
	// never taken when it returns an error.
	Scrub(ctx context.Context, st *Started, log func(string)) error
}

// SetupJob says what to set up.
type SetupJob struct {
	ProjectID   string
	WorkspaceID string
	Repo        string // normalized remote
	Branch      string
}

// SetupResult is a finished setup.
type SetupResult struct {
	SourceCommit     string
	OtherRepoCommits map[string]string
	InputsHash       string
}

// RepoInfo describes a project's primary repository for snapshot decisions.
type RepoInfo struct {
	Repo          string // normalized remote ("" = no repo: no snapshots)
	DefaultBranch string
	// InputsHash returns the setup-inputs hash (env version, template, size, lockfile blob
	// SHAs) at a branch; "" when unknown.
	InputsHash func(ctx context.Context, branch string) string
	// Enabled: "Use cloud snapshots" (environment toggle).
	Enabled bool
}

// SetSetupRunner wires the setup runner (nil disables prebuilds).
func (s *Service) SetSetupRunner(r SetupRunner) {
	s.mu.Lock()
	s.setup = r
	s.mu.Unlock()
}

func (s *Service) setupRunner() SetupRunner {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setup
}

// SnapshotsSupported reports whether any usable service can make snapshots.
func (s *Service) SnapshotsSupported() bool {
	for _, e := range s.entries() {
		if e != nil && e.row.Enabled && e.driver != nil && e.driver.Capabilities().Snapshots {
			return true
		}
	}
	return false
}

// PlanSnapshots decides, at thread start, which prebuild to queue (design: the default branch on
// first use or when its inputs changed; a branch snapshot only when the branch's inputs differ
// from the default branch's). It never blocks the turn.
func (s *Service) PlanSnapshots(ctx context.Context, projectID, workspaceID string, repo RepoInfo, branch string) {
	if !repo.Enabled || repo.Repo == "" || s.setupRunner() == nil || !s.SnapshotsSupported() {
		return
	}
	def := repo.DefaultBranch
	if def == "" {
		return
	}
	mainRow, err := s.db.EnsureCloudSnapshot(ctx, newSnapshotID(), workspaceID, repo.Repo, def, true)
	if err != nil {
		s.logf("cloud: ensure snapshot %s@%s: %v", repo.Repo, def, err)
		return
	}
	defHash := ""
	if repo.InputsHash != nil {
		defHash = repo.InputsHash(ctx, def)
	}
	switch {
	case mainRow.SnapshotRef == "" && (mainRow.Status == string(protocol.CloudSnapshotNone) || mainRow.Status == string(protocol.CloudSnapshotMissing)):
		s.QueuePrebuild(ctx, projectID, mainRow.ID, protocol.CloudTriggerFirstUse)
	case mainRow.SnapshotRef != "" && defHash != "" && mainRow.InputsHash != "" && defHash != mainRow.InputsHash:
		s.QueuePrebuild(ctx, projectID, mainRow.ID, protocol.CloudTriggerLockfile)
	}
	if branch == "" || branch == def || repo.InputsHash == nil {
		return
	}
	brHash := repo.InputsHash(ctx, branch)
	if brHash == "" || brHash == defHash {
		return // same setup inputs: reuse the default-branch snapshot
	}
	existing, err := s.db.GetCloudSnapshotByKey(ctx, workspaceID, repo.Repo, branch)
	if err == nil && existing.SnapshotRef != "" && existing.InputsHash == brHash {
		return
	}
	brRow, err := s.db.EnsureCloudSnapshot(ctx, newSnapshotID(), workspaceID, repo.Repo, branch, false)
	if err != nil {
		return
	}
	trigger := protocol.CloudTriggerBranch
	if brRow.SnapshotRef != "" {
		trigger = protocol.CloudTriggerLockfile
	}
	s.QueuePrebuild(ctx, projectID, brRow.ID, trigger)
}

// RebuildSnapshot queues a manual rebuild of a branch's snapshot (default branch when "").
func (s *Service) RebuildSnapshot(ctx context.Context, projectID, workspaceID string, repo RepoInfo, branch string) (db.CloudSnapshotRow, error) {
	if repo.Repo == "" {
		return db.CloudSnapshotRow{}, errors.New("this project has no repository")
	}
	if s.setupRunner() == nil || !s.SnapshotsSupported() {
		return db.CloudSnapshotRow{}, errors.New("cloud snapshots aren't available on this server")
	}
	if branch == "" {
		branch = repo.DefaultBranch
	}
	row, err := s.db.EnsureCloudSnapshot(ctx, newSnapshotID(), workspaceID, repo.Repo, branch, branch == repo.DefaultBranch)
	if err != nil {
		return row, err
	}
	s.QueuePrebuild(ctx, projectID, row.ID, protocol.CloudTriggerManual)
	return s.db.GetCloudSnapshot(ctx, row.ID)
}

// QueuePrebuild queues a build of snapshotID and starts it in the background (single-flight per
// snapshot; a trigger during a build runs after it).
func (s *Service) QueuePrebuild(ctx context.Context, projectID, snapshotID, trigger string) {
	row, queued, err := s.db.QueueCloudSnapshotBuild(ctx, snapshotID, projectID, trigger)
	if err != nil {
		s.logf("cloud: queue prebuild %s: %v", snapshotID, err)
		return
	}
	s.emitSnapshot(ctx, row, false)
	if !queued {
		return
	}
	s.startBuild(snapshotID)
}

func (s *Service) startBuild(snapshotID string) {
	s.mu.Lock()
	if s.building[snapshotID] {
		s.mu.Unlock()
		return
	}
	s.building[snapshotID] = true
	s.mu.Unlock()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			s.mu.Lock()
			delete(s.building, snapshotID)
			s.mu.Unlock()
		}()
		for {
			pending := s.runBuild(context.Background(), snapshotID)
			if pending == "" {
				return
			}
		}
	}()
}

// buildLog keeps a tail-capped build log.
type buildLog struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *buildLog) Line(s string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.b.WriteString(time.Now().UTC().Format("15:04:05 "))
	l.b.WriteString(s)
	l.b.WriteByte('\n')
	if l.b.Len() > MaxBuildLogBytes {
		tail := l.b.String()[l.b.Len()-MaxBuildLogBytes:]
		l.b.Reset()
		l.b.WriteString(tail)
	}
}

func (l *buildLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// runBuild executes one queued build: a prebuild sandbox runs the setup, is snapshotted and
// killed; the snapshot replaces the key's previous one. Returns the pending trigger ("" = done).
func (s *Service) runBuild(ctx context.Context, snapshotID string) string {
	snap, err := s.db.GetCloudSnapshot(ctx, snapshotID)
	if err != nil {
		return ""
	}
	runner := s.setupRunner()
	if runner == nil {
		return ""
	}
	if ok, err := s.db.StartCloudSnapshotBuild(ctx, snapshotID, "", s.now()); err != nil || !ok {
		return ""
	}
	s.snapshotChanged(ctx, snapshotID, false)
	logs := &buildLog{}
	logs.Line(fmt.Sprintf("prebuild %s@%s (trigger %s)", snap.Repo, snap.Branch, snap.Trigger))
	finish := func(r db.CloudSnapshotResult) string {
		r.Log = logs.String()
		r.FinishedAt = s.now()
		pending, err := s.db.FinishCloudSnapshotBuild(context.Background(), snapshotID, r)
		if err != nil {
			s.logf("cloud: finish prebuild %s: %v", snapshotID, err)
		}
		s.snapshotChanged(context.Background(), snapshotID, false)
		return pending
	}
	st, err := s.Ensure(ctx, StartRequest{WorkspaceID: snap.WorkspaceID, ProjectID: snap.BuildProjectID, Kind: protocol.CloudSandboxKindPrebuild,
		Size: firstNonEmpty(snap.Size, s.cfg.DefaultSize), NoSnapshot: true,
		Progress: func(stage, message string, sb *db.CloudSandboxRow) {
			if sb != nil && sb.ID != "" {
				_ = s.db.SetCloudSnapshotBuildSandbox(context.Background(), snapshotID, sb.ID)
			}
			logs.Line(message)
		}})
	if err != nil {
		logs.Line("couldn't start a sandbox: " + err.Error())
		var ge *GateError
		if errors.As(err, &ge) {
			logs.Line("request id " + ge.RequestID)
		}
		return finish(db.CloudSnapshotResult{OK: false, Error: "couldn't start a sandbox: " + err.Error()})
	}
	_ = s.db.SetCloudSnapshotBuildSandbox(ctx, snapshotID, st.Row.ID)
	release := s.Hold(ctx, st, "prebuild", "")
	killBuild := func() {
		release(context.Background())
		_, _ = s.Kill(context.Background(), st.Row.ID, Actor{Kind: protocol.CloudActorSystem}, protocol.CloudEndPrebuildDone)
	}
	logs.Line(fmt.Sprintf("sandbox %s (request id %s) on %s", st.Row.ID, st.Row.RequestID, st.Row.ServiceID))
	_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: st.Row.ID, Type: protocol.CloudEventSetupStarted, Data: map[string]any{"repo": snap.Repo, "branch": snap.Branch}})
	t0 := s.now()
	res, err := runner.RunSetup(ctx, st, SetupJob{ProjectID: snap.BuildProjectID, WorkspaceID: snap.WorkspaceID, Repo: snap.Repo, Branch: snap.Branch}, logs.Line)
	_ = s.db.UpdateCloudSnapshotLog(ctx, snapshotID, logs.String())
	_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: st.Row.ID, Type: protocol.CloudEventSetupFinished,
		Data: map[string]any{"ok": err == nil, "duration_ms": s.now().Sub(t0).Milliseconds(), "error": errString(err)}})
	if err != nil {
		logs.Line("setup failed: " + err.Error())
		killBuild()
		return finish(db.CloudSnapshotResult{OK: false, Error: "setup failed: " + err.Error()})
	}
	e := s.entry(st.Row.ServiceID)
	var sn Snapshotter
	ok := false
	if e != nil && e.driver != nil {
		sn, ok = e.driver.(Snapshotter)
	}
	if !ok || !e.driver.Capabilities().Snapshots {
		killBuild()
		return finish(db.CloudSnapshotResult{OK: false, Error: "this service can't take snapshots"})
	}
	logs.Line("taking snapshot")
	name := SnapshotName(snap.WorkspaceID, snap.Repo, snap.Branch)
	logs.Line("scrubbing secrets")
	if err := runner.Scrub(ctx, st, logs.Line); err != nil {
		logs.Line("scrub failed: " + err.Error())
		_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: st.Row.ID, Type: protocol.CloudEventSnapshotFailed, Data: map[string]any{"error": "scrub: " + err.Error()}})
		killBuild()
		return finish(db.CloudSnapshotResult{OK: false, Error: "couldn't verify the secrets scrub: " + err.Error()})
	}
	ref, cres, err := sn.CreateSnapshot(ctx, CallMeta{RequestID: st.Row.RequestID}, st.Conn, SnapshotSpec{Name: name, Memory: false})
	if err != nil {
		logs.Line("snapshot failed: " + err.Error())
		_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: st.Row.ID, Type: protocol.CloudEventSnapshotFailed, ProviderRequestID: firstNonEmpty(ProviderRequestIDOf(err), cres.ProviderRequestID),
			Data: map[string]any{"error": err.Error()}})
		killBuild()
		return finish(db.CloudSnapshotResult{OK: false, Error: "snapshot failed: " + err.Error()})
	}
	_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: st.Row.ID, Type: protocol.CloudEventSnapshotSaved, ProviderRequestID: cres.ProviderRequestID,
		Data: map[string]any{"snapshot_ref": ref.Ref, "size_bytes": ref.SizeBytes, "snapshot_id": snapshotID}})
	logs.Line("snapshot " + ref.Ref)
	killBuild()
	return finish(db.CloudSnapshotResult{OK: true, Provider: st.Row.Provider, ServiceID: st.Row.ServiceID, Size: st.Row.Size, SnapshotRef: ref.Ref,
		SnapshotAt: s.now(), Bytes: ref.SizeBytes, SourceCommit: res.SourceCommit, OtherRepoCommits: res.OtherRepoCommits, InputsHash: res.InputsHash})
}

func newSnapshotID() string { return randomID("snp_", 20) }

// SnapshotName is the E2B named-snapshot name for a key: "ton618-<repo-slug>:<branch-slug>".
// Name and tag keep [a-z0-9_-] (lowercased, other runs → "-"); long parts are cut and get a
// short hash so different keys never collide. The workspace is part of the hash so two
// workspaces on the same endpoint never share a name.
func SnapshotName(workspaceID, repo, branch string) string {
	repoPart := repo
	if i := strings.Index(repoPart, "/"); i >= 0 && strings.Contains(repoPart[:i], ".") {
		repoPart = repoPart[i+1:] // drop the host: github.com/acme/web → acme/web
	}
	name := slugPart(repoPart, 48)
	tag := slugPart(branch, 48)
	h := shortHash(workspaceID + "|" + repo)[:6]
	return "ton618-" + name + "-" + h + ":" + tag
}

func slugPart(s string, max int) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_'
		if ok {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		out = "x"
	}
	if len(out) > max {
		out = strings.Trim(out[:max-7], "-") + "-" + shortHash(s)[:6]
	}
	return out
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:12]
}

// InputsHash hashes setup inputs (env version, template, size, lockfile blob SHAs) stably.
func InputsHash(envVersion int, template, size string, lockfiles map[string]string) string {
	keys := make([]string, 0, len(lockfiles))
	for k := range lockfiles {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	canon := struct {
		Env   int        `json:"env"`
		Tpl   string     `json:"tpl"`
		Size  string     `json:"size"`
		Locks [][]string `json:"locks"`
	}{Env: envVersion, Tpl: template, Size: size}
	for _, k := range keys {
		canon.Locks = append(canon.Locks, []string{k, lockfiles[k]})
	}
	b, _ := json.Marshal(canon)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// LockfileNames are the files whose content changes trigger a refresh / rebuild.
var LockfileNames = []string{"package-lock.json", "pnpm-lock.yaml", "yarn.lock", "bun.lock", "bun.lockb", "go.sum",
	"Cargo.lock", "poetry.lock", "uv.lock", "requirements.txt", "Gemfile.lock", ".ton618/setup.json"}

// ProjectSnapshots lists the snapshots of a repo for a project page.
func (s *Service) ProjectSnapshots(ctx context.Context, projectID, workspaceID string, repo RepoInfo) (protocol.CloudProjectSnapshots, error) {
	out := protocol.CloudProjectSnapshots{ProjectID: projectID, Supported: s.SnapshotsSupported() && s.setupRunner() != nil, Enabled: repo.Enabled,
		Repo: repo.Repo, DefaultBranch: repo.DefaultBranch, Snapshots: []protocol.CloudSnapshot{}, ExpireAfterSeconds: int64(s.cfg.SnapshotExpireAfter / time.Second)}
	if repo.Repo == "" {
		return out, nil
	}
	rows, err := s.db.ListCloudSnapshotsForRepo(ctx, workspaceID, repo.Repo)
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		out.Snapshots = append(out.Snapshots, s.SnapshotView(r))
	}
	return out, nil
}

// RecoverBuilds fails builds left running by a dead process (call at startup).
func (s *Service) RecoverBuilds(ctx context.Context) {
	if n, err := s.db.FailStaleCloudSnapshotBuilds(ctx, s.now().Add(time.Second)); err == nil && n > 0 {
		s.logf("cloud: %d snapshot builds were interrupted by a restart", n)
	}
	// Builds queued but never started (a restart in between) start now.
	rows, err := s.db.ListBuildingCloudSnapshots(ctx)
	if err != nil {
		return
	}
	for _, r := range rows {
		if r.Status == string(protocol.CloudSnapshotQueued) && r.BuildProjectID != "" {
			s.startBuild(r.ID)
		}
	}
}
