package api

import (
	"context"

	"github.com/SnowingFox/ton618/server/internal/automations"
)

// automationsOutcomeScheduler runs outcome checks through the automations service (TON-168):
// each outcome with a cadence has one check automation on its captain (upserted by outcome id),
// removed when the outcome closes.
type automationsOutcomeScheduler struct{ svc *automations.Service }

func (a automationsOutcomeScheduler) EnsureOutcomeCheck(ctx context.Context, in OutcomeCheckSpec) (string, error) {
	return a.svc.EnsureOutcomeCheck(ctx, automations.OutcomeCheck{
		WorkspaceID: in.WorkspaceID, CaptainID: in.CaptainID, OutcomeID: in.OutcomeID, Metric: in.Metric,
		Cron: in.Cron, TZ: in.TZ, Prompt: in.Prompt, RunAsUserID: in.RunAsUserID,
		TimesOnly: in.TimesOnly, Reword: in.Reword, Missing: in.Missing,
	})
}

func (a automationsOutcomeScheduler) RemoveOutcomeCheck(ctx context.Context, automationID string) error {
	return a.svc.RemoveOutcomeCheck(ctx, automationID)
}

func (a automationsOutcomeScheduler) SetEnabled(ctx context.Context, automationID string, on bool) error {
	return a.svc.SetEnabled(ctx, automationID, on)
}
