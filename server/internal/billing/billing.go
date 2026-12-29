// Package billing implements ton618 billing plans, an append-only ledger in integer
// micro-dollars, machine-time and model-usage metering, and admission checks.
package billing

import (
	"context"
	"time"
)

// Micros per USD.
const MicrosPerUSD int64 = 1_000_000

// OverageMicrosPerMachineMinute: $0.10 per 60 machine minutes.
const OverageMicrosPerMachineMinute int64 = 100_000 / 60

// MachineUsage is one metering tick for an awake machine.
type MachineUsage struct {
	WorkspaceID    string
	MachineID      string
	ThreadID       string
	Size           string
	AwakeSeconds   int64 // wall seconds in this tick
	MachineMinutes int64 // derived: ceil(awake/60) * MachineMinutesPerMinute
	From, To       time.Time
	WindDown       bool // the 2-minute post-sleep charge
	IdempotencyKey string
}

// ModelUsage is one metered model call (gateway) or turn usage (harness-reported).
type ModelUsage struct {
	WorkspaceID      string
	UserID           string
	APIKeyID         string
	ThreadID         string
	TurnID           string
	ModelKey         string
	Provider         string
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	CostMicros       int64 // list price, no markup
	BYOK             bool  // tokens served by the user's own key/subscription: recorded, $0
	IdempotencyKey   string
}

// Admission is the result of a pre-flight check.
type Admission struct {
	Allowed bool   `json:"allowed"`
	Code    string `json:"code,omitempty"` // out_of_credits | plan_size_locked | memory_cap
	Message string `json:"message,omitempty"`
}

// Service is the billing API used by the machine controller, gateway and coordinator.
// Implemented in W5 (internal/billing/service.go). NoopService allows everything.
type Service interface {
	RecordMachineUsage(ctx context.Context, u MachineUsage) error
	RecordModelUsage(ctx context.Context, u ModelUsage) error
	// AdmitMachine checks plan size eligibility, org memory cap (awake machines) and credits.
	AdmitMachine(ctx context.Context, workspaceID, size string, awakeMemoryGB int) Admission
	// AdmitModel checks credits before a billed (non-BYOK) gateway call.
	AdmitModel(ctx context.Context, workspaceID, userID, turnID string) Admission
}

// NoopService admits everything and records nothing.
type NoopService struct{}

func (NoopService) RecordMachineUsage(context.Context, MachineUsage) error { return nil }
func (NoopService) RecordModelUsage(context.Context, ModelUsage) error     { return nil }
func (NoopService) AdmitMachine(context.Context, string, string, int) Admission {
	return Admission{Allowed: true}
}
func (NoopService) AdmitModel(context.Context, string, string, string) Admission {
	return Admission{Allowed: true}
}
