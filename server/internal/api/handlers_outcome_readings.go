package api

import (
	"context"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (s *Server) handleRecordOutcomeReading(w http.ResponseWriter, r *http.Request) {
	st, captain, ok := s.loadOutcome(w, r)
	if !ok {
		return
	}
	if _, ok := s.requireOutcomeRole(w, r, captain, outcomeRoleCaptain); !ok {
		return
	}
	var in protocol.RecordOutcomeReadingRequest
	if err := decodeText(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	o := st.Outcome
	if in.Value == nil {
		writeError(w, http.StatusBadRequest, "validation_error", "value is required")
		return
	}
	if o.Status == protocol.OutcomeDismissed || o.Status == protocol.OutcomeStopped || o.Status == protocol.OutcomeCompleted {
		writeError(w, http.StatusConflict, "outcome_closed", o.Code+" is closed; its history is read-only")
		return
	}
	at := time.Now().UTC()
	if raw := strings.TrimSpace(in.MeasuredAt); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			if d, err2 := time.Parse("2006-01-02", raw); err2 == nil {
				t = d
			} else {
				writeError(w, http.StatusBadRequest, "validation_error", "measuredAt is RFC3339 or YYYY-MM-DD")
				return
			}
		}
		if t.After(time.Now().Add(time.Hour)) {
			writeError(w, http.StatusBadRequest, "validation_error", "measuredAt is in the future")
			return
		}
		at = t.UTC()
	}
	ctx := s.issueActorContext(r)
	rd, err := s.db.RecordOutcomeReading(ctx, o.ID, *in.Value, in.Note, in.Source, at)
	if err != nil {
		writeOutcomeError(w, err, "outcome not found")
		return
	}
	// A proposal's first reading is its baseline.
	if o.Baseline == nil && (o.Status == protocol.OutcomeProposed || o.Status == protocol.OutcomeScoping) {
		v := *in.Value
		_ = s.db.UpdateOutcome(ctx, o.ID, db.OutcomeUpdate{Baseline: &v})
	}
	// Target met → met_monitoring (a one-time goal also gets its completion card); met → missed
	// again → running. Decided from the NEWEST reading after this insert: a backfilled reading
	// (--at in the past) doesn't flip it.
	if after, err := s.db.GetOutcome(ctx, o.WorkspaceID, o.ID); err == nil {
		s.applyTargetTransition(ctx, r, after.Outcome)
	}
	s.broadcastOutcomeByID(ctx, r, o.ID)
	writeJSON(w, http.StatusCreated, rd)
}

// applyTargetTransition moves a running outcome to met_monitoring when its newest reading meets
// the target, and back to running when it no longer does (compare-and-set, so concurrent
// readings don't both write the event). A one-time goal at its target also gets its completion
// card (TON-179); an ongoing goal just keeps being checked. r places the card (nil: the captain's
// main chat).
func (s *Server) applyTargetTransition(ctx context.Context, r *http.Request, o protocol.Outcome) {
	if o.Target == nil || o.Current == nil {
		return
	}
	met := protocol.OutcomeTargetMet(o.Direction, o.Target, o.Current)
	switch {
	case o.Status == protocol.OutcomeRunning && met:
		ok, _, _ := s.db.TransitionOutcome(ctx, o.ID, []protocol.OutcomeStatus{protocol.OutcomeRunning}, protocol.OutcomeMetMonitoring, false,
			[]db.OutcomeEventInput{{Kind: "met", Data: map[string]any{"kind": o.Kind}}}, nil, "")
		if ok {
			o.Status = protocol.OutcomeMetMonitoring
			s.offerOutcomeCompletion(ctx, r, o)
		}
	case o.Status == protocol.OutcomeMetMonitoring && met:
		// Already there (the kind or target just changed): the card, if it is still owed.
		s.offerOutcomeCompletion(ctx, r, o)
	case o.Status == protocol.OutcomeMetMonitoring && !met:
		_, _, _ = s.db.TransitionOutcome(ctx, o.ID, []protocol.OutcomeStatus{protocol.OutcomeMetMonitoring}, protocol.OutcomeRunning, false,
			[]db.OutcomeEventInput{{Kind: "missed", Summary: "Off target again"}}, nil, "")
	}
}

// offerOutcomeCompletion posts the completion card of a one-time outcome at its target (a pending
// "complete" request without a report yet) and wakes the captain to write the acceptance report.
// The owner still confirms Complete. Nothing happens for an ongoing goal, while a completion card
// is pending, or after a person chose "Keep monitoring" (the outcome then stays met and checked).
func (s *Server) offerOutcomeCompletion(ctx context.Context, r *http.Request, o protocol.Outcome) {
	if s.db == nil || protocol.IsOngoingOutcome(o.Kind) || o.Target == nil || o.Current == nil {
		return
	}
	threadID, turnID := o.CaptainID, ""
	if r != nil {
		if captain, err := s.db.GetThread(ctx, o.CaptainID); err == nil {
			threadID, turnID = s.outcomeCardPlacement(r, captain)
		}
	} else if s.coordinator != nil {
		turnID = s.coordinator.ActiveTurnID(threadID)
	}
	reached, target := formatOutcomeNumber(*o.Current, o.Unit), formatOutcomeNumber(*o.Target, o.Unit)
	actx := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorSystem, Name: "ton618"})
	rq, created, err := s.db.PostOutcomeCompletionCard(actx, o.ID, map[string]any{
		"summary": "", "auto": true, "value": *o.Current, "target": *o.Target,
	}, threadID, turnID)
	if err != nil {
		log.Printf("outcomes: completion card for %s: %s", o.Code, errkind.Of(err))
		return
	}
	if !created {
		return
	}
	_ = s.db.AddOutcomeEvent(actx, o.ID, o.WorkspaceID, db.OutcomeEventInput{Kind: "complete_offered",
		Summary: reached + " (target " + target + ")", Data: map[string]any{"value": *o.Current, "target": *o.Target}})
	s.emitOutcomeCard(ctx, threadID, o, rq)
	msg := o.Code + " (" + o.Metric + ") is at its target: " + reached + " (target " + target + "). It is a one-time goal, so a " +
		"completion card is waiting in your chat: write the acceptance report into it with `ton outcomes complete " + o.Code +
		" --report '...' [--evidence <url|path>]`. The owner confirms."
	if r != nil {
		s.wakeCaptainForOutcome(r, o, msg)
	} else {
		s.wakeCaptainOnBudget(o, msg, "", nil) // the metric is what somebody called it
	}
}

// pendingAutoCompletion is the completion card the server posted at the target that the captain
// hasn't written its report into yet (nil when there is none).
func (s *Server) pendingAutoCompletion(ctx context.Context, outcomeID string) *db.OutcomeRequest {
	reqs, err := s.db.ListOutcomeRequests(ctx, outcomeID)
	if err != nil {
		return nil
	}
	for i := range reqs {
		rq := reqs[i]
		if rq.Kind != "complete" || rq.State != "pending" {
			continue
		}
		auto, _ := rq.Payload["auto"].(bool)
		summary, _ := rq.Payload["summary"].(string)
		if auto && strings.TrimSpace(summary) == "" {
			return &rq
		}
	}
	return nil
}

// formatOutcomeNumber renders a metric value with its unit ("4.6 min", "96%", "12").
func formatOutcomeNumber(v float64, unit string) string {
	n := strconv.FormatFloat(math.Round(v*100)/100, 'f', -1, 64)
	switch u := strings.TrimSpace(unit); u {
	case "":
		return n
	case "%":
		return n + "%"
	default:
		return n + " " + u
	}
}

func (s *Server) handleEditOutcomeReading(del bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		st, captain, ok := s.loadOutcome(w, r)
		if !ok {
			return
		}
		if _, ok := s.requireOutcomeRole(w, r, captain, outcomeRoleCaptain); !ok {
			return
		}
		rid := strings.TrimSpace(chi.URLParam(r, "rid"))
		var in protocol.EditOutcomeReadingRequest
		if !del {
			if err := decodeText(r, &in); err != nil {
				writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
				return
			}
		}
		var at *time.Time
		if raw := strings.TrimSpace(in.MeasuredAt); raw != "" {
			t, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				writeError(w, http.StatusBadRequest, "validation_error", "measuredAt is RFC3339")
				return
			}
			at = &t
		}
		if err := s.db.EditOutcomeReading(r.Context(), st.Outcome.ID, rid, in.Value, in.Note, at, del); err != nil {
			writeOutcomeError(w, err, "reading not found")
			return
		}
		kind := "reading_edited"
		if del {
			kind = "reading_deleted"
		}
		_ = s.db.AddOutcomeEvent(s.issueActorContext(r), st.Outcome.ID, st.Outcome.WorkspaceID, db.OutcomeEventInput{Kind: kind})
		if after, err := s.db.GetOutcome(r.Context(), st.Outcome.WorkspaceID, st.Outcome.ID); err == nil {
			s.applyTargetTransition(s.issueActorContext(r), r, after.Outcome)
		}
		s.respondOutcome(w, r, st.Outcome.ID, &captain, nil)
	}
}
