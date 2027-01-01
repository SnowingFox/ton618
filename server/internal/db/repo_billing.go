package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// BillingPlan mirrors a billing_plans row. JSON matches @ton618/core/protocol BillingPlan.
type BillingPlan struct {
	ID                     string `json:"id"`
	Name                   string `json:"name"`
	MonthlyPriceMicros     int64  `json:"monthlyPriceMicros"`
	IncludedMachineMinutes int64  `json:"includedMachineMinutes"`
	IncludedModelMicros    int64  `json:"includedModelMicros"`
	MemoryCapGB            int    `json:"memoryCapGb"`
	MaxSize                string `json:"maxSize"`
	// MaxVCPU and MaxMemoryGB are the largest sandbox (0 = any), DriveGB and SnapshotGB the included storage.
	MaxVCPU     int `json:"maxVcpu"`
	MaxMemoryGB int `json:"maxMemoryGb"`
	DriveGB     int `json:"driveGb"`
	SnapshotGB  int `json:"snapshotGb"`
	APIRPM      int `json:"apiRpm"`
	SortOrder   int `json:"sortOrder"`
}

// BillingAccount mirrors a billing_accounts row (one per workspace).
type BillingAccount struct {
	WorkspaceID          string
	PlanID               string
	PeriodStart          time.Time
	PeriodEnd            time.Time
	PeriodAnchor         *time.Time // what the periods are counted from; nil = not known yet
	MachineMinutesUsed   int64
	ModelMicrosUsed      int64
	BalanceMicros        int64
	StripeCustomerID     string
	StripeSubscriptionID string
	StripePriceID        string
	BillingInterval      string
	UpdatedAt            time.Time
}

// BillingLedgerEntry mirrors a billing_ledger row. JSON matches @ton618/core/protocol
// LedgerEntry; the idempotency key stays server-side.
type BillingLedgerEntry struct {
	ID             int64          `json:"id"`
	WorkspaceID    string         `json:"workspaceId"`
	EntryType      string         `json:"entryType"`
	Source         string         `json:"source"`
	AmountMicros   int64          `json:"amountMicros"`
	MachineMinutes int64          `json:"machineMinutes"`
	Quantity       map[string]any `json:"quantity,omitempty"`
	MachineID      string         `json:"machineId,omitempty"`
	ThreadID       string         `json:"threadId,omitempty"`
	TurnID         string         `json:"turnId,omitempty"`
	UserID         string         `json:"userId,omitempty"`
	APIKeyID       string         `json:"apiKeyId,omitempty"`
	ModelKey       string         `json:"modelKey,omitempty"`
	Description    string         `json:"description,omitempty"`
	IdempotencyKey string         `json:"-"`
	CreatedAt      time.Time      `json:"createdAt"`
}

// BillingUsageRow is one group of the usage report, summed from machine_time and
// model_usage ledger rows. Micro amounts are what the group drew from credits (included
// model credits and balance), positive.
type BillingUsageRow struct {
	Key            string
	MachineMinutes int64
	AwakeSeconds   int64
	MachineMicros  int64
	ModelMicros    int64
	InputTokens    int64
	OutputTokens   int64
	BYOKTokens     int64
}

const billingAccountColumns = `workspace_id, plan_id, period_start, period_end, machine_minutes_used,
	model_micros_used, balance_micros,
	stripe_customer_id, stripe_subscription_id, stripe_price_id, billing_interval, updated_at, period_anchor`

func scanBillingAccount(row pgx.Row) (BillingAccount, error) {
	var a BillingAccount
	err := row.Scan(&a.WorkspaceID, &a.PlanID, &a.PeriodStart, &a.PeriodEnd, &a.MachineMinutesUsed,
		&a.ModelMicrosUsed, &a.BalanceMicros,
		&a.StripeCustomerID, &a.StripeSubscriptionID, &a.StripePriceID, &a.BillingInterval, &a.UpdatedAt, &a.PeriodAnchor)
	if err != nil {
		return BillingAccount{}, err
	}
	a.PeriodStart = a.PeriodStart.UTC()
	a.PeriodEnd = a.PeriodEnd.UTC()
	a.UpdatedAt = a.UpdatedAt.UTC()
	if a.BillingInterval == "" {
		a.BillingInterval = "monthly"
	}
	return a, nil
}

const billingPlanColumns = `id, name, monthly_price_micros, included_machine_minutes, included_model_micros,
	memory_cap_gb, max_size, max_vcpu, max_memory_gb, drive_gb, snapshot_gb, api_rpm, sort_order`

func scanBillingPlan(row pgx.Row) (BillingPlan, error) {
	var p BillingPlan
	err := row.Scan(&p.ID, &p.Name, &p.MonthlyPriceMicros, &p.IncludedMachineMinutes, &p.IncludedModelMicros,
		&p.MemoryCapGB, &p.MaxSize, &p.MaxVCPU, &p.MaxMemoryGB, &p.DriveGB, &p.SnapshotGB, &p.APIRPM, &p.SortOrder)
	return p, err
}

// ListBillingPlans returns every plan ordered by sort_order.
func (d *DB) ListBillingPlans(ctx context.Context) ([]BillingPlan, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+billingPlanColumns+` FROM billing_plans ORDER BY sort_order ASC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list billing plans: %w", err)
	}
	defer rows.Close()
	out := make([]BillingPlan, 0, 5)
	for rows.Next() {
		p, err := scanBillingPlan(rows)
		if err != nil {
			return nil, fmt.Errorf("scan billing plan: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetBillingPlan returns one plan, or ErrNotFound.
func (d *DB) GetBillingPlan(ctx context.Context, id string) (BillingPlan, error) {
	p, err := scanBillingPlan(d.pool.QueryRow(ctx, `SELECT `+billingPlanColumns+` FROM billing_plans WHERE id = $1`, id))
	if err != nil {
		return BillingPlan{}, mapNotFound(err)
	}
	return p, nil
}

// EnsureBillingAccount creates the workspace's billing account (plan free) with the given
// first period when it doesn't exist yet. Existing accounts are left untouched.
func (d *DB) EnsureBillingAccount(ctx context.Context, workspaceID string, periodStart, periodEnd time.Time) error {
	if _, err := d.pool.Exec(ctx, `
		INSERT INTO billing_accounts (workspace_id, period_start, period_end, updated_at)
		VALUES ($1, $2, $3, NOW())
		ON CONFLICT (workspace_id) DO NOTHING
	`, workspaceID, periodStart.UTC(), periodEnd.UTC()); err != nil {
		return fmt.Errorf("ensure billing account: %w", err)
	}
	return nil
}

// GetBillingAccount reads the account without locking, or ErrNotFound.
func (d *DB) GetBillingAccount(ctx context.Context, workspaceID string) (BillingAccount, error) {
	a, err := scanBillingAccount(d.pool.QueryRow(ctx,
		`SELECT `+billingAccountColumns+` FROM billing_accounts WHERE workspace_id = $1`, workspaceID))
	if err != nil {
		return BillingAccount{}, mapNotFound(err)
	}
	return a, nil
}

// BillingTx is a transaction holding the row lock on one workspace's billing account. Every
// balance or allowance change goes through it so concurrent metering ticks serialize.
type BillingTx struct {
	tx          pgx.Tx
	workspaceID string
}

// WithBillingAccountLock runs fn inside a transaction that holds `SELECT … FOR UPDATE` on the
// workspace's billing account. fn's error rolls the transaction back and is returned as is.
// The account must exist (EnsureBillingAccount); otherwise ErrNotFound.
func (d *DB) WithBillingAccountLock(ctx context.Context, workspaceID string, fn func(tx *BillingTx, acct BillingAccount) error) error {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin billing tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	acct, err := scanBillingAccount(tx.QueryRow(ctx,
		`SELECT `+billingAccountColumns+` FROM billing_accounts WHERE workspace_id = $1 FOR UPDATE`, workspaceID))
	if err != nil {
		return mapNotFound(err)
	}
	if err := fn(&BillingTx{tx: tx, workspaceID: workspaceID}, acct); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit billing tx: %w", err)
	}
	return nil
}

// Plan reads a plan inside the transaction.
func (b *BillingTx) Plan(ctx context.Context, id string) (BillingPlan, error) {
	p, err := scanBillingPlan(b.tx.QueryRow(ctx, `SELECT `+billingPlanColumns+` FROM billing_plans WHERE id = $1`, id))
	if err != nil {
		return BillingPlan{}, mapNotFound(err)
	}
	return p, nil
}

// SaveAccount writes the locked account's mutable columns.
func (b *BillingTx) SaveAccount(ctx context.Context, a BillingAccount) error {
	if a.BillingInterval == "" {
		a.BillingInterval = "monthly"
	}
	if _, err := b.tx.Exec(ctx, `
		UPDATE billing_accounts SET
			plan_id = $2, period_start = $3, period_end = $4, machine_minutes_used = $5,
			model_micros_used = $6, balance_micros = $7,
			stripe_customer_id = $8, stripe_subscription_id = $9, stripe_price_id = $10,
			billing_interval = $11, updated_at = $12, period_anchor = $13
		WHERE workspace_id = $1
	`, b.workspaceID, a.PlanID, a.PeriodStart.UTC(), a.PeriodEnd.UTC(), a.MachineMinutesUsed,
		a.ModelMicrosUsed, a.BalanceMicros,
		a.StripeCustomerID, a.StripeSubscriptionID, a.StripePriceID, a.BillingInterval, a.UpdatedAt.UTC(), a.PeriodAnchor); err != nil {
		return fmt.Errorf("save billing account: %w", err)
	}
	return nil
}

// GetBillingAccountByStripeCustomer looks up a workspace billing account by Stripe customer id.
func (d *DB) GetBillingAccountByStripeCustomer(ctx context.Context, customerID string) (BillingAccount, error) {
	a, err := scanBillingAccount(d.pool.QueryRow(ctx,
		`SELECT `+billingAccountColumns+` FROM billing_accounts WHERE stripe_customer_id = $1`, customerID))
	if err != nil {
		return BillingAccount{}, mapNotFound(err)
	}
	return a, nil
}

// LastPlanChange is when the workspace's plan changed last, or nil.
func (b *BillingTx) LastPlanChange(ctx context.Context) (at *time.Time, err error) {
	if err := b.tx.QueryRow(ctx, `SELECT MAX(created_at) FROM billing_ledger WHERE workspace_id = $1 AND entry_type = 'plan_change'`, b.workspaceID).Scan(&at); err != nil {
		return nil, fmt.Errorf("read the last plan change: %w", err)
	}
	return at, nil
}

// FirstPeriodReset is the first period that began by itself in the workspace's ledger.
func (b *BillingTx) FirstPeriodReset(ctx context.Context) (start, end time.Time, found bool, err error) {
	err = b.tx.QueryRow(ctx, `SELECT (quantity->>'periodStart')::timestamptz, (quantity->>'periodEnd')::timestamptz FROM billing_ledger
		WHERE workspace_id = $1 AND entry_type = 'period_reset' AND quantity ? 'periodStart' AND quantity ? 'periodEnd' ORDER BY created_at, id LIMIT 1`, b.workspaceID).Scan(&start, &end)
	if errors.Is(err, pgx.ErrNoRows) {
		return start, end, false, nil
	}
	if err != nil {
		return start, end, false, fmt.Errorf("read the first period: %w", err)
	}
	return start, end, true, nil
}

// LedgerKeyExists reports whether an entry with this idempotency key was already written.
func (b *BillingTx) LedgerKeyExists(ctx context.Context, key string) (bool, error) {
	var exists bool
	if err := b.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM billing_ledger WHERE idempotency_key = $1)`, key).Scan(&exists); err != nil {
		return false, fmt.Errorf("check ledger key: %w", err)
	}
	return exists, nil
}

// LedgerHasEntryType reports whether the workspace ledger has any entry of entryType.
func (b *BillingTx) LedgerHasEntryType(ctx context.Context, entryType string) (bool, error) {
	var exists bool
	if err := b.tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM billing_ledger WHERE workspace_id = $1 AND entry_type = $2)`,
		b.workspaceID, entryType).Scan(&exists); err != nil {
		return false, fmt.Errorf("check ledger entry type: %w", err)
	}
	return exists, nil
}

// BillingLedgerHasEntryTypes reports whether the workspace ledger has any entry whose type is in
// entryTypes, without taking a write lock on billing_accounts.
func (d *DB) BillingLedgerHasEntryTypes(ctx context.Context, workspaceID string, entryTypes ...string) (bool, error) {
	if len(entryTypes) == 0 {
		return false, nil
	}
	var exists bool
	if err := d.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM billing_ledger WHERE workspace_id = $1 AND entry_type = ANY($2))`,
		workspaceID, entryTypes).Scan(&exists); err != nil {
		return false, fmt.Errorf("check ledger entry types: %w", err)
	}
	return exists, nil
}

// InsertLedger appends an entry. It returns inserted=false (and no error) when the
// idempotency key already exists.
func (b *BillingTx) InsertLedger(ctx context.Context, e BillingLedgerEntry) (BillingLedgerEntry, bool, error) {
	if e.IdempotencyKey == "" {
		return BillingLedgerEntry{}, false, errors.New("ledger entry needs an idempotency key")
	}
	quantity := e.Quantity
	if quantity == nil {
		quantity = map[string]any{}
	}
	qJSON, err := json.Marshal(quantity)
	if err != nil {
		return BillingLedgerEntry{}, false, fmt.Errorf("marshal ledger quantity: %w", err)
	}
	createdAt := e.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now()
	}
	e.WorkspaceID = b.workspaceID
	err = b.tx.QueryRow(ctx, `
		INSERT INTO billing_ledger (
			workspace_id, entry_type, source, amount_micros, machine_minutes, quantity,
			machine_id, thread_id, turn_id, user_id, api_key_id, model_key, description,
			idempotency_key, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
		ON CONFLICT (idempotency_key) DO NOTHING
		RETURNING id, created_at
	`, e.WorkspaceID, e.EntryType, e.Source, e.AmountMicros, e.MachineMinutes, qJSON,
		e.MachineID, e.ThreadID, e.TurnID, e.UserID, e.APIKeyID, e.ModelKey, e.Description,
		e.IdempotencyKey, createdAt.UTC()).Scan(&e.ID, &e.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return BillingLedgerEntry{}, false, nil
	}
	if err != nil {
		return BillingLedgerEntry{}, false, fmt.Errorf("insert ledger entry: %w", err)
	}
	e.CreatedAt = e.CreatedAt.UTC()
	e.Quantity = quantity
	return e, true, nil
}

// MeterCursor returns how far a machine's awake time has been billed (billing_meter_cursors).
func (b *BillingTx) MeterCursor(ctx context.Context, machineID string) (time.Time, bool, error) {
	var until time.Time
	err := b.tx.QueryRow(ctx, `SELECT billed_until FROM billing_meter_cursors WHERE machine_id = $1 FOR UPDATE`, machineID).Scan(&until)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, fmt.Errorf("read meter cursor: %w", err)
	}
	return until.UTC(), true, nil
}

// SetMeterCursor moves a machine's cursor forward to until. It is a no-op for machine ids
// without a machines row (the cursor table references machines).
func (b *BillingTx) SetMeterCursor(ctx context.Context, machineID string, until time.Time) error {
	if _, err := b.tx.Exec(ctx, `
		INSERT INTO billing_meter_cursors (machine_id, billed_until, updated_at)
		SELECT $1, $2, NOW() WHERE EXISTS (SELECT 1 FROM machines WHERE id = $1)
		ON CONFLICT (machine_id) DO UPDATE SET
			billed_until = GREATEST(billing_meter_cursors.billed_until, EXCLUDED.billed_until),
			updated_at = NOW()
	`, machineID, until.UTC()); err != nil {
		return fmt.Errorf("set meter cursor: %w", err)
	}
	return nil
}

const billingLedgerColumns = `id, workspace_id, entry_type, source, amount_micros, machine_minutes, quantity,
	machine_id, thread_id, turn_id, user_id, api_key_id, model_key, description, idempotency_key, created_at`

// ListBillingLedger returns the newest entries first. before > 0 pages to ids below it.
func (d *DB) ListBillingLedger(ctx context.Context, workspaceID string, limit int, before int64, without []string) ([]BillingLedgerEntry, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := d.pool.Query(ctx, `
		SELECT `+billingLedgerColumns+`
		FROM billing_ledger
		WHERE workspace_id = $1 AND ($2::bigint <= 0 OR id < $2) AND NOT entry_type = ANY($4::text[])
		ORDER BY id DESC
		LIMIT $3
	`, workspaceID, before, limit, without)
	if err != nil {
		return nil, fmt.Errorf("list billing ledger: %w", err)
	}
	defer rows.Close()
	out := make([]BillingLedgerEntry, 0, limit)
	for rows.Next() {
		var e BillingLedgerEntry
		var qJSON []byte
		if err := rows.Scan(&e.ID, &e.WorkspaceID, &e.EntryType, &e.Source, &e.AmountMicros, &e.MachineMinutes, &qJSON,
			&e.MachineID, &e.ThreadID, &e.TurnID, &e.UserID, &e.APIKeyID, &e.ModelKey, &e.Description,
			&e.IdempotencyKey, &e.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan billing ledger: %w", err)
		}
		if len(qJSON) > 0 {
			_ = json.Unmarshal(qJSON, &e.Quantity)
		}
		if len(e.Quantity) == 0 {
			e.Quantity = nil
		}
		e.CreatedAt = e.CreatedAt.UTC()
		out = append(out, e)
	}
	return out, rows.Err()
}

// BillingUsageRows groups machine_time and model_usage entries in [from, to) by groupBy:
// day (UTC YYYY-MM-DD), model, machine, thread or member.
func (d *DB) BillingUsageRows(ctx context.Context, workspaceID string, from, to time.Time, groupBy string) ([]BillingUsageRow, error) {
	var keyExpr string
	switch groupBy {
	case "day":
		keyExpr = `to_char(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD')`
	case "model":
		keyExpr = `model_key`
	case "machine":
		keyExpr = `machine_id`
	case "thread":
		keyExpr = `thread_id`
	case "member":
		keyExpr = `user_id`
	default:
		return nil, fmt.Errorf("unknown usage grouping %q", groupBy)
	}
	rows, err := d.pool.Query(ctx, `
		SELECT `+keyExpr+` AS key,
			COALESCE(SUM(machine_minutes) FILTER (WHERE entry_type = 'machine_time'), 0)::bigint,
			COALESCE(SUM(COALESCE((quantity->>'awakeSeconds')::bigint, 0)) FILTER (WHERE entry_type = 'machine_time'), 0)::bigint,
			COALESCE(SUM(-amount_micros) FILTER (WHERE entry_type = 'machine_time'), 0)::bigint,
			COALESCE(SUM(-amount_micros) FILTER (WHERE entry_type = 'model_usage'), 0)::bigint,
			COALESCE(SUM(COALESCE((quantity->>'inputTokens')::bigint, 0)) FILTER (WHERE entry_type = 'model_usage'), 0)::bigint,
			COALESCE(SUM(COALESCE((quantity->>'outputTokens')::bigint, 0)) FILTER (WHERE entry_type = 'model_usage'), 0)::bigint,
			COALESCE(SUM(COALESCE((quantity->>'inputTokens')::bigint, 0) + COALESCE((quantity->>'outputTokens')::bigint, 0))
				FILTER (WHERE entry_type = 'model_usage' AND source = 'external'), 0)::bigint
		FROM billing_ledger
		WHERE workspace_id = $1 AND created_at >= $2 AND created_at < $3
			AND entry_type IN ('machine_time', 'model_usage')
		GROUP BY 1
		ORDER BY 1
	`, workspaceID, from.UTC(), to.UTC())
	if err != nil {
		return nil, fmt.Errorf("billing usage: %w", err)
	}
	defer rows.Close()
	out := make([]BillingUsageRow, 0)
	for rows.Next() {
		var r BillingUsageRow
		if err := rows.Scan(&r.Key, &r.MachineMinutes, &r.AwakeSeconds, &r.MachineMicros, &r.ModelMicros,
			&r.InputTokens, &r.OutputTokens, &r.BYOKTokens); err != nil {
			return nil, fmt.Errorf("scan billing usage: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// BillingUsageLabels returns display names for usage keys: machine names or member names. Other groupings have no labels
// here: who may read a thread's title depends on the reader (billing.ThreadsForReader).
func (d *DB) BillingUsageLabels(ctx context.Context, groupBy string, keys []string) (map[string]string, error) {
	var q string
	switch groupBy {
	case "machine":
		q = `SELECT id, name FROM machines WHERE id = ANY($1)`
	case "member":
		q = `SELECT id, name FROM users WHERE id = ANY($1)`
	default:
		return map[string]string{}, nil
	}
	out := make(map[string]string, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, q, keys)
	if err != nil {
		return nil, fmt.Errorf("billing usage labels: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, label string
		if err := rows.Scan(&id, &label); err != nil {
			return nil, fmt.Errorf("scan billing usage label: %w", err)
		}
		out[id] = label
	}
	return out, rows.Err()
}

// BillingAwakeMemoryGB sums the memory of the workspace's machines in awakeStates, using
// sizeMemoryGB (machines.Sizes) to map each machine's size to GB.
func (d *DB) BillingAwakeMemoryGB(ctx context.Context, workspaceID string, sizeMemoryGB map[string]int, awakeStates []string) (int, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT size, COUNT(*) FROM machines
		WHERE workspace_id = $1 AND deleted_at IS NULL AND state = ANY($2)
		GROUP BY size
	`, workspaceID, awakeStates)
	if err != nil {
		return 0, fmt.Errorf("awake machine memory: %w", err)
	}
	defer rows.Close()
	total := 0
	for rows.Next() {
		var size string
		var n int
		if err := rows.Scan(&size, &n); err != nil {
			return 0, fmt.Errorf("scan awake machine memory: %w", err)
		}
		total += sizeMemoryGB[size] * n
	}
	return total, rows.Err()
}
