package db

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// CloudLimits bound how many sandboxes there are (0 = no cap). Kept counts every row that holds a place at a
// provider, running or not: paused ones, those whose deletion or creation is not confirmed yet, and disks that
// nobody knows. Each disk has one row, so it counts once.
type CloudLimits struct {
	WorkspaceRunning int
	WorkspaceKept    int
	PersonKept       int // over all workspaces
	ServiceKept      int
}

// cloudRefusal says which limit has no room.
type cloudRefusal struct {
	code, reason, message string
	count                 int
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
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('ton618:cloud_admit_person'), hashtext($1))`, person); err != nil {
			return nil, nil, err
		}
	}
	if err := lockCloudServicesTx(ctx, tx, candidates); err != nil {
		return nil, nil, err
	}
	var running, kept, own int
	if err := tx.QueryRow(ctx, `SELECT
			COUNT(*) FILTER (WHERE workspace_id = $1 AND state NOT IN ('paused','killing')),
			COUNT(*) FILTER (WHERE workspace_id = $1),
			COUNT(*) FILTER (WHERE $2 <> '' AND owner_user_id = $2 AND kind = 'thread')
		FROM cloud_sandboxes WHERE state NOT IN ('killed','failed') AND (workspace_id = $1 OR owner_user_id = $2)`,
		s.WorkspaceID, person).Scan(&running, &kept, &own); err != nil {
		return nil, nil, fmt.Errorf("count cloud places: %w", err)
	}
	full := func(message string, n int) (*CloudServiceAdmission, *cloudRefusal, error) {
		return nil, &cloudRefusal{protocol.CloudErrKeptLimitReached, protocol.CloudEndLimitReached, message, n}, nil
	}
	switch {
	case limits.WorkspaceRunning > 0 && running >= limits.WorkspaceRunning:
		return nil, &cloudRefusal{protocol.CloudErrLimitReached, protocol.CloudEndLimitReached,
			fmt.Sprintf("too many running cloud sandboxes: %d of %d are running", running, limits.WorkspaceRunning), running}, nil
	case limits.PersonKept > 0 && person != "" && own >= limits.PersonKept:
		return full(fmt.Sprintf("You have %d sandboxes. End one to start a new one", own), own)
	case limits.WorkspaceKept > 0 && kept >= limits.WorkspaceKept:
		return full(fmt.Sprintf("This workspace has %d sandboxes. End one to start a new one", kept), kept)
	}
	busy := false
	for i := range candidates {
		var live, all int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FILTER (WHERE state NOT IN ('paused','killing')), COUNT(*) FROM cloud_sandboxes
			WHERE service_id = $1 AND state NOT IN ('killed','failed')`, candidates[i].ServiceID).Scan(&live, &all); err != nil {
			return nil, nil, fmt.Errorf("count cloud places at a service: %w", err)
		}
		if limits.ServiceKept > 0 && all >= limits.ServiceKept {
			busy = true
			continue
		}
		if candidates[i].MaxRunning <= 0 || live < candidates[i].MaxRunning {
			return &candidates[i], nil, nil
		}
	}
	if busy {
		return nil, &cloudRefusal{protocol.CloudErrFull, protocol.CloudEndLimitReached, "Cloud is full right now", 0}, nil
	}
	return nil, &cloudRefusal{protocol.CloudErrUnavailable, protocol.CloudEndProviderUnavailable, "no cloud service can start a sandbox right now", 0}, nil
}
