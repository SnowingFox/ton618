package automations

import (
	"context"
	"fmt"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// notifyFailure tells the automation's captain a run failed (notify-on-failure), unless the run
// failed in the captain's own thread, which already shows it. Before waking the captain as
// a.RunAsUserID, it verifies RunAsUserID is present and still passes CheckRunAs so a removed or
// revoked user never launches a turn or mints a turn token (TON-291).
func (s *Service) notifyFailure(ctx context.Context, a db.AutomationRecord, run db.AutomationRunRow) {
	if !a.NotifyOnFailure || a.CaptainID == "" || run.ThreadID == a.CaptainID || s.hooks.Send == nil {
		return
	}
	if strings.TrimSpace(a.RunAsUserID) == "" {
		return
	}
	if s.hooks.CheckRunAs != nil {
		if err := s.hooks.CheckRunAs(ctx, a); err != nil {
			if a.Enabled {
				_ = s.db.DisableAutomation(ctx, a.ID, err.Error())
				s.broadcastAutomation(ctx, a.WorkspaceID, a.ID)
			}
			return
		}
	}
	msg := fmt.Sprintf("[automation failed] %s\n%s", a.Name, firstNonEmpty(run.Reason, "The run failed."))
	if run.ThreadID != "" {
		msg += "\nRun thread: " + run.ThreadID
	}
	_, _ = s.hooks.Send(ctx, a.CaptainID, turn.StartTurnInput{
		Message:  msg,
		UserID:   a.RunAsUserID,
		CausedBy: runCause(a, run, LaunchInput{}),
		AutoWake: true,
		Source: &protocol.MessageSource{
			Kind:           protocol.MessageSourceAutomation,
			AutomationID:   a.ID,
			AutomationName: a.Name,
			RunID:          run.ID,
			TriggerKind:    "failure",
			Title:          a.Name,
		},
	})
}
