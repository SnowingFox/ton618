package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Cloud usage (TON-203): the Cloud block of the usage summary. Sandbox running time is metered
// into billing_ledger as entry_type 'sandbox_time' (billing.RecordSandboxUsage). Each metered
// window carries quantity.seconds (wall seconds) and quantity.costMicros (the window's cost at
// the provider's rates) on exactly one of its rows, so summing them counts every window once
// whatever it drew from.

// CloudUsageRow is the sandbox time metered in one UTC hour.
type CloudUsageRow struct {
	Hour    time.Time
	Seconds int64
	Micros  int64
}

// CloudThreadTime is the metered sandbox time of a thread, in seconds and in units of 1 vCPU / 4 GiB: all, from a person's
// free time, and from the plan's minutes.
type CloudThreadTime struct {
	ThreadID, ThreadCode, ThreadTitle             string
	Seconds                                       int64
	UnitSeconds, FreeUnitSeconds, PlanUnitSeconds int64
}

// CloudUsageRows sums metered sandbox seconds and cost in [from, to) by UTC hour.
func (d *DB) CloudUsageRows(ctx context.Context, workspaceID string, from, to time.Time) ([]CloudUsageRow, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT
			date_trunc('hour', created_at AT TIME ZONE 'UTC') AS hour,
			COALESCE(SUM((quantity->>'seconds')::bigint), 0)::bigint,
			COALESCE(SUM((quantity->>'costMicros')::bigint), 0)::bigint
		FROM billing_ledger
		WHERE workspace_id = $1 AND created_at >= $2 AND created_at < $3
			AND entry_type = 'sandbox_time' AND quantity ? 'seconds'
		GROUP BY 1
		ORDER BY 1
	`, workspaceID, from.UTC(), to.UTC())
	if err != nil {
		return nil, fmt.Errorf("cloud usage rows: %w", err)
	}
	defer rows.Close()
	out := make([]CloudUsageRow, 0)
	for rows.Next() {
		var r CloudUsageRow
		if err := rows.Scan(&r.Hour, &r.Seconds, &r.Micros); err != nil {
			return nil, fmt.Errorf("scan cloud usage row: %w", err)
		}
		r.Hour = time.Date(r.Hour.Year(), r.Hour.Month(), r.Hour.Day(), r.Hour.Hour(), 0, 0, 0, time.UTC)
		out = append(out, r)
	}
	return out, rows.Err()
}

// CloudUsageByThread is the metered sandbox time in [from, to) by thread, the largest first. Threads that viewerUserID
// can't open, deleted ones and snapshot builds are one entry without a thread.
func (d *DB) CloudUsageByThread(ctx context.Context, workspaceID, viewerUserID string, from, to time.Time) ([]CloudThreadTime, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT COALESCE(th.id, ''), COALESCE(MAX(th.code), ''), COALESCE(MAX(th.title), ''),
			COALESCE(SUM((quantity->>'seconds')::bigint), 0)::bigint,
			COALESCE(SUM((quantity->>'unitSeconds')::bigint), 0)::bigint,
			COALESCE(SUM((quantity->>'freeUnitSeconds')::bigint), 0)::bigint,
			COALESCE(SUM((quantity->>'includedUnitSeconds')::bigint), 0)::bigint
		FROM billing_ledger l
		LEFT JOIN threads th ON th.id = NULLIF(l.thread_id, '')
			AND ($2 = '' OR th.visibility = 'workspace' OR th.created_by_user_id = $2 OR $2 = ANY(th.editor_user_ids))
		WHERE l.workspace_id = $1 AND l.created_at >= $3 AND l.created_at < $4
			AND l.entry_type = 'sandbox_time' AND quantity ? 'seconds'
		GROUP BY th.id
		ORDER BY 5 DESC, 1
	`, workspaceID, viewerUserID, from.UTC(), to.UTC())
	if err != nil {
		return nil, fmt.Errorf("cloud usage by thread: %w", err)
	}
	defer rows.Close()
	out := []CloudThreadTime{}
	for rows.Next() {
		var u CloudThreadTime
		if err := rows.Scan(&u.ThreadID, &u.ThreadCode, &u.ThreadTitle, &u.Seconds, &u.UnitSeconds, &u.FreeUnitSeconds, &u.PlanUnitSeconds); err != nil {
			return nil, fmt.Errorf("scan cloud usage of a thread: %w", err)
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// CountCloudSandboxesStarted counts the workspace's sandboxes (thread and prebuild) that were
// created or resumed in [from, to).
func (d *DB) CountCloudSandboxesStarted(ctx context.Context, workspaceID string, from, to time.Time) (int, error) {
	var n int
	err := d.pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM cloud_sandboxes s
		WHERE s.workspace_id = $1 AND s.requested_at < $3 AND (s.ended_at IS NULL OR s.ended_at >= $2)
			AND EXISTS (
				SELECT 1 FROM cloud_sandbox_events e
				WHERE e.sandbox_id = s.id AND e.type IN ('created', 'resumed') AND e.at >= $2 AND e.at < $3
			)
	`, workspaceID, from.UTC(), to.UTC()).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count cloud sandboxes started: %w", err)
	}
	return n, nil
}

// ThreadCodeByID returns a thread's code (TH-n), "" when the thread has none or doesn't exist.
func (d *DB) ThreadCodeByID(ctx context.Context, threadID string) (string, error) {
	if strings.TrimSpace(threadID) == "" {
		return "", nil
	}
	var code string
	err := d.pool.QueryRow(ctx, `SELECT code FROM threads WHERE id = $1`, threadID).Scan(&code)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("thread code: %w", err)
	}
	return code, nil
}

// UsageSummaryCloudCredits is UsageSummaryCredits for Cloud: sandbox_time rows that drew
// included model credits or balance in [from, to), grouped the same way (entry type
// 'sandbox_time', no model).
func (d *DB) UsageSummaryCloudCredits(ctx context.Context, workspaceID string, from, to time.Time) ([]UsageSummaryCreditRow, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT
			date_trunc('hour', l.created_at AT TIME ZONE 'UTC') AS hour,
			l.entry_type,
			l.model_key,
			COALESCE(NULLIF(l.user_id, ''), NULLIF(th.created_by_user_id, ''), '') AS user_id,
			COALESCE(MAX(NULLIF(us.name, '')), MAX(NULLIF(us.email, '')), '') AS user_name,
			COALESCE(th.id IS NOT NULL AND `+privateWorkSQL+`, FALSE) AS private,
			COALESCE(SUM(-l.amount_micros), 0)::bigint
		FROM billing_ledger l
		LEFT JOIN threads th ON th.id = NULLIF(l.thread_id, '')
		LEFT JOIN users us ON us.id = COALESCE(NULLIF(l.user_id, ''), th.created_by_user_id)
		WHERE l.workspace_id = $1 AND l.created_at >= $2 AND l.created_at < $3
			AND l.entry_type = 'sandbox_time'
			AND l.source IN ('included_model', 'balance')
			AND l.amount_micros < 0
		GROUP BY 1, 2, 3, 4, 6
		ORDER BY 1
	`, workspaceID, from.UTC(), to.UTC())
	if err != nil {
		return nil, fmt.Errorf("usage summary cloud credits: %w", err)
	}
	defer rows.Close()
	out := make([]UsageSummaryCreditRow, 0)
	for rows.Next() {
		var r UsageSummaryCreditRow
		if err := rows.Scan(&r.Hour, &r.EntryType, &r.ModelKey, &r.UserID, &r.UserName, &r.Private, &r.Micros); err != nil {
			return nil, fmt.Errorf("scan usage summary cloud credits: %w", err)
		}
		r.Hour = time.Date(r.Hour.Year(), r.Hour.Month(), r.Hour.Day(), r.Hour.Hour(), 0, 0, 0, time.UTC)
		out = append(out, r)
	}
	return out, rows.Err()
}

// SandboxUnitSeconds is how many unit-seconds (seconds × size units) of a sandbox the ledger
// has metered so far (quantity.unitSeconds of its sandbox_time rows). Included cloud minutes
// are drawn as the rounded-up difference, so short metering windows never round up twice.
func (b *BillingTx) SandboxUnitSeconds(ctx context.Context, sandboxID string) (int64, error) {
	var n int64
	err := b.tx.QueryRow(ctx, `
		SELECT COALESCE(SUM((quantity->>'unitSeconds')::bigint), 0)::bigint
		FROM billing_ledger
		WHERE workspace_id = $1 AND machine_id = $2 AND entry_type = 'sandbox_time' AND quantity ? 'unitSeconds'
	`, b.workspaceID, sandboxID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("sandbox unit seconds: %w", err)
	}
	return n, nil
}

// SandboxIncludedUsage returns how many unit-seconds of sandboxID have already been covered by
// included machine minutes and how many included minutes have been paid for sandboxID so far.
// Subtracting includedUnitSeconds from paidIncludedMinutes*60 yields the sandbox's remaining
// prepaid included unit-seconds so mid-minute exhaustion never double-charges balance (TON-306).
func (b *BillingTx) SandboxIncludedUsage(ctx context.Context, sandboxID string) (includedUnitSeconds, paidIncludedMinutes int64, err error) {
	err = b.tx.QueryRow(ctx, `
		SELECT
			COALESCE(SUM(
				CASE
					WHEN quantity ? 'includedUnitSeconds' THEN (quantity->>'includedUnitSeconds')::bigint
					WHEN source IN ('included_minutes', 'unbilled') AND quantity ? 'unitSeconds' THEN (quantity->>'unitSeconds')::bigint
					ELSE 0
				END
			), 0)::bigint,
			COALESCE(SUM(machine_minutes) FILTER (WHERE source = 'included_minutes'), 0)::bigint
		FROM billing_ledger
		WHERE workspace_id = $1 AND machine_id = $2 AND entry_type = 'sandbox_time'
	`, b.workspaceID, sandboxID).Scan(&includedUnitSeconds, &paidIncludedMinutes)
	if err != nil {
		return 0, 0, fmt.Errorf("sandbox included usage: %w", err)
	}
	return includedUnitSeconds, paidIncludedMinutes, nil
}
