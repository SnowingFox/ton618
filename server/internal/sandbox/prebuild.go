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
	"github.com/SnowingFox/ton618/server/internal/gitperson"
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
	// Step reports the clone and initialize build steps (TON-209): ids SnapshotStepClone,
	// SnapshotStepInit; status running|completed|skipped|error; detail ("main @ a1b2c3d",
	// "skipped: no initialize script"). Nil-safe for callers that don't track steps.
	Step func(id, status, detail string)
}

func (j SetupJob) Report(id, status, detail string) {
	if j.Step != nil {
		j.Step(id, status, detail)
	}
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
	// NoSnapshots: the Git host wants none of its code in a snapshot, also not when somebody asks for one.
	NoSnapshots bool
}

// ErrNoSnapshotsHere: see RepoInfo.NoSnapshots.
var ErrNoSnapshotsHere = errors.New("this project's Git host doesn't allow cloud snapshots of its code")

// BuildSizer is an optional SetupRunner extension: the size a project's sandboxes start with now
// (its environment's override, "" = none). A build uses it, else the workspace default, else the
// deployment's: the same precedence the setup-inputs hash uses (TON-209).
type BuildSizer interface {
	ProjectSize(ctx context.Context, projectID string) string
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

// PlannedBuild is the snapshot build PlanSnapshots queued ("" ID = none).
type PlannedBuild struct {
	ID     string
	Branch string
}

// PlanSnapshots decides, at thread start, which prebuild to queue (design: the default branch on
// first use or when its inputs changed; a branch snapshot only when the branch's inputs differ
// from the default branch's). It never blocks the turn. It returns the build it queued (the
// branch one when both were), so the thread can link to it (TON-209).
func (s *Service) PlanSnapshots(ctx context.Context, projectID, workspaceID string, repo RepoInfo, branch string) PlannedBuild {
	var out PlannedBuild
	if !repo.Enabled || repo.NoSnapshots || repo.Repo == "" || s.setupRunner() == nil || !s.SnapshotsSupported() {
		return out
	}
	def := repo.DefaultBranch
	if def == "" {
		return out
	}
	mainRow, err := s.db.EnsureProjectCloudSnapshot(ctx, newSnapshotID(), workspaceID, projectID, repo.Repo, def, true)
	if err != nil {
		s.logf("cloud: ensure the snapshot of project %s: %v", projectID, err)
		return out
	}
	defHash := ""
	if repo.InputsHash != nil {
		defHash = repo.InputsHash(ctx, def)
	}
	switch {
	case mainRow.SnapshotRef == "" && (mainRow.Status == string(protocol.CloudSnapshotNone) || mainRow.Status == string(protocol.CloudSnapshotMissing)):
		s.QueuePrebuild(ctx, projectID, mainRow.ID, protocol.CloudTriggerFirstUse)
		out = PlannedBuild{ID: mainRow.ID, Branch: def}
	case mainRow.SnapshotRef != "" && defHash != "" && mainRow.InputsHash != "" && defHash != mainRow.InputsHash:
		s.QueuePrebuild(ctx, projectID, mainRow.ID, protocol.CloudTriggerLockfile)
		out = PlannedBuild{ID: mainRow.ID, Branch: def}
	case mainRow.SnapshotRef == "" && (mainRow.Status == string(protocol.CloudSnapshotQueued) || mainRow.Status == string(protocol.CloudSnapshotBuilding)):
		out = PlannedBuild{ID: mainRow.ID, Branch: def} // already building: link to it
	}
	if branch == "" || branch == def || repo.InputsHash == nil {
		return out
	}
	brHash := repo.InputsHash(ctx, branch)
	if brHash == "" || brHash == defHash {
		return out // same setup inputs: reuse the default-branch snapshot
	}
	existing, err := s.db.GetCloudSnapshotByKey(ctx, workspaceID, repo.Repo, branch)
	if err == nil && existing.SnapshotRef != "" && existing.InputsHash == brHash {
		return out
	}
	brRow, err := s.db.EnsureProjectCloudSnapshot(ctx, newSnapshotID(), workspaceID, projectID, repo.Repo, branch, false)
	if err != nil {
		return out
	}
	trigger := protocol.CloudTriggerBranch
	if brRow.SnapshotRef != "" {
		trigger = protocol.CloudTriggerLockfile
	}
	s.QueuePrebuild(ctx, projectID, brRow.ID, trigger)
	return PlannedBuild{ID: brRow.ID, Branch: branch}
}

// RebuildSnapshot queues a manual rebuild of a branch's snapshot (default branch when "").
func (s *Service) RebuildSnapshot(ctx context.Context, projectID, workspaceID string, repo RepoInfo, branch string) (db.CloudSnapshotRow, error) {
	if repo.Repo == "" {
		return db.CloudSnapshotRow{}, errors.New("this project has no repository")
	}
	if repo.NoSnapshots {
		return db.CloudSnapshotRow{}, ErrNoSnapshotsHere
	}
	if s.setupRunner() == nil || !s.SnapshotsSupported() {
		return db.CloudSnapshotRow{}, errors.New("cloud snapshots aren't available on this server")
	}
	if branch == "" {
		branch = repo.DefaultBranch
	}
	row, err := s.db.EnsureProjectCloudSnapshot(ctx, newSnapshotID(), workspaceID, projectID, repo.Repo, branch, branch == repo.DefaultBranch)
	if err != nil {
		return row, err
	}
	s.QueuePrebuild(ctx, projectID, row.ID, protocol.CloudTriggerManual)
	return s.db.GetCloudSnapshot(ctx, row.ID)
}

// QueuePrebuild queues a build of snapshotID and starts it in the background (single-flight per
// snapshot; a trigger during a build runs after it). It clones as ctx's gitperson.
func (s *Service) QueuePrebuild(ctx context.Context, projectID, snapshotID, trigger string) {
	if !s.Allows(gitperson.From(ctx)) {
		return
	}
	row, queued, err := s.db.QueueCloudSnapshotBuild(ctx, snapshotID, projectID, trigger, gitperson.From(ctx))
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
	if s.loopsStopped || s.building[snapshotID] {
		s.mu.Unlock()
		return
	}
	s.building[snapshotID] = true
	buildCtx := s.loopCtx
	s.wg.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		defer func() {
			s.mu.Lock()
			delete(s.building, snapshotID)
			s.mu.Unlock()
		}()
		for {
			s.waitForStartHold(buildCtx)
			if buildCtx.Err() != nil {
				return
			}
			pending := s.runBuild(buildCtx, snapshotID)
			if pending == "" || buildCtx.Err() != nil {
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

// buildSteps records a prebuild's steps (TON-209): start sandbox → clone → initialize → scrub →
// snapshot → saved, each with status, duration and detail, stored on the snapshot row (live, so
// the project page shows them while building) and on the build sandbox (/devices/cloud).
type buildSteps struct {
	s          *Service
	snapshotID string
	logs       *buildLog
	mu         sync.Mutex
	steps      []protocol.CheckoutStep
	started    map[string]time.Time
	requestID  string
}

var buildStepLabels = map[string]string{
	protocol.SnapshotStepStart:    "Start sandbox",
	protocol.SnapshotStepClone:    "Clone repository",
	protocol.SnapshotStepInit:     "Run initialize script",
	protocol.SnapshotStepScrub:    "Scrub secrets",
	protocol.SnapshotStepSnapshot: "Take snapshot",
	protocol.SnapshotStepSaved:    "Save snapshot",
}

func newBuildSteps(s *Service, snapshotID string, logs *buildLog) *buildSteps {
	b := &buildSteps{s: s, snapshotID: snapshotID, logs: logs, started: map[string]time.Time{}}
	for _, id := range []string{protocol.SnapshotStepStart, protocol.SnapshotStepClone, protocol.SnapshotStepInit,
		protocol.SnapshotStepScrub, protocol.SnapshotStepSnapshot, protocol.SnapshotStepSaved} {
		b.steps = append(b.steps, protocol.CheckoutStep{ID: id, Label: buildStepLabels[id], Status: protocol.CheckoutStepPending})
	}
	return b
}

// set updates one step (label "" keeps it) and persists the list.
func (b *buildSteps) set(id, label, status, detail string) {
	now := b.s.now()
	b.mu.Lock()
	for i := range b.steps {
		st := &b.steps[i]
		if st.ID != id {
			continue
		}
		if label != "" {
			st.Label = label
		}
		if detail != "" {
			st.Detail = detail
		}
		switch status {
		case protocol.CheckoutStepRunning:
			st.StartedAt = now.UTC().Format(time.RFC3339Nano)
			b.started[id] = now
		case protocol.CheckoutStepCompleted, protocol.CheckoutStepError, protocol.CheckoutStepSkipped:
			if st.Status == protocol.CheckoutStepError && status == protocol.CheckoutStepError && st.Output != "" {
				break // already failed with its log tail
			}
			st.CompletedAt = now.UTC().Format(time.RFC3339Nano)
			if t, ok := b.started[id]; ok && status != protocol.CheckoutStepSkipped {
				st.DurationMS = now.Sub(t).Milliseconds()
			}
			if status == protocol.CheckoutStepError {
				st.Output = lastLogLines(b.logs.String(), 12)
			}
		}
		st.Status = status
	}
	steps := append([]protocol.CheckoutStep(nil), b.steps...)
	reqID := b.requestID
	b.mu.Unlock()
	_ = b.s.db.SetCloudSnapshotBuildSteps(context.Background(), b.snapshotID, steps, reqID)
	b.s.snapshotChanged(context.Background(), b.snapshotID, false)
}

// failRunning marks the running step failed (or the first pending one when none runs).
func (b *buildSteps) failRunning(detail string) {
	b.mu.Lock()
	id, already := "", ""
	for _, st := range b.steps {
		if st.Status == protocol.CheckoutStepError && already == "" {
			already = st.ID
		}
		if st.Status == protocol.CheckoutStepRunning && id == "" {
			id = st.ID
		}
	}
	if id == "" && already == "" {
		for _, st := range b.steps {
			if st.Status == protocol.CheckoutStepPending {
				id = st.ID
				break
			}
		}
	}
	b.mu.Unlock()
	if already != "" {
		// The runner already reported the failed step (with its reason): keep it, and attach
		// the log tail to it.
		id, detail = already, ""
	}
	if id != "" {
		b.set(id, "", protocol.CheckoutStepError, detail)
	}
	// Steps after a failure never ran: drop their pending rows.
	b.mu.Lock()
	kept := b.steps[:0]
	for _, st := range b.steps {
		if st.Status != protocol.CheckoutStepPending {
			kept = append(kept, st)
		}
	}
	b.steps = kept
	steps := append([]protocol.CheckoutStep(nil), b.steps...)
	reqID := b.requestID
	b.mu.Unlock()
	_ = b.s.db.SetCloudSnapshotBuildSteps(context.Background(), b.snapshotID, steps, reqID)
}

func (b *buildSteps) list() []protocol.CheckoutStep {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]protocol.CheckoutStep(nil), b.steps...)
}

// lastLogLines is the tail of a build log (timestamps kept) for a failed step.
func lastLogLines(log string, n int) string {
	lines := strings.Split(strings.TrimRight(log, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// runBuild executes one queued build: a prebuild sandbox runs the setup, is snapshotted and
// killed; the snapshot replaces the key's previous one. Returns the pending trigger ("" = done).
func (s *Service) runBuild(ctx context.Context, snapshotID string) string {
	snap, err := s.db.GetCloudSnapshot(ctx, snapshotID)
	if err != nil {
		return ""
	}
	runner := s.setupRunner()
	if runner == nil || !s.Allows(snap.BuildUserID) {
		return ""
	}
	if ok, err := s.db.StartCloudSnapshotBuild(ctx, snapshotID, "", s.now()); err != nil || !ok {
		return ""
	}
	logs := &buildLog{}
	steps := newBuildSteps(s, snapshotID, logs)
	_ = s.db.SetCloudSnapshotBuildSteps(ctx, snapshotID, steps.list(), "")
	s.snapshotChanged(ctx, snapshotID, false)
	logs.Line(fmt.Sprintf("prebuild %s@%s (trigger %s)", snap.Repo, snap.Branch, snap.Trigger))
	var buildSandboxID string
	finish := func(r db.CloudSnapshotResult) string {
		r.Log = logs.String()
		r.FinishedAt = s.now()
		pending, err := s.db.FinishCloudSnapshotBuild(context.Background(), snapshotID, r)
		if err != nil {
			s.logf("cloud: finish prebuild %s: %v", snapshotID, err)
			// The row went while the build ran (its project was deleted or changed repository,
			// TON-212): the snapshot it just took belongs to nobody, so it is deleted too.
			if errors.Is(err, db.ErrNotFound) && r.OK && r.SnapshotRef != "" {
				if qerr := s.db.QueueOrphanSnapshotDelete(context.Background(), snap.WorkspaceID, r.ServiceID, r.SnapshotRef); qerr != nil {
					s.logf("cloud: queue delete of orphaned snapshot %s: %v", r.SnapshotRef, qerr)
				}
			}
		}
		if buildSandboxID != "" {
			// The build sandbox's detail reads its steps from the snapshot (by request id).
			if row, err := s.db.GetCloudSandbox(context.Background(), buildSandboxID); err == nil {
				s.emit(row)
			}
		}
		s.snapshotChanged(context.Background(), snapshotID, false)
		return pending
	}
	fail := func(detail, errMsg string) string {
		logs.Line(errMsg)
		steps.failRunning(detail)
		return finish(db.CloudSnapshotResult{OK: false, Error: errMsg})
	}
	steps.set(protocol.SnapshotStepStart, "", protocol.CheckoutStepRunning, "")
	st, err := s.Ensure(ctx, StartRequest{WorkspaceID: snap.WorkspaceID, ProjectID: snap.BuildProjectID, Kind: protocol.CloudSandboxKindPrebuild,
		Size: s.buildSize(ctx, runner, snap), NoSnapshot: true,
		Progress: func(stage, message string, sb *db.CloudSandboxRow) {
			if sb != nil && sb.ID != "" {
				buildSandboxID = sb.ID
				_ = s.db.SetCloudSnapshotBuildSandbox(context.Background(), snapshotID, sb.ID)
				if steps.requestID == "" && sb.RequestID != "" {
					steps.mu.Lock()
					steps.requestID = sb.RequestID
					steps.mu.Unlock()
					steps.set(protocol.SnapshotStepStart, "", protocol.CheckoutStepRunning, "request "+sb.RequestID)
				}
			}
			logs.Line(message)
		}})
	if errors.Is(err, ErrStartsHeld) {
		// A hold began after the build was claimed: it goes back in the queue and runs afterwards, here or
		// on the next server.
		if err := s.db.RequeueCloudSnapshotBuild(context.WithoutCancel(ctx), snapshotID); err != nil {
			s.logf("cloud: put snapshot build %s back in the queue: %v", snapshotID, err)
			return ""
		}
		s.snapshotChanged(context.WithoutCancel(ctx), snapshotID, false)
		return firstNonEmpty(snap.Trigger, "held") // run it again after the hold
	}
	if err != nil {
		var ge *GateError
		if errors.As(err, &ge) && ge.RequestID != "" {
			logs.Line("request id " + ge.RequestID)
		}
		return fail(lastLine(err.Error()), "couldn't start a sandbox: "+err.Error())
	}
	buildSandboxID = st.Row.ID
	steps.mu.Lock()
	steps.requestID = st.Row.RequestID
	steps.mu.Unlock()
	_ = s.db.SetCloudSnapshotBuildSandbox(ctx, snapshotID, st.Row.ID)
	release, herr := s.HoldChecked(ctx, st, "prebuild", "")
	killBuild := func() {
		kctx, kcancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer kcancel()
		if release != nil {
			release(kctx)
		}
		s.discard(st.Row, protocol.CloudEndPrebuildDone, "the build is over")
	}
	if herr != nil {
		killBuild()
		return fail(lastLine(herr.Error()), "couldn't hold build sandbox: "+herr.Error())
	}
	sizeLabel := st.Row.Size
	if sz, ok := s.cfg.SizeByID(st.Row.Size); ok {
		sizeLabel = sz.Label
	}
	steps.set(protocol.SnapshotStepStart, "", protocol.CheckoutStepCompleted, strings.Trim(sizeLabel+" · request "+st.Row.RequestID, " ·"))
	logs.Line(fmt.Sprintf("sandbox %s (request id %s) on %s", st.Row.ID, st.Row.RequestID, st.Row.ServiceID))
	_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: st.Row.ID, Type: protocol.CloudEventSetupStarted, Data: map[string]any{"repo": snap.Repo, "branch": snap.Branch}})
	t0 := s.now()
	steps.set(protocol.SnapshotStepClone, "Clone "+repoShortName(snap.Repo), protocol.CheckoutStepRunning, snap.Branch)
	res, err := runner.RunSetup(gitperson.With(ctx, snap.BuildUserID), st, SetupJob{ProjectID: snap.BuildProjectID, WorkspaceID: snap.WorkspaceID, Repo: snap.Repo, Branch: snap.Branch,
		Step: func(id, status, detail string) { steps.set(id, "", status, detail) }}, logs.Line)
	_ = s.db.UpdateCloudSnapshotLog(ctx, snapshotID, logs.String())
	_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: st.Row.ID, Type: protocol.CloudEventSetupFinished,
		Data: map[string]any{"ok": err == nil, "duration_ms": s.now().Sub(t0).Milliseconds(), "error": errString(err)}})
	if err != nil {
		killBuild()
		return fail(lastLine(err.Error()), "setup failed: "+err.Error())
	}
	e := s.entry(st.Row.ServiceID)
	var sn Snapshotter
	ok := false
	if e != nil && e.driver != nil {
		sn, ok = e.driver.(Snapshotter)
	}
	if !ok || !e.driver.Capabilities().Snapshots {
		killBuild()
		steps.set(protocol.SnapshotStepScrub, "", protocol.CheckoutStepSkipped, "skipped: no snapshot to take")
		return fail("this service can't take snapshots", "this service can't take snapshots")
	}
	name := SnapshotName(snap.WorkspaceID, snap.Repo, snap.Branch)
	logs.Line("scrubbing secrets")
	steps.set(protocol.SnapshotStepScrub, "", protocol.CheckoutStepRunning, "")
	if err := runner.Scrub(ctx, st, logs.Line); err != nil {
		logs.Line("scrub failed: " + err.Error())
		_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: st.Row.ID, Type: protocol.CloudEventSnapshotFailed, Data: map[string]any{"error": "scrub: " + err.Error()}})
		killBuild()
		return fail("couldn't verify the scrub", "couldn't verify the secrets scrub: "+err.Error())
	}
	steps.set(protocol.SnapshotStepScrub, "", protocol.CheckoutStepCompleted, "verified")
	logs.Line("taking snapshot " + name)
	steps.set(protocol.SnapshotStepSnapshot, "", protocol.CheckoutStepRunning, name)
	// The display name stays stable, but each build owns a distinct template. A late build or
	// an in-flight DELETE can never overwrite or remove a newer generation or a sibling tag.
	template := "ton618-" + slugPart(repoShortName(snap.Repo), 32) + "-" + randomID("", 20) + ":" + slugPart(snap.Branch, 48)
	ref, cres, err := sn.CreateSnapshot(ctx, CallMeta{RequestID: st.Row.RequestID}, st.Conn, SnapshotSpec{Name: template})
	if err != nil {
		_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: st.Row.ID, Type: protocol.CloudEventSnapshotFailed, ProviderRequestID: firstNonEmpty(ProviderRequestIDOf(err), cres.ProviderRequestID),
			Data: map[string]any{"error": err.Error()}})
		killBuild()
		return fail(lastLine(err.Error()), "snapshot failed: "+err.Error())
	}
	steps.set(protocol.SnapshotStepSnapshot, "", protocol.CheckoutStepCompleted, "")
	_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: st.Row.ID, Type: protocol.CloudEventSnapshotSaved, ProviderRequestID: cres.ProviderRequestID,
		Data: map[string]any{"snapshot_ref": ref.Ref, "size_bytes": ref.SizeBytes, "snapshot_id": snapshotID}})
	logs.Line("snapshot " + ref.Ref)
	saved := name
	if ref.SizeBytes > 0 {
		saved += " · " + formatBytes(ref.SizeBytes)
	}
	steps.set(protocol.SnapshotStepSaved, "Saved", protocol.CheckoutStepCompleted, saved)
	killBuild()
	return finish(db.CloudSnapshotResult{OK: true, Provider: st.Row.Provider, ServiceID: st.Row.ServiceID, Size: st.Row.Size, SnapshotRef: ref.Ref,
		Image: st.Image, SnapshotAt: s.now(), Bytes: ref.SizeBytes, SourceCommit: res.SourceCommit, OtherRepoCommits: res.OtherRepoCommits, InputsHash: res.InputsHash})
}

// buildSize is the size a build runs at: the project's override, else the workspace default,
// else the deployment's. Never the previous build's size, so a changed default rebuilds at it.
func (s *Service) buildSize(ctx context.Context, runner SetupRunner, snap db.CloudSnapshotRow) string {
	if bs, ok := runner.(BuildSizer); ok && snap.BuildProjectID != "" {
		if sz := strings.TrimSpace(bs.ProjectSize(ctx, snap.BuildProjectID)); sz != "" {
			if _, ok := s.cfg.SizeByID(sz); ok {
				return sz
			}
		}
	}
	return firstNonEmpty(s.WorkspaceDefaultSize(ctx, snap.WorkspaceID), s.cfg.DefaultSize)
}

// repoShortName is "acme/web" from "github.com/acme/web".
func repoShortName(repo string) string {
	if i := strings.Index(repo, "/"); i >= 0 && strings.Contains(repo[:i], ".") {
		return repo[i+1:]
	}
	return repo
}

// formatBytes is "1.2 GB", "340 MB", "12 KB".
func formatBytes(n int64) string {
	const k = 1024.0
	f := float64(n)
	switch {
	case f >= k*k*k:
		return fmt.Sprintf("%.1f GB", f/(k*k*k))
	case f >= k*k:
		return fmt.Sprintf("%.0f MB", f/(k*k))
	case f >= k:
		return fmt.Sprintf("%.0f KB", f/k)
	}
	return fmt.Sprintf("%d B", n)
}

func newSnapshotID() string { return randomID("snp_", 20) }

// SnapshotName is the stable display name for a key: "ton618-<repo-slug>:<branch-slug>".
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
	out := protocol.CloudProjectSnapshots{ProjectID: projectID, Supported: s.SnapshotsSupported() && s.setupRunner() != nil && !repo.NoSnapshots, Enabled: repo.Enabled,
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

// PrebuildSteps is a prebuild sandbox's build steps (from the snapshot it built, matched by
// request id; nil for thread sandboxes or a build that has since been replaced).
func (s *Service) PrebuildSteps(ctx context.Context, r db.CloudSandboxRow) []protocol.CheckoutStep {
	if r.Kind != string(protocol.CloudSandboxKindPrebuild) || r.RequestID == "" {
		return nil
	}
	snap, err := s.db.GetCloudSnapshotByBuildRequest(ctx, r.RequestID)
	if err != nil {
		return nil
	}
	return snap.BuildSteps
}
