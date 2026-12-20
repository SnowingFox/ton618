package db

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func setStepAfterTx(ctx context.Context, tx pgx.Tx, w *flowEventWriter, flowID string, byKey map[string]*storedStep, key string, after []string, emit bool) error {
	s := byKey[key]
	if s == nil {
		return flowInvalid("unknown step %q", key)
	}
	before := append([]string(nil), s.after...)
	sort.Strings(before)
	next := append([]string(nil), after...)
	sort.Strings(next)
	if strings.Join(before, ",") == strings.Join(next, ",") {
		return nil
	}
	if _, err := tx.Exec(ctx, `DELETE FROM flow_edges WHERE flow_id = $1 AND to_step_id = $2`, flowID, s.id); err != nil {
		return fmt.Errorf("clear flow edges: %w", err)
	}
	for _, a := range next {
		pred := byKey[a]
		if pred == nil {
			return flowInvalid("step %q waits on unknown step %q", key, a)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO flow_edges (flow_id, from_step_id, to_step_id) VALUES ($1, $2, $3)
			ON CONFLICT DO NOTHING`, flowID, pred.id, s.id); err != nil {
			return fmt.Errorf("insert flow edge: %w", err)
		}
	}
	s.after = next
	if emit {
		return w.emit(ctx, protocol.FlowEventStepDeps, key, strings.Join(before, ","), strings.Join(next, ","))
	}
	return nil
}

// rewireTx sets key's predecessors (after != nil) and makes each step in before wait on key.
// Inserting between a step and its successor ("--after a --before b" where b waits on a) drops
// the now-redundant direct edge a→b so the chain reads a → key → b.
func rewireTx(ctx context.Context, tx pgx.Tx, w *flowEventWriter, flowID string, byKey map[string]*storedStep, key string, after *[]string, before []string) error {
	graph := make(map[string][]string, len(byKey))
	for k, s := range byKey {
		graph[k] = append([]string(nil), s.after...)
	}
	if after != nil {
		var next []string
		for _, a := range *after {
			a = NormalizeFlowStepKey(a)
			if a == "" || a == key {
				continue
			}
			if _, ok := byKey[a]; !ok {
				return flowInvalid("unknown step %q", a)
			}
			next = append(next, a)
		}
		graph[key] = dedupeStrings(next)
	}
	changedBefore := map[string]bool{}
	for _, b := range before {
		b = NormalizeFlowStepKey(b)
		if b == "" || b == key {
			continue
		}
		if _, ok := byKey[b]; !ok {
			return flowInvalid("unknown step %q", b)
		}
		preds := graph[b]
		var kept []string
		for _, p := range preds {
			if containsString(graph[key], p) {
				continue // a→b becomes a→key→b
			}
			kept = append(kept, p)
		}
		graph[b] = dedupeStrings(append(kept, key))
		changedBefore[b] = true
	}
	if at, cyclic := flowHasCycle(graph); cyclic {
		return flowInvalid("that would make a cycle through %q", at)
	}
	if after != nil {
		if err := setStepAfterTx(ctx, tx, w, flowID, byKey, key, graph[key], true); err != nil {
			return err
		}
	}
	for b := range changedBefore {
		if err := setStepAfterTx(ctx, tx, w, flowID, byKey, b, graph[b], true); err != nil {
			return err
		}
	}
	return nil
}

func dedupeStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
