package db

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type storedStep struct {
	id, key, title, override, note, issueID, threadID string
	position                                          int
	after                                             []string
}

func loadStepsTx(ctx context.Context, tx pgx.Tx, flowID string) (map[string]*storedStep, []string, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, key, title, position, COALESCE(status_override, ''), note,
			COALESCE(issue_id, ''), COALESCE(thread_id, '')
		FROM flow_steps WHERE flow_id = $1 ORDER BY position ASC, key ASC`, flowID)
	if err != nil {
		return nil, nil, fmt.Errorf("load flow steps: %w", err)
	}
	byKey := make(map[string]*storedStep)
	var order []string
	byID := make(map[string]*storedStep)
	for rows.Next() {
		s := &storedStep{}
		if err := rows.Scan(&s.id, &s.key, &s.title, &s.position, &s.override, &s.note, &s.issueID, &s.threadID); err != nil {
			rows.Close()
			return nil, nil, fmt.Errorf("scan flow step: %w", err)
		}
		byKey[s.key] = s
		byID[s.id] = s
		order = append(order, s.key)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	erows, err := tx.Query(ctx, `SELECT from_step_id, to_step_id FROM flow_edges WHERE flow_id = $1`, flowID)
	if err != nil {
		return nil, nil, fmt.Errorf("load flow edges: %w", err)
	}
	for erows.Next() {
		var from, to string
		if err := erows.Scan(&from, &to); err != nil {
			erows.Close()
			return nil, nil, err
		}
		if f, ok := byID[from]; ok {
			if t, ok := byID[to]; ok {
				t.after = append(t.after, f.key)
			}
		}
	}
	erows.Close()
	return byKey, order, erows.Err()
}

// applyFlowStepsTx upserts steps by key and rewrites edges. With prune, stored steps absent
// from specs are removed. creating=true writes step_added events without the noise of per-field
// changes.
func applyFlowStepsTx(ctx context.Context, tx pgx.Tx, w *flowEventWriter, flowID string, specs []FlowStepInput, prune, creating bool) error {
	byKey, order, err := loadStepsTx(ctx, tx, flowID)
	if err != nil {
		return err
	}
	seen := make(map[string]bool, len(specs))
	maxPos := 0
	for _, s := range byKey {
		if s.position > maxPos {
			maxPos = s.position
		}
	}
	// Validate keys and the resulting graph before writing anything.
	finalAfter := make(map[string][]string, len(byKey)+len(specs))
	for k, s := range byKey {
		finalAfter[k] = append([]string(nil), s.after...)
	}
	for i := range specs {
		sp := &specs[i]
		sp.Key = NormalizeFlowStepKey(sp.Key)
		if sp.Key == "" {
			return flowInvalid("step %d: key is required (letters, digits, '-')", i+1)
		}
		if seen[sp.Key] {
			return flowInvalid("step %q is listed twice", sp.Key)
		}
		seen[sp.Key] = true
		if _, exists := byKey[sp.Key]; !exists && strings.TrimSpace(sp.Title) == "" {
			return flowInvalid("step %q needs a title", sp.Key)
		}
		if sp.Status != "" {
			st := protocol.NormalizeFlowStepStatus(sp.Status)
			if st != "" && !protocol.IsValidFlowStepOverride(st) {
				return flowInvalid("step %q: invalid status %q (needs_you, todo, in_progress, in_review, done, cancelled, auto)", sp.Key, sp.Status)
			}
		}
		if sp.HasAfter {
			var after []string
			for _, a := range sp.After {
				a = NormalizeFlowStepKey(a)
				if a == "" || a == sp.Key {
					continue
				}
				after = append(after, a)
			}
			finalAfter[sp.Key] = dedupeStrings(after)
		} else if _, ok := finalAfter[sp.Key]; !ok {
			finalAfter[sp.Key] = nil
		}
	}
	if prune {
		for k := range finalAfter {
			if !seen[k] {
				delete(finalAfter, k)
			}
		}
		for k, after := range finalAfter {
			kept := after[:0]
			for _, a := range after {
				if _, ok := finalAfter[a]; ok {
					kept = append(kept, a)
				}
			}
			finalAfter[k] = kept
		}
	}
	if len(finalAfter) > MaxFlowSteps {
		return flowInvalid("a flow has at most %d steps", MaxFlowSteps)
	}
	for k, after := range finalAfter {
		for _, a := range after {
			if _, ok := finalAfter[a]; !ok {
				return flowInvalid("step %q waits on unknown step %q", k, a)
			}
		}
	}
	if at, cyclic := flowHasCycle(finalAfter); cyclic {
		return flowInvalid("steps form a cycle through %q", at)
	}

	now := w.now
	if prune {
		for _, k := range order {
			if seen[k] {
				continue
			}
			if _, err := tx.Exec(ctx, `DELETE FROM flow_steps WHERE id = $1`, byKey[k].id); err != nil {
				return fmt.Errorf("delete flow step: %w", err)
			}
			if err := w.emit(ctx, protocol.FlowEventStepRemoved, k, byKey[k].title, ""); err != nil {
				return err
			}
			delete(byKey, k)
		}
	}
	for _, sp := range specs {
		cur, exists := byKey[sp.Key]
		override := protocol.NormalizeFlowStepStatus(sp.Status)
		if !exists {
			maxPos++
			s := &storedStep{id: uuid.NewString(), key: sp.Key, title: strings.TrimSpace(sp.Title), position: maxPos,
				override: string(override), note: strings.TrimSpace(sp.Note)}
			if sp.IssueID != "-" {
				s.issueID = sp.IssueID
			}
			if sp.ThreadID != "-" {
				s.threadID = sp.ThreadID
			}
			var started *time.Time
			if s.threadID != "" || override == protocol.IssueStatusInProgress {
				started = &now
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO flow_steps (id, flow_id, key, title, position, status_override, note, issue_id, thread_id,
					started_at, created_at, updated_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $11)`,
				s.id, flowID, s.key, s.title, s.position, nullableString(s.override), s.note,
				nullableString(s.issueID), nullableString(s.threadID), started, now); err != nil {
				if isUniqueViolation(err) {
					return flowInvalid("step %q already exists", s.key)
				}
				return fmt.Errorf("insert flow step: %w", err)
			}
			byKey[s.key] = s
			if err := w.emit(ctx, protocol.FlowEventStepAdded, s.key, "", s.title); err != nil {
				return err
			}
			if !creating && s.override != "" {
				if err := w.emit(ctx, protocol.FlowEventStepStatus, s.key, "", s.override); err != nil {
					return err
				}
			}
			continue
		}
		patch := StepPatch{}
		if t := strings.TrimSpace(sp.Title); t != "" && t != cur.title {
			patch.Title = &t
		}
		if sp.Status != "" && string(override) != cur.override {
			v := string(override)
			patch.Status = &v
		}
		if sp.HasNote {
			n := strings.TrimSpace(sp.Note)
			patch.Note = &n
		}
		if sp.IssueID != "" {
			v := sp.IssueID
			if v == "-" {
				v = ""
			}
			patch.IssueID = &v
		}
		if sp.ThreadID != "" {
			v := sp.ThreadID
			if v == "-" {
				v = ""
			}
			patch.ThreadID = &v
		}
		if err := updateStepTx(ctx, tx, w, cur, patch); err != nil {
			return err
		}
	}
	// Edges: rewrite for every step whose After was given, keeping others.
	for _, sp := range specs {
		if !sp.HasAfter {
			continue
		}
		if err := setStepAfterTx(ctx, tx, w, flowID, byKey, sp.Key, finalAfter[sp.Key], !creating); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE flows SET updated_at = $2 WHERE id = $1`, flowID, now)
	return err
}

// StepPatch is a partial step update; nil keeps the value. IssueID/ThreadID "" clears.
type StepPatch struct {
	Title    *string
	Status   *string
	Note     *string
	IssueID  *string
	ThreadID *string
}

func updateStepTx(ctx context.Context, tx pgx.Tx, w *flowEventWriter, cur *storedStep, p StepPatch) error {
	sets := []string{}
	args := []any{cur.id}
	add := func(col string, v any) {
		args = append(args, v)
		sets = append(sets, fmt.Sprintf("%s = $%d", col, len(args)))
	}
	if p.Title != nil && strings.TrimSpace(*p.Title) != "" && strings.TrimSpace(*p.Title) != cur.title {
		t := strings.TrimSpace(*p.Title)
		add("title", t)
		if err := w.emit(ctx, protocol.FlowEventStepRenamed, cur.key, cur.title, t); err != nil {
			return err
		}
		cur.title = t
	}
	if p.Status != nil {
		st := protocol.NormalizeFlowStepStatus(*p.Status)
		if st != "" && !protocol.IsValidFlowStepOverride(st) {
			return flowInvalid("invalid status %q (needs_you, todo, in_progress, in_review, done, cancelled, auto)", *p.Status)
		}
		if string(st) != cur.override {
			add("status_override", nullableString(string(st)))
			to := string(st)
			if to == "" {
				to = "auto"
			}
			if err := w.emit(ctx, protocol.FlowEventStepStatus, cur.key, cur.override, to); err != nil {
				return err
			}
			switch st {
			case protocol.IssueStatusInProgress:
				sets = append(sets, "started_at = COALESCE(started_at, NOW())", "finished_at = NULL")
			case protocol.IssueStatusDone, protocol.IssueStatusCancelled:
				sets = append(sets, "finished_at = COALESCE(finished_at, NOW())")
			case "":
				sets = append(sets, "finished_at = NULL")
			}
			cur.override = string(st)
		}
	}
	if p.Note != nil {
		n := strings.TrimSpace(*p.Note)
		if n != cur.note {
			add("note", n)
			if n != "" {
				if err := w.emit(ctx, protocol.FlowEventStepNote, cur.key, "", n); err != nil {
					return err
				}
			}
			cur.note = n
		}
	}
	if p.IssueID != nil && strings.TrimSpace(*p.IssueID) != cur.issueID {
		v := strings.TrimSpace(*p.IssueID)
		add("issue_id", nullableString(v))
		code, _ := issueRefTx(ctx, tx, v)
		from, _ := issueRefTx(ctx, tx, cur.issueID)
		if err := w.emit(ctx, protocol.FlowEventStepLinked, cur.key, from, code); err != nil {
			return err
		}
		cur.issueID = v
	}
	if p.ThreadID != nil && strings.TrimSpace(*p.ThreadID) != cur.threadID {
		v := strings.TrimSpace(*p.ThreadID)
		add("thread_id", nullableString(v))
		if v != "" {
			sets = append(sets, "started_at = COALESCE(started_at, NOW())")
		}
		code, _ := threadRefTx(ctx, tx, v)
		from, _ := threadRefTx(ctx, tx, cur.threadID)
		if err := w.emit(ctx, protocol.FlowEventStepLinked, cur.key, from, code); err != nil {
			return err
		}
		cur.threadID = v
	}
	if len(sets) == 0 {
		return nil
	}
	sets = append(sets, "updated_at = NOW()")
	_, err := tx.Exec(ctx, `UPDATE flow_steps SET `+strings.Join(sets, ", ")+` WHERE id = $1`, args...)
	if err != nil {
		return fmt.Errorf("update flow step: %w", err)
	}
	return nil
}

// UpdateFlowStep patches one step. after (when non-nil) replaces its predecessors; before lists
// steps that should now also wait on it.
func (d *DB) UpdateFlowStep(ctx context.Context, flowID, key string, patch StepPatch, after *[]string, before []string) error {
	tx, w, err := d.beginFlowWrite(ctx, flowID)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	byKey, _, err := loadStepsTx(ctx, tx, flowID)
	if err != nil {
		return err
	}
	key = NormalizeFlowStepKey(key)
	cur := byKey[key]
	if cur == nil {
		return ErrNotFound
	}
	if err := updateStepTx(ctx, tx, w, cur, patch); err != nil {
		return err
	}
	if err := rewireTx(ctx, tx, w, flowID, byKey, key, after, before); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE flows SET updated_at = NOW() WHERE id = $1`, flowID); err != nil {
		return err
	}
	return d.commitAndSettleFlow(ctx, tx, flowID)
}

// AddFlowStep inserts one step (after/before wire it into the graph).
func (d *DB) AddFlowStep(ctx context.Context, flowID string, spec FlowStepInput, before []string) error {
	tx, w, err := d.beginFlowWrite(ctx, flowID)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	key := NormalizeFlowStepKey(spec.Key)
	if key == "" {
		key = NormalizeFlowStepKey(spec.Title)
	}
	spec.Key = key
	byKey, _, err := loadStepsTx(ctx, tx, flowID)
	if err != nil {
		return err
	}
	if _, exists := byKey[key]; exists {
		return flowInvalid("step %q already exists (use `ton flows step set`)", key)
	}
	if err := applyFlowStepsTx(ctx, tx, w, flowID, []FlowStepInput{spec}, false, false); err != nil {
		return err
	}
	if len(before) > 0 {
		byKey, _, err = loadStepsTx(ctx, tx, flowID)
		if err != nil {
			return err
		}
		if err := rewireTx(ctx, tx, w, flowID, byKey, key, nil, before); err != nil {
			return err
		}
	}
	return d.commitAndSettleFlow(ctx, tx, flowID)
}

// RemoveFlowStep deletes a step; its successors inherit its predecessors so the chain stays
// connected (a → x → b becomes a → b).
func (d *DB) RemoveFlowStep(ctx context.Context, flowID, key string) error {
	tx, w, err := d.beginFlowWrite(ctx, flowID)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	byKey, _, err := loadStepsTx(ctx, tx, flowID)
	if err != nil {
		return err
	}
	key = NormalizeFlowStepKey(key)
	cur := byKey[key]
	if cur == nil {
		return ErrNotFound
	}
	for k, s := range byKey {
		if k == key || !containsString(s.after, key) {
			continue
		}
		var next []string
		for _, a := range s.after {
			if a != key {
				next = append(next, a)
			}
		}
		next = dedupeStrings(append(next, cur.after...))
		if err := setStepAfterTx(ctx, tx, w, flowID, byKey, k, next, false); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM flow_steps WHERE id = $1`, cur.id); err != nil {
		return fmt.Errorf("delete flow step: %w", err)
	}
	if err := w.emit(ctx, protocol.FlowEventStepRemoved, key, cur.title, ""); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE flows SET updated_at = NOW() WHERE id = $1`, flowID); err != nil {
		return err
	}
	return d.commitAndSettleFlow(ctx, tx, flowID)
}
