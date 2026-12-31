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
	Threads       []string          // it and every thread that went with it: their turns have to stop
	Crew          []protocol.Thread // archived, because their captain is gone
	CrewSides     []string          // side threads of that crew: they stay, and their turns have to stop too
	CrewSandboxes []CloudDiskUse    // those that ran then, with the use they had: they end when nobody used them since
	Connectors    []string          // chat connections that went with a captain: their runners have to stop
	Sandboxes     []CloudSandboxRow // with a stored permit: the caller deletes them at the provider
}

// CloudDisksInUse refuses a deletion: these used disks would go too, and the person has not decided about exactly
// this set (TON-362).
type CloudDisksInUse struct{ Disks []CloudDiskUse }

func (e *CloudDisksInUse) Error() string {
	return fmt.Sprintf("%d cloud sandboxes with work would be deleted too", len(e.Disks))
}

// coversDisks reports whether a person confirmed exactly the disks that would be deleted.
func coversDisks(confirmed, found []CloudDiskUse) bool {
	order := func(a, b CloudDiskUse) int { return strings.Compare(a.ID, b.ID) }
	a, b := slices.Clone(confirmed), slices.Clone(found)
	slices.SortFunc(a, order)
	slices.SortFunc(b, order)
	return slices.EqualFunc(a, b, CloudDiskUse.Covers)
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

// threadsDeletedWith selects thread $1 and every thread that goes with it.
const threadsDeletedWith = `WITH RECURSIVE tree AS (SELECT id FROM threads WHERE id = $1
	UNION SELECT t.id FROM threads t JOIN tree ON t.parent_thread_id = tree.id OR t.integration_bot_id = tree.id)
	SELECT id FROM tree`

// lockWorkOf locks the plans, issues and steps that a deletion changes or that name its threads. Whoever changes one of them
// locks it before its thread (keep_thread_usage), so a deletion does that too: the other way round, both would wait for each
// other. threads and issues select ids for $1.
func lockWorkOf(ctx context.Context, tx pgx.Tx, id, threads, issues string, more ...any) error {
	steps := `SELECT s.id FROM flow_steps s WHERE s.thread_id IN (` + threads + `) OR s.issue_id IN (` + issues + `)`
	for _, q := range []string{
		`SELECT 1 FROM flows WHERE captain_id IN (` + threads + `) OR request_thread_id IN (` + threads + `) OR id IN (SELECT flow_id FROM flow_steps WHERE id IN (` + steps + `)) ORDER BY id FOR NO KEY UPDATE`,
		`SELECT 1 FROM issues WHERE id IN (` + issues + `) ORDER BY id FOR NO KEY UPDATE`,
		`SELECT 1 FROM flow_steps WHERE id IN (` + steps + `) ORDER BY id FOR NO KEY UPDATE`,
	} {
		if _, err := tx.Exec(ctx, q, append([]any{id}, more...)...); err != nil {
			return fmt.Errorf("lock the work of deleted threads: %w", err)
		}
	}
	return nil
}

// ThreadsDeletedWith is a thread and every thread that DeleteThreadTree deletes with it.
func (d *DB) ThreadsDeletedWith(ctx context.Context, id string) ([]string, error) {
	rows, err := d.pool.Query(ctx, threadsDeletedWith+` ORDER BY id`, id)
	if err != nil {
		return nil, fmt.Errorf("threads that go with a thread: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("threads that go with a thread: %w", err)
	}
	return ids, nil
}

// DeleteThreadTree deletes a thread with its side and integration threads, archives a captain's crew, and permits the
// end of their sandboxes, all in one transaction. It is refused with *SharedWorkUnsavedError while work is only on a
// disk that other threads share with it, and with *CloudDisksInUse unless confirmed names exactly
// the used disks that go with it, as they are at this moment. proofs: the saves of shared disks made for this deletion.
func (d *DB) DeleteThreadTree(ctx context.Context, id string, confirmed []CloudDiskUse, proofs ...CloudSaveProof) (out ThreadDeletion, err error) {
	return d.deleteThreadTree(ctx, id, nil, confirmed, proofs...)
}

// treeGuard has a say in a deletion: issue is locked with the work of the threads, locked runs once they are locked too. An
// error refuses it.
type treeGuard struct {
	issue  string
	locked func(tx pgx.Tx, tree []string) error
}

// deleteThreadTree is DeleteThreadTree with a guard, if there is one.
func (d *DB) deleteThreadTree(ctx context.Context, id string, guard *treeGuard, confirmed []CloudDiskUse, proofs ...CloudSaveProof) (out ThreadDeletion, err error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return out, fmt.Errorf("begin delete thread tx: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	issue := ""
	if guard != nil {
		issue = guard.issue
	}
	if err := lockWorkOf(ctx, tx, id, threadsDeletedWith,
		`SELECT i.id FROM issues i WHERE i.id = $2 OR i.assigned_thread_id IN (`+threadsDeletedWith+`) OR i.captain_id IN (`+threadsDeletedWith+`)`, issue); err != nil {
		return out, err
	}
	if issue != "" { // Its assignee goes back, and a trigger needs the parent of a changed issue: before the threads, as here.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM issues WHERE id = (SELECT parent_issue_id FROM issues WHERE id = $1) FOR SHARE`, issue); err != nil {
			return out, fmt.Errorf("lock the parent of an issue: %w", err)
		}
	}
	tree, err := lockThreadTree(ctx, tx, id)
	if err != nil {
		return out, fmt.Errorf("lock threads before delete: %w", err)
	}
	if len(tree) == 0 {
		return out, ErrNotFound
	}
	if guard != nil {
		if err := guard.locked(tx, tree); err != nil {
			return out, err
		}
	}
	out.Threads = tree
	// The Drive of a captain goes with it, and with it the place for files of its crew.
	if err := refuseUnsavedSharedWorkTx(ctx, tx, `t.captain_id = $1`, id, proofs); err != nil {
		return out, err
	}
	ending, err := d.permitThreadSandboxesTx(ctx, tx, tree, confirmed, proofs)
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
	crew := make([]string, len(out.Crew))
	for i, c := range out.Crew {
		crew[i] = c.ID
	}
	if rows, err = tx.Query(ctx, `SELECT id FROM threads WHERE parent_thread_id = ANY($1)`, crew); err != nil {
		return out, fmt.Errorf("list side threads of the crew: %w", err)
	}
	if out.CrewSides, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
		return out, fmt.Errorf("list side threads of the crew: %w", err)
	}
	if rows, err = tx.Query(ctx, `SELECT s.id, s.use_count FROM cloud_sandboxes s WHERE s.state = 'running' AND s.kind = 'thread' AND NOT s.spare
		AND (s.thread_id = ANY($1) OR EXISTS (SELECT 1 FROM cloud_sandbox_members m WHERE m.sandbox_id = s.id AND m.thread_id = ANY($1) AND m.left_at IS NULL))`, crew); err != nil {
		return out, fmt.Errorf("list sandboxes of the crew: %w", err)
	}
	if out.CrewSandboxes, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (u CloudDiskUse, err error) { return u, r.Scan(&u.ID, &u.Use) }); err != nil {
		return out, fmt.Errorf("list sandboxes of the crew: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM turns_to_continue WHERE thread_id = ANY($1)`, crew); err != nil {
		return out, fmt.Errorf("let no crew go on after a restart: %w", err)
	}
	if rows, err = tx.Query(ctx, `SELECT id FROM connectors WHERE bot_id = ANY($1)`, tree); err != nil {
		return out, fmt.Errorf("list connectors of deleted threads: %w", err)
	}
	if out.Connectors, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
		return out, fmt.Errorf("list connectors of deleted threads: %w", err)
	}
	for _, q := range []string{
		`SELECT blob_key FROM drive_entry_versions WHERE captain_id = ANY($1) UNION SELECT blob_key FROM drive_entries WHERE captain_id = ANY($1)`,
		`DELETE FROM uploaded_attachments WHERE thread_id = ANY($1) RETURNING blob_key`,
		`SELECT copy_key FROM agent_sessions WHERE thread_id = ANY($1) AND copy_key <> ''`,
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
// disk yet that anybody knows: it only loses its thread, and ends as soon as its create is over. A shared one stays for the
// others, and as long as work of others is only there.
func (d *DB) permitThreadSandboxesTx(ctx context.Context, tx pgx.Tx, threads []string, confirmed []CloudDiskUse, proofs []CloudSaveProof) (ending []string, err error) {
	rows, err := tx.Query(ctx, `SELECT s.id, s.use_count, `+cloudSaveFailure+`, s.provider_ref = '' FROM cloud_sandboxes s
		WHERE (thread_id = ANY($1) OR EXISTS (SELECT 1 FROM cloud_sandbox_members m WHERE m.sandbox_id = s.id AND m.thread_id = ANY($1)))
			AND kind = 'thread' AND NOT spare AND state NOT IN ('killed','failed') ORDER BY id FOR UPDATE OF s`, threads)
	if err != nil {
		return nil, fmt.Errorf("lock sandboxes of deleted threads: %w", err)
	}
	type box struct {
		CloudDiskUse
		creating bool
	}
	boxes, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (b box, err error) {
		return b, r.Scan(&b.ID, &b.Use, &b.Failure, &b.creating)
	})
	if err != nil {
		return nil, fmt.Errorf("lock sandboxes of deleted threads: %w", err)
	}
	var used []CloudDiskUse
	ends := boxes[:0]
	for _, b := range boxes {
		unsaved, err := unsavedSharedWorkTx(ctx, tx, b.ID, proofs)
		if err != nil {
			return nil, err
		}
		keep, err := deleteCloudMembersTx(ctx, tx, b.ID, threads, proofs)
		if err != nil {
			return nil, fmt.Errorf("take deleted threads out of a sandbox: %w", err)
		}
		if keep {
			if unsaved != nil {
				return nil, unsaved
			}
			continue
		}
		ends = append(ends, b)
		if b.Use > 0 {
			used = append(used, b.CloudDiskUse)
		}
	}
	if !coversDisks(confirmed, used) {
		return nil, &CloudDisksInUse{Disks: used}
	}
	for _, b := range ends {
		if b.creating {
			spare := true
			if err := d.transitionCloudSandboxTx(ctx, tx, b.ID, -1, "", CloudSandboxPatch{Spare: &spare}, nil, nil); err != nil {
				return nil, fmt.Errorf("release a sandbox of a deleted thread: %w", err)
			}
			continue
		}
		permit, reason := CloudPermitUnused, protocol.CloudEndThreadDeleted
		if b.Use > 0 {
			permit = CloudPermitPerson
		}
		if err := d.transitionCloudSandboxTx(ctx, tx, b.ID, -1, protocol.CloudSandboxKilling, CloudSandboxPatch{EndReason: &reason, EndHolds: true},
			&CloudEventRow{Type: protocol.CloudEventKilling, Reason: reason, ActorKind: protocol.CloudActorUser, Data: map[string]any{"permit": string(permit)}},
			storePermit(b.ID, permit, b.CloudDiskUse)); err != nil {
			return nil, fmt.Errorf("permit the end of a sandbox of a deleted thread: %w", err)
		}
		ending = append(ending, b.ID)
	}
	return ending, nil
}
