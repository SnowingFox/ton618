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

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// FailedCheck is a check of a pull request's head that failed.
type FailedCheck struct {
	Name string `json:"name"`
	URL  string `json:"url,omitempty"`
}

// PullRequestSeen is what GitHub last said about a pull request.
type PullRequestSeen struct {
	State          string // open | merged | closed
	IsDraft        bool
	Title          string
	HeadRef        string
	HeadSHA        string
	BaseRef        string
	Mergeable      string // mergeable | conflicting | unknown
	ChecksState    string // passing | failing | pending | none
	ReviewDecision string
	FailedChecks   []FailedCheck
}

// PullRequestRow is a pull request that belongs to a thread or an issue (table pull_requests).
type PullRequestRow struct {
	ID          string
	WorkspaceID string
	Repo        string // owner/name, lower case
	Number      int
	URL         string
	OwnerID     string // the thread it belongs to ("" = none)
	Opened      bool   // the owner opened it here; else an issue of the owner links to it
	Seen        PullRequestSeen
	CreatedAt   time.Time
	ReadAt      *time.Time
	Failures    int
	OwnerActive bool // the owner worked since the last read
}

// TrackPullRequest records a pull request a thread opened, to be read soon.
func (d *DB) TrackPullRequest(ctx context.Context, workspaceID, repo string, number int, url, threadID string) error {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	if _, err := d.pool.Exec(ctx, `INSERT INTO pull_requests (id, workspace_id, repo, number, url, thread_id)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (workspace_id, repo, number) DO UPDATE SET thread_id = COALESCE(pull_requests.thread_id, EXCLUDED.thread_id)`,
		uuid.NewString(), workspaceID, strings.ToLower(repo), number, url, nullableString(threadID)); err != nil {
		return fmt.Errorf("track pull request: %w", err)
	}
	return nil
}

// TrackLinkedPullRequests records the pull requests on github.com that are linked to an open issue. The
// address decides, since people type repo and number of a link by hand.
func (d *DB) TrackLinkedPullRequests(ctx context.Context) error {
	if _, err := d.pool.Exec(ctx, `INSERT INTO pull_requests (id, workspace_id, repo, number, url)
		SELECT gen_random_uuid()::text, l.workspace_id, l.repo, l.number::int, 'https://github.com/' || l.repo || '/pull/' || l.number
		FROM (SELECT DISTINCT i.workspace_id,
				lower(substring(k.pr_url from '^[Hh][Tt][Tt][Pp][Ss]?://[Gg][Ii][Tt][Hh][Uu][Bb]\.[Cc][Oo][Mm]/([A-Za-z0-9._-]+/[A-Za-z0-9._-]+)/pull/[0-9]')) AS repo,
				substring(k.pr_url from '/pull/([1-9][0-9]{0,8})(?:[/?#]|$)') AS number
			FROM issue_links k JOIN issues i ON i.id = k.issue_id
			WHERE k.kind = 'pr' AND i.status NOT IN ('done', 'cancelled')) l
		WHERE l.repo IS NOT NULL AND l.number IS NOT NULL
		ON CONFLICT (workspace_id, repo, number) DO NOTHING`); err != nil {
		return fmt.Errorf("track linked pull requests: %w", err)
	}
	return nil
}

// pullRequestOwner is the thread a pull request belongs to: the one that opened it, else the one its open
// issue is assigned to. Never a captain.
const pullRequestOwner = `COALESCE(p.thread_id, (SELECT i.assigned_thread_id FROM issue_links k JOIN issues i ON i.id = k.issue_id
	WHERE k.kind = 'pr' AND i.workspace_id = p.workspace_id AND i.assigned_thread_id IS NOT NULL
		AND lower(k.pr_url) ~ ('^https?://github\.com/' || replace(p.repo, '.', '\.') || '/pull/' || p.number || '([/?#]|$)')
	ORDER BY (i.status IN ('done', 'cancelled')), k.created_at DESC LIMIT 1))`

// DuePullRequests are the pull requests to read now, the longest waiting first.
func (d *DB) DuePullRequests(ctx context.Context, now time.Time, limit int) ([]PullRequestRow, error) {
	rows, err := d.pool.Query(ctx, `SELECT p.id, p.workspace_id, p.repo, p.number, p.url, COALESCE(t.id, ''), p.thread_id IS NOT NULL,
			p.state, p.is_draft, p.title, p.head_ref, p.head_sha, p.base_ref, p.mergeable, p.checks_state, p.review_decision,
			p.failed_checks, p.created_at, p.read_at, p.failures, COALESCE(t.status = 'running' OR t.last_activity_at > p.read_at, FALSE)
		FROM (SELECT p.*, `+pullRequestOwner+` AS owner_id FROM pull_requests p WHERE p.next_read_at <= $1) p
		LEFT JOIN threads t ON t.id = p.owner_id
		ORDER BY p.next_read_at, p.id LIMIT $2`, now, limit)
	if err != nil {
		return nil, fmt.Errorf("due pull requests: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (PullRequestRow, error) {
		var r PullRequestRow
		var failed []byte
		s := &r.Seen
		if err := row.Scan(&r.ID, &r.WorkspaceID, &r.Repo, &r.Number, &r.URL, &r.OwnerID, &r.Opened,
			&s.State, &s.IsDraft, &s.Title, &s.HeadRef, &s.HeadSHA, &s.BaseRef, &s.Mergeable, &s.ChecksState, &s.ReviewDecision,
			&failed, &r.CreatedAt, &r.ReadAt, &r.Failures, &r.OwnerActive); err != nil {
			return r, err
		}
		return r, json.Unmarshal(failed, &s.FailedChecks)
	})
	if err != nil {
		return nil, fmt.Errorf("due pull requests: %w", err)
	}
	return out, nil
}

// PullFact is one thing to tell the thread of a pull request (table pull_request_facts).
type PullFact struct {
	ID     string
	Key    string // what it is, once per pull request
	Says   string // the server's words
	Quoted string // GitHub's text, cut
	Wakes  bool   // false: it waits until the thread works anyway
	OfHead bool   // it holds only while GitHub says so about the present head
	Known  bool   // the thread knows it already
	// Rest is how long after a wake another fact of the same kind (the first line of Key) doesn't wake. It waits then.
	Rest time.Duration
}

// SavePullRequestSeen stores GitHub's answer and what is to be told to threadID about it ("" = nobody), as read
// with the access of readerID. What was read for another thread or person and not told yet is deleted. Facts
// that were told stay told. Facts about the head that aren't among facts any more are dropped: there is a new push,
// or the check passed now. Whether a waiting fact wakes is decided anew each time: a draft can become ready. next
// nil: it is never read again.
func (d *DB) SavePullRequestSeen(ctx context.Context, id string, s PullRequestSeen, threadID, readerID string, facts []PullFact, now time.Time, next *time.Time) error {
	if s.FailedChecks == nil {
		s.FailedChecks = []FailedCheck{}
	}
	failed, err := json.Marshal(s.FailedChecks)
	if err != nil {
		return fmt.Errorf("save pull request: %w", err)
	}
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("save pull request: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `UPDATE pull_requests SET state = $2, is_draft = $3, title = $4, head_ref = $5, head_sha = $6,
			base_ref = $7, mergeable = $8, checks_state = $9, review_decision = $10, failed_checks = $11, read_at = $12,
			next_read_at = $13, failures = 0 WHERE id = $1`,
		id, s.State, s.IsDraft, s.Title, s.HeadRef, s.HeadSHA, s.BaseRef, s.Mergeable, s.ChecksState, s.ReviewDecision, failed, now, next); err != nil {
		return fmt.Errorf("save pull request: %w", err)
	}
	if threadID == "" {
		facts = nil
	}
	if _, err := tx.Exec(ctx, `DELETE FROM pull_request_facts WHERE pull_request_id = $1 AND delivered_at IS NULL AND dropped_at IS NULL
		AND (thread_id <> $2 OR reader_id <> $3)`, id, threadID, readerID); err != nil {
		return fmt.Errorf("delete pull request facts: %w", err)
	}
	keys := make([]string, len(facts))
	for i, f := range facts {
		keys[i] = f.Key
	}
	if _, err := tx.Exec(ctx, `UPDATE pull_request_facts SET dropped_at = clock_timestamp()
		WHERE pull_request_id = $1 AND of_head AND delivered_at IS NULL AND dropped_at IS NULL AND key <> ALL($2)`, id, keys); err != nil {
		return fmt.Errorf("drop pull request facts: %w", err)
	}
	for _, f := range facts {
		if _, err := tx.Exec(ctx, `INSERT INTO pull_request_facts (id, pull_request_id, thread_id, key, says, quoted, wakes, of_head, delivered_at, reader_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7 AND NOT $9 AND NOT EXISTS (SELECT 1 FROM pull_request_facts o
					WHERE o.pull_request_id = $2 AND o.thread_id = $3 AND o.wakes AND split_part(o.key, E'\n', 1) = split_part($4, E'\n', 1)
						AND o.delivered_at > clock_timestamp() - make_interval(secs => $11::float8)),
				$8, CASE WHEN $9 THEN NOW() END, $10)
			ON CONFLICT (pull_request_id, thread_id, key) DO UPDATE SET dropped_at = NULL, reader_id = EXCLUDED.reader_id, says = EXCLUDED.says, quoted = EXCLUDED.quoted, wakes = EXCLUDED.wakes,
				delivered_at = EXCLUDED.delivered_at
				WHERE pull_request_facts.delivered_at IS NULL AND pull_request_facts.of_head`,
			uuid.NewString(), id, threadID, f.Key, f.Says, f.Quoted, f.Wakes, f.OfHead, f.Known, readerID, f.Rest.Seconds()); err != nil {
			return fmt.Errorf("save pull request fact: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("save pull request: %w", err)
	}
	return nil
}

// PullNews is what one pull request has to tell, the oldest first.
type PullNews struct {
	PullRequestRow
	ThreadID string // whom to tell; OwnerID may be another one by now
	ReaderID string // the person whose access read it
	Facts    []PullFact
	Told     int // messages that could wake the thread since the given time
}

// PendingPullNews are the pull requests with something to tell now, at most perMessage facts each. What doesn't
// wake is there only while the thread works, or behind something that wakes: comments of strangers never hold up
// a failed check.
func (d *DB) PendingPullNews(ctx context.Context, now, toldSince time.Time, perMessage int) ([]PullNews, error) {
	rows, err := d.pool.Query(ctx, `SELECT p.id, p.workspace_id, p.repo, p.number, p.url, p.thread_id IS NOT NULL, COALESCE(`+pullRequestOwner+`, ''), f.thread_id, f.reader_id,
			(SELECT COUNT(DISTINCT o.delivered_at) FROM pull_request_facts o WHERE o.pull_request_id = p.id AND o.thread_id = f.thread_id AND o.wakes AND o.delivered_at > $2),
			f.id, f.key, f.says, f.quoted, f.wakes, f.of_head
		FROM (SELECT *, bool_or(wakes) OVER (PARTITION BY pull_request_id, thread_id) AS any_wakes FROM pull_request_facts
			WHERE delivered_at IS NULL AND dropped_at IS NULL AND try_at <= $1) f
		JOIN pull_requests p ON p.id = f.pull_request_id JOIN threads t ON t.id = f.thread_id
		WHERE f.any_wakes OR t.status = 'running'
		ORDER BY p.id, f.thread_id, f.reader_id, f.wakes DESC, f.created_at, f.id LIMIT 1000`, now, toldSince)
	if err != nil {
		return nil, fmt.Errorf("pending pull request facts: %w", err)
	}
	defer rows.Close()
	var out []PullNews
	for rows.Next() {
		var n PullNews
		var f PullFact
		if err := rows.Scan(&n.ID, &n.WorkspaceID, &n.Repo, &n.Number, &n.URL, &n.Opened, &n.OwnerID, &n.ThreadID, &n.ReaderID, &n.Told,
			&f.ID, &f.Key, &f.Says, &f.Quoted, &f.Wakes, &f.OfHead); err != nil {
			return nil, fmt.Errorf("pending pull request facts: %w", err)
		}
		if len(out) == 0 || out[len(out)-1].ID != n.ID || out[len(out)-1].ThreadID != n.ThreadID || out[len(out)-1].ReaderID != n.ReaderID {
			out = append(out, n)
		}
		if last := &out[len(out)-1]; len(last.Facts) < perMessage {
			last.Facts = append(last.Facts, f)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("pending pull request facts: %w", err)
	}
	return out, nil
}

// takePullFacts marks the facts $1 as told to a turn of person $3 on thread $2, if they were read for that thread
// with that person's access and the pull request still belongs to the thread.
const takePullFacts = `UPDATE pull_request_facts f SET delivered_at = NOW() FROM pull_requests p, threads t
	WHERE f.id = ANY($1) AND f.thread_id = $2 AND f.reader_id = $3 AND f.delivered_at IS NULL AND f.dropped_at IS NULL
		AND p.id = f.pull_request_id AND t.id = f.thread_id AND NOT t.archived AND NOT t.is_captain AND ` + pullRequestOwner + ` = f.thread_id`

// ErrPullFactsGone: not all of the facts may be told any more, so none is.
var ErrPullFactsGone = errors.New("the pull request's news are not for this turn any more")

func settlePullFacts(ctx context.Context, tx pgx.Tx, ids []string, threadID, personID string) error {
	tag, err := tx.Exec(ctx, takePullFacts, ids, threadID, personID)
	if err != nil {
		return fmt.Errorf("deliver pull request facts: %w", err)
	}
	if len(ids) == 0 || int(tag.RowsAffected()) != len(ids) {
		return ErrPullFactsGone
	}
	return nil
}

// settleTurnFacts settles the facts a new turn starts with, in its transaction.
func settleTurnFacts(ctx context.Context, tx pgx.Tx, t protocol.TurnRecord) error {
	if t.Source == nil || t.Source.Kind != protocol.MessageSourcePullRequest {
		return settleCrewUpdates(ctx, tx, t.Source)
	}
	ids := make([]string, len(t.Source.Items))
	for i, item := range t.Source.Items {
		ids[i] = item.UpdateID
	}
	return settlePullFacts(ctx, tx, ids, t.ThreadID, t.UserID)
}

// ClaimPullFacts marks facts as told before a running turn gets them, so that nothing is ever told twice.
func (d *DB) ClaimPullFacts(ctx context.Context, ids []string, threadID, personID string) error {
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error { return settlePullFacts(ctx, tx, ids, threadID, personID) })
}

// UnclaimPullFacts: the turn certainly did not take them.
func (d *DB) UnclaimPullFacts(ctx context.Context, ids []string) error {
	if _, err := d.pool.Exec(ctx, `UPDATE pull_request_facts SET delivered_at = NULL WHERE id = ANY($1)`, ids); err != nil {
		return fmt.Errorf("unclaim pull request facts: %w", err)
	}
	return nil
}

// ReadPullRequestAgain deletes what waits to be told about a pull request and lets it be read again now, for the
// thread and with the access of the person it belongs to by then.
func (d *DB) ReadPullRequestAgain(ctx context.Context, id string, now time.Time) error {
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE pull_requests SET next_read_at = $2 WHERE id = $1`, id, now); err != nil {
			return fmt.Errorf("read pull request again: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM pull_request_facts WHERE pull_request_id = $1 AND delivered_at IS NULL AND dropped_at IS NULL`, id); err != nil {
			return fmt.Errorf("delete pull request facts: %w", err)
		}
		return nil
	})
}

// DropPullFacts: nobody is to be told.
func (d *DB) DropPullFacts(ctx context.Context, ids []string) error {
	if _, err := d.pool.Exec(ctx, `UPDATE pull_request_facts SET dropped_at = clock_timestamp() WHERE id = ANY($1) AND delivered_at IS NULL`, ids); err != nil {
		return fmt.Errorf("drop pull request facts: %w", err)
	}
	return nil
}

// RetryPullFacts puts off facts that could not be told, from one minute up to an hour.
func (d *DB) RetryPullFacts(ctx context.Context, ids []string, now time.Time) error {
	if _, err := d.pool.Exec(ctx, `UPDATE pull_request_facts SET try_at = $2::timestamptz + LEAST(60 * 2 ^ LEAST(tries, 10), 3600) * INTERVAL '1 second', tries = tries + 1
		WHERE id = ANY($1)`, ids, now); err != nil {
		return fmt.Errorf("put off pull request facts: %w", err)
	}
	return nil
}

// ThreadIsDone: the thread has issues assigned, and all of them are done or cancelled.
func (d *DB) ThreadIsDone(ctx context.Context, threadID string) (done bool, err error) {
	if err := d.pool.QueryRow(ctx, `SELECT COALESCE(bool_and(status IN ('done', 'cancelled')), FALSE) FROM issues WHERE assigned_thread_id = $1`, threadID).Scan(&done); err != nil {
		return false, fmt.Errorf("is the thread done: %w", err)
	}
	return done, nil
}

// PutOffPullRequests sets the next read of pull requests that could not be read. What was seen before stays.
func (d *DB) PutOffPullRequests(ctx context.Context, ids []string, next time.Time) error {
	if _, err := d.pool.Exec(ctx, `UPDATE pull_requests SET next_read_at = $2, failures = failures + 1 WHERE id = ANY($1)`, ids, next); err != nil {
		return fmt.Errorf("put off pull requests: %w", err)
	}
	return nil
}
