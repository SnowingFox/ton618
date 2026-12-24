package db

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ---------------------------------------------------------------------------
// Sandboxes
// ---------------------------------------------------------------------------

// CloudSandboxRow is a stored sandbox. AccessToken is opened from access_token_enc.
type CloudSandboxRow struct {
	ID               string
	RequestID        string
	WorkspaceID      string
	OwnerUserID      string
	Kind             string
	ThreadID         string
	ProjectID        string
	FirstTurnID      string
	Provider         string
	ServiceID        string
	ProviderRef      string
	ProviderDomain   string
	AccessToken      string
	Region           string
	Template         string
	StartedFrom      string
	SnapshotRef      string
	AgentVersion     string
	Size             string
	VCPU             int
	MemoryMB         int
	DiskMB           int
	State            protocol.CloudSandboxState
	StateVersion     int64
	StateReason      string
	PauseMode        string
	ExecutionSeq     int
	Attempts         int
	BusyHolder       string
	Unavailable      bool
	NodeID           string
	AgentConnectedAt *time.Time
	RequestedAt      time.Time
	StartedAt        *time.Time
	LastRunningAt    *time.Time
	LastActiveAt     *time.Time
	ExpiresAt        *time.Time
	PausedAt         *time.Time
	EndedAt          *time.Time
	EndReason        string
	RunSeconds       int64
	MeteredAt        *time.Time
	CostMicros       int64
	Metadata         map[string]string
	Error            string
	// UseCount: 0 = nobody ever used it. EndPermit, for this use and failure: why it may be deleted.
	UseCount      int64
	EndPermit     CloudEndPermit
	EndPermitUse  int64
	EndPermitFail int64
	KeepUntil     *time.Time    // the date: last use + KeepFor. The disk is kept at least until then
	KeepFor       time.Duration // how long it is kept (0 = 7 days). Only written with a new row
	LastUsedAt    *time.Time
	ProviderUntil *time.Time       // the provider itself would delete it then
	SaveFailedAt  *time.Time       // the first save since the last complete one that did not work
	SaveFailure   int64            // its number (0 = nothing is unsaved as far as we know)
	SaveTries     int              // regular saves of the last use
	SaveOutcome   CloudSaveOutcome // of the last use
	WarnedAt      *time.Time       // the person was told that work is not saved
	SaveWaits     bool             // a save runs, or the next one may not begin yet
	SaveRuns      bool             // a save runs now
	SaveUntil     *time.Time       // when the save that runs gives up its place, else when the last one ended or the next may begin
	RefusalOld    bool             // the save was refused, and whoever was warned had 72 hours since: it has to be tried again before the end
	PauseError    string           // why the provider refused the last pause
	SavedAt       *time.Time       // the last push, or copy to the server, that worked
	SavedPulls    []int            // of the last use, when its save worked: the pull requests on GitHub that have the work, where no branch has it
	Spare         bool             // no thread uses it any more, but it still holds a place at the provider
	OpSeq         int64            // the claim on the pause or wake under way
	OpOpen        bool             // its server may still be at it
	CopyOp        int64            // the claim of the last copy of its disk (Copying), negative when somebody asked for its end, 0 after the next wake
	CopyFails     int              // copies of the work of this use that failed, with one that runs now
	CopiedAt      *time.Time       // when the newest copy of its disk was checked
	// SettingsVersion of the provider that it was created with. 0 = not known. It never changes.
	SettingsVersion int
	CreatedAt       time.Time
	UpdatedAt       time.Time

	// Joined, read-only.
	ThreadCode  string
	ThreadTitle string
	ProjectName string
	// ProjectOnlyUserID is Project.OnlyUserID: nobody else may see which project this is.
	ProjectOnlyUserID string
	OwnerName         string
	ServiceName       string
	WorkspaceNm       string
}

// cloudDate is until when a used disk is kept at least.
const cloudDate = `(s.last_used_at + s.keep_for)`

// cloudRefusalOld: a save was refused, its person was warned CloudWarnTime ago, and no save has looked since. They may
// have repaired it, so it allows no end before another save says the same. save_until is when the last one ended.
const cloudRefusalOld = `(s.save_outcome = 'refused' AND s.save_use = s.use_count AND COALESCE(s.warned_at + INTERVAL '72 hours' <= clock_timestamp()
	AND COALESCE(s.save_until, '-infinity') < s.warned_at + INTERVAL '72 hours', FALSE))`

// cloudSaveFailure is the number of the failure that nothing has settled, 0 without one.
const cloudSaveFailure = `CASE WHEN s.save_failed_at IS NULL THEN 0 ELSE s.save_failures END`

const cloudSandboxCols = `s.id, s.request_id, s.workspace_id, s.owner_user_id, s.kind, s.thread_id, s.project_id,
	s.first_turn_id, s.provider, s.service_id, s.provider_ref, s.provider_domain, s.access_token, s.access_token_enc,
	s.region, s.template, s.started_from, s.snapshot_ref, s.agent_version, s.size, s.vcpu, s.memory_mb, s.disk_mb,
	s.state, s.state_version, s.state_reason, s.pause_mode, s.execution_seq, s.attempts, ` + cloudHolder + `, s.unavailable,
	s.node_id, s.agent_connected_at, s.requested_at, s.started_at, s.last_running_at, s.last_active_at, s.expires_at,
	s.paused_at, s.ended_at, s.end_reason, s.run_seconds, s.metered_at, s.cost_micros, s.metadata, s.error,
	s.use_count, s.end_permit, s.end_permit_use, s.end_permit_failure, ` + cloudDate + `,
	s.last_used_at, s.provider_until, s.save_failed_at, ` + cloudSaveFailure + `,
	CASE WHEN s.save_use = s.use_count THEN s.save_tries ELSE 0 END, CASE WHEN s.save_use = s.use_count THEN s.save_outcome ELSE '' END,
	s.warned_at, s.save_until, COALESCE(s.save_until > clock_timestamp(), FALSE), COALESCE(s.save_until > clock_timestamp() AND s.save_until <= clock_timestamp() + INTERVAL '3 minutes', FALSE), ` + cloudRefusalOld + `, s.pause_error, s.saved_at, CASE WHEN s.save_use = s.use_count AND s.save_outcome IN ('saved', 'refused') THEN s.saved_pulls ELSE '{}' END, s.spare, s.op_seq, COALESCE(s.op_until > clock_timestamp(), FALSE), s.copy_op, CASE WHEN s.copy_use = s.use_count THEN s.copy_fails ELSE 0 END, (SELECT MAX(c.checked_at) FROM cloud_saves c WHERE c.sandbox_id = s.id AND c.state = 'kept'), s.settings_version, s.created_at, s.updated_at,
	COALESCE(t.code, ''), COALESCE(t.title, ''), COALESCE(p.name, ''), COALESCE(u.name, ''), COALESCE(cs.name, ''),
	COALESCE(w.name, ''), COALESCE(p.only_user_id, '')`

const cloudSandboxFrom = ` FROM cloud_sandboxes s
	LEFT JOIN threads t ON t.id = s.thread_id AND s.thread_id <> ''
	LEFT JOIN projects p ON p.id = s.project_id AND s.project_id <> ''
	LEFT JOIN users u ON u.id = s.owner_user_id AND s.owner_user_id <> ''
	LEFT JOIN cloud_services cs ON cs.id = s.service_id AND s.service_id <> ''
	LEFT JOIN workspaces w ON w.id = s.workspace_id`

func (d *DB) scanCloudSandbox(row pgx.Row) (CloudSandboxRow, error) {
	var (
		s     CloudSandboxRow
		enc   []byte
		plain string
		state string
		meta  []byte
	)
	if err := row.Scan(&s.ID, &s.RequestID, &s.WorkspaceID, &s.OwnerUserID, &s.Kind, &s.ThreadID, &s.ProjectID,
		&s.FirstTurnID, &s.Provider, &s.ServiceID, &s.ProviderRef, &s.ProviderDomain, &plain, &enc,
		&s.Region, &s.Template, &s.StartedFrom, &s.SnapshotRef, &s.AgentVersion, &s.Size, &s.VCPU, &s.MemoryMB, &s.DiskMB,
		&state, &s.StateVersion, &s.StateReason, &s.PauseMode, &s.ExecutionSeq, &s.Attempts, &s.BusyHolder, &s.Unavailable,
		&s.NodeID, &s.AgentConnectedAt, &s.RequestedAt, &s.StartedAt, &s.LastRunningAt, &s.LastActiveAt, &s.ExpiresAt,
		&s.PausedAt, &s.EndedAt, &s.EndReason, &s.RunSeconds, &s.MeteredAt, &s.CostMicros, &meta, &s.Error,
		&s.UseCount, &s.EndPermit, &s.EndPermitUse, &s.EndPermitFail, &s.KeepUntil, &s.LastUsedAt, &s.ProviderUntil, &s.SaveFailedAt, &s.SaveFailure,
		&s.SaveTries, &s.SaveOutcome, &s.WarnedAt, &s.SaveUntil, &s.SaveWaits, &s.SaveRuns, &s.RefusalOld, &s.PauseError, &s.SavedAt, &s.SavedPulls, &s.Spare, &s.OpSeq, &s.OpOpen, &s.CopyOp, &s.CopyFails, &s.CopiedAt, &s.SettingsVersion, &s.CreatedAt, &s.UpdatedAt,
		&s.ThreadCode, &s.ThreadTitle, &s.ProjectName, &s.OwnerName, &s.ServiceName, &s.WorkspaceNm, &s.ProjectOnlyUserID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return s, ErrNotFound
		}
		return s, err
	}
	s.State = protocol.CloudSandboxState(state)
	if len(meta) > 0 {
		_ = json.Unmarshal(meta, &s.Metadata)
	}
	tok, err := d.openString(enc, plain, cloudSandboxAAD(s.ID))
	if err != nil {
		logSecretOpenFailure("cloud sandbox", s.ID, err)
	}
	s.AccessToken = tok
	return s, nil
}

// CreateCloudSandbox inserts a new row (state requested by default) and its event. A thread
// that already has a live sandbox returns ErrCloudThreadBusy.
func (d *DB) CreateCloudSandbox(ctx context.Context, s CloudSandboxRow, ev CloudEventRow) (CloudSandboxRow, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return CloudSandboxRow{}, err
	}
	defer tx.Rollback(ctx)
	if err := insertCloudSandboxTx(ctx, tx, s); err != nil {
		return CloudSandboxRow{}, err
	}
	ev.SandboxID, ev.WorkspaceID = s.ID, s.WorkspaceID
	if ev.RequestID == "" {
		ev.RequestID = s.RequestID
	}
	if ev.Type != "" {
		if err := insertCloudEvent(ctx, tx, ev); err != nil {
			return CloudSandboxRow{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return CloudSandboxRow{}, err
	}
	return d.GetCloudSandbox(ctx, s.ID)
}

func nonZeroTime(t time.Time) time.Time {
	if t.IsZero() {
		return time.Now().UTC()
	}
	return t.UTC()
}

// GetCloudSandbox returns one sandbox (any workspace; callers check access).
func (d *DB) GetCloudSandbox(ctx context.Context, id string) (CloudSandboxRow, error) {
	return d.scanCloudSandbox(d.pool.QueryRow(ctx, `SELECT `+cloudSandboxCols+cloudSandboxFrom+` WHERE s.id = $1`, id))
}

// GetCloudSandboxByRequestID finds a sandbox by its request id.
func (d *DB) GetCloudSandboxByRequestID(ctx context.Context, requestID string) (CloudSandboxRow, error) {
	return d.scanCloudSandbox(d.pool.QueryRow(ctx, `SELECT `+cloudSandboxCols+cloudSandboxFrom+` WHERE s.request_id = $1`, requestID))
}

// GetLiveThreadSandbox returns the live sandbox the thread works in, its own or a shared one, or ErrNotFound.
func (d *DB) GetLiveThreadSandbox(ctx context.Context, threadID string) (CloudSandboxRow, error) {
	return d.scanCloudSandbox(d.pool.QueryRow(ctx, `SELECT `+cloudSandboxCols+cloudSandboxFrom+`
		WHERE `+cloudWorksIn+` AND s.kind = 'thread' AND s.state NOT IN ('killed','failed') AND NOT s.spare
		ORDER BY s.requested_at DESC LIMIT 1`, threadID))
}

// CloudSandboxPatch is the set of columns a transition may change (nil = unchanged).
type CloudSandboxPatch struct {
	ServiceID        *string
	Provider         *string
	ProviderRef      *string
	ProviderDomain   *string
	AccessToken      *string
	Region           *string
	Template         *string
	StartedFrom      *string
	SnapshotRef      *string
	AgentVersion     *string
	VCPU             *int
	MemoryMB         *int
	DiskMB           *int
	StateReason      *string
	PauseMode        *string
	BumpExecution    bool
	Attempts         *int
	EndHolds         bool // nobody holds it any more: it pauses or ends
	LookAgain        bool // its work may have changed since the last save (cloudLookAgain)
	Unavailable      *bool
	NodeID           *string
	AgentConnectedAt **time.Time
	StartedAt        *time.Time
	LastRunningAt    *time.Time
	LastActiveAt     *time.Time
	ExpiresAt        **time.Time
	PausedAt         **time.Time
	EndedAt          *time.Time
	EndReason        *string
	Error            *string
	LastUsedAt       *time.Time // the end of a use: the date counts from there
	ProviderUntil    **time.Time
	PauseError       *string
	Spare            *bool
	SettingsVersion  *int // only with the create
	// ClaimFor begins a pause or a wake, or takes one over, for that long. Op ends one, or refuses with
	// ErrCloudStateConflict when another server has taken it over.
	ClaimFor *time.Duration
	Op       *int64
}

// TransitionCloudSandbox moves a sandbox from its current state (checked against
// expectVersion) to `to` with patch applied, and appends ev, in one transaction. to == ""
// keeps the state (a non-state update, e.g. busy or expires_at) but still bumps the version.
// It returns ErrCloudStateConflict when the row moved.
func (d *DB) TransitionCloudSandbox(ctx context.Context, id string, expectVersion int64, to protocol.CloudSandboxState, patch CloudSandboxPatch, ev *CloudEventRow) (CloudSandboxRow, error) {
	return d.transitionCloudSandbox(ctx, id, expectVersion, to, patch, ev, nil)
}

// transitionCloudSandbox also runs check on the locked row, before the change. Its error ends it all.
func (d *DB) transitionCloudSandbox(ctx context.Context, id string, expectVersion int64, to protocol.CloudSandboxState, patch CloudSandboxPatch, ev *CloudEventRow, check func(context.Context, pgx.Tx) error) (CloudSandboxRow, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return CloudSandboxRow{}, err
	}
	defer tx.Rollback(ctx)
	if err := d.transitionCloudSandboxTx(ctx, tx, id, expectVersion, to, patch, ev, check); err != nil {
		return CloudSandboxRow{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return CloudSandboxRow{}, err
	}
	return d.GetCloudSandbox(ctx, id)
}

func (d *DB) transitionCloudSandboxTx(ctx context.Context, tx pgx.Tx, id string, expectVersion int64, to protocol.CloudSandboxState, patch CloudSandboxPatch, ev *CloudEventRow, check func(context.Context, pgx.Tx) error) error {
	var cur struct {
		state, ws, request, service string
		version, op                 int64
		seq                         int
	}
	if err := tx.QueryRow(ctx, `SELECT state, workspace_id, request_id, service_id, state_version, execution_seq, op_seq
		FROM cloud_sandboxes WHERE id = $1 FOR UPDATE`, id).Scan(&cur.state, &cur.ws, &cur.request, &cur.service, &cur.version, &cur.seq, &cur.op); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if (expectVersion >= 0 && cur.version != expectVersion) || (patch.Op != nil && cur.op != *patch.Op) {
		return ErrCloudStateConflict
	}
	if check != nil {
		if err := check(ctx, tx); err != nil {
			return err
		}
	}

	if patch.EndHolds {
		if _, err := tx.Exec(ctx, `DELETE FROM cloud_sandbox_holds WHERE sandbox_id = $1`, id); err != nil {
			return fmt.Errorf("end cloud holds: %w", err)
		}
	}
	sets := []string{"state_version = state_version + 1", "updated_at = NOW()"}
	args := []any{id}
	add := func(col string, v any) {
		args = append(args, v)
		sets = append(sets, fmt.Sprintf("%s = $%d", col, len(args)))
	}
	if patch.LookAgain {
		sets = append(sets, cloudLookAgain)
	}
	newState := cur.state
	if to != "" {
		newState = string(to)
		add("state", newState)
	}
	str := func(col string, p *string) {
		if p != nil {
			add(col, *p)
		}
	}
	str("service_id", patch.ServiceID)
	str("provider", patch.Provider)
	str("provider_ref", patch.ProviderRef)
	str("provider_domain", patch.ProviderDomain)
	str("region", patch.Region)
	str("template", patch.Template)
	str("started_from", patch.StartedFrom)
	str("snapshot_ref", patch.SnapshotRef)
	str("agent_version", patch.AgentVersion)
	str("state_reason", patch.StateReason)
	str("pause_mode", patch.PauseMode)
	str("node_id", patch.NodeID)
	str("end_reason", patch.EndReason)
	str("error", patch.Error)
	str("pause_error", patch.PauseError)
	if patch.Spare != nil {
		add("spare", *patch.Spare)
	}
	if patch.SettingsVersion != nil {
		add("settings_version", *patch.SettingsVersion)
	}
	if patch.AccessToken != nil {
		enc, plain, err := d.sealString(*patch.AccessToken, cloudSandboxAAD(id))
		if err != nil {
			return err
		}
		add("access_token", plain)
		add("access_token_enc", enc)
	}
	if patch.VCPU != nil {
		add("vcpu", *patch.VCPU)
	}
	if patch.MemoryMB != nil {
		add("memory_mb", *patch.MemoryMB)
	}
	if patch.DiskMB != nil {
		add("disk_mb", *patch.DiskMB)
	}
	seq := cur.seq
	if patch.BumpExecution {
		seq++
		add("execution_seq", seq)
	}
	if patch.Attempts != nil {
		add("attempts", *patch.Attempts)
	}
	if patch.Unavailable != nil {
		add("unavailable", *patch.Unavailable)
	}
	if patch.AgentConnectedAt != nil {
		add("agent_connected_at", *patch.AgentConnectedAt)
	}
	tm := func(col string, p *time.Time) {
		if p != nil {
			add(col, p.UTC())
		}
	}
	tm("started_at", patch.StartedAt)
	tm("last_running_at", patch.LastRunningAt)
	tm("last_active_at", patch.LastActiveAt)
	tm("ended_at", patch.EndedAt)
	tm("last_used_at", patch.LastUsedAt)
	if patch.ExpiresAt != nil {
		add("expires_at", *patch.ExpiresAt)
	}
	if patch.PausedAt != nil {
		add("paused_at", *patch.PausedAt)
	}
	if patch.ProviderUntil != nil {
		add("provider_until", *patch.ProviderUntil)
	}
	if patch.ClaimFor != nil {
		sets = append(sets, "op_seq = op_seq + 1")
		args = append(args, patch.ClaimFor.Seconds())
		sets = append(sets, fmt.Sprintf("op_until = clock_timestamp() + make_interval(secs => $%d)", len(args)))
	} else if patch.Op != nil {
		sets = append(sets, "op_until = NULL")
	}
	if _, err := tx.Exec(ctx, `UPDATE cloud_sandboxes SET `+strings.Join(sets, ", ")+` WHERE id = $1`, args...); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && strings.Contains(pgErr.ConstraintName, "thread_live") {
			return ErrCloudThreadBusy
		}
		if g := cloudGuardError(err); g != err {
			return g
		}
		return fmt.Errorf("update cloud sandbox: %w", err)
	}
	if ev != nil && ev.Type != "" {
		e := *ev
		e.SandboxID, e.WorkspaceID = id, cur.ws
		if e.FromState == "" && to != "" && cur.state != newState {
			e.FromState = cur.state
		}
		if e.ToState == "" && to != "" && cur.state != newState {
			e.ToState = newState
		}
		if e.RequestID == "" {
			e.RequestID = cur.request
		}
		if e.ServiceID == "" {
			e.ServiceID = cur.service
			if patch.ServiceID != nil {
				e.ServiceID = *patch.ServiceID
			}
		}
		if e.ExecutionSeq == 0 {
			e.ExecutionSeq = seq
		}
		if err := insertCloudEvent(ctx, tx, e); err != nil {
			return err
		}
	}
	return nil
}

// MeterCloudSandbox adds running seconds and cost (micro-USD) as of at. from is the metered_at that they were counted from:
// false when it is another one by now, and nothing was added.
func (d *DB) MeterCloudSandbox(ctx context.Context, id string, from *time.Time, seconds, micros int64, at time.Time) (bool, error) {
	tag, err := d.pool.Exec(ctx, `UPDATE cloud_sandboxes SET run_seconds = run_seconds + $2, cost_micros = cost_micros + $3,
		metered_at = $4 WHERE id = $1 AND metered_at IS NOT DISTINCT FROM $5`, id, seconds, micros, at.UTC(), from)
	return err == nil && tag.RowsAffected() == 1, err
}

// SetCloudSandboxMetered sets metered_at without adding time (start of a run). It never goes back: what a pass has metered
// meanwhile is paid.
func (d *DB) SetCloudSandboxMetered(ctx context.Context, id string, at time.Time) error {
	_, err := d.pool.Exec(ctx, `UPDATE cloud_sandboxes SET metered_at = $2 WHERE id = $1 AND (metered_at IS NULL OR metered_at < $2)`, id, at.UTC())
	return err
}

// ForgetCloudSandboxMetered says that nobody knows since when a running sandbox runs, until somebody sets metered_at again.
func (d *DB) ForgetCloudSandboxMetered(ctx context.Context, id string) error {
	_, err := d.pool.Exec(ctx, `UPDATE cloud_sandboxes SET metered_at = NULL WHERE id = $1 AND state = 'running'`, id)
	return err
}

// CloudSandboxFilter selects sandboxes for a list.
type CloudSandboxFilter struct {
	WorkspaceID string   // "" = all workspaces (operator)
	OwnerUserID string   // members see only their own
	States      []string // empty = all
	Unavailable *bool
	ThreadID    string
	ProjectID   string
	Kind        string
	ServiceID   string
	Query       string // request id / sandbox id / provider ref / thread code or id / workspace id or name
	From, To    *time.Time
	Cursor      string
	Limit       int
}

type cloudCursor struct {
	At time.Time `json:"a"`
	ID string    `json:"i"`
}

// EncodeCloudCursor builds the opaque "next" cursor.
func EncodeCloudCursor(at time.Time, id string) string {
	b, _ := json.Marshal(cloudCursor{At: at.UTC(), ID: id})
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeCloudCursor(raw string) (cloudCursor, bool) {
	if raw == "" {
		return cloudCursor{}, false
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return cloudCursor{}, false
	}
	var c cloudCursor
	if json.Unmarshal(b, &c) != nil || c.ID == "" {
		return cloudCursor{}, false
	}
	return c, true
}

// ListCloudSandboxes returns one page, newest first, and the next cursor ("" = last page).
func (d *DB) ListCloudSandboxes(ctx context.Context, f CloudSandboxFilter) ([]CloudSandboxRow, string, error) {
	where := []string{"TRUE"}
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	if f.WorkspaceID != "" {
		where = append(where, "s.workspace_id = "+arg(f.WorkspaceID))
	}
	if f.OwnerUserID != "" {
		where = append(where, "s.owner_user_id = "+arg(f.OwnerUserID))
	}
	if len(f.States) > 0 {
		where = append(where, "s.state = ANY("+arg(f.States)+")")
	}
	if f.Unavailable != nil {
		where = append(where, "s.unavailable = "+arg(*f.Unavailable))
	}
	if f.ThreadID != "" {
		// Also a shared one that it works in, or worked in when it ended, or left without a proven save: it has to hear when that
		// work is lost. Whoever left with everything saved has nothing there any more.
		p := arg(f.ThreadID)
		where = append(where, "(s.thread_id = "+p+" OR EXISTS (SELECT 1 FROM cloud_sandbox_members m WHERE m.sandbox_id = s.id AND m.thread_id = "+p+" AND (m.left_at IS NULL OR m.saved_at IS NULL)))")
	}
	if f.ProjectID != "" {
		where = append(where, "s.project_id = "+arg(f.ProjectID))
	}
	if f.Kind != "" {
		where = append(where, "s.kind = "+arg(f.Kind))
	}
	if f.ServiceID != "" {
		where = append(where, "s.service_id = "+arg(f.ServiceID))
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		p := arg(q)
		where = append(where, "(s.request_id = "+p+" OR s.id = "+p+" OR s.provider_ref = "+p+" OR s.thread_id = "+p+
			" OR upper(COALESCE(t.code,'')) = upper("+p+") OR s.workspace_id = "+p+" OR lower(COALESCE(w.name,'')) = lower("+p+")"+
			" OR EXISTS (SELECT 1 FROM cloud_sandbox_events e WHERE e.sandbox_id = s.id AND (e.request_id = "+p+" OR e.provider_request_id = "+p+")))")
	}
	if f.From != nil {
		where = append(where, "s.requested_at >= "+arg(f.From.UTC()))
	}
	if f.To != nil {
		where = append(where, "s.requested_at < "+arg(f.To.UTC()))
	}
	if c, ok := decodeCloudCursor(f.Cursor); ok {
		where = append(where, "(s.requested_at, s.id) < ("+arg(c.At)+", "+arg(c.ID)+")")
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	q := `SELECT ` + cloudSandboxCols + cloudSandboxFrom + ` WHERE ` + strings.Join(where, " AND ") +
		` ORDER BY s.requested_at DESC, s.id DESC LIMIT ` + strconv.Itoa(limit+1)
	rows, err := d.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, "", fmt.Errorf("list cloud sandboxes: %w", err)
	}
	defer rows.Close()
	var out []CloudSandboxRow
	for rows.Next() {
		s, err := d.scanCloudSandbox(rows)
		if err != nil {
			return nil, "", fmt.Errorf("scan cloud sandbox: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		last := out[len(out)-1]
		next = EncodeCloudCursor(last.RequestedAt, last.ID)
	}
	return out, next, nil
}

// ListLiveCloudSandboxes returns every non-terminal sandbox (reconciler, policy loop).
func (d *DB) ListLiveCloudSandboxes(ctx context.Context) ([]CloudSandboxRow, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+cloudSandboxCols+cloudSandboxFrom+` WHERE s.state NOT IN ('killed','failed') ORDER BY s.requested_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CloudSandboxRow
	for rows.Next() {
		s, err := d.scanCloudSandbox(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// CountRunningCloudSandboxes counts a workspace's sandboxes that hold compute (creating,
// running, pausing, resuming; paused ones don't count, like E2B concurrency).
func (d *DB) CountRunningCloudSandboxes(ctx context.Context, workspaceID, excludeID string) (int, error) {
	var n int
	err := d.pool.QueryRow(ctx, `SELECT COUNT(*) FROM cloud_sandboxes WHERE workspace_id = $1
		AND state IN ('requested','creating','running','pausing','resuming') AND id <> $2`, workspaceID, excludeID).Scan(&n)
	return n, err
}

// CloudUsageTotals sums sandbox time and cost for a workspace over [from, to) from the ledger.
type CloudUsagePoint struct {
	Bucket  time.Time
	Seconds int64
	Micros  int64
}
