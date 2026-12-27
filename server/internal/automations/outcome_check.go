package automations

import (
	"context"
	"errors"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// OutcomeCheck is the scheduled check of an outcome: an automation on the outcome's captain.
type OutcomeCheck struct {
	WorkspaceID string
	CaptainID   string
	OutcomeID   string
	Metric      string
	Cron        string
	TZ          string
	Prompt      string
	RunAsUserID string
	// TimesOnly changes how often an existing check runs, and neither what it says nor as whom it runs (TON-565).
	TimesOnly bool
	// Reword is for a request outside of the app, in place of Metric and Prompt. It gets what an existing check is about and says, and
	// gives both as they are from now on; ok is false when they stay. Only the person whom the check runs as can change them:
	// nobody's text runs with somebody else's access.
	Reword func(metric, text string) (newMetric, newText string, ok bool)
	// Missing makes a check when there is none. Without it only one that exists is changed.
	Missing bool
}

// EnsureOutcomeCheck creates or updates the check automation of an outcome (one per outcome)
// and returns its id, "" when there is none. It runs in the captain's own thread, as RunAsUserID.
func (s *Service) EnsureOutcomeCheck(ctx context.Context, in OutcomeCheck) (string, error) {
	if strings.TrimSpace(in.OutcomeID) == "" || strings.TrimSpace(in.CaptainID) == "" {
		return "", errors.New("an outcome check needs an outcome and a captain")
	}
	sched, err := ParseSchedule(in.Cron, in.TZ)
	if err != nil {
		return "", err
	}
	now := s.now()
	next := sched.Next(now)
	trig := []db.AutomationTriggerRow{{Kind: string(protocol.AutomationTriggerSchedule), Cron: sched.Expr, Timezone: tzName(in.TZ), NextFireAt: &next}}
	name := func(metric string) string { return "Outcome check · " + firstNonEmpty(metric, "metric") }
	for try := 1; ; try++ {
		existing, err := s.db.GetAutomationByOutcome(ctx, in.OutcomeID)
		if errors.Is(err, db.ErrNotFound) {
			break
		}
		if err != nil {
			return "", err
		}
		row := existing.AutomationRow
		metric, text, reworded := in.Metric, in.Prompt, !in.TimesOnly
		if reworded && in.Reword != nil {
			if reworded = row.RunAsUserID == in.RunAsUserID; reworded {
				metric, text, reworded = in.Reword(row.OutcomeMetric, row.Instructions)
			}
		}
		if reworded {
			if in.RunAsUserID != "" {
				row.RunAsUserID = in.RunAsUserID
			}
			row.Name, row.Instructions, row.CaptainID, row.OutcomeMetric = name(metric), text, in.CaptainID, metric
		}
		if _, err := s.db.UpdateAutomation(ctx, row, existing.UpdatedAt, trig); errors.Is(err, db.ErrConflict) && try < 5 {
			continue
		} else if err != nil {
			return "", err
		}
		s.broadcastAutomation(ctx, row.WorkspaceID, row.ID)
		return row.ID, nil
	}
	if !in.Missing {
		return "", nil
	}
	rec, _, err := s.db.CreateAutomation(ctx, db.AutomationRow{
		WorkspaceID:     in.WorkspaceID,
		Name:            name(in.Metric),
		Instructions:    in.Prompt,
		TargetKind:      string(protocol.AutomationTargetCaptain),
		CaptainID:       in.CaptainID,
		ThreadMode:      string(protocol.AutomationThreadSingle),
		RunAsUserID:     in.RunAsUserID,
		CreatedByUserID: in.RunAsUserID,
		Enabled:         true,
		OutcomeID:       in.OutcomeID,
		OutcomeMetric:   in.Metric,
	}, trig)
	if err != nil {
		return "", err
	}
	s.broadcastAutomation(ctx, rec.WorkspaceID, rec.ID)
	return rec.ID, nil
}

// RemoveOutcomeCheck deletes an outcome's check automation.
func (s *Service) RemoveOutcomeCheck(ctx context.Context, automationID string) error {
	a, err := s.db.GetAutomationAnyWorkspace(ctx, automationID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil
		}
		return err
	}
	if err := s.db.DeleteAutomation(ctx, a.WorkspaceID, a.ID); err != nil {
		return err
	}
	if s.hooks.Broadcast != nil {
		s.hooks.Broadcast(protocol.WorkspaceEvent{WorkspaceID: a.WorkspaceID, Type: "automation.deleted", AutomationID: a.ID})
	}
	return nil
}
