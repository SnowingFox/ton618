package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	WorkspaceID         string // its own service: only it runs there ("" = everybody)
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
	circuit_open_until, created_at, updated_at, workspace_id`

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
		&s.ConsecutiveFailures, &s.CircuitOpenUntil, &s.CreatedAt, &s.UpdatedAt, &s.WorkspaceID); err != nil {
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
	return d.listCloudServices(ctx, d.pool)
}

func (d *DB) listCloudServices(ctx context.Context, q rowQuerier) ([]CloudServiceRow, error) {
	rows, err := q.Query(ctx, `SELECT `+cloudServiceCols+` FROM cloud_services ORDER BY priority, lower(name), id`)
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
	return d.SaveCloudService(ctx, s, keepKey, nil)
}

// SaveCloudService is UpsertCloudService after check has allowed it. check gets all services as they are now, and no
// other service is saved between it and the write, on any server (TON-444). It must not use the database.
func (d *DB) SaveCloudService(ctx context.Context, s CloudServiceRow, keepKey bool, check func(all []CloudServiceRow) error) (CloudServiceRow, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return CloudServiceRow{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('ton618:cloud_services'))`); err != nil {
		return CloudServiceRow{}, fmt.Errorf("lock cloud services: %w", err)
	}
	if check != nil {
		all, err := d.listCloudServices(ctx, tx)
		if err != nil {
			return CloudServiceRow{}, err
		}
		if err := check(all); err != nil {
			return CloudServiceRow{}, err
		}
	}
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
	_, err = tx.Exec(ctx, `
		INSERT INTO cloud_services (id, name, provider, enabled, priority, max_running, source, config,
			api_key, api_key_enc, api_key_hint, sizes, workspace_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $14)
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
		plain, enc, hint, sizes, updateKey, s.WorkspaceID)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return CloudServiceRow{}, fmt.Errorf("a %s service named %q already exists: %w", s.Provider, s.Name, ErrConflict)
		}
		return CloudServiceRow{}, fmt.Errorf("upsert cloud service: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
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
		WHERE state IN ('requested','creating','running','pausing','resuming') AND service_id <> '' GROUP BY service_id`)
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
