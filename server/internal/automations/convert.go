package automations

import (
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func ts(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// RunToProtocol converts a stored run.
func RunToProtocol(r db.AutomationRunRow) protocol.AutomationRun {
	created := r.CreatedAt
	return protocol.AutomationRun{
		ID:           r.ID,
		AutomationID: r.AutomationID,
		TriggerID:    r.TriggerID,
		TriggerKind:  r.TriggerKind,
		Status:       protocol.AutomationRunStatus(r.Status),
		Reason:       r.Reason,
		Folded:       r.Folded,
		ScheduledFor: ts(r.ScheduledFor),
		ThreadID:     r.ThreadID,
		ThreadCode:   r.ThreadCode,
		ThreadTitle:  r.ThreadTitle,
		TurnID:       r.TurnID,
		CostUSD:      r.CostUSD,
		RetryAt:      ts(r.RetryAt),
		RetryCount:   r.RetryCount,
		CreatedAt:    ts(&created),
		StartedAt:    ts(r.StartedAt),
		FinishedAt:   ts(r.FinishedAt),
	}
}

// TriggerToProtocol converts a stored trigger with its plain-language summary.
func TriggerToProtocol(t db.AutomationTriggerRow) protocol.AutomationTrigger {
	out := protocol.AutomationTrigger{
		ID:          t.ID,
		Kind:        protocol.AutomationTriggerKind(t.Kind),
		Cron:        t.Cron,
		Timezone:    t.Timezone,
		RunAt:       ts(t.RunAt),
		NextFireAt:  ts(t.NextFireAt),
		LastFiredAt: ts(t.LastFiredAt),
		Position:    t.Position,
	}
	switch out.Kind {
	case protocol.AutomationTriggerSchedule:
		out.Summary = Describe(t.Cron, t.Timezone)
	case protocol.AutomationTriggerOnce:
		if t.RunAt != nil {
			out.Summary = DescribeOnce(*t.RunAt, t.Timezone)
		}
	case protocol.AutomationTriggerManual:
		out.Summary = "On demand"
	}
	return out
}

// ToProtocol converts a stored automation (usage and lastRun are filled by the caller).
func ToProtocol(a db.AutomationRecord) protocol.Automation {
	out := protocol.Automation{
		ID:                 a.ID,
		WorkspaceID:        a.WorkspaceID,
		Name:               a.Name,
		Description:        a.Description,
		Instructions:       a.Instructions,
		TargetKind:         protocol.AutomationTargetKind(a.TargetKind),
		CaptainID:          a.CaptainID,
		CaptainTitle:       a.CaptainTitle,
		ProjectID:          a.ProjectID,
		ProjectName:        a.ProjectName,
		ThreadMode:         protocol.AutomationThreadMode(a.ThreadMode),
		StandingThreadID:   a.StandingThreadID,
		StandingThreadCode: a.StandingThreadCode,
		RunAs:              protocol.AutomationRunAs{UserID: a.RunAsUserID, Name: a.RunAsName, Email: a.RunAsEmail},
		CreatedByUserID:    a.CreatedByUserID,
		CreatedByName:      a.CreatedByName,
		CreatedByThreadID:  a.CreatedByThreadID,
		Enabled:            a.Enabled,
		DisabledReason:     a.DisabledReason,
		Approval:           protocol.AutomationApproval(a.Approval),
		Harness:            protocol.HarnessID(a.Harness),
		ModelKey:           a.ModelKey,
		RouteID:            a.RouteID,
		MaxRunsPerDay:      a.MaxRunsPerDay,
		Preflight:          a.Preflight,
		NotifyOnFailure:    a.NotifyOnFailure,
		OutcomeID:          a.OutcomeID,
		OutcomeMetric:      a.OutcomeMetric,
		CreatedAt:          ts(&a.CreatedAt),
		UpdatedAt:          ts(&a.UpdatedAt),
		Triggers:           []protocol.AutomationTrigger{},
	}
	var summaries []string
	var next *time.Time
	for _, t := range a.Triggers {
		pt := TriggerToProtocol(t)
		out.Triggers = append(out.Triggers, pt)
		if pt.Kind != protocol.AutomationTriggerManual && pt.Summary != "" {
			summaries = append(summaries, pt.Summary)
		}
		if t.NextFireAt != nil && (next == nil || t.NextFireAt.Before(*next)) {
			v := *t.NextFireAt
			next = &v
		}
	}
	if len(summaries) == 0 {
		out.WhenSummary = "On demand"
	} else {
		out.WhenSummary = strings.Join(summaries, " · ")
	}
	if a.Enabled && (a.Approval == "" || a.Approval == string(protocol.AutomationApprovalApproved)) {
		out.NextRunAt = ts(next)
	}
	return out
}
