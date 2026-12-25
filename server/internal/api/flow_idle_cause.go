package api

import (
	"context"
	"slices"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// nudgeGroup are the reminders of one captain that the same person set off ("" = its owner, or only the clock).
type nudgeGroup struct {
	causedBy string
	nudges   []idleNudge
}

// nudgesByCause splits a captain's reminders by who moved their step last (TON-499): one about work that another
// person set off starts no turn on the owner's account.
func (s *Server) nudgesByCause(ctx context.Context, captainID string, nudges []idleNudge) ([]nudgeGroup, error) {
	captain, err := s.db.GetThread(ctx, captainID)
	if err != nil {
		return nil, err
	}
	var groups []nudgeGroup
	for _, n := range nudges {
		who, err := s.db.LastMover(ctx, movedBefore(n))
		if err != nil {
			return nil, err
		}
		// In a workstream it runs on the account of whoever moved the step, also when that is its creator.
		if !protocol.IsWorkstream(captain) && (captain.CreatedByUserID == "" || who == captain.CreatedByUserID) {
			who = ""
		}
		i := slices.IndexFunc(groups, func(g nudgeGroup) bool { return g.causedBy == who })
		if i < 0 {
			i = len(groups)
			groups = append(groups, nudgeGroup{causedBy: who})
		}
		groups[i].nudges = append(groups[i].nudges, n)
	}
	return groups, nil
}

// movedBefore is what a reminder waited on: the step with its issue and crew, for a ready step those of the steps
// before it, and for a finished flow that it was reopened.
func movedBefore(n idleNudge) db.Moved {
	m := db.Moved{FlowID: n.flow.ID}
	if n.close {
		m.StepKeys = []string{""}
		return m
	}
	steps := []protocol.FlowStep{n.step}
	if n.step.Ready {
		for _, st := range n.flow.Steps {
			if slices.Contains(n.step.After, st.Key) {
				steps = append(steps, st)
			}
		}
	}
	for _, st := range steps {
		m.StepKeys = append(m.StepKeys, st.Key)
		if st.Thread != nil && st.Thread.ID != n.flow.CaptainID {
			m.ThreadIDs = append(m.ThreadIDs, st.Thread.ID)
		}
		if st.Issue != nil {
			m.IssueIDs = append(m.IssueIDs, st.Issue.ID)
			if a := st.Issue.Assignee; a != nil && a.ID != n.flow.CaptainID {
				m.ThreadIDs = append(m.ThreadIDs, a.ID)
			}
		}
	}
	return m
}
