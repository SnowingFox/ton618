package db

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// CloudSnapshotDelete is a provider snapshot still to be deleted.
type CloudSnapshotDelete struct {
	ServiceID string `json:"serviceId"`
	Ref       string `json:"ref"`
	Attempts  int    `json:"attempts"`
	LastError string `json:"lastError,omitempty"`
	// NotBefore: a running build is making it. When that build never ends, it is deleted then.
	NotBefore *time.Time `json:"notBefore,omitempty"`
}

func marshalDeletes(pend []CloudSnapshotDelete) []byte {
	if len(pend) == 0 {
		return []byte("[]")
	}
	b, _ := json.Marshal(pend)
	return b
}

// SetCloudSnapshotPendingDeletes only replaces the list we actually processed. A concurrent
// rebuild may have appended another ref; leave the whole list for the next idempotent pass.
func (d *DB) SetCloudSnapshotPendingDeletes(ctx context.Context, snapshotID string, before, pend []CloudSnapshotDelete) error {
	_, err := d.pool.Exec(ctx, `UPDATE cloud_snapshots SET pending_deletes = $2 WHERE id = $1 AND pending_deletes = $3`, snapshotID, marshalDeletes(pend), marshalDeletes(before))
	return err
}

// NoteCloudSnapshotInMaking writes down a snapshot before its provider is asked to make it, so that it is deleted also when
// this server ends in the middle. FinishCloudSnapshotBuild settles it.
func (d *DB) NoteCloudSnapshotInMaking(ctx context.Context, snapshotID, serviceID, ref string, until time.Time) error {
	until = until.UTC()
	tag, err := d.pool.Exec(ctx, `UPDATE cloud_snapshots SET pending_deletes = pending_deletes || $2::jsonb WHERE id = $1`,
		snapshotID, marshalDeletes([]CloudSnapshotDelete{{ServiceID: serviceID, Ref: ref, NotBefore: &until}}))
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// CloudSnapshotStorage is what a service stores: how many snapshots, with those that are still to be deleted, and their bytes.
// Of the ones to delete only the number is known.
func (d *DB) CloudSnapshotStorage(ctx context.Context, serviceID string) (count int, bytes int64, err error) {
	err = d.pool.QueryRow(ctx, `SELECT COUNT(*) FILTER (WHERE service_id = $1 AND snapshot_ref <> '')
			+ COALESCE(SUM((SELECT COUNT(*) FROM jsonb_array_elements(pending_deletes) p WHERE p->>'serviceId' = $1)), 0)
			+ (SELECT COUNT(*) FROM cloud_snapshot_deletes WHERE service_id = $1),
		COALESCE(SUM(snapshot_bytes) FILTER (WHERE service_id = $1 AND snapshot_ref <> ''), 0) FROM cloud_snapshots`, serviceID).Scan(&count, &bytes)
	return count, bytes, err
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
