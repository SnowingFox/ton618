package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// nextOutcomeCode reserves OC-n in the workspace.
func nextOutcomeCode(ctx context.Context, tx pgx.Tx, workspaceID string) (string, int, error) {
	var num int
	if err := tx.QueryRow(ctx, `UPDATE workspaces SET next_outcome_number = next_outcome_number + 1
		WHERE id = $1 RETURNING next_outcome_number - 1`, workspaceID).Scan(&num); err != nil {
		return "", 0, mapNotFound(err)
	}
	for {
		code := fmt.Sprintf("OC-%d", num)
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM outcomes WHERE workspace_id = $1 AND code = $2)`,
			workspaceID, code).Scan(&exists); err != nil {
			return "", 0, err
		}
		if !exists {
			return code, num, nil
		}
		num++
		if _, err := tx.Exec(ctx, `UPDATE workspaces SET next_outcome_number = $2 WHERE id = $1`, workspaceID, num+1); err != nil {
			return "", 0, err
		}
	}
}

// CreateOutcome stores a proposed (or, for people, tracked) outcome. A proposal also stores a
// pending "approve" request (the card) and, when amounts were suggested, keeps them on it.
func (d *DB) CreateOutcome(ctx context.Context, in NewOutcome) (OutcomeState, error) {
	st, _, err := d.CreateOutcomeIdempotent(ctx, in)
	return st, err
}

// CreateOutcomeIdempotent creates an outcome, or returns the existing live (non-dismissed) outcome
// with created=false when in.IdempotentKickoff is true and the exact command source is already claimed.
func (d *DB) CreateOutcomeIdempotent(ctx context.Context, in NewOutcome) (OutcomeState, bool, error) {
	if in.WorkspaceID == "" {
		in.WorkspaceID = DefaultWorkspaceID
	}
	in.Metric = strings.TrimSpace(in.Metric)
	if in.Metric == "" {
		return OutcomeState{}, false, outcomeInvalid("an outcome needs a metric")
	}
	if len(in.Metric) > 200 {
		return OutcomeState{}, false, outcomeInvalid("metric name is too long")
	}
	in.Direction = protocol.NormalizeOutcomeDirection(in.Direction)
	if in.Direction == "" {
		return OutcomeState{}, false, outcomeInvalid("direction is lower or higher")
	}
	in.Cadence = protocol.NormalizeOutcomeCadence(in.Cadence)
	if in.Cadence == "invalid" {
		return OutcomeState{}, false, outcomeInvalid("cadence is hourly, daily or weekly")
	}
	in.Kind = protocol.NormalizeOutcomeKind(in.Kind)
	switch in.Kind {
	case "invalid":
		return OutcomeState{}, false, outcomeInvalid("kind is one_time or ongoing")
	case "":
		in.Kind = protocol.OutcomeKindOneTime
	}
	in.SuggestPeriod = protocol.NormalizeBudgetPeriod(in.SuggestPeriod)
	if in.SuggestPeriod == "invalid" {
		return OutcomeState{}, false, outcomeInvalid("recurring period is weekly or monthly")
	}
	if err := validAmount(in.SuggestOneTime); err != nil {
		return OutcomeState{}, false, err
	}
	if err := validAmount(in.SuggestRecurring); err != nil {
		return OutcomeState{}, false, err
	}
	if in.SuggestRecurring > 0 && in.SuggestPeriod == "" {
		in.SuggestPeriod = "monthly"
	}
	tiers, err := normalizeBudgetTiers(in.BudgetTiers, in.SuggestOneTime, in.SuggestRecurring, in.SuggestPeriod)
	if err != nil {
		return OutcomeState{}, false, err
	}
	in.Proof = strings.TrimSpace(in.Proof)
	if len(in.Proof) > 1000 {
		return OutcomeState{}, false, outcomeInvalid("proof is too long (1000 characters at most)")
	}
	in.Machine = strings.TrimSpace(in.Machine)
	if len(in.Machine) > 120 {
		return OutcomeState{}, false, outcomeInvalid("machine is too long")
	}
	in.MachineLabel = strings.TrimSpace(in.MachineLabel)
	if in.MachineLabel == "" && in.Machine != "" {
		in.MachineLabel = protocol.FormatOutcomeMachineLabel(in.Machine)
	}
	in.MachineLabel = truncateUTF8(in.MachineLabel, 160)
	in.Models = strings.TrimSpace(in.Models)
	if len(in.Models) > 200 {
		return OutcomeState{}, false, outcomeInvalid("models is too long")
	}
	summary := strings.TrimSpace(in.Summary)
	if summary == "" {
		summary = strings.TrimSpace(in.Goal)
	}
	summary = truncateUTF8(summary, 2000)
	if err := validNumber(in.Baseline, "baseline"); err != nil {
		return OutcomeState{}, false, err
	}
	if err := validNumber(in.Target, "target"); err != nil {
		return OutcomeState{}, false, err
	}
	if in.Status == "" {
		in.Status = protocol.OutcomeProposed
	}
	if in.Status != protocol.OutcomeProposed && in.Status != protocol.OutcomeScoping {
		return OutcomeState{}, false, outcomeInvalid("a new outcome is proposed or scoping")
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = in.Metric
	}
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return OutcomeState{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Lock the workspace row up front (same lock nextOutcomeCode takes) so concurrent proposals
	// serialize cleanly and an idempotent retry never burns a workspace OC-n code.
	var wsLocked string
	if err := tx.QueryRow(ctx, `SELECT id FROM workspaces WHERE id = $1 FOR UPDATE`, in.WorkspaceID).Scan(&wsLocked); err != nil {
		return OutcomeState{}, false, mapNotFound(err)
	}

	// Resolve kickoff strictly for the calling command source (never scanning older turns by recency).
	kickoff := in.Kickoff
	if kickoff == nil && in.KickoffSource != nil && strings.TrimSpace(in.KickoffSource.TurnID) != "" {
		kickoff, err = resolveOutcomeKickoffForTurnTx(ctx, tx, in.CaptainID, in.KickoffSource.TurnID, in.KickoffSource.SteerID)
		if err != nil {
			return OutcomeState{}, false, err
		}
	}
	if kickoff != nil && kickoff.TurnID != "" {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('outcome_kickoff_captain'), hashtext($1))`, in.CaptainID); err != nil {
			return OutcomeState{}, false, fmt.Errorf("lock captain kickoff: %w", err)
		}
		var existingID string
		err := tx.QueryRow(ctx, `
			SELECT id FROM outcomes
			WHERE captain_id = $1 AND kickoff_turn_id = $2 AND kickoff_steer_id = $3 AND status <> 'dismissed'
			ORDER BY created_at ASC LIMIT 1`,
			in.CaptainID, kickoff.TurnID, kickoff.SteerID).Scan(&existingID)
		if err == nil && existingID != "" {
			if in.IdempotentKickoff {
				_ = tx.Rollback(ctx)
				st, gErr := d.GetOutcome(ctx, in.WorkspaceID, existingID)
				return st, false, gErr
			}
			kickoff = nil
		} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return OutcomeState{}, false, fmt.Errorf("check outcome kickoff claim: %w", err)
		}
	}

	code, num, err := nextOutcomeCode(ctx, tx, in.WorkspaceID)
	if err != nil {
		return OutcomeState{}, false, err
	}
	actor := issueActorFromContext(ctx)
	id := uuid.NewString()
	now := time.Now().UTC()
	var approvedID, approvedName string
	var approvedAt, spendSince *time.Time
	if in.Status == protocol.OutcomeScoping {
		approvedID, approvedName, approvedAt, spendSince = actor.ID, actor.Name, &now, &now
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO outcomes (id, workspace_id, captain_id, code, number, title, goal, metric, unit, direction,
			baseline, target, status, cadence, created_by_kind, created_by_id, created_by_name,
			approved_by_id, approved_by_name, approved_at, spend_since, created_at, updated_at, goal_kind,
			proof, machine, machine_label, models)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$22,$23,$24,$25,$26,$27)`,
		id, in.WorkspaceID, in.CaptainID, code, num, title, strings.TrimSpace(in.Goal), in.Metric,
		strings.TrimSpace(in.Unit), in.Direction, in.Baseline, in.Target, string(in.Status), in.Cadence,
		string(actor.Kind), actor.ID, actor.Name, approvedID, approvedName, approvedAt, spendSince, now, in.Kind,
		in.Proof, in.Machine, in.MachineLabel, in.Models); err != nil {
		return OutcomeState{}, false, fmt.Errorf("insert outcome: %w", err)
	}
	if in.Baseline != nil && in.Status == protocol.OutcomeScoping {
		// A tracked outcome starts its history at the baseline.
		if err := insertReadingTx(ctx, tx, id, *in.Baseline, "baseline", "", now, actor); err != nil {
			return OutcomeState{}, false, err
		}
	}
	if k := kickoff; k != nil && k.ThreadID != "" && k.TurnID != "" {
		if _, err := tx.Exec(ctx, `UPDATE outcomes SET kickoff_thread_id = $2, kickoff_turn_id = $3, kickoff_steer_id = $4 WHERE id = $1`,
			id, k.ThreadID, k.TurnID, k.SteerID); err != nil {
			return OutcomeState{}, false, fmt.Errorf("link outcome kickoff: %w", err)
		}
		// First in the Activity: when (and where) the person asked for it.
		data, _ := json.Marshal(map[string]any{"threadId": k.ThreadID, "turnId": k.TurnID, "steerId": k.SteerID})
		if _, err := tx.Exec(ctx, `INSERT INTO outcome_events (id, outcome_id, workspace_id, kind, actor_kind, actor_id,
			actor_name, summary, data, created_at) VALUES ($1,$2,$3,'started_from_chat','user','','','',$4,$5)`,
			uuid.NewString(), id, in.WorkspaceID, data, k.At); err != nil {
			return OutcomeState{}, false, fmt.Errorf("insert outcome kickoff event: %w", err)
		}
	}
	if err := emitOutcomeEventTx(ctx, tx, id, in.WorkspaceID, actor, string(in.Status), "", map[string]any{
		"metric": in.Metric, "baseline": in.Baseline, "target": in.Target, "kind": in.Kind,
	}); err != nil {
		return OutcomeState{}, false, err
	}
	if in.Status == protocol.OutcomeProposed {
		suggested, _ := protocol.SuggestedOutcomeTier(tiers)
		payload := map[string]any{
			"metric":     in.Metric,
			"unit":       in.Unit,
			"direction":  in.Direction,
			"kind":       in.Kind,
			"tiers":      tiers,
			"oneTimeUsd": suggested.OneTimeUSD,
		}
		// Only set top-level recurringUsd when it is a proposal-wide default (not from a single mixed tier).
		if in.SuggestRecurring > 0 {
			payload["recurringUsd"] = in.SuggestRecurring
			payload["recurringPeriod"] = in.SuggestPeriod
		}
		if in.Baseline != nil {
			payload["baseline"] = *in.Baseline
		}
		if in.Target != nil {
			payload["target"] = *in.Target
		}
		if in.Cadence != "" {
			payload["cadence"] = in.Cadence
		}
		if summary != "" {
			payload["summary"] = summary
		}
		if in.Machine != "" {
			payload["machine"] = in.Machine
		}
		if in.MachineLabel != "" {
			payload["machineLabel"] = in.MachineLabel
		}
		if in.Models != "" {
			payload["models"] = in.Models
		}
		if in.Proof != "" {
			payload["proof"] = in.Proof
		}
		if _, err := insertRequestTx(ctx, tx, id, in.WorkspaceID, "approve", payload, in.ThreadID, in.TurnID, actor); err != nil {
			return OutcomeState{}, false, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return OutcomeState{}, false, err
	}
	st, err := d.GetOutcome(ctx, in.WorkspaceID, id)
	return st, true, err
}

func normalizeBudgetTiers(in []protocol.OutcomeBudgetTier, fallbackOneTime, fallbackRec float64, fallbackPeriod string) ([]protocol.OutcomeBudgetTier, error) {
	generated := len(in) == 0
	if generated {
		in = protocol.DefaultOutcomeBudgetTiers(fallbackOneTime, fallbackRec, fallbackPeriod)
	}
	if len(in) > 3 {
		return nil, outcomeInvalid("at most 3 budget tiers may be proposed (Custom is always option 4)")
	}
	out := make([]protocol.OutcomeBudgetTier, 0, len(in))
	suggestedIdx := -1
	for i, t := range in {
		if err := validAmount(t.OneTimeUSD); err != nil {
			return nil, err
		}
		if err := validAmount(t.RecurringUSD); err != nil {
			return nil, err
		}
		rec := t.RecurringUSD
		period := protocol.NormalizeBudgetPeriod(t.RecurringPeriod)
		if period == "invalid" {
			return nil, outcomeInvalid("tier %d: recurring period is weekly or monthly", i+1)
		}
		if !generated && rec == 0 && fallbackRec > 0 {
			rec = fallbackRec
			period = fallbackPeriod
		}
		if rec > 0 && period == "" {
			period = "monthly"
		}
		if t.OneTimeUSD == 0 && rec == 0 {
			return nil, outcomeInvalid("tier %d: budget amount must be greater than $0", i+1)
		}
		label := strings.TrimSpace(t.Label)
		if label == "" {
			label = fmt.Sprintf("Tier %d", i+1)
		}
		label = truncateUTF8(label, 100)
		isSuggested := t.Suggested && suggestedIdx < 0
		if isSuggested {
			suggestedIdx = i
		}
		out = append(out, protocol.OutcomeBudgetTier{
			OneTimeUSD:      t.OneTimeUSD,
			RecurringUSD:    rec,
			RecurringPeriod: period,
			Label:           label,
			Suggested:       isSuggested,
		})
	}
	out = protocol.DedupeOutcomeBudgetTiers(out)
	hasSuggested := false
	for _, t := range out {
		if t.Suggested {
			hasSuggested = true
			break
		}
	}
	if !hasSuggested && len(out) > 0 {
		out[len(out)/2].Suggested = true
	}
	return out, nil
}

func validAmount(v float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > protocol.MaxOutcomeBudgetUSD {
		return outcomeInvalid("budget amounts are between $0 and $1,000,000")
	}
	return nil
}

// truncateUTF8 caps s at maxRunes Unicode code points without splitting multi-byte UTF-8 sequences.
func truncateUTF8(s string, maxRunes int) string {
	if maxRunes <= 0 || len(s) <= maxRunes {
		return s
	}
	n := 0
	for i := range s {
		if n == maxRunes {
			return s[:i]
		}
		n++
	}
	return s
}

func validNumber(v *float64, name string) error {
	if v != nil && (math.IsNaN(*v) || math.IsInf(*v, 0)) {
		return outcomeInvalid("%s must be a number", name)
	}
	return nil
}

func firstNonEmptyOutcomeStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
