package protocol

import (
	"math"
	"strings"
	"unicode/utf8"
)

// Outcomes (TON-169): a captain's measurable goal. Mirrors packages/core/protocol/outcomes.ts.

// Goal kinds (TON-179): a one-time target is reached once, then completed; an ongoing goal is
// reached and then held (monitored, acted on when it drifts).
const (
	OutcomeKindOneTime = "one_time"
	OutcomeKindOngoing = "ongoing"
)

// NormalizeOutcomeKind canonicalizes a goal kind ("" stays "", unknown is "invalid").
func NormalizeOutcomeKind(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "one_time", "one-time", "onetime", "once", "one":
		return OutcomeKindOneTime
	case "ongoing", "keep", "hold", "continuous", "recurring":
		return OutcomeKindOngoing
	case "":
		return ""
	default:
		return "invalid"
	}
}

// IsOngoingOutcome reports an ongoing goal ("" counts as one-time, the default for new ones).
// Both kinds sit in met_monitoring while the newest reading meets the target (checks keep
// running); a one-time outcome also gets a completion card when it gets there.
func IsOngoingOutcome(kind string) bool { return kind == OutcomeKindOngoing }

// OutcomeStatus is an outcome's lifecycle.
type OutcomeStatus string

const (
	OutcomeProposed         OutcomeStatus = "proposed"
	OutcomeScoping          OutcomeStatus = "scoping"
	OutcomeAwaitingApproval OutcomeStatus = "awaiting_approval"
	OutcomeRunning          OutcomeStatus = "running"
	OutcomeMetMonitoring    OutcomeStatus = "met_monitoring"
	OutcomePausedBudget     OutcomeStatus = "paused_budget"
	// OutcomePaused: the owner paused it by hand. Only they resume it (the budget watcher never does).
	OutcomePaused    OutcomeStatus = "paused"
	OutcomeCompleted OutcomeStatus = "completed"
	OutcomeStopped   OutcomeStatus = "stopped"
	OutcomeDismissed OutcomeStatus = "dismissed"
)

// OpenOutcomeStatuses are tracked and not closed (proposals don't count).
var OpenOutcomeStatuses = []OutcomeStatus{
	OutcomeScoping, OutcomeAwaitingApproval, OutcomeRunning, OutcomeMetMonitoring, OutcomePausedBudget, OutcomePaused,
}

// IsOpenOutcome reports whether s is tracked and not closed.
func IsOpenOutcome(s OutcomeStatus) bool {
	for _, o := range OpenOutcomeStatuses {
		if o == s {
			return true
		}
	}
	return false
}

// IsClosedOutcome reports whether s is final (completed, stopped, dismissed).
func IsClosedOutcome(s OutcomeStatus) bool {
	return s == OutcomeCompleted || s == OutcomeStopped || s == OutcomeDismissed
}

// IsValidOutcomeStatus reports whether s is a canonical status.
func IsValidOutcomeStatus(s OutcomeStatus) bool {
	switch s {
	case OutcomeProposed, OutcomeScoping, OutcomeAwaitingApproval, OutcomeRunning, OutcomeMetMonitoring,
		OutcomePausedBudget, OutcomePaused, OutcomeCompleted, OutcomeStopped, OutcomeDismissed:
		return true
	}
	return false
}

// IsPausedOutcome reports a paused outcome (on budget or by the owner).
func IsPausedOutcome(s OutcomeStatus) bool { return s == OutcomePausedBudget || s == OutcomePaused }

// MayStartCrewWork: only an approved, running outcome spends (met-monitoring keeps checking).
func MayStartCrewWork(s OutcomeStatus) bool {
	return s == OutcomeRunning || s == OutcomeMetMonitoring
}

// NormalizeOutcomeDirection canonicalizes a direction ("down", "lower", "min" → lower).
func NormalizeOutcomeDirection(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "higher", "up", "max", "increase", "higher_is_better", "higher-is-better":
		return "higher"
	case "", "lower", "down", "min", "decrease", "lower_is_better", "lower-is-better":
		return "lower"
	default:
		return ""
	}
}

// NormalizeOutcomeCadence canonicalizes a check cadence ("" stays "").
func NormalizeOutcomeCadence(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "hourly", "hour", "1h":
		return "hourly"
	case "daily", "day", "1d":
		return "daily"
	case "weekly", "week", "1w", "7d":
		return "weekly"
	case "":
		return ""
	default:
		return "invalid"
	}
}

// NormalizeBudgetPeriod canonicalizes a recurring period ("" = none).
func NormalizeBudgetPeriod(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "weekly", "week", "wk", "w":
		return "weekly"
	case "monthly", "month", "mo", "m":
		return "monthly"
	case "", "none", "once", "one-time", "onetime":
		return ""
	default:
		return "invalid"
	}
}

// CadenceCron compiles a cadence to a 5-field cron for the scheduled check.
func CadenceCron(cadence string) string {
	switch cadence {
	case "hourly":
		return "0 * * * *"
	case "weekly":
		return "0 9 * * 1"
	case "daily":
		return "0 9 * * *"
	default:
		return ""
	}
}

// OutcomeBudgetTier is one AI-proposed budget limit option on the unified approval card (TON-226).
type OutcomeBudgetTier struct {
	OneTimeUSD      float64 `json:"oneTimeUsd"`
	RecurringUSD    float64 `json:"recurringUsd,omitempty"`
	RecurringPeriod string  `json:"recurringPeriod,omitempty"`
	Label           string  `json:"label"`
	Suggested       bool    `json:"suggested,omitempty"`
}

// OutcomeApprovalRequest is the single goal + budget approval card waiting on the owner (TON-226).
type OutcomeApprovalRequest struct {
	ID              string              `json:"id"`
	Tiers           []OutcomeBudgetTier `json:"tiers"`
	RecurringUSD    float64             `json:"recurringUsd,omitempty"`
	RecurringPeriod string              `json:"recurringPeriod,omitempty"`
	Summary         string              `json:"summary,omitempty"`
	Machine         string              `json:"machine,omitempty"`
	MachineLabel    string              `json:"machineLabel,omitempty"`
	Models          string              `json:"models,omitempty"`
	Proof           string              `json:"proof,omitempty"`
	RequestedByName string              `json:"requestedByName,omitempty"`
	RequestedAt     string              `json:"requestedAt"`
	ThreadID        string              `json:"threadId,omitempty"`
	TurnID          string              `json:"turnId,omitempty"`
}

// MaxOutcomeBudgetUSD is the approval ceiling for any one-time or recurring outcome budget amount.
const MaxOutcomeBudgetUSD = 1_000_000

// DefaultOutcomeBudgetTiers builds up to 3 clean tiers (Pilot / Suggested / Extended) around a
// suggested budget when the caller did not specify custom tiers. Every generated amount is capped
// at MaxOutcomeBudgetUSD and tiers that collapse to the same amounts at the boundary are deduped.
func DefaultOutcomeBudgetTiers(oneTime, recurring float64, period string) []OutcomeBudgetTier {
	if math.IsNaN(oneTime) || math.IsInf(oneTime, 0) || oneTime < 0 {
		oneTime = 0
	}
	if math.IsNaN(recurring) || math.IsInf(recurring, 0) || recurring < 0 {
		recurring = 0
	}
	if oneTime > MaxOutcomeBudgetUSD {
		oneTime = MaxOutcomeBudgetUSD
	}
	if recurring > MaxOutcomeBudgetUSD {
		recurring = MaxOutcomeBudgetUSD
	}
	if oneTime <= 0 && recurring <= 0 {
		return []OutcomeBudgetTier{
			{OneTimeUSD: 15, Label: "Pilot"},
			{OneTimeUSD: 45, Label: "Suggested", Suggested: true},
			{OneTimeUSD: 120, Label: "Extended"},
		}
	}
	if oneTime > 0 {
		pilot := roundNiceBudget(oneTime * 0.35)
		if pilot >= oneTime {
			pilot = math.Floor(oneTime * 0.5)
		}
		full := roundNiceBudget(oneTime * 2.5)
		if full <= oneTime {
			full = oneTime + 10
		}
		if full > MaxOutcomeBudgetUSD {
			full = MaxOutcomeBudgetUSD
		}
		tiers := make([]OutcomeBudgetTier, 0, 3)
		if pilot > 0 && pilot < oneTime {
			tiers = append(tiers, OutcomeBudgetTier{OneTimeUSD: pilot, RecurringUSD: recurring, RecurringPeriod: period, Label: "Pilot"})
		}
		tiers = append(tiers, OutcomeBudgetTier{OneTimeUSD: oneTime, RecurringUSD: recurring, RecurringPeriod: period, Label: "Suggested", Suggested: true})
		if full > oneTime {
			tiers = append(tiers, OutcomeBudgetTier{OneTimeUSD: full, RecurringUSD: recurring, RecurringPeriod: period, Label: "Extended"})
		}
		return DedupeOutcomeBudgetTiers(tiers)
	}
	pilotRec := roundNiceBudget(recurring * 0.5)
	if pilotRec >= recurring {
		pilotRec = math.Floor(recurring * 0.5)
	}
	fullRec := roundNiceBudget(recurring * 2.0)
	if fullRec <= recurring {
		fullRec = recurring + 5
	}
	if fullRec > MaxOutcomeBudgetUSD {
		fullRec = MaxOutcomeBudgetUSD
	}
	tiers := make([]OutcomeBudgetTier, 0, 3)
	if pilotRec > 0 && pilotRec < recurring {
		tiers = append(tiers, OutcomeBudgetTier{RecurringUSD: pilotRec, RecurringPeriod: period, Label: "Pilot"})
	}
	tiers = append(tiers, OutcomeBudgetTier{RecurringUSD: recurring, RecurringPeriod: period, Label: "Suggested", Suggested: true})
	if fullRec > recurring {
		tiers = append(tiers, OutcomeBudgetTier{RecurringUSD: fullRec, RecurringPeriod: period, Label: "Extended"})
	}
	return DedupeOutcomeBudgetTiers(tiers)
}

// DedupeOutcomeBudgetTiers drops duplicate budget tiers that share the same
// (OneTimeUSD, RecurringUSD, RecurringPeriod), keeping the Suggested tier when duplicates collide.
func DedupeOutcomeBudgetTiers(tiers []OutcomeBudgetTier) []OutcomeBudgetTier {
	if len(tiers) <= 1 {
		return tiers
	}
	type key struct {
		oneTime float64
		rec     float64
		period  string
	}
	out := make([]OutcomeBudgetTier, 0, len(tiers))
	idxByKey := make(map[key]int, len(tiers))
	for _, t := range tiers {
		p := t.RecurringPeriod
		if t.RecurringUSD <= 0 {
			p = ""
		}
		k := key{oneTime: t.OneTimeUSD, rec: t.RecurringUSD, period: p}
		if prevIdx, seen := idxByKey[k]; seen {
			if t.Suggested && !out[prevIdx].Suggested {
				out[prevIdx] = t
			}
			continue
		}
		idxByKey[k] = len(out)
		out = append(out, t)
	}
	return out
}

func roundNiceBudget(v float64) float64 {
	switch {
	case v < 10:
		return math.Max(1, math.Round(v))
	case v < 100:
		return math.Round(v/5) * 5
	case v < 500:
		return math.Round(v/10) * 10
	case v < 2000:
		return math.Round(v/50) * 50
	default:
		return math.Round(v/100) * 100
	}
}

// SuggestedOutcomeTier returns the suggested tier (or the middle/first tier if none is flagged).
func SuggestedOutcomeTier(tiers []OutcomeBudgetTier) (OutcomeBudgetTier, int) {
	if len(tiers) == 0 {
		return OutcomeBudgetTier{OneTimeUSD: 45, Label: "Suggested", Suggested: true}, 0
	}
	for i, t := range tiers {
		if t.Suggested {
			return t, i
		}
	}
	idx := len(tiers) / 2
	return tiers[idx], idx
}

// FormatOutcomeMachineLabel turns a machine spec ("cloud:medium", "local") into a short display label.
func FormatOutcomeMachineLabel(machine string) string {
	raw := strings.TrimSpace(machine)
	if raw == "" {
		return ""
	}
	low := strings.ToLower(raw)
	switch {
	case low == "cloud":
		return "Cloud"
	case low == "local":
		return "Local machine"
	case strings.HasPrefix(low, "cloud:"):
		size := strings.TrimSpace(raw[len("cloud:"):])
		if size == "" {
			return "Cloud"
		}
		if strings.EqualFold(size, "xlarge") || strings.EqualFold(size, "xl") {
			return "Cloud · XL"
		}
		r, n := utf8.DecodeRuneInString(size)
		return "Cloud · " + strings.ToUpper(string(r)) + size[n:]
	case strings.HasPrefix(low, "local:"):
		name := strings.TrimSpace(raw[len("local:"):])
		if name == "" {
			return "Local machine"
		}
		return "Local · " + name
	default:
		return raw
	}
}

// OutcomeBudgetRequest is a budget request waiting for an approver.
type OutcomeBudgetRequest struct {
	ID              string  `json:"id"`
	OneTimeUSD      float64 `json:"oneTimeUsd"`
	RecurringUSD    float64 `json:"recurringUsd,omitempty"`
	RecurringPeriod string  `json:"recurringPeriod,omitempty"`
	Reason          string  `json:"reason,omitempty"`
	RequestedByName string  `json:"requestedByName,omitempty"`
	// Auto: ton618 suggested it when the budget ran out (not the captain's own ask).
	Auto        bool   `json:"auto,omitempty"`
	RequestedAt string `json:"requestedAt"`
	ThreadID    string `json:"threadId,omitempty"`
	TurnID      string `json:"turnId,omitempty"`
}

// OutcomeBudget is what the outcome may spend and has spent.
type OutcomeBudget struct {
	OneTimeUSD      float64               `json:"oneTimeUsd"`
	RecurringUSD    float64               `json:"recurringUsd,omitempty"`
	RecurringPeriod string                `json:"recurringPeriod,omitempty"`
	TotalUSD        float64               `json:"totalUsd"`
	SpentUSD        float64               `json:"spentUsd"`
	LeftUSD         float64               `json:"leftUsd"`
	PeriodStart     string                `json:"periodStart,omitempty"`
	NextResetAt     string                `json:"nextResetAt,omitempty"`
	Approved        bool                  `json:"approved"`
	PendingRequest  *OutcomeBudgetRequest `json:"pendingRequest,omitempty"`
	// Suggested amounts from the proposal (before anything is approved).
	SuggestedOneTimeUSD   float64 `json:"suggestedOneTimeUsd,omitempty"`
	SuggestedRecurringUSD float64 `json:"suggestedRecurringUsd,omitempty"`
	SuggestedPeriod       string  `json:"suggestedPeriod,omitempty"`
}

// OutcomeReading is one recorded value of the metric.
type OutcomeReading struct {
	ID             string  `json:"id"`
	Value          float64 `json:"value"`
	Note           string  `json:"note,omitempty"`
	Source         string  `json:"source,omitempty"`
	MeasuredAt     string  `json:"measuredAt"`
	RecordedByName string  `json:"recordedByName,omitempty"`
}

// OutcomeTask is one item of the task plan.
type OutcomeTask struct {
	Key     string      `json:"key"`
	Title   string      `json:"title"`
	Effect  string      `json:"effect,omitempty"`
	CostUSD float64     `json:"costUsd,omitempty"`
	Status  IssueStatus `json:"status"`
	// After: keys of the plan items this one depends on (TON-182). Empty = independent.
	After []string `json:"after,omitempty"`
	// Thread working on it (the step's crew), for the checklist.
	ThreadCode string `json:"threadCode,omitempty"`
	ThreadID   string `json:"threadId,omitempty"`
	Note       string `json:"note,omitempty"`
}

// OutcomeLink is a thread or issue that works for the outcome.
type OutcomeLink struct {
	Kind           string      `json:"kind"` // thread | issue
	ID             string      `json:"id"`
	Code           string      `json:"code,omitempty"`
	Title          string      `json:"title,omitempty"`
	Status         string      `json:"status"`
	CostUSD        float64     `json:"costUsd,omitempty"`
	LastActivityAt string      `json:"lastActivityAt,omitempty"`
	Via            string      `json:"via,omitempty"`
	Linked         bool        `json:"linked,omitempty"` // beyond the plan's steps, so unlinking takes it out
	IssueStatus    IssueStatus `json:"-"`
}

// OutcomeCaptainRef is the owning captain, as much as a card shows.
type OutcomeCaptainRef struct {
	ID     string         `json:"id"`
	Code   string         `json:"code,omitempty"`
	Title  string         `json:"title"`
	Avatar *CaptainAvatar `json:"avatar,omitempty"`
	Status string         `json:"status,omitempty"`
}

// OutcomeReport is an acceptance report (completing, or proposing to complete).
type OutcomeReport struct {
	Summary  string   `json:"summary"`
	Evidence []string `json:"evidence,omitempty"`
	At       string   `json:"at"`
}

// OutcomePendingPlan is a plan change waiting for approval.
type OutcomePendingPlan struct {
	Summary     string        `json:"summary"`
	Tasks       []OutcomeTask `json:"tasks,omitempty"`
	RequestedAt string        `json:"requestedAt"`
}

// OutcomeProofRequest is another measuring method that waits for a person: it is in the text of every check (TON-565).
type OutcomeProofRequest struct {
	ID              string `json:"id"`
	Proof           string `json:"proof"`
	RequestedByName string `json:"requestedByName,omitempty"`
	RequestedAt     string `json:"requestedAt"`
}

// DecideOutcomeProofRequest answers an OutcomeProofRequest.
type DecideOutcomeProofRequest struct {
	RequestID string `json:"requestId"`
	Approve   bool   `json:"approve"`
}

// Outcome is a captain's measurable goal with its live numbers.
type Outcome struct {
	ID          string             `json:"id"`
	WorkspaceID string             `json:"workspaceId,omitempty"`
	Code        string             `json:"code"`
	CaptainID   string             `json:"captainId"`
	Captain     *OutcomeCaptainRef `json:"captain,omitempty"`
	Title       string             `json:"title"`
	Goal        string             `json:"goal,omitempty"`
	Metric      string             `json:"metric"`
	Unit        string             `json:"unit,omitempty"`
	Direction   string             `json:"direction"`
	// Kind: one_time (reach it, then complete) | ongoing (reach it, then hold it). TON-179.
	Kind              string              `json:"kind"`
	Baseline          *float64            `json:"baseline"`
	Target            *float64            `json:"target"`
	Current           *float64            `json:"current"`
	WeekChange        *float64            `json:"weekChange"`
	Progress          *float64            `json:"progress"`
	Status            OutcomeStatus       `json:"status"`
	Cadence           string              `json:"cadence,omitempty"`
	CheckAutomationID string              `json:"checkAutomationId,omitempty"`
	Budget            OutcomeBudget           `json:"budget"`
	Tasks             []OutcomeTask           `json:"tasks"`
	Readings          []OutcomeReading        `json:"readings"`
	Links             []OutcomeLink           `json:"links"`
	// Proof, Machine/MachineLabel and Models capture the agreed measuring method and run setup (TON-226).
	Proof             string                  `json:"proof,omitempty"`
	Machine           string                  `json:"machine,omitempty"`
	MachineLabel      string                  `json:"machineLabel,omitempty"`
	Models            string                  `json:"models,omitempty"`
	PendingApproval   *OutcomeApprovalRequest `json:"pendingApproval,omitempty"`
	PendingPlan       *OutcomePendingPlan     `json:"pendingPlan,omitempty"`
	PendingProof      *OutcomeProofRequest    `json:"pendingProof,omitempty"`
	PendingCompletion *OutcomeReport      `json:"pendingCompletion,omitempty"`
	Report            *OutcomeReport      `json:"report,omitempty"`
	ProposedThreadID  string              `json:"proposedThreadId,omitempty"`
	ProposedTurnID    string              `json:"proposedTurnId,omitempty"`
	// Kickoff: the person's "new outcome" message it came from (TON-176), when there was one.
	KickoffThreadID string         `json:"kickoffThreadId,omitempty"`
	KickoffTurnID   string         `json:"kickoffTurnId,omitempty"`
	KickoffSteerID  string         `json:"kickoffSteerId,omitempty"`
	CreatedByKind   IssueActorKind `json:"createdByKind,omitempty"`
	CreatedByID     string         `json:"createdById,omitempty"`
	CreatedByName   string         `json:"createdByName,omitempty"`
	ApprovedByName  string         `json:"approvedByName,omitempty"`
	ApprovedAt      string         `json:"approvedAt,omitempty"`
	CreatedAt       string         `json:"createdAt"`
	UpdatedAt       string         `json:"updatedAt"`
	ClosedAt        string         `json:"closedAt,omitempty"`
	// CanManage: the caller may approve budgets, complete or stop (captain editor or admin).
	CanManage bool `json:"canManage"`
}

// OutcomeEvent is one entry of an outcome's activity.
type OutcomeEvent struct {
	ID        string         `json:"id"`
	OutcomeID string         `json:"outcomeId,omitempty"`
	Kind      string         `json:"kind"`
	ActorKind IssueActorKind `json:"actorKind"`
	ActorID   string         `json:"actorId,omitempty"`
	ActorName string         `json:"actorName,omitempty"`
	Summary   string         `json:"summary,omitempty"`
	Data      map[string]any `json:"data,omitempty"`
	ThreadID  string         `json:"threadId,omitempty"`
	TurnID    string         `json:"turnId,omitempty"`
	CreatedAt string         `json:"createdAt"`
}

// OutcomeDetail is an outcome with every reading and its activity.
type OutcomeDetail struct {
	Outcome  Outcome          `json:"outcome"`
	Readings []OutcomeReading `json:"readings"`
	Events   []OutcomeEvent   `json:"events"`
}

// CreateOutcomeRequest proposes (agents) or tracks (people) an outcome.
type CreateOutcomeRequest struct {
	CaptainID string `json:"captainId,omitempty"`
	Title     string `json:"title,omitempty"`
	Goal      string `json:"goal,omitempty"`
	Metric    string `json:"metric"`
	Unit      string `json:"unit,omitempty"`
	Direction string `json:"direction,omitempty"`
	// Kind: one_time (default) | ongoing.
	Kind                  string   `json:"kind,omitempty"`
	Baseline              *float64 `json:"baseline,omitempty"`
	Target                *float64 `json:"target,omitempty"`
	Cadence               string   `json:"cadence,omitempty"`
	BudgetOneTimeUSD      float64             `json:"budgetOneTimeUsd,omitempty"`
	BudgetRecurringUSD    float64             `json:"budgetRecurringUsd,omitempty"`
	BudgetRecurringPeriod string              `json:"budgetRecurringPeriod,omitempty"`
	// Unified proposal fields (TON-226): 3 AI-proposed budget tiers, machine, models, proof and why/how summary.
	BudgetTiers  []OutcomeBudgetTier `json:"budgetTiers,omitempty"`
	Machine      string              `json:"machine,omitempty"`
	MachineLabel string              `json:"machineLabel,omitempty"`
	Models       string              `json:"models,omitempty"`
	Proof        string              `json:"proof,omitempty"`
	Summary      string              `json:"summary,omitempty"`
	// proposed (default) | scoping (people only: tracked right away)
	Status string `json:"status,omitempty"`
	// Optional explicit chat command source (validated against the calling turn on the captain).
	KickoffTurnID  string `json:"kickoffTurnId,omitempty"`
	KickoffSteerID string `json:"kickoffSteerId,omitempty"`
}

// ApproveOutcomeRequest approves a proposed outcome and its budget in one decision (TON-226).
type ApproveOutcomeRequest struct {
	RequestID       string   `json:"requestId,omitempty"`
	OneTimeUSD      *float64 `json:"oneTimeUsd,omitempty"`
	RecurringUSD    *float64 `json:"recurringUsd,omitempty"`
	RecurringPeriod string   `json:"recurringPeriod,omitempty"`
	TierIndex       *int     `json:"tierIndex,omitempty"`
	Machine         string   `json:"machine,omitempty"`
	MachineLabel    string   `json:"machineLabel,omitempty"`
	Models          string   `json:"models,omitempty"`
	Note            string   `json:"note,omitempty"`
}

// UpdateOutcomeRequest adjusts the goal. Nil fields are unchanged; ClearTarget/ClearBaseline clear.
type UpdateOutcomeRequest struct {
	Title        *string  `json:"title,omitempty"`
	Goal         *string  `json:"goal,omitempty"`
	Metric       *string  `json:"metric,omitempty"`
	Unit         *string  `json:"unit,omitempty"`
	Direction    *string  `json:"direction,omitempty"`
	Kind         *string  `json:"kind,omitempty"`
	Baseline     *float64 `json:"baseline,omitempty"`
	Target       *float64 `json:"target,omitempty"`
	Cadence      *string  `json:"cadence,omitempty"`
	Proof        *string  `json:"proof,omitempty"`
	Machine      *string  `json:"machine,omitempty"`
	MachineLabel *string  `json:"machineLabel,omitempty"`
	Models       *string  `json:"models,omitempty"`
	PlanChange   *string  `json:"planChange,omitempty"`
}

// SetOutcomeTasksRequest replaces the task plan.
type SetOutcomeTasksRequest struct {
	Tasks []OutcomeTask `json:"tasks"`
	// Summary explains a plan change once running (it then needs approval).
	Summary string `json:"summary,omitempty"`
}

// RecordOutcomeReadingRequest records a metric value.
type RecordOutcomeReadingRequest struct {
	Value      *float64 `json:"value"`
	Note       string   `json:"note,omitempty"`
	Source     string   `json:"source,omitempty"`
	MeasuredAt string   `json:"measuredAt,omitempty"`
}

// EditOutcomeReadingRequest edits a reading.
type EditOutcomeReadingRequest struct {
	Value      *float64 `json:"value,omitempty"`
	Note       *string  `json:"note,omitempty"`
	MeasuredAt string   `json:"measuredAt,omitempty"`
}

// RequestOutcomeBudgetRequest asks for (more) budget.
type RequestOutcomeBudgetRequest struct {
	OneTimeUSD      float64 `json:"oneTimeUsd"`
	RecurringUSD    float64 `json:"recurringUsd,omitempty"`
	RecurringPeriod string  `json:"recurringPeriod,omitempty"`
	Reason          string  `json:"reason,omitempty"`
}

// DecideOutcomeBudgetRequest approves (the full amount or a different one) or declines the
// pending budget request, with an optional one-line note for the captain (TON-181).
type DecideOutcomeBudgetRequest struct {
	RequestID    string   `json:"requestId,omitempty"`
	Approve      bool     `json:"approve"`
	OneTimeUSD   *float64 `json:"oneTimeUsd,omitempty"`
	RecurringUSD *float64 `json:"recurringUsd,omitempty"`
	Note         string   `json:"note,omitempty"`
}

// CompleteOutcomeRequest closes an outcome with an acceptance report (people), or proposes
// completing it (agents: the owner confirms on the card).
type CompleteOutcomeRequest struct {
	Summary  string   `json:"summary"`
	Evidence []string `json:"evidence,omitempty"`
}

// LinkOutcomeRequest links (or unlinks) a thread or issue.
type LinkOutcomeRequest struct {
	Thread string `json:"thread,omitempty"`
	Issue  string `json:"issue,omitempty"`
	Unlink bool   `json:"unlink,omitempty"`
}

// OutcomeProgress is how far from baseline to target the current value is (0..1), or nil.
func OutcomeProgress(baseline, target, current *float64) *float64 {
	if baseline == nil || target == nil || current == nil {
		return nil
	}
	span := *target - *baseline
	if span == 0 {
		return nil
	}
	p := math.Max(0, math.Min(1, (*current-*baseline)/span))
	return &p
}

// OutcomeTargetMet reports whether current reached the target in the metric's direction.
func OutcomeTargetMet(direction string, target, current *float64) bool {
	if target == nil || current == nil {
		return false
	}
	if direction == "higher" {
		return *current >= *target
	}
	return *current <= *target
}
