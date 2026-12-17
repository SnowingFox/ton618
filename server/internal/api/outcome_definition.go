package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Measurement definitions (TON-192): how an outcome's metric is measured (its 口径). The captain
// states it when it proposes and the owner approves it with Track goal. Every reading records the
// window and sample it covers and is checked against it; a reading measured differently is kept
// but "off-definition" (off the chart and the weekly change, never moves the status). Changing the
// definition after tracking is a decision card: on approval the version bumps, the chart marks the
// change and the captain re-measures the baseline under the new definition.

// parseReadingTime reads RFC3339 or YYYY-MM-DD.
func parseReadingTime(raw, field string) (*time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		d, err2 := time.Parse("2006-01-02", raw)
		if err2 != nil {
			return nil, errors.New(field + " is RFC3339 or YYYY-MM-DD")
		}
		t = d
	}
	t = t.UTC()
	return &t, nil
}

// readingWindow turns the request's window fields into a window ending at `at` when only Days is
// given. Start and end come together; Days can't be mixed with them.
func readingWindow(in protocol.ReadingWindowInput, at time.Time) (*db.ReadingWindow, error) {
	start, err := parseReadingTime(in.WindowStart, "windowStart")
	if err != nil {
		return nil, err
	}
	end, err := parseReadingTime(in.WindowEnd, "windowEnd")
	if err != nil {
		return nil, err
	}
	if in.WindowDays < 0 || in.WindowDays > 3650 {
		return nil, errors.New("windowDays is between 1 and 3650")
	}
	if in.SampleSize != nil && *in.SampleSize < 0 {
		return nil, errors.New("sample size can't be negative")
	}
	if in.WindowDays > 0 {
		if start != nil {
			return nil, errors.New("give the window as --days or as --window-start/--window-end, not both")
		}
		e := at
		if end != nil {
			e = *end
		}
		s := e.Add(-time.Duration(in.WindowDays) * 24 * time.Hour)
		start, end = &s, &e
	}
	if (start == nil) != (end == nil) {
		if start != nil && end == nil {
			e := at // a start alone runs to the measurement time
			end = &e
		} else {
			return nil, errors.New("give the window start too (--window-start)")
		}
	}
	if start != nil && !end.After(*start) {
		return nil, errors.New("the window ends before it starts")
	}
	if end != nil && end.After(time.Now().Add(time.Hour)) {
		return nil, errors.New("the window ends in the future")
	}
	if start == nil && in.SampleSize == nil {
		return nil, nil
	}
	return &db.ReadingWindow{Start: start, End: end, SampleSize: in.SampleSize}, nil
}

// requireDefinitionInput validates a proposal's definition. Agents must state one (that is what
// the owner approves with Track goal); people tracking by hand may leave it to be derived.
func requireDefinitionInput(in *protocol.OutcomeDefinitionInput, agent bool) (*protocol.OutcomeDefinition, error) {
	if in == nil {
		if agent {
			return nil, errors.New("say how it is measured: --stat p90|mean|count|rate|… --window 14d|week|point " +
				"--population '<what is counted>' --source '<where the numbers come from>' [--command '<reproducible command>'] [--min-n N]")
		}
		return nil, nil
	}
	return protocol.NormalizeOutcomeDefinition(in)
}

// proposeDefinitionChange stores a definition change as a pending "definition" request (a card
// the owner approves) and returns the reloaded outcome. Before tracking (proposed) the captain
// may still rewrite its own proposal: the owner approves it with Track goal.
func (s *Server) proposeDefinitionChange(ctx context.Context, r *http.Request, st db.OutcomeState, captain protocol.Thread, def protocol.OutcomeDefinition, reason string) (db.OutcomeRequest, error) {
	o := st.Outcome
	threadID, turnID := s.outcomeCardPlacement(r, captain)
	payload := map[string]any{"definition": def, "reason": strings.TrimSpace(reason), "fromVersion": o.DefinitionVersion}
	if o.Definition != nil {
		payload["previous"] = *o.Definition
	}
	rq, err := s.db.CreateOutcomeRequest(ctx, o.ID, "definition", payload, threadID, turnID, &db.OutcomeEventInput{
		Kind: "definition_requested", Summary: strings.TrimSpace(reason), Data: map[string]any{"definition": def.Summary()},
	})
	if err != nil {
		return db.OutcomeRequest{}, err
	}
	s.emitOutcomeCard(ctx, threadID, o, rq)
	return rq, nil
}

// handleDecideOutcomeDefinition is POST /api/outcomes/{id}/definition/decide: the owner approves or
// declines the pending definition change. Approval bumps the version (the baseline is cleared
// until the captain re-measures it under the new definition) and wakes the captain to do so.
func (s *Server) handleDecideOutcomeDefinition(w http.ResponseWriter, r *http.Request) {
	st, captain, ok := s.loadOutcome(w, r)
	if !ok {
		return
	}
	if _, ok := s.requireOutcomeRole(w, r, captain, outcomeRoleManager); !ok {
		return
	}
	var in protocol.DecideOutcomeDefinitionRequest
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	o := st.Outcome
	pd := o.PendingDefinition
	if pd == nil {
		writeError(w, http.StatusConflict, "no_request", "there is no definition change to decide")
		return
	}
	if protocol.IsClosedOutcome(o.Status) {
		writeError(w, http.StatusConflict, "outcome_closed", o.Code+" is closed; its history is read-only")
		return
	}
	if rq, err := s.db.GetOutcomeRequest(r.Context(), pd.RequestID); err == nil {
		if from, ok := rq.Payload["fromVersion"].(float64); ok && int(from) != o.DefinitionVersion {
			// The definition moved on since the captain asked (changed directly): a stale card.
			_ = s.db.CancelOutcomeRequest(s.issueActorContext(r), pd.RequestID, "superseded")
			writeError(w, http.StatusConflict, "stale_request", "this change was proposed against v"+strconv.Itoa(int(from))+
				"; the definition is v"+strconv.Itoa(o.DefinitionVersion)+" now")
			return
		}
	}
	note := strings.Join(strings.Fields(in.Note), " ")
	if len(note) > 280 {
		writeError(w, http.StatusBadRequest, "validation_error", "keep the note to one line (280 characters)")
		return
	}
	ctx := s.issueActorContext(r)
	var decision map[string]any
	if note != "" {
		decision = map[string]any{"note": note}
	}
	quoted := ""
	if note != "" {
		quoted = " Their note: \"" + note + "\"."
	}
	if !in.Approve {
		u := db.OutcomeUpdate{Events: []db.OutcomeEventInput{{Kind: "definition_declined", Summary: note}}}
		if _, err := s.db.DecideOutcomeRequest(ctx, pd.RequestID, false, decision, u); err != nil {
			writeOutcomeError(w, err, "request not found")
			return
		}
		s.respondOutcome(w, r, o.ID, &captain, func(out protocol.Outcome) {
			s.wakeCaptainForOutcome(r, out, "The owner kept the current definition of "+o.Code+"."+quoted+
				" Keep measuring as it says: "+definitionLine(out.Definition)+".")
		})
		return
	}
	def := pd.Definition
	def.Derived = false
	if protocol.ConfirmsDerived(o.Definition, def) {
		// Confirming a guessed definition: the same version, refined; its readings keep counting.
		u := db.OutcomeUpdate{Definition: &def, Events: []db.OutcomeEventInput{{
			Kind: "definition_confirmed", Summary: note,
			Data: map[string]any{"version": o.DefinitionVersion, "definition": def.Summary()},
		}}}
		if _, err := s.db.DecideOutcomeRequest(ctx, pd.RequestID, true, decision, u); err != nil {
			writeOutcomeError(w, err, "request not found")
			return
		}
		s.respondOutcome(w, r, o.ID, &captain, func(out protocol.Outcome) {
			s.syncOutcomeCheck(r.Context(), r, out)
			s.wakeCaptainForOutcome(r, out, "The owner confirmed how "+o.Code+" is measured (v"+strconv.Itoa(o.DefinitionVersion)+"): "+
				def.Summary()+"."+quoted+" Record every reading with its window and sample (`"+protocol.MeasureFlagsHint(o.Code, &def)+"`).")
		})
		return
	}
	next := o.DefinitionVersion + 1
	u := db.OutcomeUpdate{Definition: &def, BumpDefinition: true, Events: []db.OutcomeEventInput{{
		Kind: "definition_changed", Summary: note,
		Data: map[string]any{"version": next, "definition": def.Summary()},
	}}}
	if _, err := s.db.DecideOutcomeRequest(ctx, pd.RequestID, true, decision, u); err != nil {
		writeOutcomeError(w, err, "request not found")
		return
	}
	s.respondOutcome(w, r, o.ID, &captain, func(out protocol.Outcome) {
		s.syncOutcomeCheck(r.Context(), r, out)
		s.wakeCaptainForOutcome(r, out, "The owner approved definition v"+strconv.Itoa(next)+" of "+o.Code+": "+def.Summary()+"."+quoted+
			" Readings from v"+strconv.Itoa(o.DefinitionVersion)+" stay in the history but no longer count. Measure a new baseline under v"+
			strconv.Itoa(next)+" now (`"+protocol.MeasureFlagsHint(o.Code, &def)+"`), then set it with `ton outcomes update "+o.Code+" --baseline N`.")
	})
}

// definitionLine is the definition in words for prompts ("not set" when missing).
func definitionLine(def *protocol.OutcomeDefinition) string {
	if def == nil {
		return "not set"
	}
	return def.Summary()
}

// readingOffMessage is what the captain is told when a reading is off-definition.
func readingOffMessage(o protocol.Outcome, rd protocol.OutcomeReading) string {
	return "Recorded on " + o.Code + " as OFF-DEFINITION (" + rd.OffReason + "): it stays in Activity, off the chart, " +
		"and doesn't move the status. Measure as the definition says (" + definitionLine(o.Definition) + ") and record it again, " +
		"or propose a new definition with `ton outcomes update " + o.Code + " --stat … --window … --reason '...'`."
}

// baselineWindowFromPayload reads the proposal's baseline window (track request payload).
func baselineWindowFromPayload(v any) (*time.Time, *time.Time, *int) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, nil, nil
	}
	var start, end *time.Time
	if s, ok := m["windowStart"].(string); ok {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			start = &t
		}
	}
	if s, ok := m["windowEnd"].(string); ok {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			end = &t
		}
	}
	if start == nil || end == nil {
		start, end = nil, nil
	}
	var n *int
	if f, ok := m["sampleSize"].(float64); ok {
		x := int(f)
		n = &x
	}
	return start, end, n
}

// syncDefinitionRequests follows a definition set directly (not through a card): a proposal's
// pending Track goal card carries the new definition (the owner approves what it shows), and a
// pending definition-change card is withdrawn as replaced.
func (s *Server) syncDefinitionRequests(ctx context.Context, o protocol.Outcome, def protocol.OutcomeDefinition) {
	reqs, err := s.db.ListOutcomeRequests(ctx, o.ID)
	if err != nil {
		return
	}
	for _, rq := range reqs {
		if rq.State != "pending" {
			continue
		}
		switch rq.Kind {
		case "track":
			payload := rq.Payload
			payload["definition"] = def
			if _, err := s.db.FillOutcomeRequest(ctx, rq.ID, payload, "", "", nil); err != nil {
				log.Printf("outcomes: sync track card definition of %s: %v", o.Code, err)
			}
		case "definition":
			_ = s.db.CancelOutcomeRequest(ctx, rq.ID, "superseded")
		}
	}
}
