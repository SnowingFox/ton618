package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ErrConflict is returned when a write races a concurrent one (unique index, stale version).
var ErrConflict = errors.New("conflicting concurrent update")

// ProjectRepoInfo is the machines-round view of a project: its repository URL and environment.
type ProjectRepoInfo struct {
	ProjectID     string
	WorkspaceID   string
	TargetID      string
	Name          string
	Cwd           string
	DefaultBranch string
	RepoURL       string
	EnvironmentID string
}

// GetProjectRepoInfo reads a project's repo URL, default branch and environment id.
func (d *DB) GetProjectRepoInfo(ctx context.Context, projectID string) (ProjectRepoInfo, error) {
	var p ProjectRepoInfo
	err := d.pool.QueryRow(ctx, `
		SELECT id, workspace_id, COALESCE(target_id, ''), name, cwd, default_branch, repo_url, environment_id
		FROM projects WHERE id = $1
	`, projectID).Scan(&p.ProjectID, &p.WorkspaceID, &p.TargetID, &p.Name, &p.Cwd, &p.DefaultBranch, &p.RepoURL, &p.EnvironmentID)
	if err != nil {
		return ProjectRepoInfo{}, mapNotFound(err)
	}
	return p, nil
}

// SetProjectRepoURL records the repository URL a project was created from or discovered at.
// When the repository changes, the old one's cloud snapshots are released if no other project
// of the workspace still uses it (TON-212).
func (d *DB) SetProjectRepoURL(ctx context.Context, projectID, repoURL string) error {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("set project repo url: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var workspaceID, old string
	if err := tx.QueryRow(ctx, `SELECT workspace_id, repo_url FROM projects WHERE id = $1 FOR UPDATE`, projectID).Scan(&workspaceID, &old); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return fmt.Errorf("set project repo url: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE projects SET repo_url = $2 WHERE id = $1`, projectID, strings.TrimSpace(repoURL)); err != nil {
		return fmt.Errorf("set project repo url: %w", err)
	}
	if repoChanged(old, repoURL) {
		if _, err := releaseCloudSnapshotsTx(ctx, tx, workspaceID, old); err != nil {
			return fmt.Errorf("set project repo url: release cloud snapshots: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("set project repo url: %w", err)
	}
	return nil
}

// repoChanged reports whether a project's repository moved to another one (spelling changes of
// the same remote, such as ssh vs https, don't count).
func repoChanged(old, next string) bool {
	o := protocol.NormalizeRepoRemote(old)
	return o != "" && o != protocol.NormalizeRepoRemote(next)
}

const environmentCols = `e.id, e.workspace_id, COALESCE(e.project_id, ''), e.name, e.current_version,
	e.prebuild_enabled, e.source, v.spec, e.created_at, e.updated_at`

func scanEnvironment(row pgx.Row) (machines.Environment, error) {
	var e machines.Environment
	var rawSpec []byte
	if err := row.Scan(&e.ID, &e.WorkspaceID, &e.ProjectID, &e.Name, &e.CurrentVersion,
		&e.PrebuildEnabled, &e.Source, &rawSpec, &e.CreatedAt, &e.UpdatedAt); err != nil {
		return machines.Environment{}, mapNotFound(err)
	}
	if err := json.Unmarshal(rawSpec, &e.Spec); err != nil {
		return machines.Environment{}, fmt.Errorf("decode environment spec: %w", err)
	}
	e.CreatedAt, e.UpdatedAt = e.CreatedAt.UTC(), e.UpdatedAt.UTC()
	return e, nil
}

// CreateEnvironment inserts an environment with version 1 = spec and links it to its project.
// A concurrent create for the same project returns ErrConflict (the caller re-reads).
func (d *DB) CreateEnvironment(ctx context.Context, env machines.Environment, author, note string) (machines.Environment, error) {
	if env.ID == "" {
		env.ID = uuid.NewString()
	}
	if env.WorkspaceID == "" {
		env.WorkspaceID = DefaultWorkspaceID
	}
	if env.Source == "" {
		env.Source = machines.EnvironmentSourceApp
	}
	specJSON, err := json.Marshal(env.Spec)
	if err != nil {
		return machines.Environment{}, fmt.Errorf("marshal environment spec: %w", err)
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return machines.Environment{}, fmt.Errorf("begin create environment: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	now := time.Now().UTC()
	if _, err := tx.Exec(ctx, `
		INSERT INTO environments (id, workspace_id, project_id, name, current_version, prebuild_enabled, source, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 1, $5, $6, $7, $7)
	`, env.ID, env.WorkspaceID, nullableString(env.ProjectID), env.Name, env.Spec.Prebuild.Enabled, env.Source, now); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return machines.Environment{}, ErrConflict
		}
		return machines.Environment{}, fmt.Errorf("insert environment: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO environment_versions (environment_id, version, spec, author, note, created_at)
		VALUES ($1, 1, $2, $3, $4, $5)
	`, env.ID, specJSON, author, note, now); err != nil {
		return machines.Environment{}, fmt.Errorf("insert environment version: %w", err)
	}
	if env.ProjectID != "" {
		if _, err := tx.Exec(ctx, `UPDATE projects SET environment_id = $2 WHERE id = $1`, env.ProjectID, env.ID); err != nil {
			return machines.Environment{}, fmt.Errorf("link project environment: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return machines.Environment{}, fmt.Errorf("commit create environment: %w", err)
	}
	return d.GetEnvironment(ctx, env.ID)
}

// GetEnvironment returns an environment with the spec of its current version.
func (d *DB) GetEnvironment(ctx context.Context, id string) (machines.Environment, error) {
	return scanEnvironment(d.pool.QueryRow(ctx, `
		SELECT `+environmentCols+`
		FROM environments e
		JOIN environment_versions v ON v.environment_id = e.id AND v.version = e.current_version
		WHERE e.id = $1
	`, id))
}

// GetEnvironmentByProject returns the environment of a project.
func (d *DB) GetEnvironmentByProject(ctx context.Context, projectID string) (machines.Environment, error) {
	return scanEnvironment(d.pool.QueryRow(ctx, `
		SELECT `+environmentCols+`
		FROM environments e
		JOIN environment_versions v ON v.environment_id = e.id AND v.version = e.current_version
		WHERE e.project_id = $1
	`, projectID))
}

// ListPrebuildEnabledEnvironments returns every environment with prebuilds turned on.
func (d *DB) ListPrebuildEnabledEnvironments(ctx context.Context) ([]machines.Environment, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT `+environmentCols+`
		FROM environments e
		JOIN environment_versions v ON v.environment_id = e.id AND v.version = e.current_version
		WHERE e.prebuild_enabled
		ORDER BY e.created_at ASC, e.id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list prebuild environments: %w", err)
	}
	defer rows.Close()
	out := []machines.Environment{}
	for rows.Next() {
		e, err := scanEnvironment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// AddEnvironmentVersion saves spec as version expectedVersion+1 and makes it current. It
// fails with ErrConflict when another save landed first (current_version moved).
func (d *DB) AddEnvironmentVersion(ctx context.Context, envID string, expectedVersion int, spec machines.EnvironmentSpec, source, author, note string) (machines.Environment, error) {
	specJSON, err := json.Marshal(spec)
	if err != nil {
		return machines.Environment{}, fmt.Errorf("marshal environment spec: %w", err)
	}
	if source == "" {
		source = machines.EnvironmentSourceApp
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return machines.Environment{}, fmt.Errorf("begin environment version: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	now := time.Now().UTC()
	next := expectedVersion + 1
	ct, err := tx.Exec(ctx, `
		UPDATE environments SET current_version = $3, prebuild_enabled = $4, source = $5, updated_at = $6
		WHERE id = $1 AND current_version = $2
	`, envID, expectedVersion, next, spec.Prebuild.Enabled, source, now)
	if err != nil {
		return machines.Environment{}, fmt.Errorf("bump environment version: %w", err)
	}
	if ct.RowsAffected() == 0 {
		if _, gerr := d.GetEnvironment(ctx, envID); errors.Is(gerr, ErrNotFound) {
			return machines.Environment{}, ErrNotFound
		}
		return machines.Environment{}, ErrConflict
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO environment_versions (environment_id, version, spec, author, note, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, envID, next, specJSON, author, note, now); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return machines.Environment{}, ErrConflict
		}
		return machines.Environment{}, fmt.Errorf("insert environment version: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return machines.Environment{}, fmt.Errorf("commit environment version: %w", err)
	}
	return d.GetEnvironment(ctx, envID)
}

// ListEnvironmentVersions returns an environment's versions, newest first.
func (d *DB) ListEnvironmentVersions(ctx context.Context, envID string) ([]machines.EnvironmentVersion, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT environment_id, version, spec, author, note, created_at
		FROM environment_versions WHERE environment_id = $1 ORDER BY version DESC
	`, envID)
	if err != nil {
		return nil, fmt.Errorf("list environment versions: %w", err)
	}
	defer rows.Close()
	out := []machines.EnvironmentVersion{}
	for rows.Next() {
		v, err := scanEnvironmentVersion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// GetEnvironmentVersion returns one version of an environment.
func (d *DB) GetEnvironmentVersion(ctx context.Context, envID string, version int) (machines.EnvironmentVersion, error) {
	return scanEnvironmentVersion(d.pool.QueryRow(ctx, `
		SELECT environment_id, version, spec, author, note, created_at
		FROM environment_versions WHERE environment_id = $1 AND version = $2
	`, envID, version))
}

func scanEnvironmentVersion(row pgx.Row) (machines.EnvironmentVersion, error) {
	var v machines.EnvironmentVersion
	var rawSpec []byte
	if err := row.Scan(&v.EnvironmentID, &v.Version, &rawSpec, &v.Author, &v.Note, &v.CreatedAt); err != nil {
		return machines.EnvironmentVersion{}, mapNotFound(err)
	}
	if err := json.Unmarshal(rawSpec, &v.Spec); err != nil {
		return machines.EnvironmentVersion{}, fmt.Errorf("decode environment spec: %w", err)
	}
	v.CreatedAt = v.CreatedAt.UTC()
	return v, nil
}

// --- Prebuilds ---------------------------------------------------------------

const prebuildCols = `id, environment_id, env_version, build_key, provider, size_tier, status, is_current,
	native_ref, inputs, log, error, trigger, duration_ms, started_at, completed_at, created_at`

// prebuildColsNoLog selects everything but the (up to 256 KB) log.
const prebuildColsNoLog = `id, environment_id, env_version, build_key, provider, size_tier, status, is_current,
	native_ref, inputs, '' AS log, error, trigger, duration_ms, started_at, completed_at, created_at`

func scanPrebuild(row pgx.Row) (machines.Prebuild, error) {
	var p machines.Prebuild
	var provider, status string
	var rawInputs []byte
	if err := row.Scan(&p.ID, &p.EnvironmentID, &p.EnvVersion, &p.BuildKey, &provider, &p.SizeTier, &status, &p.IsCurrent,
		&p.NativeRef, &rawInputs, &p.Log, &p.Error, &p.Trigger, &p.DurationMS, &p.StartedAt, &p.CompletedAt, &p.CreatedAt); err != nil {
		return machines.Prebuild{}, mapNotFound(err)
	}
	p.Provider = machines.ProviderID(provider)
	p.Status = machines.PrebuildStatus(status)
	if len(rawInputs) > 0 {
		if err := json.Unmarshal(rawInputs, &p.Inputs); err != nil {
			return machines.Prebuild{}, fmt.Errorf("decode prebuild inputs: %w", err)
		}
	}
	p.CreatedAt = p.CreatedAt.UTC()
	if p.StartedAt != nil {
		t := p.StartedAt.UTC()
		p.StartedAt = &t
	}
	if p.CompletedAt != nil {
		t := p.CompletedAt.UTC()
		p.CompletedAt = &t
	}
	return p, nil
}

// InsertPrebuild records a queued prebuild.
func (d *DB) InsertPrebuild(ctx context.Context, p machines.Prebuild) (machines.Prebuild, error) {
	if p.ID == "" {
		p.ID = uuid.NewString()
	}
	if p.Status == "" {
		p.Status = machines.PrebuildQueued
	}
	if p.Trigger == "" {
		p.Trigger = machines.PrebuildTriggerManual
	}
	inputsJSON, err := json.Marshal(p.Inputs)
	if err != nil {
		return machines.Prebuild{}, fmt.Errorf("marshal prebuild inputs: %w", err)
	}
	return scanPrebuild(d.pool.QueryRow(ctx, `
		INSERT INTO prebuilds (id, environment_id, env_version, build_key, provider, size_tier, status, is_current,
			native_ref, inputs, log, error, trigger, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, FALSE, $8, $9, $10, $11, $12, $13)
		RETURNING `+prebuildCols,
		p.ID, p.EnvironmentID, p.EnvVersion, p.BuildKey, string(p.Provider), p.SizeTier, string(p.Status),
		p.NativeRef, inputsJSON, p.Log, p.Error, p.Trigger, time.Now().UTC()))
}

// GetPrebuild returns one prebuild including its log.
func (d *DB) GetPrebuild(ctx context.Context, id string) (machines.Prebuild, error) {
	return scanPrebuild(d.pool.QueryRow(ctx, `SELECT `+prebuildCols+` FROM prebuilds WHERE id = $1`, id))
}

// ListPrebuilds returns an environment's prebuilds, newest first, without logs.
func (d *DB) ListPrebuilds(ctx context.Context, envID string, limit int) ([]machines.Prebuild, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := d.pool.Query(ctx, `
		SELECT `+prebuildColsNoLog+` FROM prebuilds WHERE environment_id = $1
		ORDER BY created_at DESC, id DESC LIMIT $2
	`, envID, limit)
	if err != nil {
		return nil, fmt.Errorf("list prebuilds: %w", err)
	}
	defer rows.Close()
	out := []machines.Prebuild{}
	for rows.Next() {
		p, err := scanPrebuild(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ListCurrentPrebuilds returns an environment's current (serving) prebuilds.
func (d *DB) ListCurrentPrebuilds(ctx context.Context, envID string) ([]machines.Prebuild, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT `+prebuildColsNoLog+` FROM prebuilds WHERE environment_id = $1 AND is_current
		ORDER BY provider, size_tier
	`, envID)
	if err != nil {
		return nil, fmt.Errorf("list current prebuilds: %w", err)
	}
	defer rows.Close()
	out := []machines.Prebuild{}
	for rows.Next() {
		p, err := scanPrebuild(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// FindActivePrebuild returns a prebuild with buildKey that makes a new build of the same
// inputs pointless: the current ready one, a queued/building one of the same lane, and for the
// test lane also a finished test build. ErrNotFound when there is none.
func (d *DB) FindActivePrebuild(ctx context.Context, envID, buildKey string, test bool) (machines.Prebuild, error) {
	return scanPrebuild(d.pool.QueryRow(ctx, `
		SELECT `+prebuildColsNoLog+` FROM prebuilds
		WHERE environment_id = $1 AND build_key = $2 AND (
			(status IN ('queued', 'building') AND COALESCE((inputs->>'test')::boolean, FALSE) = $3)
			OR (status = 'ready' AND is_current)
			OR ($3 AND status = 'test'))
		ORDER BY created_at DESC LIMIT 1
	`, envID, buildKey, test))
}

// MarkPrebuildBuilding moves a queued prebuild to building.
func (d *DB) MarkPrebuildBuilding(ctx context.Context, id string) error {
	ct, err := d.pool.Exec(ctx, `
		UPDATE prebuilds SET status = 'building', started_at = $2 WHERE id = $1 AND status = 'queued'
	`, id, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("mark prebuild building: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrConflict
	}
	return nil
}

// FinishPrebuild ends a build. On success with activate, the prebuild becomes the current one
// for its (environment, provider, size tier) and the previous current is superseded, in one
// transaction. A failure (or a test-lane build) never touches the current prebuild.
func (d *DB) FinishPrebuild(ctx context.Context, id string, status machines.PrebuildStatus, nativeRef, logText, errMsg string, durationMS int64, activate bool) (machines.Prebuild, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return machines.Prebuild{}, fmt.Errorf("begin finish prebuild: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var envID, provider, tier string
	if err := tx.QueryRow(ctx, `SELECT environment_id, provider, size_tier FROM prebuilds WHERE id = $1 FOR UPDATE`, id).
		Scan(&envID, &provider, &tier); err != nil {
		return machines.Prebuild{}, mapNotFound(err)
	}
	now := time.Now().UTC()
	if activate && status == machines.PrebuildReady {
		if _, err := tx.Exec(ctx, `
			UPDATE prebuilds SET is_current = FALSE, status = 'superseded'
			WHERE environment_id = $1 AND provider = $2 AND size_tier = $3 AND is_current AND id <> $4
		`, envID, provider, tier, id); err != nil {
			return machines.Prebuild{}, fmt.Errorf("supersede prebuild: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE prebuilds SET status = $2, native_ref = $3, log = $4, error = $5, duration_ms = $6,
			completed_at = $7, is_current = $8, started_at = COALESCE(started_at, $7)
		WHERE id = $1
	`, id, string(status), nativeRef, logText, errMsg, durationMS, now, activate && status == machines.PrebuildReady); err != nil {
		return machines.Prebuild{}, fmt.Errorf("finish prebuild: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return machines.Prebuild{}, fmt.Errorf("commit finish prebuild: %w", err)
	}
	return d.GetPrebuild(ctx, id)
}

// UpdatePrebuildLog stores the running log of a build.
func (d *DB) UpdatePrebuildLog(ctx context.Context, id, logText string) error {
	if _, err := d.pool.Exec(ctx, `UPDATE prebuilds SET log = $2 WHERE id = $1`, id, logText); err != nil {
		return fmt.Errorf("update prebuild log: %w", err)
	}
	return nil
}

// ListPrunablePrebuilds returns prebuilds whose snapshot no longer serves machines
// (superseded, test lane, or failed with a ref) but still holds a native snapshot.
func (d *DB) ListPrunablePrebuilds(ctx context.Context, envID string) ([]machines.Prebuild, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT `+prebuildColsNoLog+` FROM prebuilds
		WHERE environment_id = $1 AND NOT is_current AND native_ref <> ''
			AND status IN ('superseded', 'test', 'failed')
		ORDER BY created_at ASC
	`, envID)
	if err != nil {
		return nil, fmt.Errorf("list prunable prebuilds: %w", err)
	}
	defer rows.Close()
	out := []machines.Prebuild{}
	for rows.Next() {
		p, err := scanPrebuild(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ClearPrebuildNativeRef forgets a deleted snapshot.
func (d *DB) ClearPrebuildNativeRef(ctx context.Context, id string) error {
	if _, err := d.pool.Exec(ctx, `UPDATE prebuilds SET native_ref = '' WHERE id = $1 AND NOT is_current`, id); err != nil {
		return fmt.Errorf("clear prebuild native ref: %w", err)
	}
	return nil
}

// FailStalePrebuilds marks queued/building prebuilds left by a previous server process failed.
func (d *DB) FailStalePrebuilds(ctx context.Context, reason string) (int64, error) {
	ct, err := d.pool.Exec(ctx, `
		UPDATE prebuilds SET status = 'failed', error = $1, completed_at = $2
		WHERE status IN ('queued', 'building')
	`, reason, time.Now().UTC())
	if err != nil {
		return 0, fmt.Errorf("fail stale prebuilds: %w", err)
	}
	return ct.RowsAffected(), nil
}
