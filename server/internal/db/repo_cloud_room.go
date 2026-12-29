package db

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// CloudLimits bound what runs at once and how many sandboxes are kept (0 = no cap). Kept counts every row that holds a
// place at a provider, running or not: paused ones, those whose deletion or creation is not confirmed yet, and disks that
// nobody knows. Each disk has one row, so it counts once.
type CloudLimits struct {
	WorkspaceRunning int
	WorkspaceKept    int
	PersonRunning    int // over all workspaces, like the other two of a person
	PersonMemoryMB   int // of the running ones, added up
	PersonKept       int
	ServiceKept      int
	// PlanMemoryMB is what the plan of the workspace lets run at once, added up (TON-621). Only sandboxes of threads count, and
	// none on a service of the workspace's own.
	PlanMemoryMB int
	// Waits: the caller asks again when there is no place now, so that refusal leaves no row and no event.
	Waits bool
	// KeptTaken are the services where somebody who came earlier waits for the next sandbox that may be kept (CloudPlace.Kept).
	KeptTaken []string
}

// cloudOwnRuns says that a row counts against what one person may run at once (PersonRunning, PersonMemoryMB). A sandbox that
// crew share is one row, so it counts once. Not a spare one: nobody can use it. Not one that the server started to copy its disk,
// also when it runs on because the pause after that was refused: it is no run of theirs until they take it over, and for that
// they need a place (TakeOverCloudCopy). RunsForPerson is the same rule for a row.
const cloudOwnRuns = `(kind = 'thread' AND NOT spare AND state IN ('requested','creating','running','pausing','resuming') AND NOT (state IN ('running','resuming') AND copy_op <> 0))`

// RunsForPerson is cloudOwnRuns.
func (r CloudSandboxRow) RunsForPerson() bool {
	switch r.State {
	case protocol.CloudSandboxRequested, protocol.CloudSandboxCreating, protocol.CloudSandboxPausing:
	case protocol.CloudSandboxRunning, protocol.CloudSandboxResuming:
		if r.CopyOp != 0 {
			return false
		}
	default:
		return false
	}
	return r.Kind == string(protocol.CloudSandboxKindThread) && !r.Spare
}

// CountCloudSandboxesOfPerson is how many sandboxes of one person run now, over all workspaces, as the admission counts them.
func (d *DB) CountCloudSandboxesOfPerson(ctx context.Context, userID string) (n int, err error) {
	if userID == "" {
		return 0, nil
	}
	if err = d.pool.QueryRow(ctx, `SELECT COUNT(*) FROM cloud_sandboxes WHERE owner_user_id = $1 AND `+cloudOwnRuns, userID).Scan(&n); err != nil {
		return 0, fmt.Errorf("count the running cloud sandboxes of a person: %w", err)
	}
	return n, nil
}

// cloudRefusal says which limit has no room.
type cloudRefusal struct {
	code, reason, message string
	count                 int
	place                 *CloudPlace
}

// fullPlace is what is full when one more sandbox of needMB would run beside n with usedMB (nil = there is room).
func fullPlace(scope string, n, limit, usedMB, limitMB, needMB int) *CloudPlace {
	switch {
	case limitMB > 0 && usedMB+needMB > limitMB:
		return &CloudPlace{Scope: scope, Unit: protocol.CloudPlaceMemory, Used: usedMB, Limit: limitMB, Need: needMB}
	case limit > 0 && n >= limit:
		return &CloudPlace{Scope: scope, Unit: protocol.CloudPlaceCount, Used: n, Limit: limit, Need: 1}
	}
	return nil
}

// planPlace is fullPlace for the memory of a plan. A sandbox that is larger than all of it, from before the plan got smaller,
// runs alone.
func planPlace(usedMB, limitMB, needMB int) *CloudPlace {
	return fullPlace(protocol.CloudPlaceWorkspace, 0, 0, usedMB, limitMB, min(needMB, limitMB))
}

// Never reports a sandbox that is larger than the whole limit: waiting doesn't help.
func (p CloudPlace) Never() bool { return p.Limit > 0 && p.Need > p.Limit }

// Text is what a person reads who can't wait for a place. The numbers of a service are the operator's own.
func (p CloudPlace) Text() string {
	gb := func(mb int) string { return strconv.FormatFloat(math.Round(float64(mb)/102.4)/10, 'f', -1, 64) }
	switch {
	case p.Never() && p.Scope != protocol.CloudPlaceService:
		return fmt.Sprintf("This sandbox needs %s GB of memory, and all of yours together may use %s GB. Pick a smaller size", gb(p.Need), gb(p.Limit))
	case p.Never():
		return "Cloud can't run a sandbox of this size right now. Pick a smaller size"
	case p.Scope == protocol.CloudPlaceService:
		return "Cloud is busy right now. Try again in a few minutes"
	case p.Unit == protocol.CloudPlaceMemory && p.Scope == protocol.CloudPlaceWorkspace:
		return fmt.Sprintf("The sandboxes of this workspace use %s of the %s GB of memory in its plan. Pause one first", gb(p.Used), gb(p.Limit))
	case p.Unit == protocol.CloudPlaceMemory:
		return fmt.Sprintf("Your running sandboxes use %s of %s GB of memory. Pause one first", gb(p.Used), gb(p.Limit))
	case p.Scope == protocol.CloudPlaceWorkspace:
		return fmt.Sprintf("%d of %d sandboxes are running in this workspace. Pause one first", p.Used, p.Limit)
	case p.Limit == 1:
		return "Only one of your sandboxes can run at a time. Pause the other one first"
	}
	return fmt.Sprintf("Only %d of your sandboxes can run at a time. Pause one first", p.Limit)
}

// neverFits is the limit that is smaller than the sandbox itself at c, whatever pauses or ends (nil = none).
func neverFits(person string, limits CloudLimits, c *CloudServiceAdmission) *CloudPlace {
	if p := (CloudPlace{Scope: protocol.CloudPlacePerson, Unit: protocol.CloudPlaceMemory, Limit: limits.PersonMemoryMB, Need: c.MemoryMB}); person != "" && p.Never() {
		return &p
	}
	if p := (CloudPlace{Scope: protocol.CloudPlaceService, Unit: protocol.CloudPlaceMemory, ServiceID: c.ServiceID, Limit: c.MaxMemoryMB, Need: c.MemoryMB}); p.Never() {
		return &p
	}
	return nil
}

// cloudRoomTx is the only place that decides whether a new sandbox gets a place, and at which candidate. It holds
// the locks of the workspace, the person and the services until the transaction ends, so two at once can't both
// take the last place.
func cloudRoomTx(ctx context.Context, tx pgx.Tx, limits CloudLimits, s CloudSandboxRow, candidates []CloudServiceAdmission) (*CloudServiceAdmission, *cloudRefusal, error) {
	if err := lockCloudWorkspaceTx(ctx, tx, s.WorkspaceID); err != nil {
		return nil, nil, err
	}
	person := s.OwnerUserID
	if s.Kind != string(protocol.CloudSandboxKindThread) {
		person = "" // a snapshot build or a connection test is nobody's
	}
	if person != "" {
		if err := lockCloudPersonTx(ctx, tx, person); err != nil {
			return nil, nil, err
		}
	}
	if err := lockCloudServicesTx(ctx, tx, candidates); err != nil {
		return nil, nil, err
	}
	var running, kept, own, ownRunning, ownMB, planMB int
	if err := tx.QueryRow(ctx, `SELECT
			COUNT(*) FILTER (WHERE workspace_id = $1 AND state NOT IN ('paused','killing')),
			COUNT(*) FILTER (WHERE workspace_id = $1),
			COUNT(*) FILTER (WHERE $2 <> '' AND owner_user_id = $2 AND kind = 'thread'),
			COUNT(*) FILTER (WHERE $2 <> '' AND owner_user_id = $2 AND `+cloudOwnRuns+`),
			COALESCE(SUM(memory_mb) FILTER (WHERE $2 <> '' AND owner_user_id = $2 AND `+cloudOwnRuns+`), 0),
			COALESCE(SUM(memory_mb) FILTER (WHERE $3 AND workspace_id = $1 AND `+cloudPlanRuns+`), 0)
		FROM cloud_sandboxes WHERE state NOT IN ('killed','failed') AND (workspace_id = $1 OR owner_user_id = $2)`,
		s.WorkspaceID, person, limits.PlanMemoryMB > 0).Scan(&running, &kept, &own, &ownRunning, &ownMB, &planMB); err != nil {
		return nil, nil, fmt.Errorf("count cloud places: %w", err)
	}
	tooMany := func(message string, n int) (*CloudServiceAdmission, *cloudRefusal, error) {
		return nil, &cloudRefusal{code: protocol.CloudErrKeptLimitReached, reason: protocol.CloudEndLimitReached, message: message, count: n}, nil
	}
	// The kept ones first: no pause makes room for them, so nobody waits for that.
	switch {
	case (limits.PersonRunning > 0 || limits.PersonMemoryMB > 0 || limits.PlanMemoryMB > 0) && person == "" && s.Kind == string(protocol.CloudSandboxKindThread): // else it would have no limit
		return nil, &cloudRefusal{code: protocol.CloudErrUnavailable, reason: protocol.CloudEndProviderUnavailable, message: "nobody is known whose sandbox this would be"}, nil
	case limits.PersonKept > 0 && person != "" && own >= limits.PersonKept:
		return tooMany(fmt.Sprintf("You have %d sandboxes. End one to start a new one", own), own)
	case limits.WorkspaceKept > 0 && kept >= limits.WorkspaceKept:
		return tooMany(fmt.Sprintf("This workspace has %d sandboxes. End one to start a new one", kept), kept)
	}
	// Each service is asked by itself: the same size can have more memory at the next one.
	workspace := fullPlace(protocol.CloudPlaceWorkspace, running, limits.WorkspaceRunning, 0, 0, 0)
	var keptFull []string // CloudPlace.Kept
	var full *CloudPlace  // the one to wait for: the first that can have room again
	waitFor := func(p *CloudPlace) {
		if full == nil || (full.Never() && !p.Never()) {
			full = p
		}
	}
	for i := range candidates {
		c := &candidates[i]
		var live, all, liveMB int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FILTER (WHERE state NOT IN ('paused','killing')), COUNT(*),
				COALESCE(SUM(memory_mb) FILTER (WHERE state NOT IN ('paused','killing')), 0)
			FROM cloud_sandboxes WHERE service_id = $1 AND state NOT IN ('killed','failed')`, c.ServiceID).Scan(&live, &all, &liveMB); err != nil {
			return nil, nil, fmt.Errorf("count cloud places at a service: %w", err)
		}
		if limits.ServiceKept > 0 && (all >= limits.ServiceKept || slices.Contains(limits.KeptTaken, c.ServiceID)) {
			// Before the limits below: a pause makes room there, and still nothing could start here (TON-561).
			if never := neverFits(person, limits, c); never != nil {
				waitFor(never)
			} else {
				keptFull = append(keptFull, c.ServiceID)
			}
			continue
		}
		if person != "" {
			if p := fullPlace(protocol.CloudPlacePerson, ownRunning, limits.PersonRunning, ownMB, limits.PersonMemoryMB, c.MemoryMB); p != nil {
				waitFor(p)
				continue
			}
		}
		if workspace != nil {
			waitFor(workspace)
			continue
		}
		if person != "" && !c.Own {
			if p := planPlace(planMB, limits.PlanMemoryMB, c.MemoryMB); p != nil {
				waitFor(p)
				continue
			}
		}
		busy := fullPlace(protocol.CloudPlaceService, live, c.MaxRunning, liveMB, c.MaxMemoryMB, c.MemoryMB)
		if busy == nil {
			return c, nil, nil
		}
		busy.ServiceID = c.ServiceID
		waitFor(busy)
	}
	switch {
	case full != nil && !(full.Never() && len(keptFull) > 0):
	case own > 0: // every service keeps as many as it may: ending one of theirs is what helps
		return tooMany("Cloud can't keep more sandboxes right now. End one of yours to start a new one", own)
	default:
		no := &cloudRefusal{code: protocol.CloudErrFull, reason: protocol.CloudEndLimitReached, message: "Cloud is full right now"}
		if len(keptFull) > 0 {
			no.place = &CloudPlace{Scope: protocol.CloudPlaceService, Unit: protocol.CloudPlaceCount, Kept: keptFull}
		}
		return nil, no, nil
	}
	return nil, &cloudRefusal{code: protocol.CloudErrLimitReached, reason: protocol.CloudEndLimitReached, message: full.Text(), count: running, place: full}, nil
}
