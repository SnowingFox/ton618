package sandbox

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A project has one snapshot, for everybody in its workspace (TON-614): built from the default branch as it is on the Git
// host, and replaced by the next build. No thread's branch or folder ever gets into one, and no other project starts from it,
// also not one of the same repository: its setup is another.

const (
	// snapshotGap is the least time between two builds that nobody asked for. Until then a thread whose setup inputs differ
	// runs the setup itself.
	snapshotGap = time.Hour
	// snapshotAge: when the default branch has moved on, a snapshot older than this is built again.
	snapshotAge = 24 * time.Hour
	// snapshotTakes is how long a provider may take for one.
	snapshotTakes = 10 * time.Minute

	noSnapshotRoom = "there is no room for a snapshot right now"
)

// PlannedBuild is the snapshot build PlanSnapshots queued ("" ID = none).
type PlannedBuild struct {
	ID     string
	Branch string
}

// DefaultBranchNow is the default branch as a thread has just fetched it. "" = not known.
type DefaultBranchNow struct{ Commit, InputsHash string }

// PlanSnapshots decides, once a thread has fetched the repository, whether the project's snapshot is built (again). It returns
// the build that the thread can link to (TON-209).
func (s *Service) PlanSnapshots(ctx context.Context, projectID, workspaceID string, repo RepoInfo, now DefaultBranchNow) PlannedBuild {
	if !repo.Enabled || repo.NoSnapshots || repo.Repo == "" || repo.DefaultBranch == "" || s.setupRunner() == nil || !s.SnapshotsSupported() {
		return PlannedBuild{}
	}
	row, err := s.db.EnsureProjectCloudSnapshot(ctx, newSnapshotID(), workspaceID, projectID, repo.Repo, repo.DefaultBranch)
	if err != nil {
		s.logf("cloud: ensure the snapshot of project %s: %v", projectID, err)
		return PlannedBuild{}
	}
	planned := PlannedBuild{ID: row.ID, Branch: row.Branch}
	if building(row) {
		if row.SnapshotRef != "" {
			return PlannedBuild{}
		}
		return planned // link to it
	}
	trigger := s.rebuildFor(row, now)
	if trigger == "" || !s.anySnapshotRoom(ctx, row) {
		return PlannedBuild{}
	}
	s.QueuePrebuild(ctx, row.ID, trigger)
	return planned
}

func building(row db.CloudSnapshotRow) bool {
	return row.Status == string(protocol.CloudSnapshotQueued) || row.Status == string(protocol.CloudSnapshotBuilding)
}

// rebuildFor is the reason to build row again, "" = none.
func (s *Service) rebuildFor(row db.CloudSnapshotRow, now DefaultBranchNow) string {
	if row.BuildFinishedAt != nil && s.now().Sub(*row.BuildFinishedAt) < snapshotGap && row.Status != string(protocol.CloudSnapshotMissing) {
		return ""
	}
	switch {
	case row.SnapshotRef == "" && row.Status == string(protocol.CloudSnapshotMissing):
		return protocol.CloudTriggerBroken
	case row.SnapshotRef == "":
		return protocol.CloudTriggerFirstUse
	case now.InputsHash != "" && now.InputsHash != row.InputsHash:
		return protocol.CloudTriggerLockfile
	case now.Commit != "" && now.Commit != row.SourceCommit && (row.SnapshotAt == nil || s.now().Sub(*row.SnapshotAt) >= snapshotAge):
		return protocol.CloudTriggerMoved
	}
	return ""
}

// RebuildSnapshot queues a build because somebody asked for it. branch may only be the default branch ("" = that one).
func (s *Service) RebuildSnapshot(ctx context.Context, projectID, workspaceID string, repo RepoInfo, branch string) (db.CloudSnapshotRow, error) {
	switch {
	case repo.Repo == "":
		return db.CloudSnapshotRow{}, errors.New("this project has no repository")
	case repo.NoSnapshots:
		return db.CloudSnapshotRow{}, ErrNoSnapshotsHere
	case branch != "" && branch != repo.DefaultBranch:
		return db.CloudSnapshotRow{}, fmt.Errorf("a project has one snapshot, of its default branch %s", repo.DefaultBranch)
	case s.setupRunner() == nil || !s.SnapshotsSupported():
		return db.CloudSnapshotRow{}, errors.New("cloud snapshots aren't available on this server")
	}
	row, err := s.db.EnsureProjectCloudSnapshot(ctx, newSnapshotID(), workspaceID, projectID, repo.Repo, repo.DefaultBranch)
	if err != nil {
		return row, err
	}
	if !s.anySnapshotRoom(ctx, row) {
		return db.CloudSnapshotRow{}, errors.New(noSnapshotRoom)
	}
	s.QueuePrebuild(ctx, row.ID, protocol.CloudTriggerManual)
	return s.db.GetCloudSnapshot(ctx, row.ID)
}

// WhyNoSnapshot says in a few words why st did not start from the project's snapshot.
func (s *Service) WhyNoSnapshot(ctx context.Context, st *Started, projectID string, repo RepoInfo) string {
	switch {
	case repo.Repo == "":
		return "no git remote to key a snapshot on"
	case repo.NoSnapshots:
		return "its Git host allows no snapshots of its code"
	case !repo.Enabled:
		return "turned off in this project's environment"
	case !s.SnapshotsSupported() || s.setupRunner() == nil:
		return "this provider has no snapshots"
	case st.SnapshotNotTheirs:
		return "access to the repository isn't confirmed for this thread"
	}
	row, err := s.db.GetProjectCloudSnapshot(ctx, projectID)
	if err == nil && !snapshotOf(row, repo.Repo, repo.DefaultBranch) {
		return "there is none of its default branch yet"
	}
	switch {
	case err == nil && row.SnapshotRef != "":
		return "the one there is doesn't fit this sandbox"
	case err == nil && building(row):
		return "it is being built"
	case !s.anySnapshotRoom(ctx, db.CloudSnapshotRow{}):
		return noSnapshotRoom
	case err == nil && row.Status == string(protocol.CloudSnapshotFailed):
		return "the last build failed"
	}
	return "there is none yet"
}

// snapshotOf reports whether row is still about the project's repository and default branch: either can have changed since.
func snapshotOf(row db.CloudSnapshotRow, repo, branch string) bool {
	return row.Repo == repo && row.Branch == branch
}

// lookupSnapshot finds the project's snapshot for a new sandbox. Whether this one may use it is another question (mayStartFrom).
func (s *Service) lookupSnapshot(ctx context.Context, req StartRequest) *db.CloudSnapshotRow {
	if req.snapshot != nil {
		return req.snapshot
	}
	if req.NoSnapshot || req.ProjectID == "" || req.Repo == "" || req.DefaultBranch == "" {
		return nil
	}
	if req.ThreadID != "" {
		// A thread on a copied folder (TON-368): the repository's snapshot has other files at the same path.
		if folder, err := s.db.CloudThreadWorksOnFolder(ctx, req.ThreadID); err != nil || folder {
			return nil
		}
	}
	row, err := s.db.GetProjectCloudSnapshot(ctx, req.ProjectID)
	if err != nil || row.WorkspaceID != req.WorkspaceID || !snapshotOf(row, req.Repo, req.DefaultBranch) || row.SnapshotRef == "" || row.Image != s.ImageHere(req.image) {
		return nil
	}
	if e := s.entry(row.ServiceID); e == nil || e.driver == nil {
		return nil
	}
	return &row
}

// mayStartFrom asks whether this sandbox may start from the project's snapshot: a clear yes to MayRead. It is asked right before
// the service makes the sandbox, once there is a place, and never while a turn waits for one: each answer is a request to the Git
// host with the person's own account (TON-626).
func (s *Service) mayStartFrom(ctx context.Context, req StartRequest) bool {
	if req.snapshot != nil {
		return true // the smoke's own
	}
	return req.MayRead != nil && req.MayRead(ctx) == nil
}

// snapshotRoom says why e can't store a snapshot now, for the log. "" = it can. Only a service that we pay from a balance has
// limits: people's own work comes first there. own are the stored ones that don't count. How large a snapshot gets is known only
// when it is there, so the last one can go beyond the limit in GB.
func (s *Service) snapshotRoom(ctx context.Context, e *svcEntry, own int) string {
	if _, pays := e.driver.(BalanceReader); !pays {
		return ""
	}
	if !s.moneyForCopies(ctx, e) {
		return "the balance is low or can't be read"
	}
	n, bytes, err := s.db.CloudSnapshotStorage(ctx, e.row.ID)
	if err != nil {
		return "what is stored can't be read: " + err.Error()
	}
	n -= own
	switch {
	case n >= s.cfg.SnapshotsMax:
		return fmt.Sprintf("%d are stored (TON618_CLOUD_SNAPSHOTS_MAX is %d)", n, s.cfg.SnapshotsMax)
	case bytes >= int64(s.cfg.SnapshotsMaxGB)<<30:
		return fmt.Sprintf("%s are stored (TON618_CLOUD_SNAPSHOTS_MAX_GB is %d)", formatBytes(bytes), s.cfg.SnapshotsMaxGB)
	}
	return ""
}

// ownSnapshots is 1 when a new one at e takes the place of row's. One at another service gives e no room.
func ownSnapshots(row db.CloudSnapshotRow, e *svcEntry) int {
	if row.SnapshotRef != "" && row.ServiceID == e.row.ID {
		return 1
	}
	return 0
}

func (s *Service) anySnapshotRoom(ctx context.Context, row db.CloudSnapshotRow) bool {
	var why []string
	for _, e := range s.entries() {
		if e == nil || !e.row.Enabled || e.driver == nil || !e.driver.Capabilities().Snapshots {
			continue
		}
		no := s.snapshotRoom(ctx, e, ownSnapshots(row, e))
		if no == "" {
			return true
		}
		why = append(why, e.row.ID+": "+no)
	}
	if len(why) > 0 {
		s.logf("cloud: no room for a snapshot: %s", strings.Join(why, "; "))
	}
	return false
}

// RunAsRoot runs script as root in a sandbox. ran is false where there is no root of its own: the fake provider's commands are
// this server's.
func (s *Service) RunAsRoot(ctx context.Context, st *Started, script string, limit time.Duration) (res ExecResult, ran bool, err error) {
	e := s.entry(st.Row.ServiceID)
	if e == nil || e.driver == nil {
		return res, false, errors.New(s.serviceProblem(e))
	}
	if s.noPrepare || e.driver.Capabilities().Isolation == IsolationNone {
		return res, false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	res, err = e.driver.Exec(ctx, CallMeta{RequestID: st.Row.RequestID}, st.Conn, ExecSpec{Cmd: []string{"/bin/bash", "-c", script}, User: "root", Cwd: "/", Timeout: limit})
	return res, true, err
}

// buildAlone lets one build run at a time where a service is paid from a balance: such an account also has little memory, and
// people's sandboxes need it.
func (s *Service) buildAlone(ctx context.Context) (done func()) {
	for _, e := range s.entries() {
		if e == nil || e.driver == nil {
			continue
		}
		if _, pays := e.driver.(BalanceReader); pays && e.driver.Capabilities().Snapshots {
			for !s.buildTurn.TryLock() {
				select {
				case <-ctx.Done():
					return func() {}
				case <-time.After(200 * time.Millisecond):
				}
			}
			return s.buildTurn.Unlock
		}
	}
	return func() {}
}
