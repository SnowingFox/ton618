package db

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ThreadDeletion is what went with a thread.
type ThreadDeletion struct {
	DriveBlobKeys []string
	Crew          []protocol.Thread // archived, because their captain is gone
	Sandboxes     []CloudSandboxRow // with a stored permit: the caller deletes them at the provider
}

// CloudDisksInUse refuses a deletion: these used disks would go too, and the person has not decided about exactly
// this set (TON-362).
type CloudDisksInUse struct{ Disks []CloudDiskUse }

func (e *CloudDisksInUse) Error() string {
	return fmt.Sprintf("%d cloud sandboxes with work would be deleted too", len(e.Disks))
}

// sameDisks compares what would be deleted with what a person confirmed.
func sameDisks(found, confirmed []CloudDiskUse) bool {
	order := func(a, b CloudDiskUse) int { return strings.Compare(a.Ref, b.Ref) }
	a, b := slices.Clone(found), slices.Clone(confirmed)
	slices.SortFunc(a, order)
	slices.SortFunc(b, order)
	return slices.Equal(a, b)
}

// CheckThreadDeletion says early whether DeleteThreadTree would refuse, so a refused deletion stops no turn. Only
// DeleteThreadTree decides.
func (d *DB) CheckThreadDeletion(ctx context.Context, id string, confirmed []CloudDiskUse) error {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `WITH RECURSIVE doomed AS (
			SELECT id FROM threads WHERE id = $1
			UNION SELECT t.id FROM threads t JOIN doomed d ON t.parent_thread_id = d.id OR t.integration_bot_id = d.id)
		SELECT provider_ref, use_count FROM cloud_sandboxes
		WHERE thread_id IN (SELECT id FROM doomed) AND kind = 'thread' AND NOT spare AND state NOT IN ('killed','failed') AND use_count > 0`, id)
	if err != nil {
		return fmt.Errorf("check thread deletion: %w", err)
	}
	found, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (u CloudDiskUse, err error) { return u, r.Scan(&u.Ref, &u.Use) })
	if err != nil {
		return fmt.Errorf("check thread deletion: %w", err)
	}
	if len(found) > 0 && !sameDisks(found, confirmed) {
		return &CloudDisksInUse{Disks: found}
	}
	return nil
}

// lockThreadTree locks a thread and all threads that go with it, level by level: nobody can add one below a locked
// thread, or start a sandbox for it.
func lockThreadTree(ctx context.Context, tx pgx.Tx, id string) ([]string, error) {
	var all []string
	for level := []string{id}; len(level) > 0; {
		rows, err := tx.Query(ctx, `SELECT id FROM threads WHERE id = ANY($1) ORDER BY id FOR UPDATE`, level)
		if err != nil {
			return nil, err
		}
		locked, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return nil, err
		}
		all = append(all, locked...)
		rows, err = tx.Query(ctx, `SELECT id FROM threads WHERE (parent_thread_id = ANY($1) OR integration_bot_id = ANY($1)) AND id <> ALL($2)`, locked, all)
		if err != nil {
			return nil, err
		}
		if level, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return nil, err
		}
	}
	return all, nil
}

// DeleteThreadTree deletes a thread with its side and integration threads, archives a captain's crew, and permits the
// end of their sandboxes, all in one transaction. It is refused with *CloudDisksInUse unless confirmed names exactly
// the used disks that go with it, as they are at this moment.
func (d *DB) DeleteThreadTree(ctx context.Context, id string, confirmed []CloudDiskUse) (out ThreadDeletion, err error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return out, fmt.Errorf("begin delete thread tx: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	tree, err := lockThreadTree(ctx, tx, id)
	if err != nil {
		return out, fmt.Errorf("lock threads before delete: %w", err)
	}
	if len(tree) == 0 {
		return out, ErrNotFound
	}
	ending, err := permitThreadSandboxesTx(ctx, tx, tree, confirmed)
	if err != nil {
		return out, err
	}
	rows, err := tx.Query(ctx, `UPDATE threads SET archived = TRUE, status = 'archived', updated_at = $2
		WHERE captain_id = $1 AND archived = FALSE AND id <> ALL($3) AND EXISTS (SELECT 1 FROM threads c WHERE c.id = $1 AND c.is_captain AND c.workspace_id = threads.workspace_id)
		RETURNING `+threadSelectCols, id, time.Now().UTC(), tree)
	if err != nil {
		return out, fmt.Errorf("archive crew: %w", err)
	}
	if out.Crew, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (protocol.Thread, error) { return scanThread(r) }); err != nil {
		return out, fmt.Errorf("archive crew: %w", err)
	}
	for _, q := range []string{
		`SELECT blob_key FROM drive_entry_versions WHERE captain_id = ANY($1) UNION SELECT blob_key FROM drive_entries WHERE captain_id = ANY($1)`,
		`DELETE FROM uploaded_attachments WHERE thread_id = ANY($1) RETURNING blob_key`,
	} {
		rows, err := tx.Query(ctx, q, tree)
		if err != nil {
			return out, fmt.Errorf("collect blobs of deleted threads: %w", err)
		}
		keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return out, fmt.Errorf("collect blobs of deleted threads: %w", err)
		}
		for _, k := range keys {
			if k = strings.TrimSpace(k); k != "" && !slices.Contains(out.DriveBlobKeys, k) {
				out.DriveBlobKeys = append(out.DriveBlobKeys, k)
			}
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM threads WHERE id = $1`, id); err != nil {
		return out, fmt.Errorf("delete thread: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return out, fmt.Errorf("commit delete thread tx: %w", err)
	}
	for _, sb := range ending {
		r, err := d.GetCloudSandbox(ctx, sb)
		if err != nil {
			continue // the reconciler finishes it: its permit is stored
		}
		out.Sandboxes = append(out.Sandboxes, r)
	}
	return out, nil
}

// permitThreadSandboxesTx locks the sandboxes of locked threads and permits their end. One that is being created has no
// disk yet that anybody knows: it only loses its thread, and ends as soon as its create is over.
func permitThreadSandboxesTx(ctx context.Context, tx pgx.Tx, threads []string, confirmed []CloudDiskUse) (ending []string, err error) {
	rows, err := tx.Query(ctx, `SELECT id, workspace_id, request_id, service_id, state, provider_ref, use_count FROM cloud_sandboxes
		WHERE thread_id = ANY($1) AND kind = 'thread' AND NOT spare AND state NOT IN ('killed','failed') ORDER BY id FOR UPDATE`, threads)
	if err != nil {
		return nil, fmt.Errorf("lock sandboxes of deleted threads: %w", err)
	}
	type box struct {
		id, ws, request, service, state, ref string
		use                                  int64
	}
	boxes, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (b box, err error) {
		return b, r.Scan(&b.id, &b.ws, &b.request, &b.service, &b.state, &b.ref, &b.use)
	})
	if err != nil {
		return nil, fmt.Errorf("lock sandboxes of deleted threads: %w", err)
	}
	var used []CloudDiskUse
	for _, b := range boxes {
		if b.use > 0 {
			used = append(used, CloudDiskUse{Ref: b.ref, Use: b.use})
		}
	}
	if len(used) > 0 && !sameDisks(used, confirmed) {
		return nil, &CloudDisksInUse{Disks: used}
	}
	for _, b := range boxes {
		if b.ref == "" {
			if _, err := tx.Exec(ctx, `UPDATE cloud_sandboxes SET spare = TRUE, state_version = state_version + 1, updated_at = NOW() WHERE id = $1`, b.id); err != nil {
				return nil, fmt.Errorf("release a sandbox of a deleted thread: %w", cloudGuardError(err))
			}
			continue
		}
		permit := CloudPermitUnused
		if b.use > 0 {
			permit = CloudPermitPerson
		}
		if _, err := tx.Exec(ctx, `UPDATE cloud_sandboxes SET state = 'killing', end_permit = $2, end_permit_ref = provider_ref, end_permit_use = use_count,
				end_reason = $3, spare = TRUE, busy_holder = '', state_version = state_version + 1, updated_at = NOW() WHERE id = $1`,
			b.id, string(permit), protocol.CloudEndThreadDeleted); err != nil {
			return nil, fmt.Errorf("permit the end of a sandbox of a deleted thread: %w", cloudGuardError(err))
		}
		if err := insertCloudEvent(ctx, tx, CloudEventRow{SandboxID: b.id, WorkspaceID: b.ws, Type: protocol.CloudEventKilling, FromState: b.state, ToState: string(protocol.CloudSandboxKilling),
			Reason: protocol.CloudEndThreadDeleted, ActorKind: protocol.CloudActorUser, RequestID: b.request, ServiceID: b.service, Data: map[string]any{"permit": string(permit)}}); err != nil {
			return nil, err
		}
		ending = append(ending, b.id)
	}
	return ending, nil
}
