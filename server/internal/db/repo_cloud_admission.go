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
	// MaxMemoryMB is what the provider's account lets run at once (0 = no cap, or not known yet).
	MaxMemoryMB int
	// VCPU, MemoryMB, DiskMB are the size of the sandbox there. The row has it from the start, so it counts at once.
	VCPU, MemoryMB, DiskMB int
	// Own: a service of the workspace's own. Nothing there counts in its plan.
	Own bool
}

// CloudPlace says what is full when a sandbox may not run now. It has room again when another one pauses (PauseHelps), or ends.
type CloudPlace struct {
	Scope     string // protocol.CloudPlacePerson, ...Workspace or ...Service
	Unit      string // protocol.CloudPlaceMemory (the numbers are MB) or ...Count
	ServiceID string // of ...Service
	Used      int
	Limit     int
	Need      int
	// Kept are the services that would do once they may keep another sandbox. The others can never run this one.
	Kept []string
	// Account: the provider's disk or our balance there is too low.
	Account bool
	// Pause: the workspace has no credits left, or a spending cap is reached (...Credits).
	Pause *protocol.WorkPause
}

// PauseHelps: another sandbox that pauses makes room.
func (p CloudPlace) PauseHelps() bool { return len(p.Kept) == 0 && !p.Account && p.Pause == nil }

// CloudWakeClaim is how long a server has for a wake before another one may take it over: longer than its
// own wait for the provider.
const CloudWakeClaim = 4 * time.Minute

// CloudAdmissionOutcome reports the result of an atomic workspace + per-service admission check.
type CloudAdmissionOutcome struct {
	Row            CloudSandboxRow
	Ending         string      // there is no room yet: this sandbox of the thread is being deleted, wait for it. No row was made
	RefusedCode    string      // "" when admitted; protocol.CloudErrLimitReached or protocol.CloudErrUnavailable
	RefusedText    string      // of a refused wake
	Place          *CloudPlace // of a refusal that ends when another sandbox pauses
	WorkspaceCount int
	ServiceID      string
	CopyFor        time.Duration // of a wake for a copy: how long the copy may work
}

func lockCloudWorkspaceTx(ctx context.Context, tx pgx.Tx, workspaceID string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('ton618:cloud_admit_ws'), hashtext($1))`, workspaceID)
	return err
}

// lockCloudPersonTx comes after the workspace and before the services, in every admission.
func lockCloudPersonTx(ctx context.Context, tx pgx.Tx, userID string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('ton618:cloud_admit_person'), hashtext($1))`, userID)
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
	keepFor := s.KeepFor
	if keepFor <= 0 {
		keepFor = 7 * 24 * time.Hour
	}
	_, err := tx.Exec(ctx, `INSERT INTO cloud_sandboxes (id, request_id, workspace_id, owner_user_id, kind, thread_id,
		project_id, first_turn_id, provider, service_id, template, started_from, snapshot_ref, size, vcpu, memory_mb, disk_mb,
		state, state_reason, ended_at, end_reason, error, metadata, requested_at, use_count, keep_for)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,0,make_interval(secs => $25::float8))`,
		s.ID, s.RequestID, s.WorkspaceID, s.OwnerUserID, s.Kind, s.ThreadID, s.ProjectID, s.FirstTurnID,
		s.Provider, s.ServiceID, s.Template, s.StartedFrom, s.SnapshotRef, s.Size, s.VCPU, s.MemoryMB, s.DiskMB,
		string(s.State), s.StateReason, endedAt, s.EndReason, s.Error, meta, nonZeroTime(s.RequestedAt), keepFor.Seconds())
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && strings.Contains(pgErr.ConstraintName, "thread_live") {
			return ErrCloudThreadBusy
		}
		return fmt.Errorf("insert cloud sandbox: %w", err)
	}
	return nil
}

// EndingThreadSandbox is the sandbox of a thread whose deletion is permitted and not confirmed yet ("" = none).
func (d *DB) EndingThreadSandbox(ctx context.Context, threadID string) (string, error) {
	return endingThreadSandbox(ctx, d.pool, threadID)
}

func endingThreadSandbox(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, threadID string) (id string, err error) {
	if threadID == "" {
		return "", nil
	}
	err = q.QueryRow(ctx, `SELECT id FROM cloud_sandboxes WHERE thread_id = $1 AND kind = 'thread' AND state = 'killing' ORDER BY id LIMIT 1`, threadID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return id, err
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
	if s.ThreadID != "" && s.Kind == string(protocol.CloudSandboxKindThread) {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM cloud_sandboxes
			WHERE thread_id = $1 AND kind = 'thread' AND state NOT IN ('killed','failed') AND NOT spare LIMIT 1`, s.ThreadID).Scan(&one); err == nil {
			return CloudAdmissionOutcome{}, ErrCloudThreadBusy
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return CloudAdmissionOutcome{}, err
		}
	}

	if s.ThreadID != "" {
		// A deletion of the thread holds it, and then it is gone.
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM threads WHERE id = $1 FOR KEY SHARE`, s.ThreadID).Scan(&one); errors.Is(err, pgx.ErrNoRows) {
			return CloudAdmissionOutcome{}, fmt.Errorf("%w: the thread was deleted", ErrNotFound)
		} else if err != nil {
			return CloudAdmissionOutcome{}, err
		}
		// It joined another thread's sandbox meanwhile (JoinCloudSandbox holds the thread).
		var shared string
		if err := tx.QueryRow(ctx, `SELECT s.id FROM cloud_sandboxes s WHERE s.kind = 'thread' AND s.state NOT IN ('killed','failed') AND NOT s.spare AND `+cloudWorksIn+` LIMIT 1`, s.ThreadID).Scan(&shared); err == nil {
			return CloudAdmissionOutcome{}, ErrCloudThreadBusy
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return CloudAdmissionOutcome{}, err
		}
	} else if s.WorkspaceID != "" {
		// A deletion of the workspace holds it, and then it is gone. A sandbox without a thread, such as a snapshot build, has nothing
		// else that says so. A connection test is for no workspace.
		if err := tx.QueryRow(ctx, `SELECT 1 FROM workspaces WHERE id = $1 FOR KEY SHARE`, s.WorkspaceID).Scan(new(int)); errors.Is(err, pgx.ErrNoRows) {
			return CloudAdmissionOutcome{}, fmt.Errorf("%w: the workspace was deleted", ErrNotFound)
		} else if err != nil {
			return CloudAdmissionOutcome{}, err
		}
	}
	chosen, no, err := cloudRoomTx(ctx, tx, limits, s, candidates)
	if err != nil {
		return CloudAdmissionOutcome{}, err
	}
	if no != nil && (no.code == protocol.CloudErrKeptLimitReached || no.code == protocol.CloudErrFull) {
		// The thread's last sandbox is being deleted and still holds its place: that is no reason to refuse this one.
		if ending, err := endingThreadSandbox(ctx, tx, s.ThreadID); err != nil || ending != "" {
			return CloudAdmissionOutcome{Ending: ending}, err
		}
	}
	if no != nil && no.place != nil && limits.Waits {
		return CloudAdmissionOutcome{RefusedCode: no.code, RefusedText: no.message, Place: no.place}, nil
	}
	if no != nil {
		now := nonZeroTime(s.RequestedAt)
		s.State, s.EndedAt, s.EndReason, s.Error = protocol.CloudSandboxFailed, &now, no.reason, no.message
		if err := insertCloudSandboxTx(ctx, tx, s); err != nil {
			return CloudAdmissionOutcome{}, err
		}
		evType := protocol.CloudEventAdmissionRefused
		if no.code == protocol.CloudErrUnavailable {
			evType = protocol.CloudEventCreateFailed
		}
		if err := insertCloudEvent(ctx, tx, CloudEventRow{
			SandboxID: s.ID, WorkspaceID: s.WorkspaceID, Type: evType, ToState: string(protocol.CloudSandboxFailed), Reason: no.reason,
			ActorKind: evRequested.ActorKind, ActorID: evRequested.ActorID, TurnID: evRequested.TurnID,
			RequestID: s.RequestID, Data: map[string]any{"error": no.message},
		}); err != nil {
			return CloudAdmissionOutcome{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return CloudAdmissionOutcome{}, err
		}
		out, err := d.GetCloudSandbox(ctx, s.ID)
		return CloudAdmissionOutcome{Row: out, RefusedCode: no.code, RefusedText: no.message, Place: no.place, WorkspaceCount: no.count}, err
	}

	if chosen.MemoryMB > 0 {
		s.VCPU, s.MemoryMB, s.DiskMB = chosen.VCPU, chosen.MemoryMB, chosen.DiskMB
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

// AdmitResumeCloudSandbox atomically checks the limits of what runs at once (person, workspace and its own service)
// and transitions a paused/pausing sandbox to 'resuming' under per-workspace + per-service
// pg_advisory_xact_lock so concurrent resumes cannot bypass MaxRunning (TON-272). While new turns are
// held, only a turn (evResuming.TurnID) wakes a sandbox: anything else is refused with ErrTurnsHeld.
func (d *DB) AdmitResumeCloudSandbox(
	ctx context.Context,
	id string,
	expectVersion int64,
	workspaceID string,
	svc CloudServiceAdmission,
	limits CloudLimits,
	evResuming CloudEventRow,
) (CloudAdmissionOutcome, error) {
	return d.admitWake(ctx, id, expectVersion, workspaceID, svc, limits, evResuming, nil)
}

// admitWake is AdmitResumeCloudSandbox. copies: the wake is for a copy of the disk, within these limits.
func (d *DB) admitWake(ctx context.Context, id string, expectVersion int64, workspaceID string, svc CloudServiceAdmission, limits CloudLimits, evResuming CloudEventRow, copies *CloudCopyLimits) (CloudAdmissionOutcome, error) {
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
	var person string // it never changes
	if err := tx.QueryRow(ctx, `SELECT CASE WHEN kind = 'thread' THEN owner_user_id ELSE '' END FROM cloud_sandboxes WHERE id = $1`, id).Scan(&person); err != nil {
		return CloudAdmissionOutcome{}, mapNotFound(err)
	}
	if (limits.PersonRunning > 0 || limits.PersonMemoryMB > 0) && person != "" {
		if err := lockCloudPersonTx(ctx, tx, person); err != nil {
			return CloudAdmissionOutcome{}, err
		}
	}
	if (svc.MaxRunning > 0 || svc.MaxMemoryMB > 0) && svc.ServiceID != "" {
		if err := lockCloudServicesTx(ctx, tx, []CloudServiceAdmission{svc}); err != nil {
			return CloudAdmissionOutcome{}, err
		}
	}

	if copies != nil {
		if err := lockCloudCopies(ctx, tx, svc.ServiceID); err != nil {
			return CloudAdmissionOutcome{}, err
		}
	}

	var cur struct {
		state, ws, request, service string
		version                     int64
		seq, memory                 int
	}
	if err := tx.QueryRow(ctx, `SELECT state, workspace_id, request_id, service_id, state_version, execution_seq, memory_mb
		FROM cloud_sandboxes WHERE id = $1 FOR UPDATE`, id).Scan(&cur.state, &cur.ws, &cur.request, &cur.service, &cur.version, &cur.seq, &cur.memory); err != nil {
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
	claim, copyMark := CloudWakeClaim, "copy_op = 0, " // no copy has it any more
	if copies != nil {
		if err := admitCopyTx(ctx, tx, id); err != nil {
			return CloudAdmissionOutcome{}, err
		}
		claim, copyMark = CloudCopyClaim, cloudCopyBegins+", "
	}

	planOf := cur.ws
	if svc.Own || person == "" {
		planOf = ""
	}
	others := func(where, value string) (n, mb int, err error) {
		err = tx.QueryRow(ctx, `SELECT COUNT(*), COALESCE(SUM(memory_mb), 0) FROM cloud_sandboxes
			WHERE `+where+` = $1 AND state IN ('requested','creating','running','pausing','resuming') AND id <> $2`, value, id).Scan(&n, &mb)
		return n, mb, err
	}
	for _, l := range []struct {
		scope, where, value string
		running, memoryMB   int
	}{
		{protocol.CloudPlacePerson, cloudOwnRuns + " AND owner_user_id", person, limits.PersonRunning, limits.PersonMemoryMB},
		{protocol.CloudPlaceWorkspace, "workspace_id", cur.ws, limits.WorkspaceRunning, 0},
		{protocol.CloudPlaceWorkspace, cloudPlanRuns + " AND workspace_id", planOf, 0, limits.PlanMemoryMB},
		{protocol.CloudPlaceService, "service_id", cur.service, svc.MaxRunning, svc.MaxMemoryMB},
	} {
		if l.value == "" || (l.running <= 0 && l.memoryMB <= 0) {
			continue
		}
		n, mb, err := others(l.where, l.value)
		if err != nil {
			return CloudAdmissionOutcome{}, err
		}
		need := cur.memory
		if l.scope == protocol.CloudPlaceWorkspace {
			need = min(need, l.memoryMB) // planPlace
		}
		full := fullPlace(l.scope, n, l.running, mb, l.memoryMB, need)
		if full == nil {
			continue
		}
		full.ServiceID = cur.service
		out := CloudAdmissionOutcome{RefusedCode: protocol.CloudErrLimitReached, RefusedText: full.Text(), Place: full, WorkspaceCount: n, ServiceID: cur.service}
		if limits.Waits {
			return out, nil
		}
		if err := insertCloudEvent(ctx, tx, CloudEventRow{SandboxID: id, WorkspaceID: cur.ws, Type: protocol.CloudEventAdmissionRefused, Reason: out.RefusedCode,
			RequestID: cur.request, ServiceID: cur.service, ExecutionSeq: cur.seq, Data: map[string]any{"error": out.RefusedText}}); err != nil {
			return CloudAdmissionOutcome{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return CloudAdmissionOutcome{}, err
		}
		out.Row, err = d.GetCloudSandbox(ctx, id)
		return out, err
	}

	var copyFor time.Duration
	if copies != nil {
		if copyFor, err = beginCloudCopyRun(ctx, tx, id, cur.service, *copies); err != nil {
			return CloudAdmissionOutcome{}, err
		}
	}
	// Nobody pays for a run from before this wake: the last one can be that of a copy, which is after paused_at.
	if _, err := tx.Exec(ctx, `UPDATE cloud_sandboxes
		SET state = $2, metered_at = CASE WHEN state = 'paused' THEN clock_timestamp() ELSE metered_at END, metered_unknown = metered_unknown AND state <> 'paused', `+copyMark+cloudLookAgain+`, state_version = state_version + 1, updated_at = NOW(), op_seq = op_seq + 1, op_until = clock_timestamp() + make_interval(secs => $3)
		WHERE id = $1`, id, string(protocol.CloudSandboxResuming), claim.Seconds()); err != nil {
		return CloudAdmissionOutcome{}, cloudGuardError(err)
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
	return CloudAdmissionOutcome{Row: out, ServiceID: cur.service, CopyFor: copyFor}, nil
}
