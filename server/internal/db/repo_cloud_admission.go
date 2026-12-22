package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// CloudServiceAdmission describes one healthy candidate service for atomic create admission.
type CloudServiceAdmission struct {
	ServiceID  string
	Provider   string
	MaxRunning int // 0 = no cap
}

// CloudLimits bound how many sandboxes there are (0 = no cap). Kept counts every one that has a disk,
// running or paused: a paused one is kept until its date, so it takes room at the provider.
type CloudLimits struct {
	WorkspaceRunning int
	WorkspaceKept    int
	ServiceKept      int
}

// CloudWakeClaim is how long a server has for a wake before another one may take it over: longer than its
// own wait for the provider.
const CloudWakeClaim = 4 * time.Minute

// CloudAdmissionOutcome reports the result of an atomic workspace + per-service admission check.
type CloudAdmissionOutcome struct {
	Row            CloudSandboxRow
	RefusedCode    string // "" when admitted; protocol.CloudErrLimitReached or protocol.CloudErrUnavailable
	WorkspaceCount int
	ServiceID      string
	ServiceCount   int
	ServiceLimit   int
}

func lockCloudWorkspaceTx(ctx context.Context, tx pgx.Tx, workspaceID string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('ton618:cloud_admit_ws'), hashtext($1))`, workspaceID)
	return err
}

// lockCloudServicesTx acquires per-service advisory locks in canonical sorted order so concurrent
// multi-service admission transactions can never deadlock (always called after lockCloudWorkspaceTx).
func lockCloudServicesTx(ctx context.Context, tx pgx.Tx, candidates []CloudServiceAdmission) error {
	if len(candidates) == 0 {
		return nil
	}
	ids := make([]string, 0, len(candidates))
	seen := make(map[string]bool, len(candidates))
	for _, c := range candidates {
		if c.ServiceID == "" || seen[c.ServiceID] {
			continue
		}
		seen[c.ServiceID] = true
		ids = append(ids, c.ServiceID)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('ton618:cloud_admit_svc'), hashtext($1))`, id); err != nil {
			return err
		}
	}
	return nil
}

func insertCloudSandboxTx(ctx context.Context, tx pgx.Tx, s CloudSandboxRow) error {
	meta, _ := json.Marshal(s.Metadata)
	if s.Metadata == nil {
		meta = []byte("{}")
	}
	if s.State == "" {
		s.State = protocol.CloudSandboxRequested
	}
	if s.Kind == "" {
		s.Kind = string(protocol.CloudSandboxKindThread)
	}
	var endedAt any
	if s.EndedAt != nil {
		endedAt = s.EndedAt.UTC()
	}
	_, err := tx.Exec(ctx, `INSERT INTO cloud_sandboxes (id, request_id, workspace_id, owner_user_id, kind, thread_id,
		project_id, first_turn_id, provider, service_id, template, started_from, snapshot_ref, size, vcpu, memory_mb, disk_mb,
		state, state_reason, ended_at, end_reason, error, metadata, requested_at, use_count)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,0)`,
		s.ID, s.RequestID, s.WorkspaceID, s.OwnerUserID, s.Kind, s.ThreadID, s.ProjectID, s.FirstTurnID,
		s.Provider, s.ServiceID, s.Template, s.StartedFrom, s.SnapshotRef, s.Size, s.VCPU, s.MemoryMB, s.DiskMB,
		string(s.State), s.StateReason, endedAt, s.EndReason, s.Error, meta, nonZeroTime(s.RequestedAt))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && strings.Contains(pgErr.ConstraintName, "thread_live") {
			return ErrCloudThreadBusy
		}
		return fmt.Errorf("insert cloud sandbox: %w", err)
	}
	return nil
}

func keptLimitMessage(n int) string {
	return fmt.Sprintf("%d sandboxes keep unsaved work. End one to start a new one", n)
}

type serviceCount struct{ running, kept int }

func countByServiceTx(ctx context.Context, tx pgx.Tx, excludeID string) (map[string]serviceCount, error) {
	rows, err := tx.Query(ctx, `SELECT service_id, COUNT(*) FILTER (WHERE state <> 'paused' AND state <> 'killing'), COUNT(*) FROM cloud_sandboxes
		WHERE state NOT IN ('killed','failed') AND service_id <> '' AND id <> $1
		GROUP BY service_id`, excludeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]serviceCount{}
	for rows.Next() {
		var id string
		var n serviceCount
		if err := rows.Scan(&id, &n.running, &n.kept); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// AdmitCreateCloudSandbox atomically checks the limits of the workspace and of each service under
// per-workspace + sorted per-service pg_advisory_xact_lock, and inserts the row directly into
// 'creating' with its chosen candidate service_id persisted BEFORE driver.Create runs (TON-272).
// On limit or service-capacity refusal, the row is inserted directly in 'failed' state so it never
// occupies a live slot or causes concurrent cold starts to reject each other. While new turns are held,
// only a turn (evRequested.TurnID) gets a sandbox: anything else is refused with ErrTurnsHeld and
// leaves no row.
func (d *DB) AdmitCreateCloudSandbox(
	ctx context.Context,
	s CloudSandboxRow,
	limits CloudLimits,
	candidates []CloudServiceAdmission,
	evRequested, evCreating CloudEventRow,
) (CloudAdmissionOutcome, error) {
	if s.Kind == "" {
		s.Kind = string(protocol.CloudSandboxKindThread)
	}
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return CloudAdmissionOutcome{}, err
	}
	defer tx.Rollback(ctx)

	if evRequested.TurnID == "" {
		if err := refuseWhileHeld(ctx, tx); err != nil {
			return CloudAdmissionOutcome{}, err
		}
	}
	if err := lockCloudWorkspaceTx(ctx, tx, s.WorkspaceID); err != nil {
		return CloudAdmissionOutcome{}, err
	}
	if err := lockCloudServicesTx(ctx, tx, candidates); err != nil {
		return CloudAdmissionOutcome{}, err
	}

	if s.ThreadID != "" && s.Kind == string(protocol.CloudSandboxKindThread) {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM cloud_sandboxes
			WHERE thread_id = $1 AND kind = 'thread' AND state NOT IN ('killed','failed') LIMIT 1`, s.ThreadID).Scan(&one); err == nil {
			return CloudAdmissionOutcome{}, ErrCloudThreadBusy
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return CloudAdmissionOutcome{}, err
		}
	}

	now := nonZeroTime(s.RequestedAt)
	refuse := func(code, reason, evType, msg string, count int) (CloudAdmissionOutcome, error) {
		s.State, s.EndedAt, s.EndReason, s.Error = protocol.CloudSandboxFailed, &now, reason, msg
		if err := insertCloudSandboxTx(ctx, tx, s); err != nil {
			return CloudAdmissionOutcome{}, err
		}
		if err := insertCloudEvent(ctx, tx, CloudEventRow{
			SandboxID: s.ID, WorkspaceID: s.WorkspaceID, Type: evType, ToState: string(protocol.CloudSandboxFailed), Reason: reason,
			ActorKind: evRequested.ActorKind, ActorID: evRequested.ActorID, TurnID: evRequested.TurnID,
			RequestID: s.RequestID, Data: map[string]any{"error": msg},
		}); err != nil {
			return CloudAdmissionOutcome{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return CloudAdmissionOutcome{}, err
		}
		out, err := d.GetCloudSandbox(ctx, s.ID)
		return CloudAdmissionOutcome{Row: out, RefusedCode: code, WorkspaceCount: count}, err
	}
	var running, kept int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FILTER (WHERE state <> 'paused' AND state <> 'killing'), COUNT(*) FROM cloud_sandboxes
		WHERE workspace_id = $1 AND state NOT IN ('killed','failed') AND id <> $2`, s.WorkspaceID, s.ID).Scan(&running, &kept); err != nil {
		return CloudAdmissionOutcome{}, err
	}
	if limits.WorkspaceRunning > 0 && running >= limits.WorkspaceRunning {
		return refuse(protocol.CloudErrLimitReached, protocol.CloudErrLimitReached, protocol.CloudEventAdmissionRefused,
			fmt.Sprintf("too many running cloud sandboxes: %d of %d are running", running, limits.WorkspaceRunning), running)
	}
	if limits.WorkspaceKept > 0 && kept >= limits.WorkspaceKept {
		return refuse(protocol.CloudErrKeptLimitReached, protocol.CloudErrLimitReached, protocol.CloudEventAdmissionRefused, keptLimitMessage(kept), kept)
	}

	counts, err := countByServiceTx(ctx, tx, s.ID)
	if err != nil {
		return CloudAdmissionOutcome{}, err
	}
	var chosen *CloudServiceAdmission
	keptFull := 0
	for i := range candidates {
		c := &candidates[i]
		n := counts[c.ServiceID]
		if limits.ServiceKept > 0 && n.kept >= limits.ServiceKept {
			keptFull = max(keptFull, n.kept)
			continue
		}
		if c.MaxRunning <= 0 || n.running < c.MaxRunning {
			chosen = c
			break
		}
	}
	if chosen == nil && keptFull > 0 {
		return refuse(protocol.CloudErrKeptLimitReached, protocol.CloudErrLimitReached, protocol.CloudEventAdmissionRefused, keptLimitMessage(keptFull), keptFull)
	}
	if chosen == nil {
		return refuse(protocol.CloudErrUnavailable, protocol.CloudEndProviderUnavailable, protocol.CloudEventCreateFailed, "no cloud service can start a sandbox right now", 0)
	}

	s.ServiceID = chosen.ServiceID
	s.Provider = chosen.Provider
	s.State = protocol.CloudSandboxCreating
	if err := insertCloudSandboxTx(ctx, tx, s); err != nil {
		return CloudAdmissionOutcome{}, err
	}
	if evRequested.Type != "" {
		ev := evRequested
		ev.SandboxID, ev.WorkspaceID, ev.ServiceID = s.ID, s.WorkspaceID, chosen.ServiceID
		if ev.RequestID == "" {
			ev.RequestID = s.RequestID
		}
		if err := insertCloudEvent(ctx, tx, ev); err != nil {
			return CloudAdmissionOutcome{}, err
		}
	}
	if evCreating.Type != "" {
		ev := evCreating
		ev.SandboxID, ev.WorkspaceID, ev.ServiceID = s.ID, s.WorkspaceID, chosen.ServiceID
		ev.FromState, ev.ToState = string(protocol.CloudSandboxRequested), string(protocol.CloudSandboxCreating)
		if ev.RequestID == "" {
			ev.RequestID = s.RequestID
		}
		if err := insertCloudEvent(ctx, tx, ev); err != nil {
			return CloudAdmissionOutcome{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return CloudAdmissionOutcome{}, err
	}
	out, err := d.GetCloudSandbox(ctx, s.ID)
	if err != nil {
		return CloudAdmissionOutcome{}, err
	}
	return CloudAdmissionOutcome{Row: out, ServiceID: chosen.ServiceID}, nil
}

// ClaimNextCloudService atomically switches a 'creating' sandbox to the next candidate service
// with available per-service capacity during create failover (TON-272).
func (d *DB) ClaimNextCloudService(
	ctx context.Context,
	id string,
	expectVersion int64,
	serviceKept int,
	candidates []CloudServiceAdmission,
) (CloudSandboxRow, bool, error) {
	if len(candidates) == 0 {
		return CloudSandboxRow{}, false, nil
	}
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return CloudSandboxRow{}, false, err
	}
	defer tx.Rollback(ctx)

	if err := lockCloudServicesTx(ctx, tx, candidates); err != nil {
		return CloudSandboxRow{}, false, err
	}
	var state string
	var version int64
	if err := tx.QueryRow(ctx, `SELECT state, state_version FROM cloud_sandboxes WHERE id = $1 FOR UPDATE`, id).Scan(&state, &version); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CloudSandboxRow{}, false, ErrNotFound
		}
		return CloudSandboxRow{}, false, err
	}
	if expectVersion >= 0 && version != expectVersion {
		return CloudSandboxRow{}, false, ErrCloudStateConflict
	}
	if state != string(protocol.CloudSandboxCreating) {
		return CloudSandboxRow{}, false, ErrCloudStateConflict
	}
	counts, err := countByServiceTx(ctx, tx, id)
	if err != nil {
		return CloudSandboxRow{}, false, err
	}
	var chosen *CloudServiceAdmission
	for i := range candidates {
		c := &candidates[i]
		n := counts[c.ServiceID]
		if (c.MaxRunning <= 0 || n.running < c.MaxRunning) && (serviceKept <= 0 || n.kept < serviceKept) {
			chosen = c
			break
		}
	}
	if chosen == nil {
		return CloudSandboxRow{}, false, nil
	}
	if _, err := tx.Exec(ctx, `UPDATE cloud_sandboxes
		SET service_id = $2, provider = $3, state_version = state_version + 1, updated_at = NOW()
		WHERE id = $1`, id, chosen.ServiceID, chosen.Provider); err != nil {
		return CloudSandboxRow{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return CloudSandboxRow{}, false, err
	}
	out, err := d.GetCloudSandbox(ctx, id)
	if err != nil {
		return CloudSandboxRow{}, false, err
	}
	return out, true, nil
}

// AdmitResumeCloudSandbox atomically checks workspace MaxRunning (and pinned service MaxRunning)
// and transitions a paused/pausing sandbox to 'resuming' under per-workspace + per-service
// pg_advisory_xact_lock so concurrent resumes cannot bypass MaxRunning (TON-272). While new turns are
// held, only a turn (evResuming.TurnID) wakes a sandbox: anything else is refused with ErrTurnsHeld.
func (d *DB) AdmitResumeCloudSandbox(
	ctx context.Context,
	id string,
	expectVersion int64,
	workspaceID, serviceID string,
	maxWorkspaceRunning, maxServiceRunning int,
	evResuming CloudEventRow,
) (CloudAdmissionOutcome, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return CloudAdmissionOutcome{}, err
	}
	defer tx.Rollback(ctx)

	if evResuming.TurnID == "" {
		if err := refuseWhileHeld(ctx, tx); err != nil {
			return CloudAdmissionOutcome{}, err
		}
	}
	if err := lockCloudWorkspaceTx(ctx, tx, workspaceID); err != nil {
		return CloudAdmissionOutcome{}, err
	}
	if maxServiceRunning > 0 && serviceID != "" {
		if err := lockCloudServicesTx(ctx, tx, []CloudServiceAdmission{{ServiceID: serviceID, MaxRunning: maxServiceRunning}}); err != nil {
			return CloudAdmissionOutcome{}, err
		}
	}

	var cur struct {
		state, ws, request, service string
		version                     int64
		seq                         int
	}
	if err := tx.QueryRow(ctx, `SELECT state, workspace_id, request_id, service_id, state_version, execution_seq
		FROM cloud_sandboxes WHERE id = $1 FOR UPDATE`, id).Scan(&cur.state, &cur.ws, &cur.request, &cur.service, &cur.version, &cur.seq); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CloudAdmissionOutcome{}, ErrNotFound
		}
		return CloudAdmissionOutcome{}, err
	}
	if expectVersion >= 0 && cur.version != expectVersion {
		return CloudAdmissionOutcome{}, ErrCloudStateConflict
	}
	switch protocol.CloudSandboxState(cur.state) {
	case protocol.CloudSandboxPaused, protocol.CloudSandboxPausing, protocol.CloudSandboxResuming:
	default:
		return CloudAdmissionOutcome{}, ErrCloudStateConflict
	}

	if maxWorkspaceRunning > 0 {
		var wsCount int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM cloud_sandboxes
			WHERE workspace_id = $1
			  AND state IN ('requested','creating','running','pausing','resuming')
			  AND id <> $2`, cur.ws, id).Scan(&wsCount); err != nil {
			return CloudAdmissionOutcome{}, err
		}
		if wsCount >= maxWorkspaceRunning {
			msg := fmt.Sprintf("too many running cloud sandboxes: %d of %d are running", wsCount, maxWorkspaceRunning)
			refEv := CloudEventRow{
				SandboxID: id, WorkspaceID: cur.ws, Type: protocol.CloudEventAdmissionRefused,
				Reason: protocol.CloudErrLimitReached, RequestID: cur.request, ServiceID: cur.service,
				ExecutionSeq: cur.seq, Data: map[string]any{"error": msg},
			}
			if err := insertCloudEvent(ctx, tx, refEv); err != nil {
				return CloudAdmissionOutcome{}, err
			}
			if err := tx.Commit(ctx); err != nil {
				return CloudAdmissionOutcome{}, err
			}
			out, err := d.GetCloudSandbox(ctx, id)
			if err != nil {
				return CloudAdmissionOutcome{}, err
			}
			return CloudAdmissionOutcome{Row: out, RefusedCode: protocol.CloudErrLimitReached, WorkspaceCount: wsCount}, nil
		}
	}

	if maxServiceRunning > 0 && cur.service != "" {
		var svcCount int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM cloud_sandboxes
			WHERE service_id = $1
			  AND state IN ('requested','creating','running','pausing','resuming')
			  AND id <> $2`, cur.service, id).Scan(&svcCount); err != nil {
			return CloudAdmissionOutcome{}, err
		}
		if svcCount >= maxServiceRunning {
			msg := fmt.Sprintf("too many running cloud sandboxes on service: %d of %d are running", svcCount, maxServiceRunning)
			refEv := CloudEventRow{
				SandboxID: id, WorkspaceID: cur.ws, Type: protocol.CloudEventAdmissionRefused,
				Reason: protocol.CloudErrLimitReached, RequestID: cur.request, ServiceID: cur.service,
				ExecutionSeq: cur.seq, Data: map[string]any{"error": msg},
			}
			if err := insertCloudEvent(ctx, tx, refEv); err != nil {
				return CloudAdmissionOutcome{}, err
			}
			if err := tx.Commit(ctx); err != nil {
				return CloudAdmissionOutcome{}, err
			}
			out, err := d.GetCloudSandbox(ctx, id)
			if err != nil {
				return CloudAdmissionOutcome{}, err
			}
			return CloudAdmissionOutcome{
				Row: out, RefusedCode: protocol.CloudErrLimitReached,
				ServiceID: cur.service, ServiceCount: svcCount, ServiceLimit: maxServiceRunning,
			}, nil
		}
	}

	if _, err := tx.Exec(ctx, `UPDATE cloud_sandboxes
		SET state = $2, state_version = state_version + 1, updated_at = NOW(), op_seq = op_seq + 1, op_until = clock_timestamp() + make_interval(secs => $3)
		WHERE id = $1`, id, string(protocol.CloudSandboxResuming), CloudWakeClaim.Seconds()); err != nil {
		return CloudAdmissionOutcome{}, err
	}
	if cur.state != string(protocol.CloudSandboxResuming) {
		if evResuming.Type != "" {
			e := evResuming
			e.SandboxID, e.WorkspaceID = id, cur.ws
			e.FromState, e.ToState = cur.state, string(protocol.CloudSandboxResuming)
			if e.RequestID == "" {
				e.RequestID = cur.request
			}
			if e.ServiceID == "" {
				e.ServiceID = cur.service
			}
			if e.ExecutionSeq == 0 {
				e.ExecutionSeq = cur.seq
			}
			if err := insertCloudEvent(ctx, tx, e); err != nil {
				return CloudAdmissionOutcome{}, err
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return CloudAdmissionOutcome{}, err
	}
	out, err := d.GetCloudSandbox(ctx, id)
	if err != nil {
		return CloudAdmissionOutcome{}, err
	}
	return CloudAdmissionOutcome{Row: out, ServiceID: cur.service}, nil
}
