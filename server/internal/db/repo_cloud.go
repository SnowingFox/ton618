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

// Cloud sandboxes (TON-203): provider services, sandbox records + lifecycle events, and the one
// snapshot per project. Behaviour (state machine, admission, failover) lives in
// internal/sandbox; this file only stores rows. Every state change goes through
// TransitionCloudSandbox, which CAS-checks state_version and appends its event in the same
// transaction.

// ErrCloudStateConflict is returned when a sandbox's state_version moved since it was read.
var ErrCloudStateConflict = errors.New("cloud sandbox state changed concurrently")

// ErrCloudThreadBusy is returned when a thread already has a live sandbox.
var ErrCloudThreadBusy = errors.New("thread already has a live cloud sandbox")

// ---------------------------------------------------------------------------
// Services
// ---------------------------------------------------------------------------

// CloudServiceRow is a stored provider service. APIKey is the plaintext key (opened from
// api_key_enc when sealed); it never leaves the server.
type CloudServiceRow struct {
	ID                  string
	Name                string
	Provider            string
	Enabled             bool
	Priority            int
	MaxRunning          int
	Source              string
	Config              json.RawMessage
	APIKey              string
	APIKeyHint          string
	Sizes               []protocol.CloudSize
	Capabilities        json.RawMessage
	Health              string
	HealthError         string
	LastCheckedAt       *time.Time
	LatencyMS           int64
	ConsecutiveFailures int
	CircuitOpenUntil    *time.Time
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

func cloudServiceAAD(id string) []byte { return []byte("cloud_service:" + id) }
func cloudSandboxAAD(id string) []byte { return []byte("cloud_sandbox:" + id) }

// sealString seals s (nil, "" when no sealer: stored plaintext).
func (d *DB) sealString(s string, aad []byte) (enc []byte, plain string, err error) {
	if s == "" {
		return nil, "", nil
	}
	sealer := d.secretSealer()
	if sealer == nil {
		return nil, s, nil
	}
	enc, err = sealer.Seal([]byte(s), aad)
	if err != nil {
		return nil, "", fmt.Errorf("seal secret: %w", err)
	}
	return enc, "", nil
}

// openString opens a sealed value, falling back to the plaintext column.
func (d *DB) openString(enc []byte, plain string, aad []byte) (string, error) {
	if len(enc) == 0 {
		return plain, nil
	}
	sealer := d.secretSealer()
	if sealer == nil {
		return "", ErrSecretsUnavailable
	}
	raw, err := sealer.Open(enc, aad)
	if err != nil {
		return "", ErrSecretsUnavailable
	}
	return string(raw), nil
}

const cloudServiceCols = `id, name, provider, enabled, priority, max_running, source, config, api_key, api_key_enc,
	api_key_hint, sizes, capabilities, health, health_error, last_checked_at, latency_ms, consecutive_failures,
	circuit_open_until, created_at, updated_at`

func (d *DB) scanCloudService(row pgx.Row) (CloudServiceRow, error) {
	var (
		s      CloudServiceRow
		enc    []byte
		plain  string
		sizes  []byte
		config []byte
		caps   []byte
	)
	if err := row.Scan(&s.ID, &s.Name, &s.Provider, &s.Enabled, &s.Priority, &s.MaxRunning, &s.Source, &config,
		&plain, &enc, &s.APIKeyHint, &sizes, &caps, &s.Health, &s.HealthError, &s.LastCheckedAt, &s.LatencyMS,
		&s.ConsecutiveFailures, &s.CircuitOpenUntil, &s.CreatedAt, &s.UpdatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return s, ErrNotFound
		}
		return s, err
	}
	s.Config = json.RawMessage(config)
	s.Capabilities = json.RawMessage(caps)
	if len(sizes) > 0 {
		_ = json.Unmarshal(sizes, &s.Sizes)
	}
	key, err := d.openString(enc, plain, cloudServiceAAD(s.ID))
	if err != nil {
		logSecretOpenFailure("cloud service", s.ID, err)
	}
	s.APIKey = key
	return s, nil
}

// ListCloudServices returns every service in priority order (then name).
func (d *DB) ListCloudServices(ctx context.Context) ([]CloudServiceRow, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+cloudServiceCols+` FROM cloud_services ORDER BY priority, lower(name), id`)
	if err != nil {
		return nil, fmt.Errorf("list cloud services: %w", err)
	}
	defer rows.Close()
	var out []CloudServiceRow
	for rows.Next() {
		s, err := d.scanCloudService(rows)
		if err != nil {
			return nil, fmt.Errorf("scan cloud service: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// GetCloudService returns one service.
func (d *DB) GetCloudService(ctx context.Context, id string) (CloudServiceRow, error) {
	return d.scanCloudService(d.pool.QueryRow(ctx, `SELECT `+cloudServiceCols+` FROM cloud_services WHERE id = $1`, id))
}

func keyHint(key string) string {
	key = strings.TrimSpace(key)
	if len(key) < 8 {
		return ""
	}
	return "…" + key[len(key)-4:]
}

// UpsertCloudService inserts or fully replaces a service's configuration. keepKey keeps the
// stored API key when s.APIKey is empty (a PATCH without a new key). Health columns are left
// alone on update.
func (d *DB) UpsertCloudService(ctx context.Context, s CloudServiceRow, keepKey bool) (CloudServiceRow, error) {
	config := s.Config
	if len(config) == 0 {
		config = json.RawMessage(`{}`)
	}
	sizes, _ := json.Marshal(s.Sizes)
	if s.Sizes == nil {
		sizes = []byte("[]")
	}
	enc, plain, err := d.sealString(s.APIKey, cloudServiceAAD(s.ID))
	if err != nil {
		return CloudServiceRow{}, err
	}
	hint := keyHint(s.APIKey)
	updateKey := !(keepKey && s.APIKey == "")
	_, err = d.pool.Exec(ctx, `
		INSERT INTO cloud_services (id, name, provider, enabled, priority, max_running, source, config,
			api_key, api_key_enc, api_key_hint, sizes)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		ON CONFLICT (id) DO UPDATE SET
			name = EXCLUDED.name, provider = EXCLUDED.provider, enabled = EXCLUDED.enabled,
			priority = EXCLUDED.priority, max_running = EXCLUDED.max_running, source = EXCLUDED.source,
			config = EXCLUDED.config, sizes = EXCLUDED.sizes,
			capabilities = CASE
				WHEN cloud_services.provider IS DISTINCT FROM EXCLUDED.provider
					OR cloud_services.config IS DISTINCT FROM EXCLUDED.config
				THEN '{}'::jsonb
				ELSE cloud_services.capabilities
			END,
			api_key = CASE WHEN $13 THEN EXCLUDED.api_key ELSE cloud_services.api_key END,
			api_key_enc = CASE WHEN $13 THEN EXCLUDED.api_key_enc ELSE cloud_services.api_key_enc END,
			api_key_hint = CASE WHEN $13 THEN EXCLUDED.api_key_hint ELSE cloud_services.api_key_hint END,
			updated_at = NOW()`,
		s.ID, s.Name, s.Provider, s.Enabled, s.Priority, s.MaxRunning, s.Source, []byte(config),
		plain, enc, hint, sizes, updateKey)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return CloudServiceRow{}, fmt.Errorf("a %s service named %q already exists: %w", s.Provider, s.Name, ErrConflict)
		}
		return CloudServiceRow{}, fmt.Errorf("upsert cloud service: %w", err)
	}
	return d.GetCloudService(ctx, s.ID)
}

// DeleteCloudService removes a service. It refuses (ErrConflict) while live sandboxes are
// pinned to it.
func (d *DB) DeleteCloudService(ctx context.Context, id string) error {
	var live int
	if err := d.pool.QueryRow(ctx, `SELECT COUNT(*) FROM cloud_sandboxes WHERE service_id = $1 AND state NOT IN ('killed','failed')`, id).Scan(&live); err != nil {
		return fmt.Errorf("count live sandboxes: %w", err)
	}
	if live > 0 {
		return fmt.Errorf("%d live sandboxes run on this service: %w", live, ErrConflict)
	}
	tag, err := d.pool.Exec(ctx, `DELETE FROM cloud_services WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete cloud service: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ReorderCloudServices sets priority = position for ids (0-based); others follow, keeping
// their relative order.
func (d *DB) ReorderCloudServices(ctx context.Context, ids []string) error {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	seen := map[string]bool{}
	pos := 0
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if _, err := tx.Exec(ctx, `UPDATE cloud_services SET priority = $2, updated_at = NOW() WHERE id = $1`, id, pos); err != nil {
			return err
		}
		pos++
	}
	rows, err := tx.Query(ctx, `SELECT id FROM cloud_services ORDER BY priority, lower(name), id`)
	if err != nil {
		return err
	}
	var rest []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		if !seen[id] {
			rest = append(rest, id)
		}
	}
	rows.Close()
	for _, id := range rest {
		if _, err := tx.Exec(ctx, `UPDATE cloud_services SET priority = $2, updated_at = NOW() WHERE id = $1`, id, pos); err != nil {
			return err
		}
		pos++
	}
	return tx.Commit(ctx)
}

// CloudServiceHealthUpdate is one health check result.
type CloudServiceHealthUpdate struct {
	Health              string
	Error               string
	CheckedAt           time.Time
	LatencyMS           int64
	ConsecutiveFailures int
	CircuitOpenUntil    *time.Time
	Capabilities        json.RawMessage // nil keeps the stored ones
}

// SetCloudServiceHealth records a health check.
func (d *DB) SetCloudServiceHealth(ctx context.Context, id string, h CloudServiceHealthUpdate) error {
	var caps any
	if len(h.Capabilities) > 0 {
		caps = []byte(h.Capabilities)
	}
	_, err := d.pool.Exec(ctx, `
		UPDATE cloud_services SET health = $2, health_error = $3, last_checked_at = $4, latency_ms = $5,
			consecutive_failures = $6, circuit_open_until = $7,
			capabilities = COALESCE($8::jsonb, capabilities)
		WHERE id = $1`,
		id, h.Health, h.Error, h.CheckedAt.UTC(), h.LatencyMS, h.ConsecutiveFailures, h.CircuitOpenUntil, caps)
	if err != nil {
		return fmt.Errorf("set cloud service health: %w", err)
	}
	return nil
}

// CountLiveCloudSandboxesByService returns live sandbox counts per service.
func (d *DB) CountLiveCloudSandboxesByService(ctx context.Context) (map[string]int, error) {
	rows, err := d.pool.Query(ctx, `SELECT service_id, COUNT(*) FROM cloud_sandboxes
		WHERE state IN ('creating','running','pausing','resuming') AND service_id <> '' GROUP BY service_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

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
	CreatedAt        time.Time
	UpdatedAt        time.Time

	// Joined, read-only.
	ThreadCode  string
	ThreadTitle string
	ProjectName string
	OwnerName   string
	ServiceName string
	WorkspaceNm string
}

const cloudSandboxCols = `s.id, s.request_id, s.workspace_id, s.owner_user_id, s.kind, s.thread_id, s.project_id,
	s.first_turn_id, s.provider, s.service_id, s.provider_ref, s.provider_domain, s.access_token, s.access_token_enc,
	s.region, s.template, s.started_from, s.snapshot_ref, s.agent_version, s.size, s.vcpu, s.memory_mb, s.disk_mb,
	s.state, s.state_version, s.state_reason, s.pause_mode, s.execution_seq, s.attempts, s.busy_holder, s.unavailable,
	s.node_id, s.agent_connected_at, s.requested_at, s.started_at, s.last_running_at, s.last_active_at, s.expires_at,
	s.paused_at, s.ended_at, s.end_reason, s.run_seconds, s.metered_at, s.cost_micros, s.metadata, s.error,
	s.created_at, s.updated_at,
	COALESCE(t.code, ''), COALESCE(t.title, ''), COALESCE(p.name, ''), COALESCE(u.name, ''), COALESCE(cs.name, ''),
	COALESCE(w.name, '')`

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
		&s.CreatedAt, &s.UpdatedAt,
		&s.ThreadCode, &s.ThreadTitle, &s.ProjectName, &s.OwnerName, &s.ServiceName, &s.WorkspaceNm); err != nil {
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

// CloudEventRow is one lifecycle event to append.
type CloudEventRow struct {
	ID                int64
	SandboxID         string
	WorkspaceID       string
	Type              string
	FromState         string
	ToState           string
	Reason            string
	ActorKind         string
	ActorID           string
	TurnID            string
	ExecutionSeq      int
	RequestID         string
	ProviderRequestID string
	ServiceID         string
	Data              map[string]any
	At                time.Time

	// Joined on read.
	ActorName   string
	ServiceName string
}

func insertCloudEvent(ctx context.Context, q interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, e CloudEventRow) error {
	data := []byte("{}")
	if len(e.Data) > 0 {
		b, err := json.Marshal(e.Data)
		if err != nil {
			return fmt.Errorf("marshal event data: %w", err)
		}
		data = b
	}
	actor := e.ActorKind
	if actor == "" {
		actor = protocol.CloudActorSystem
	}
	at := e.At
	if at.IsZero() {
		at = time.Now()
	}
	_, err := q.Exec(ctx, `INSERT INTO cloud_sandbox_events (sandbox_id, workspace_id, type, from_state, to_state, reason,
		actor_kind, actor_id, turn_id, execution_seq, request_id, provider_request_id, service_id, data, at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)`,
		e.SandboxID, e.WorkspaceID, e.Type, e.FromState, e.ToState, e.Reason, actor, e.ActorID, e.TurnID,
		e.ExecutionSeq, e.RequestID, e.ProviderRequestID, e.ServiceID, data, at.UTC())
	if err != nil {
		return fmt.Errorf("insert cloud sandbox event: %w", err)
	}
	return nil
}

// CreateCloudSandbox inserts a new row (state requested) and its "requested" event. A thread
// that already has a live sandbox returns ErrCloudThreadBusy.
func (d *DB) CreateCloudSandbox(ctx context.Context, s CloudSandboxRow, ev CloudEventRow) (CloudSandboxRow, error) {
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
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return CloudSandboxRow{}, err
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `INSERT INTO cloud_sandboxes (id, request_id, workspace_id, owner_user_id, kind, thread_id,
		project_id, first_turn_id, provider, template, started_from, snapshot_ref, size, vcpu, memory_mb, disk_mb,
		state, state_reason, end_reason, error, metadata, requested_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22)`,
		s.ID, s.RequestID, s.WorkspaceID, s.OwnerUserID, s.Kind, s.ThreadID, s.ProjectID, s.FirstTurnID,
		s.Provider, s.Template, s.StartedFrom, s.SnapshotRef, s.Size, s.VCPU, s.MemoryMB, s.DiskMB,
		string(s.State), s.StateReason, s.EndReason, s.Error, meta, nonZeroTime(s.RequestedAt))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && strings.Contains(pgErr.ConstraintName, "thread_live") {
			return CloudSandboxRow{}, ErrCloudThreadBusy
		}
		return CloudSandboxRow{}, fmt.Errorf("insert cloud sandbox: %w", err)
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

// GetLiveThreadSandbox returns the thread's live sandbox, or ErrNotFound.
func (d *DB) GetLiveThreadSandbox(ctx context.Context, threadID string) (CloudSandboxRow, error) {
	return d.scanCloudSandbox(d.pool.QueryRow(ctx, `SELECT `+cloudSandboxCols+cloudSandboxFrom+`
		WHERE s.thread_id = $1 AND s.kind = 'thread' AND s.state NOT IN ('killed','failed')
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
	BusyHolder       *string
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
}

// TransitionCloudSandbox moves a sandbox from its current state (checked against
// expectVersion) to `to` with patch applied, and appends ev, in one transaction. to == ""
// keeps the state (a non-state update, e.g. busy or expires_at) but still bumps the version.
// It returns ErrCloudStateConflict when the row moved.
func (d *DB) TransitionCloudSandbox(ctx context.Context, id string, expectVersion int64, to protocol.CloudSandboxState, patch CloudSandboxPatch, ev *CloudEventRow) (CloudSandboxRow, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return CloudSandboxRow{}, err
	}
	defer tx.Rollback(ctx)

	var cur struct {
		state, ws, request, service string
		version                     int64
		seq                         int
	}
	if err := tx.QueryRow(ctx, `SELECT state, workspace_id, request_id, service_id, state_version, execution_seq
		FROM cloud_sandboxes WHERE id = $1 FOR UPDATE`, id).Scan(&cur.state, &cur.ws, &cur.request, &cur.service, &cur.version, &cur.seq); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CloudSandboxRow{}, ErrNotFound
		}
		return CloudSandboxRow{}, err
	}
	if expectVersion >= 0 && cur.version != expectVersion {
		return CloudSandboxRow{}, ErrCloudStateConflict
	}

	sets := []string{"state_version = state_version + 1", "updated_at = NOW()"}
	args := []any{id}
	add := func(col string, v any) {
		args = append(args, v)
		sets = append(sets, fmt.Sprintf("%s = $%d", col, len(args)))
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
	str("busy_holder", patch.BusyHolder)
	str("node_id", patch.NodeID)
	str("end_reason", patch.EndReason)
	str("error", patch.Error)
	if patch.AccessToken != nil {
		enc, plain, err := d.sealString(*patch.AccessToken, cloudSandboxAAD(id))
		if err != nil {
			return CloudSandboxRow{}, err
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
	if patch.ExpiresAt != nil {
		add("expires_at", *patch.ExpiresAt)
	}
	if patch.PausedAt != nil {
		add("paused_at", *patch.PausedAt)
	}
	if _, err := tx.Exec(ctx, `UPDATE cloud_sandboxes SET `+strings.Join(sets, ", ")+` WHERE id = $1`, args...); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && strings.Contains(pgErr.ConstraintName, "thread_live") {
			return CloudSandboxRow{}, ErrCloudThreadBusy
		}
		return CloudSandboxRow{}, fmt.Errorf("update cloud sandbox: %w", err)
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
			return CloudSandboxRow{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return CloudSandboxRow{}, err
	}
	return d.GetCloudSandbox(ctx, id)
}

// AppendCloudSandboxEvent appends an event without touching the row (agent_connected,
// create_attempt_failed, turn_started, ...). RequestID/ServiceID default to the row's.
func (d *DB) AppendCloudSandboxEvent(ctx context.Context, e CloudEventRow) error {
	if e.WorkspaceID == "" || e.RequestID == "" || e.ServiceID == "" || e.ExecutionSeq == 0 {
		var ws, req, svc string
		var seq int
		if err := d.pool.QueryRow(ctx, `SELECT workspace_id, request_id, service_id, execution_seq FROM cloud_sandboxes WHERE id = $1`, e.SandboxID).Scan(&ws, &req, &svc, &seq); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if e.WorkspaceID == "" {
			e.WorkspaceID = ws
		}
		if e.RequestID == "" {
			e.RequestID = req
		}
		if e.ServiceID == "" {
			e.ServiceID = svc
		}
		if e.ExecutionSeq == 0 {
			e.ExecutionSeq = seq
		}
	}
	return insertCloudEvent(ctx, d.pool, e)
}

// MeterCloudSandbox adds running seconds and cost (micro-USD) as of at. Returns the new totals.
func (d *DB) MeterCloudSandbox(ctx context.Context, id string, seconds, micros int64, at time.Time) error {
	_, err := d.pool.Exec(ctx, `UPDATE cloud_sandboxes SET run_seconds = run_seconds + $2, cost_micros = cost_micros + $3,
		metered_at = $4 WHERE id = $1`, id, seconds, micros, at.UTC())
	return err
}

// SetCloudSandboxMetered sets metered_at without adding time (start of a run).
func (d *DB) SetCloudSandboxMetered(ctx context.Context, id string, at time.Time) error {
	_, err := d.pool.Exec(ctx, `UPDATE cloud_sandboxes SET metered_at = $2 WHERE id = $1`, id, at.UTC())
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
		where = append(where, "s.thread_id = "+arg(f.ThreadID))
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

// ListCloudSandboxEvents returns a sandbox's events oldest first, after cursor (event id).
func (d *DB) ListCloudSandboxEvents(ctx context.Context, sandboxID string, afterID int64, limit int) ([]CloudEventRow, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := d.pool.Query(ctx, `SELECT e.id, e.sandbox_id, e.workspace_id, e.type, e.from_state, e.to_state, e.reason,
		e.actor_kind, e.actor_id, e.turn_id, e.execution_seq, e.request_id, e.provider_request_id, e.service_id, e.data, e.at,
		COALESCE(u.name, ''), COALESCE(cs.name, '')
		FROM cloud_sandbox_events e
		LEFT JOIN users u ON e.actor_kind = 'user' AND u.id = e.actor_id
		LEFT JOIN cloud_services cs ON cs.id = e.service_id AND e.service_id <> ''
		WHERE e.sandbox_id = $1 AND e.id > $2 ORDER BY e.at, e.id LIMIT $3`, sandboxID, afterID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CloudEventRow
	for rows.Next() {
		var e CloudEventRow
		var data []byte
		if err := rows.Scan(&e.ID, &e.SandboxID, &e.WorkspaceID, &e.Type, &e.FromState, &e.ToState, &e.Reason,
			&e.ActorKind, &e.ActorID, &e.TurnID, &e.ExecutionSeq, &e.RequestID, &e.ProviderRequestID, &e.ServiceID, &data, &e.At,
			&e.ActorName, &e.ServiceName); err != nil {
			return nil, err
		}
		if len(data) > 2 {
			_ = json.Unmarshal(data, &e.Data)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// LatestCloudSandboxEvents returns the newest n events, oldest first (detail pane).
func (d *DB) LatestCloudSandboxEvents(ctx context.Context, sandboxID string, n int) ([]CloudEventRow, error) {
	var minID int64
	err := d.pool.QueryRow(ctx, `SELECT COALESCE(MIN(id), 0) FROM (SELECT id FROM cloud_sandbox_events WHERE sandbox_id = $1
		ORDER BY at DESC, id DESC LIMIT $2) x`, sandboxID, n).Scan(&minID)
	if err != nil {
		return nil, err
	}
	if minID > 0 {
		minID--
	}
	return d.ListCloudSandboxEvents(ctx, sandboxID, minID, n)
}

// PruneCloudSandboxEventData empties event data older than before (rows stay, design §4.4).
func (d *DB) PruneCloudSandboxEventData(ctx context.Context, before time.Time) (int64, error) {
	tag, err := d.pool.Exec(ctx, `UPDATE cloud_sandbox_events SET data = '{}'::jsonb WHERE at < $1 AND data <> '{}'::jsonb`, before.UTC())
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// CloudUsageTotals sums sandbox time and cost for a workspace over [from, to) from the ledger.
type CloudUsagePoint struct {
	Bucket  time.Time
	Seconds int64
	Micros  int64
}

// ---------------------------------------------------------------------------
// Snapshots: one row per (workspace, repo, branch), shared across projects on that repo
// ---------------------------------------------------------------------------

// CloudSnapshotRow is a git-keyed snapshot row.
type CloudSnapshotRow struct {
	ID               string
	WorkspaceID      string
	Repo             string
	Branch           string
	IsDefaultBranch  bool
	Provider         string
	ServiceID        string
	Size             string
	SnapshotRef      string
	SnapshotAt       *time.Time
	SnapshotBytes    int64
	LastUsedAt       *time.Time
	SourceCommit     string
	OtherRepoCommits map[string]string
	InputsHash       string
	Status           string
	Trigger          string
	PendingTrigger   string
	BuildProjectID   string
	BuildSandboxID   string
	BuildStartedAt   *time.Time
	BuildFinishedAt  *time.Time
	BuildLog         string
	Error            string
	PendingDeletes   []CloudSnapshotDelete
	CreatedAt        time.Time
	UpdatedAt        time.Time
	// BuildSteps / BuildRequestID: the last (or running) build's steps and its sandbox's request
	// id (TON-209, migration 061).
	BuildSteps     []protocol.CheckoutStep
	BuildRequestID string

	ServiceName string // joined
}

// CloudSnapshotDelete is a provider snapshot still to be deleted.
type CloudSnapshotDelete struct {
	ServiceID string `json:"serviceId"`
	Ref       string `json:"ref"`
	Attempts  int    `json:"attempts"`
	LastError string `json:"lastError,omitempty"`
}

const cloudSnapshotCols = `c.id, c.workspace_id, c.repo, c.branch, c.is_default_branch, c.provider, c.service_id, c.size,
	c.snapshot_ref, c.snapshot_at, c.snapshot_bytes, c.last_used_at, c.source_commit, c.other_repo_commits, c.inputs_hash,
	c.status, c.trigger, c.pending_trigger, c.build_project_id, c.build_sandbox_id, c.build_started_at, c.build_finished_at,
	c.build_log, c.error, c.pending_deletes, c.created_at, c.updated_at, c.build_steps, c.build_request_id, COALESCE(cs.name, '')`

const cloudSnapshotFrom = ` FROM cloud_snapshots c LEFT JOIN cloud_services cs ON cs.id = c.service_id AND c.service_id <> ''`

func scanCloudSnapshot(row pgx.Row) (CloudSnapshotRow, error) {
	var c CloudSnapshotRow
	var pend, other, steps []byte
	if err := row.Scan(&c.ID, &c.WorkspaceID, &c.Repo, &c.Branch, &c.IsDefaultBranch, &c.Provider, &c.ServiceID, &c.Size,
		&c.SnapshotRef, &c.SnapshotAt, &c.SnapshotBytes, &c.LastUsedAt, &c.SourceCommit, &other, &c.InputsHash,
		&c.Status, &c.Trigger, &c.PendingTrigger, &c.BuildProjectID, &c.BuildSandboxID, &c.BuildStartedAt, &c.BuildFinishedAt,
		&c.BuildLog, &c.Error, &pend, &c.CreatedAt, &c.UpdatedAt, &steps, &c.BuildRequestID, &c.ServiceName); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return c, ErrNotFound
		}
		return c, err
	}
	if len(pend) > 0 {
		_ = json.Unmarshal(pend, &c.PendingDeletes)
	}
	if len(other) > 2 {
		_ = json.Unmarshal(other, &c.OtherRepoCommits)
	}
	if len(steps) > 2 {
		_ = json.Unmarshal(steps, &c.BuildSteps)
	}
	return c, nil
}

func (d *DB) querySnapshots(ctx context.Context, where string, args ...any) ([]CloudSnapshotRow, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+cloudSnapshotCols+cloudSnapshotFrom+` WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CloudSnapshotRow
	for rows.Next() {
		c, err := scanCloudSnapshot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetCloudSnapshot returns one snapshot by id.
func (d *DB) GetCloudSnapshot(ctx context.Context, id string) (CloudSnapshotRow, error) {
	return scanCloudSnapshot(d.pool.QueryRow(ctx, `SELECT `+cloudSnapshotCols+cloudSnapshotFrom+` WHERE c.id = $1`, id))
}

// GetCloudSnapshotByKey returns the snapshot for (workspace, repo, branch), or ErrNotFound.
func (d *DB) GetCloudSnapshotByKey(ctx context.Context, workspaceID, repo, branch string) (CloudSnapshotRow, error) {
	return scanCloudSnapshot(d.pool.QueryRow(ctx, `SELECT `+cloudSnapshotCols+cloudSnapshotFrom+`
		WHERE c.workspace_id = $1 AND c.repo = $2 AND c.branch = $3`, workspaceID, repo, branch))
}

// ListCloudSnapshotsForRepo returns a repo's snapshots, default branch first, then by branch.
func (d *DB) ListCloudSnapshotsForRepo(ctx context.Context, workspaceID, repo string) ([]CloudSnapshotRow, error) {
	return d.querySnapshots(ctx, `c.workspace_id = $1 AND c.repo = $2 ORDER BY c.is_default_branch DESC, c.branch`, workspaceID, repo)
}

// ListCloudSnapshotsWithPendingDeletes returns rows that still owe provider deletes.
func (d *DB) ListCloudSnapshotsWithPendingDeletes(ctx context.Context) ([]CloudSnapshotRow, error) {
	return d.querySnapshots(ctx, `jsonb_array_length(c.pending_deletes) > 0`)
}

// ListBuildingCloudSnapshots returns rows in queued or building.
func (d *DB) ListBuildingCloudSnapshots(ctx context.Context) ([]CloudSnapshotRow, error) {
	return d.querySnapshots(ctx, `c.status IN ('queued','building')`)
}

// ListExpiredCloudSnapshots returns snapshots unused since before cutoff (last_used_at, else
// snapshot_at, else created_at) that are not building.
func (d *DB) ListExpiredCloudSnapshots(ctx context.Context, cutoff time.Time) ([]CloudSnapshotRow, error) {
	return d.querySnapshots(ctx, `c.status NOT IN ('queued','building')
		AND COALESCE(c.last_used_at, c.snapshot_at, c.created_at) < $1`, cutoff.UTC())
}

// EnsureCloudSnapshot returns the row for a key, creating it (status none) when missing.
func (d *DB) EnsureCloudSnapshot(ctx context.Context, id, workspaceID, repo, branch string, isDefault bool) (CloudSnapshotRow, error) {
	return d.EnsureProjectCloudSnapshot(ctx, id, workspaceID, "", repo, branch, isDefault)
}

// EnsureProjectCloudSnapshot fences asynchronous planning against project deletion and repo
// changes. FOR SHARE holds the requesting project's URL stable until the snapshot row exists;
// a later project mutation will see the row. Projectless callers only supply the git key.
func (d *DB) EnsureProjectCloudSnapshot(ctx context.Context, id, workspaceID, projectID, repo, branch string, isDefault bool) (CloudSnapshotRow, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return CloudSnapshotRow{}, err
	}
	defer tx.Rollback(ctx)
	if projectID != "" {
		var remote string
		if err := tx.QueryRow(ctx, `SELECT repo_url FROM projects WHERE workspace_id = $1 AND id = $2 FOR SHARE`, workspaceID, projectID).Scan(&remote); err != nil {
			return CloudSnapshotRow{}, mapNotFound(err)
		}
		if protocol.NormalizeRepoRemote(remote) != repo {
			return CloudSnapshotRow{}, ErrNotFound
		}
	}
	if err := lockSnapshotRepo(ctx, tx, workspaceID, repo); err != nil {
		return CloudSnapshotRow{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO cloud_snapshots (id, workspace_id, repo, branch, is_default_branch)
		VALUES ($1, $2, $3, $4, $5) ON CONFLICT (workspace_id, repo, branch) DO UPDATE SET is_default_branch = EXCLUDED.is_default_branch
		WHERE cloud_snapshots.is_default_branch <> EXCLUDED.is_default_branch`, id, workspaceID, repo, branch, isDefault)
	if err != nil {
		return CloudSnapshotRow{}, fmt.Errorf("ensure cloud snapshot: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return CloudSnapshotRow{}, err
	}
	return d.GetCloudSnapshotByKey(ctx, workspaceID, repo, branch)
}

// QueueCloudSnapshotBuild marks a snapshot queued for trigger. While queued it only updates the
// trigger; while building it records pending_trigger (newest wins) and returns queued=false.
func (d *DB) QueueCloudSnapshotBuild(ctx context.Context, snapshotID, projectID, trigger string) (row CloudSnapshotRow, queued bool, err error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return CloudSnapshotRow{}, false, err
	}
	defer tx.Rollback(ctx)
	var status string
	if err := tx.QueryRow(ctx, `SELECT status FROM cloud_snapshots WHERE id = $1 FOR UPDATE`, snapshotID).Scan(&status); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CloudSnapshotRow{}, false, ErrNotFound
		}
		return CloudSnapshotRow{}, false, err
	}
	switch status {
	case string(protocol.CloudSnapshotBuilding):
		_, err = tx.Exec(ctx, `UPDATE cloud_snapshots SET pending_trigger = $2, updated_at = NOW() WHERE id = $1`, snapshotID, trigger)
	case string(protocol.CloudSnapshotQueued):
		_, err = tx.Exec(ctx, `UPDATE cloud_snapshots SET trigger = $2, build_project_id = $3, updated_at = NOW() WHERE id = $1`, snapshotID, trigger, projectID)
	default:
		queued = true
		_, err = tx.Exec(ctx, `UPDATE cloud_snapshots SET status = 'queued', trigger = $2, pending_trigger = '', build_project_id = $3,
			error = '', updated_at = NOW() WHERE id = $1`, snapshotID, trigger, projectID)
	}
	if err != nil {
		return CloudSnapshotRow{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return CloudSnapshotRow{}, false, err
	}
	row, err = d.GetCloudSnapshot(ctx, snapshotID)
	return row, queued, err
}

// StartCloudSnapshotBuild moves queued → building (CAS on status). false = someone else did.
func (d *DB) StartCloudSnapshotBuild(ctx context.Context, snapshotID, buildSandboxID string, at time.Time) (bool, error) {
	tag, err := d.pool.Exec(ctx, `UPDATE cloud_snapshots SET status = 'building', build_sandbox_id = $2,
		build_started_at = $3, build_finished_at = NULL, build_log = '', error = '', build_steps = '[]'::jsonb,
		build_request_id = '', updated_at = NOW()
		WHERE id = $1 AND status = 'queued'`, snapshotID, buildSandboxID, at.UTC())
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// SetCloudSnapshotBuildSandbox records the build sandbox once it exists.
func (d *DB) SetCloudSnapshotBuildSandbox(ctx context.Context, snapshotID, sandboxID string) error {
	_, err := d.pool.Exec(ctx, `UPDATE cloud_snapshots SET build_sandbox_id = $2, updated_at = NOW() WHERE id = $1`, snapshotID, sandboxID)
	return err
}

// SetCloudSnapshotBuildSteps stores the running build's steps and its sandbox's request id.
func (d *DB) SetCloudSnapshotBuildSteps(ctx context.Context, snapshotID string, steps []protocol.CheckoutStep, requestID string) error {
	if steps == nil {
		steps = []protocol.CheckoutStep{}
	}
	raw, err := json.Marshal(steps)
	if err != nil {
		return err
	}
	_, err = d.pool.Exec(ctx, `UPDATE cloud_snapshots SET build_steps = $2, build_request_id = $3 WHERE id = $1`, snapshotID, raw, requestID)
	return err
}

// GetCloudSnapshotByBuildRequest returns the snapshot whose last build ran in the sandbox with
// requestID (a prebuild sandbox's detail shows that build's steps).
func (d *DB) GetCloudSnapshotByBuildRequest(ctx context.Context, requestID string) (CloudSnapshotRow, error) {
	if strings.TrimSpace(requestID) == "" {
		return CloudSnapshotRow{}, ErrNotFound
	}
	return scanCloudSnapshot(d.pool.QueryRow(ctx, `SELECT `+cloudSnapshotCols+cloudSnapshotFrom+` WHERE c.build_request_id = $1 LIMIT 1`, requestID))
}

// UpdateCloudSnapshotLog stores the running build log (tail-capped by the caller).
func (d *DB) UpdateCloudSnapshotLog(ctx context.Context, snapshotID, log string) error {
	_, err := d.pool.Exec(ctx, `UPDATE cloud_snapshots SET build_log = $2 WHERE id = $1`, snapshotID, log)
	return err
}

// CloudSnapshotResult finishes a build.
type CloudSnapshotResult struct {
	OK               bool
	Provider         string
	ServiceID        string
	Size             string
	SnapshotRef      string
	SnapshotAt       time.Time
	Bytes            int64
	SourceCommit     string
	OtherRepoCommits map[string]string
	InputsHash       string
	Log              string
	Error            string
	FinishedAt       time.Time
}

// FinishCloudSnapshotBuild records a build's end. On success the new ref replaces the old one,
// which (when different) is queued in pending_deletes; last_used_at restarts from now so a fresh
// snapshot doesn't expire at once. On failure the previous snapshot stays. Returns the pending
// trigger that arrived during the build (already re-queued) or "".
func (d *DB) FinishCloudSnapshotBuild(ctx context.Context, snapshotID string, r CloudSnapshotResult) (pending string, err error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	var oldRef, oldService, pendingTrigger string
	var pendRaw []byte
	if err := tx.QueryRow(ctx, `SELECT snapshot_ref, service_id, pending_trigger, pending_deletes FROM cloud_snapshots
		WHERE id = $1 FOR UPDATE`, snapshotID).Scan(&oldRef, &oldService, &pendingTrigger, &pendRaw); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrNotFound
		}
		return "", err
	}
	var pend []CloudSnapshotDelete
	_ = json.Unmarshal(pendRaw, &pend)
	status := string(protocol.CloudSnapshotFailed)
	if r.OK {
		status = string(protocol.CloudSnapshotReady)
		r.SnapshotRef = strings.TrimSpace(r.SnapshotRef)
		if old := strings.TrimSpace(oldRef); old != "" && !(canonicalSnapshotRef(old) == canonicalSnapshotRef(r.SnapshotRef) && oldService == r.ServiceID) {
			pend = append(pend, CloudSnapshotDelete{ServiceID: oldService, Ref: old})
		}
	}
	pendJSON := marshalDeletes(pend)
	next := status
	if pendingTrigger != "" {
		next = string(protocol.CloudSnapshotQueued)
	}
	if r.OK {
		other, _ := json.Marshal(r.OtherRepoCommits)
		if r.OtherRepoCommits == nil {
			other = []byte("{}")
		}
		// A provider may return a previously used ref. Cancel any old queued delete.
		if _, err := tx.Exec(ctx, `DELETE FROM cloud_snapshot_deletes WHERE service_id = $1 AND `+sqlCanonicalSnapshotRef("ref")+` = `+sqlCanonicalSnapshotRef("$2"), r.ServiceID, r.SnapshotRef); err != nil {
			return "", err
		}
		_, err = tx.Exec(ctx, `UPDATE cloud_snapshots SET status = $2, provider = $3, service_id = $4, size = $5,
			snapshot_ref = $6, snapshot_at = $7, snapshot_bytes = $8, source_commit = $9, other_repo_commits = $10, inputs_hash = $11,
			build_log = $12, error = '', build_finished_at = $13, pending_deletes = $14, build_sandbox_id = '', last_used_at = $13,
			trigger = CASE WHEN $15 <> '' THEN $15 ELSE trigger END, pending_trigger = '', updated_at = NOW()
			WHERE id = $1`,
			snapshotID, next, r.Provider, r.ServiceID, r.Size, r.SnapshotRef, r.SnapshotAt.UTC(), r.Bytes, r.SourceCommit,
			other, r.InputsHash, r.Log, r.FinishedAt.UTC(), pendJSON, pendingTrigger)
	} else {
		// A failed build keeps a usable previous snapshot: status reflects the last build, the ref stays.
		_, err = tx.Exec(ctx, `UPDATE cloud_snapshots SET status = $2, build_log = $3, error = $4,
			build_finished_at = $5, build_sandbox_id = '',
			trigger = CASE WHEN $6 <> '' THEN $6 ELSE trigger END, pending_trigger = '', updated_at = NOW()
			WHERE id = $1`, snapshotID, next, r.Log, r.Error, r.FinishedAt.UTC(), pendingTrigger)
	}
	if err != nil {
		return "", err
	}
	return pendingTrigger, tx.Commit(ctx)
}

func marshalDeletes(pend []CloudSnapshotDelete) []byte {
	if len(pend) == 0 {
		return []byte("[]")
	}
	b, _ := json.Marshal(pend)
	return b
}

// TouchCloudSnapshot records that a sandbox started from the snapshot (expiry clock).
func (d *DB) TouchCloudSnapshot(ctx context.Context, snapshotID string, at time.Time) error {
	_, err := d.pool.Exec(ctx, `UPDATE cloud_snapshots SET last_used_at = $2 WHERE id = $1`, snapshotID, at.UTC())
	return err
}

// MarkCloudSnapshotMissing records that the service no longer has the snapshot: the ref is
// cleared (nothing to delete) and status becomes missing unless a build is under way.
func (d *DB) MarkCloudSnapshotMissing(ctx context.Context, snapshotID, reason string) error {
	_, err := d.pool.Exec(ctx, `UPDATE cloud_snapshots SET snapshot_ref = '', snapshot_bytes = 0, error = $2,
		status = CASE WHEN status IN ('queued','building') THEN status ELSE 'missing' END, updated_at = NOW()
		WHERE id = $1`, snapshotID, reason)
	return err
}

// SetCloudSnapshotPendingDeletes only replaces the list we actually processed. A concurrent
// rebuild may have appended another ref; leave the whole list for the next idempotent pass.
func (d *DB) SetCloudSnapshotPendingDeletes(ctx context.Context, snapshotID string, before, pend []CloudSnapshotDelete) error {
	_, err := d.pool.Exec(ctx, `UPDATE cloud_snapshots SET pending_deletes = $2 WHERE id = $1 AND pending_deletes = $3`, snapshotID, marshalDeletes(pend), marshalDeletes(before))
	return err
}

// ExpireCloudSnapshot removes a snapshot row, moving its current ref and pending deletes into
// cloud_snapshot_deletes (the reconciler deletes them at their services, with retries).
func (d *DB) ExpireCloudSnapshot(ctx context.Context, snapshotID string) (CloudSnapshotRow, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return CloudSnapshotRow{}, err
	}
	defer tx.Rollback(ctx)
	row, err := scanCloudSnapshot(tx.QueryRow(ctx, `SELECT `+cloudSnapshotCols+cloudSnapshotFrom+` WHERE c.id = $1 FOR UPDATE OF c`, snapshotID))
	if err != nil {
		return CloudSnapshotRow{}, err
	}
	if err := queueSnapshotDeletesTx(ctx, tx, row.WorkspaceID, snapshotRefs(row)); err != nil {
		return CloudSnapshotRow{}, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM cloud_snapshots WHERE id = $1`, snapshotID); err != nil {
		return CloudSnapshotRow{}, err
	}
	return row, tx.Commit(ctx)
}

// snapshotRefs is every provider snapshot a row holds: its pending deletes and its current ref.
func snapshotRefs(row CloudSnapshotRow) []CloudSnapshotDelete {
	refs := append([]CloudSnapshotDelete(nil), row.PendingDeletes...)
	if row.SnapshotRef != "" {
		refs = append(refs, CloudSnapshotDelete{ServiceID: row.ServiceID, Ref: row.SnapshotRef})
	}
	return refs
}

// queueSnapshotDeletesTx records refs owed a provider delete after their row goes.
func queueSnapshotDeletesTx(ctx context.Context, tx pgx.Tx, workspaceID string, refs []CloudSnapshotDelete) error {
	for _, r := range refs {
		ref := strings.TrimSpace(r.Ref)
		if ref == "" {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO cloud_snapshot_deletes (workspace_id, service_id, ref, attempts, last_error)
			VALUES ($1, $2, $3, $4, $5) ON CONFLICT (service_id, ref) DO UPDATE SET id = EXCLUDED.id, attempts = EXCLUDED.attempts, last_error = EXCLUDED.last_error`, workspaceID, r.ServiceID, ref, r.Attempts, r.LastError); err != nil {
			return err
		}
	}
	return nil
}

// Always take the project row lock first, then the lock for its snapshot keys.
func lockSnapshotRepo(ctx context.Context, tx pgx.Tx, workspaceID, repo string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), hashtext($2))`, "snapshot:"+workspaceID, repo)
	return err
}

// releaseCloudSnapshotsTx runs after a project leaves its primary repo. Serialize the last-owner
// check so concurrent removals cannot both see the other project and keep the snapshots.
func releaseCloudSnapshotsTx(ctx context.Context, tx pgx.Tx, workspaceID, oldURL, newURL string) error {
	repo := protocol.NormalizeRepoRemote(oldURL)
	if repo == "" || repo == protocol.NormalizeRepoRemote(newURL) {
		return nil
	}
	if err := lockSnapshotRepo(ctx, tx, workspaceID, repo); err != nil {
		return err
	}
	owners, err := projectIDsForRepo(ctx, tx, workspaceID, repo)
	if err != nil || len(owners) != 0 {
		return err
	}
	// Return exactly the refs removed, including any undispatched deletes from prior builds.
	rows, err := tx.Query(ctx, `DELETE FROM cloud_snapshots WHERE workspace_id = $1 AND repo = $2
		RETURNING service_id, snapshot_ref, pending_deletes`, workspaceID, repo)
	if err != nil {
		return err
	}
	var row CloudSnapshotRow
	var refs []CloudSnapshotDelete
	_, err = pgx.ForEachRow(rows, []any{&row.ServiceID, &row.SnapshotRef, &row.PendingDeletes}, func() error {
		refs = append(refs, snapshotRefs(row)...)
		row = CloudSnapshotRow{}
		return nil
	})
	if err != nil {
		return err
	}
	return queueSnapshotDeletesTx(ctx, tx, workspaceID, refs)
}

// QueueOrphanSnapshotDelete records one provider snapshot owed a delete whose row is already gone
// (a build that finished after its project was deleted).
func (d *DB) QueueOrphanSnapshotDelete(ctx context.Context, workspaceID, serviceID, ref string) error {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil
	}
	// A worker acknowledging a previous obligation must not consume this one.
	_, err := d.pool.Exec(ctx, `INSERT INTO cloud_snapshot_deletes (workspace_id, service_id, ref)
		VALUES ($1, $2, $3) ON CONFLICT (service_id, ref) DO UPDATE SET id = EXCLUDED.id, attempts = 0, last_error = ''`, workspaceID, serviceID, ref)
	return err
}

// canonicalSnapshotRef normalizes a provider snapshot ref: trimmed, lowercased, and with an
// omitted or empty tag treated as ":default" (matching sqlCanonicalSnapshotRef).
func canonicalSnapshotRef(ref string) string {
	s := strings.ToLower(strings.TrimSpace(ref))
	if s == "" {
		return ""
	}
	name, tag, found := strings.Cut(s, ":")
	if !found || tag == "" {
		return strings.TrimSpace(name) + ":default"
	}
	return s
}

// sqlCanonicalSnapshotRef normalizes a provider snapshot ref in SQL: trimmed, lowercased, and
// with an omitted or empty tag treated as ":default" (matching E2B ref normalization).
func sqlCanonicalSnapshotRef(expr string) string {
	return `CASE WHEN strpos(btrim(` + expr + `), ':') > 0 AND split_part(btrim(` + expr + `), ':', 2) <> '' ` +
		`THEN lower(btrim(` + expr + `)) ` +
		`ELSE lower(btrim(split_part(btrim(` + expr + `), ':', 1))) || ':default' END`
}

// CloudSnapshotRefUsage checks all branches before deleting a provider ref. With legacy E2B
// names, different tags share the same template; deleting the template removes every tag.
// Refs are normalized (trimmed, lowercased, implicit ":default" tag) so spelling differences
// never destroy a live snapshot.
func (d *DB) CloudSnapshotRefUsage(ctx context.Context, serviceID, ref string) (owned, shared bool, err error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return false, false, nil
	}
	err = d.pool.QueryRow(ctx, `SELECT
		COALESCE(bool_or(`+sqlCanonicalSnapshotRef("snapshot_ref")+` = `+sqlCanonicalSnapshotRef("$2")+`), false), count(*) > 0
		FROM cloud_snapshots WHERE service_id = $1 AND btrim(snapshot_ref) <> ''
		AND split_part(lower(btrim(snapshot_ref)), ':', 1) = split_part(lower(btrim($2)), ':', 1)`, serviceID, ref).Scan(&owned, &shared)
	return
}

// OrphanSnapshotDelete is a provider snapshot owed a delete after its row was removed.
type OrphanSnapshotDelete struct {
	ID          int64
	WorkspaceID string
	ServiceID   string
	Ref         string
	Attempts    int
	LastError   string
}

// ListOrphanSnapshotDeletes returns refs whose rows are gone (expired, or released with their
// last project) still to delete.
func (d *DB) ListOrphanSnapshotDeletes(ctx context.Context, limit int) ([]OrphanSnapshotDelete, error) {
	rows, err := d.pool.Query(ctx, `SELECT id, workspace_id, service_id, ref, attempts, last_error FROM cloud_snapshot_deletes ORDER BY id LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OrphanSnapshotDelete
	for rows.Next() {
		var o OrphanSnapshotDelete
		if err := rows.Scan(&o.ID, &o.WorkspaceID, &o.ServiceID, &o.Ref, &o.Attempts, &o.LastError); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// ResolveOrphanSnapshotDelete removes a done delete or rotates a failure to the back of the
// queue. The sequence id doubles as a receipt: stale workers cannot clear newer obligations.
func (d *DB) ResolveOrphanSnapshotDelete(ctx context.Context, id int64, done bool, lastErr string) error {
	if done {
		_, err := d.pool.Exec(ctx, `DELETE FROM cloud_snapshot_deletes WHERE id = $1`, id)
		return err
	}
	_, err := d.pool.Exec(ctx, `UPDATE cloud_snapshot_deletes SET id = DEFAULT, attempts = attempts + 1, last_error = $2 WHERE id = $1`, id, lastErr)
	return err
}

// FailStaleCloudSnapshotBuilds marks builds left in building by a dead process as failed
// (keeping the previous snapshot). Returns how many.
func (d *DB) FailStaleCloudSnapshotBuilds(ctx context.Context, olderThan time.Time) (int64, error) {
	rows, err := d.querySnapshots(ctx, `c.status = 'building' AND c.build_started_at < $1`, olderThan.UTC())
	if err != nil {
		return 0, err
	}
	var n int64
	for _, r := range rows {
		// The step that was running fails with the interruption; steps that never ran go (TON-209:
		// a failed build must not show a live step forever).
		steps := make([]protocol.CheckoutStep, 0, len(r.BuildSteps))
		for _, st := range r.BuildSteps {
			switch st.Status {
			case protocol.CheckoutStepPending:
				continue
			case protocol.CheckoutStepRunning:
				st.Status, st.Detail = protocol.CheckoutStepError, "interrupted: the server restarted"
			}
			steps = append(steps, st)
		}
		raw, _ := json.Marshal(steps)
		tag, err := d.pool.Exec(ctx, `UPDATE cloud_snapshots SET status = 'failed', error = 'build interrupted (server restarted)',
			build_finished_at = NOW(), build_sandbox_id = '', build_steps = $2, updated_at = NOW() WHERE id = $1 AND status = 'building'`, r.ID, raw)
		if err != nil {
			return n, err
		}
		n += tag.RowsAffected()
	}
	return n, nil
}

// ProjectIDsForRepo returns the projects of a workspace whose primary repo normalizes to repo.
func (d *DB) ProjectIDsForRepo(ctx context.Context, workspaceID, repo string) ([]string, error) {
	return projectIDsForRepo(ctx, d.pool, workspaceID, repo)
}

func projectIDsForRepo(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, workspaceID, repo string) ([]string, error) {
	rows, err := q.Query(ctx, `SELECT id, repo_url FROM projects WHERE workspace_id = $1 AND repo_url <> ''`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id, url string
		if err := rows.Scan(&id, &url); err != nil {
			return nil, err
		}
		if protocol.NormalizeRepoRemote(url) == repo {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}
