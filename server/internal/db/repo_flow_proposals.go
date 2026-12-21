package db

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// MaxPendingFlowProposals bounds a flow's review queue.
const MaxPendingFlowProposals = 20

// NormalizeFlowProposalKind canonicalizes a proposal kind ("" → other).
func NormalizeFlowProposalKind(raw string) string {
	switch k := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(raw, "-", "_"))); k {
	case "add", "add_step":
		return "add_step"
	case "split", "split_step":
		return "split_step"
	case "reorder", "move", "move_step":
		return "reorder"
	case "drop", "drop_step", "remove", "remove_step":
		return "drop_step"
	default:
		return "other"
	}
}

func scanFlowProposal(row pgx.Row) (protocol.FlowProposal, error) {
	var p protocol.FlowProposal
	var spec []byte
	var state, fromKind string
	var createdAt time.Time
	var decidedAt *time.Time
	err := row.Scan(&p.ID, &p.FlowID, &p.Kind, &p.Summary, &p.Detail, &p.StepKey, &spec, &state,
		&fromKind, &p.FromID, &p.FromName, &p.FromThreadCode, &p.DecidedByName, &createdAt, &decidedAt)
	if err != nil {
		return protocol.FlowProposal{}, err
	}
	p.State = protocol.FlowProposalState(state)
	p.FromKind = protocol.IssueActorKind(fromKind)
	p.CreatedAt = formatTS(createdAt)
	if decidedAt != nil {
		p.DecidedAt = formatTS(*decidedAt)
	}
	if len(spec) > 0 && string(spec) != "null" {
		var s protocol.ApplyFlowSpecRequest
		if json.Unmarshal(spec, &s) == nil {
			p.Spec = &s
		}
	}
	return p, nil
}

const flowProposalCols = `p.id, p.flow_id, p.kind, p.summary, p.detail, p.step_key, p.spec, p.state,
	p.from_kind, p.from_id, p.from_name, COALESCE(t.code, ''), p.decided_by_name, p.created_at, p.decided_at`

const flowProposalFrom = `FROM flow_proposals p LEFT JOIN threads t ON t.id = p.from_id`

// CreateFlowProposal queues a change for the captain, attributed to the actor in ctx.
func (d *DB) CreateFlowProposal(ctx context.Context, flowID string, in protocol.CreateFlowProposalRequest) (protocol.FlowProposal, error) {
	summary := strings.TrimSpace(in.Summary)
	if summary == "" {
		return protocol.FlowProposal{}, flowInvalid("a proposal needs a one-line summary")
	}
	tx, w, err := d.beginFlowWrite(ctx, flowID)
	if err != nil {
		return protocol.FlowProposal{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var pending int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM flow_proposals WHERE flow_id = $1 AND state = 'pending'`, flowID).Scan(&pending); err != nil {
		return protocol.FlowProposal{}, err
	}
	if pending >= MaxPendingFlowProposals {
		return protocol.FlowProposal{}, flowInvalid("this flow already has %d proposals waiting for the captain", pending)
	}
	var spec []byte
	if in.Spec != nil {
		if spec, err = json.Marshal(in.Spec); err != nil {
			return protocol.FlowProposal{}, err
		}
	}
	id := uuid.NewString()
	if _, err := tx.Exec(ctx, `
		INSERT INTO flow_proposals (id, flow_id, workspace_id, kind, summary, detail, step_key, spec, state,
			from_kind, from_id, from_name, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'pending', $9, $10, $11, $12)`,
		id, flowID, w.workspaceID, NormalizeFlowProposalKind(in.Kind), summary, strings.TrimSpace(in.Detail),
		NormalizeFlowStepKey(in.StepKey), spec, string(w.actor.Kind), w.actor.ID, w.actor.Name, w.now); err != nil {
		return protocol.FlowProposal{}, fmt.Errorf("insert flow proposal: %w", err)
	}
	if err := w.emit(ctx, protocol.FlowEventProposed, NormalizeFlowStepKey(in.StepKey), "", summary); err != nil {
		return protocol.FlowProposal{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE flows SET updated_at = NOW() WHERE id = $1`, flowID); err != nil {
		return protocol.FlowProposal{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return protocol.FlowProposal{}, err
	}
	return d.GetFlowProposal(ctx, id)
}

// GetFlowProposal loads one proposal.
func (d *DB) GetFlowProposal(ctx context.Context, id string) (protocol.FlowProposal, error) {
	p, err := scanFlowProposal(d.pool.QueryRow(ctx, `SELECT `+flowProposalCols+` `+flowProposalFrom+` WHERE p.id = $1`, id))
	return p, mapNotFound(err)
}

// DecideFlowProposal accepts (applying its spec, if any, in the same transaction) or declines a
// pending proposal.
func (d *DB) DecideFlowProposal(ctx context.Context, flowID, proposalID string, accept bool) (protocol.FlowProposal, error) {
	tx, w, err := d.beginFlowWrite(ctx, flowID)
	if err != nil {
		return protocol.FlowProposal{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	cur, err := scanFlowProposal(tx.QueryRow(ctx, `SELECT `+flowProposalCols+` `+flowProposalFrom+`
		WHERE p.id = $1 AND p.flow_id = $2 FOR UPDATE OF p`, proposalID, flowID))
	if err != nil {
		return protocol.FlowProposal{}, mapNotFound(err)
	}
	if cur.State != protocol.FlowProposalPending {
		return protocol.FlowProposal{}, flowInvalid("this proposal was already %s", cur.State)
	}
	state, kind := protocol.FlowProposalDeclined, protocol.FlowEventDeclined
	if accept {
		state, kind = protocol.FlowProposalAccepted, protocol.FlowEventAccepted
		if cur.Spec != nil && len(cur.Spec.Steps) > 0 {
			steps := make([]FlowStepInput, 0, len(cur.Spec.Steps))
			for _, sp := range cur.Spec.Steps {
				steps = append(steps, FlowStepInput{Key: sp.Key, Title: sp.Title, After: sp.After, HasAfter: sp.After != nil,
					Status: sp.Status, Note: sp.Note, HasNote: sp.Note != ""})
			}
			if err := applyFlowStepsTx(ctx, tx, w, flowID, steps, cur.Spec.Prune, false); err != nil {
				return protocol.FlowProposal{}, err
			}
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE flow_proposals SET state = $2, decided_by_name = $3, decided_at = NOW() WHERE id = $1`,
		proposalID, string(state), w.actor.Name); err != nil {
		return protocol.FlowProposal{}, err
	}
	if err := w.emit(ctx, kind, cur.StepKey, "", cur.Summary); err != nil {
		return protocol.FlowProposal{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE flows SET updated_at = NOW() WHERE id = $1`, flowID); err != nil {
		return protocol.FlowProposal{}, err
	}
	if err := d.commitAndSettleFlow(ctx, tx, flowID); err != nil {
		return protocol.FlowProposal{}, err
	}
	return d.GetFlowProposal(ctx, proposalID)
}

// hydrateFlowProposals attaches each flow's pending proposals, oldest first.
func (d *DB) hydrateFlowProposals(ctx context.Context, flows []protocol.Flow, ids []string, idx map[string]int) error {
	rows, err := d.pool.Query(ctx, `SELECT `+flowProposalCols+` `+flowProposalFrom+`
		WHERE p.flow_id = ANY($1) AND p.state = 'pending' ORDER BY p.created_at ASC`, ids)
	if err != nil {
		return fmt.Errorf("load flow proposals: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		p, err := scanFlowProposal(rows)
		if err != nil {
			return fmt.Errorf("scan flow proposal: %w", err)
		}
		if i, ok := idx[p.FlowID]; ok {
			flows[i].Proposals = append(flows[i].Proposals, p)
		}
	}
	return rows.Err()
}
