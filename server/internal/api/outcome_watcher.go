package api

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Outcome budget watcher (TON-169): crossing the budget pauses the outcome, flags it as needing
// the owner and asks for more budget on a card; 80% spent leaves a quiet heads-up line. A new
// recurring cycle (or more budget) resumes a paused outcome. Runs every minute and after every
// finished captain or crew turn (OnOutcomeTurnFinished).

// OutcomeBudgetInterval is how often running outcomes are re-priced.
const OutcomeBudgetInterval = time.Minute

// StartOutcomeBudgetWatcher runs the budget loop until ctx ends (start it under watchCtx).
func (s *Server) StartOutcomeBudgetWatcher(ctx context.Context) {
	if s.db == nil {
		return
	}
	go func() {
		t := time.NewTicker(OutcomeBudgetInterval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.checkOutcomeBudgets(ctx)
			}
		}
	}()
}

// OnOutcomeTurnFinished re-checks the budget of every non-closed outcome a thread works for
// (cheap no-op for threads outside any outcome).
func (s *Server) OnOutcomeTurnFinished(threadID string) {
	if s.db == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		ids, err := s.db.OutcomesForThread(ctx, threadID)
		if err != nil || len(ids) == 0 {
			return
		}
		list, err := s.db.GetOutcomesForSpendCheck(ctx, ids)
		if err != nil {
			return
		}
		for _, st := range list {
			s.applyOutcomeBudget(ctx, st)
		}
	}()
}

func (s *Server) checkOutcomeBudgets(ctx context.Context) {
	cctx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	list, err := s.db.OpenOutcomesForSpendCheck(cctx)
	if err != nil {
		log.Printf("outcomes: budget check: %s", errkind.Of(err))
		return
	}
	for _, st := range list {
		s.applyOutcomeBudget(cctx, st)
	}
}

// applyOutcomeBudget pauses, warns or resumes one outcome by its spend.
func (s *Server) applyOutcomeBudget(ctx context.Context, st db.OutcomeState) {
	o := st.Outcome
	b, _, err := s.outcomeBudgetNow(ctx, st, time.Now())
	if err != nil {
		log.Printf("outcomes: skip budget transition for %s (spend lookup failed): %s", o.Code, errkind.Of(err))
		return
	}
	actx := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorSystem, Name: "ton618"})
	// An automatic top-up request ("Budget used up") is stale once spend is below the total again
	// (a link was removed, a new cycle started): withdraw it, keep any request the captain made
	// (TON-185).
	if req := o.Budget.PendingRequest; req != nil && req.Auto && b.SpentUSD < b.TotalUSD {
		if ok, err := s.db.WithdrawAutoBudgetRequest(actx, o.ID, req.ID, fmt.Sprintf("spent $%.2f of $%.2f", b.SpentUSD, b.TotalUSD)); err != nil {
			log.Printf("outcomes: withdraw auto request on %s: %s", o.Code, errkind.Of(err))
		} else if ok {
			o.Budget.PendingRequest = nil
			defer s.broadcastOutcomeState(ctx, o.WorkspaceID, o.ID)
		}
	}
	switch {
	case outcomeShouldPause(o.Status, b):
		// Ask for more on a card, unless the captain already asked (its amount and reason win).
		suggest := b.TotalUSD * 0.5
		if suggest < 20 {
			suggest = 20
		}
		ok, reqID, err := s.db.TransitionOutcome(actx, o.ID,
			[]protocol.OutcomeStatus{protocol.OutcomeRunning, protocol.OutcomeMetMonitoring}, protocol.OutcomePausedBudget, false,
			[]db.OutcomeEventInput{{Kind: "paused", Summary: "Paused: budget used up",
				Data: map[string]any{"spentUsd": b.SpentUSD, "totalUsd": b.TotalUSD}}},
			map[string]any{"oneTimeUsd": round2(suggest), "reason": "Budget used up", "auto": true}, o.CaptainID)
		if err != nil {
			log.Printf("outcomes: pause %s: %s", o.Code, errkind.Of(err))
			return
		}
		if !ok {
			return // the other writer (ticker or turn hook) already paused it
		}
		if reqID != "" {
			if rq, err := s.db.GetOutcomeRequest(actx, reqID); err == nil {
				s.emitOutcomeCard(ctx, o.CaptainID, o, rq)
			}
		}
		s.wakeCaptainOnBudget(o, budgetUsedUp(o, b.SpentUSD, b.TotalUSD), protocol.ServerTextBudget, s.db.OutcomeSpendThreads(ctx, o))
		s.broadcastOutcomeState(ctx, o.WorkspaceID, o.ID)
	case outcomeShouldResume(o.Status, b):
		next := protocol.OutcomeRunning
		if protocol.OutcomeTargetMet(o.Direction, o.Target, o.Current) {
			next = protocol.OutcomeMetMonitoring
		}
		ok, _, err := s.db.TransitionOutcome(actx, o.ID, []protocol.OutcomeStatus{protocol.OutcomePausedBudget}, next, true,
			[]db.OutcomeEventInput{{Kind: "resumed", Summary: "New budget cycle"}}, nil, "")
		if err == nil && ok {
			if next == protocol.OutcomeMetMonitoring {
				o.Status = next
				s.offerOutcomeCompletion(ctx, nil, o) // a new cycle resumes a one-time goal at its target
			}
			s.broadcastOutcomeState(ctx, o.WorkspaceID, o.ID)
		}
	case protocol.MayStartCrewWork(o.Status) && outcomeBudgetLevel(b) == "low" && st.BudgetWarnedAt == nil:
		ok, err := s.db.MarkOutcomeBudgetWarned(actx, o.ID, map[string]any{"spentUsd": b.SpentUSD, "totalUsd": b.TotalUSD})
		if err == nil && ok {
			s.broadcastOutcomeState(ctx, o.WorkspaceID, o.ID)
		}
	}
}

// budgetUsedUp is protocol.ServerTextBudget: nothing that somebody else wrote may get into it.
func budgetUsedUp(o protocol.Outcome, spentUSD, totalUSD float64) string {
	return fmt.Sprintf("%s paused: the budget is used up ($%.2f of $%.2f). Stop starting crew work for it. "+
		"If more is worth it, ask once with `ton outcomes budget %s request <usd> --reason '...'`; the owner decides on the card.",
		o.Code, spentUSD, totalUSD, o.Code)
}

// wakeCaptainOnBudget: spentBy are the threads whose turns led to it (nil = only the clock did). The last one says who
// set it off (TON-499). text names msg when nobody else's words are in it.
func (s *Server) wakeCaptainOnBudget(o protocol.Outcome, msg string, text protocol.ServerText, spentBy []string) {
	if s.coordinator == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		who, err := s.db.LastMover(ctx, db.Moved{ThreadIDs: spentBy})
		if err != nil {
			log.Printf("outcomes: wake for %s: %s", o.Code, errkind.Of(err))
			return
		}
		_, _ = s.coordinator.Wake(ctx, o.CaptainID, turn.StartTurnInput{
			Message:  "[outcome] " + msg,
			AutoWake: true,
			Source:   &protocol.MessageSource{Kind: protocol.MessageSourceOutcome, OutcomeID: o.ID, Metric: o.Metric, Title: o.Code, ServerText: text},
		}, who)
	}()
}

func (s *Server) broadcastOutcomeState(ctx context.Context, workspaceID, id string) {
	st, err := s.db.GetOutcome(ctx, workspaceID, id)
	if err != nil {
		return
	}
	o := st.Outcome
	b, _, err := s.outcomeBudgetNow(ctx, st, time.Now())
	if err != nil {
		return
	}
	o.Budget = b
	s.broadcastOutcome("outcome.updated", o)
}
