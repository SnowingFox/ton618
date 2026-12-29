package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// CloudWorkBinding is where the work of a thread on a shared disk belongs (TON-430). It is written once and kept as long as
// the work is not proven saved, also when the thread leaves and comes back: a save never goes anywhere else.
type CloudWorkBinding struct {
	ProjectID, Repo, Branch, GitPerson string
}

// Known: a save may use it.
func (b CloudWorkBinding) Known() bool {
	return b.ProjectID != "" && b.Repo != "" && b.Branch != "" && b.GitPerson != ""
}

// BindCloudWork notes where the work of a member belongs, when nothing is noted yet. It returns what holds. ErrNotFound: the
// thread is no member that works there now.
func (d *DB) BindCloudWork(ctx context.Context, sandboxID, threadID string, b CloudWorkBinding) (now CloudWorkBinding, err error) {
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT project_id, repo, branch, git_person FROM cloud_sandbox_members
			WHERE sandbox_id = $1 AND thread_id = $2 AND left_at IS NULL FOR UPDATE`, sandboxID, threadID).Scan(&now.ProjectID, &now.Repo, &now.Branch, &now.GitPerson)
		if err != nil || now != (CloudWorkBinding{}) || !b.Known() {
			return mapNotFound(err)
		}
		now = b
		_, err = tx.Exec(ctx, `UPDATE cloud_sandbox_members SET project_id = $3, repo = $4, branch = $5, git_person = $6 WHERE sandbox_id = $1 AND thread_id = $2`,
			sandboxID, threadID, b.ProjectID, b.Repo, b.Branch, b.GitPerson)
		return err
	})
	if err != nil {
		return CloudWorkBinding{}, fmt.Errorf("bind the work of a cloud thread: %w", err)
	}
	return now, nil
}

// MoveCloudWork notes the new branch of a member's work, when it was noted for from in the same project and repository. What stays on
// from still counts as unsaved while the remote doesn't have it.
func (d *DB) MoveCloudWork(ctx context.Context, sandboxID, threadID string, to CloudWorkBinding, from string) error {
	if to.Branch == "" || from == "" {
		return nil
	}
	if _, err := d.pool.Exec(ctx, `UPDATE cloud_sandbox_members SET branch = $5 WHERE sandbox_id = $1 AND thread_id = $2 AND left_at IS NULL AND project_id = $3 AND repo = $4 AND branch = $6`,
		sandboxID, threadID, to.ProjectID, to.Repo, to.Branch, from); err != nil {
		return fmt.Errorf("move the work of a cloud thread: %w", err)
	}
	return nil
}

// CloudWorkBindingOf is what BindCloudWork noted, also for a thread that left. ok is false when its work may not be saved for
// it: it is no member, or it was deleted.
func (d *DB) CloudWorkBindingOf(ctx context.Context, sandboxID, threadID string) (b CloudWorkBinding, ok bool, err error) {
	err = d.pool.QueryRow(ctx, `SELECT project_id, repo, branch, git_person FROM cloud_sandbox_members
		WHERE sandbox_id = $1 AND thread_id = $2 AND deleted_at IS NULL`, sandboxID, threadID).Scan(&b.ProjectID, &b.Repo, &b.Branch, &b.GitPerson)
	if errors.Is(err, pgx.ErrNoRows) {
		return b, false, nil
	}
	if err != nil {
		return b, false, fmt.Errorf("where the work of a cloud thread belongs: %w", err)
	}
	return b, true, nil
}

// cloudPublishes says that the server publishes work from sandbox s now.
const cloudPublishes = `COALESCE(publish_until > clock_timestamp(), FALSE)`

// ClaimCloudPublish lets this server write to a Git host for work of a running sandbox, for that long. It is decided on the
// locked row, like a hold: nobody gets it while a read-only side thread holds the sandbox on any server or while an operation on
// it is open (op_until), and while it is open no side thread gets a hold. ErrConflict: not now.
func (d *DB) ClaimCloudPublish(ctx context.Context, sandboxID string, takes time.Duration) (number int64, err error) {
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		var free bool
		if err := tx.QueryRow(ctx, `SELECT state = 'running' AND NOT `+cloudPublishes+` AND NOT COALESCE(op_until > clock_timestamp(), FALSE) FROM cloud_sandboxes WHERE id = $1 FOR UPDATE`, sandboxID).Scan(&free); err != nil {
			return mapNotFound(err)
		}
		var side bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM cloud_sandbox_holds h WHERE h.sandbox_id = $1 AND h.side AND `+cloudHoldLive+`)`, sandboxID).Scan(&side); err != nil {
			return err
		}
		if !free || side {
			return fmt.Errorf("%w: the sandbox is in use", ErrConflict)
		}
		return tx.QueryRow(ctx, `UPDATE cloud_sandboxes SET publish_seq = publish_seq + 1, publish_until = clock_timestamp() + make_interval(secs => $2::float8)
			WHERE id = $1 RETURNING publish_seq`, sandboxID, takes.Seconds()).Scan(&number)
	})
	if err != nil {
		return 0, fmt.Errorf("claim a publication: %w", err)
	}
	return number, nil
}

// EndCloudPublish gives back exactly that claim.
func (d *DB) EndCloudPublish(ctx context.Context, sandboxID string, number int64) error {
	if _, err := d.pool.Exec(ctx, `UPDATE cloud_sandboxes SET publish_until = NULL WHERE id = $1 AND publish_seq = $2`, sandboxID, number); err != nil {
		return fmt.Errorf("end a publication: %w", err)
	}
	return nil
}
