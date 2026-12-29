package sandbox

import (
	"context"
	"fmt"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// What the plan of a workspace allows (TON-621): how much memory its sandboxes use at once, and the largest size. A server that
// doesn't bill has no plans. There the limits per person and per workspace of the settings hold instead (person_limits.go).

// PlanLimits are those of one workspace. 0 = no limit.
type PlanLimits struct {
	Name                 string
	MemoryMB             int
	MaxVCPU, MaxMemoryMB int
}

// PlanBilling is implemented by a Billing with plans.
type PlanBilling interface {
	// PlansApply is false on a server that doesn't bill.
	PlansApply() bool
	SandboxPlan(ctx context.Context, workspaceID string) (PlanLimits, error)
	// PlanWithSize names the smallest plan that has this size ("" = none).
	PlanWithSize(ctx context.Context, vcpu, memoryMB int) string
	// Stopped is why nothing pays for this person's sandboxes in the workspace any more ("" = something does). atFloor: what runs
	// has to stop too.
	Stopped(ctx context.Context, workspaceID, userID string) (why string, atFloor bool, err error)
}

// plans is billing with its plans, or nil on a server that has none.
func (s *Service) plans() PlanBilling {
	if b, ok := s.billing.(PlanBilling); ok && b.PlansApply() {
		return b
	}
	return nil
}

// PlansApply reports whether workspaces have plans here. Then a turn waits for a place without an end.
func (s *Service) PlansApply() bool { return s.plans() != nil }

// limitsIn are the limits for a sandbox of this person in a workspace.
func (s *Service) limitsIn(ctx context.Context, workspaceID, userID string) (db.CloudLimits, error) {
	l := s.limitsFor(userID)
	b := s.plans()
	if b == nil {
		return l, nil
	}
	p, err := b.SandboxPlan(ctx, workspaceID)
	if err != nil {
		return l, fmt.Errorf("read the plan of the workspace: %w", err)
	}
	l.PlanMemoryMB = p.MemoryMB
	return l, nil
}

func (p PlanLimits) has(size Size) bool {
	return (p.MaxVCPU <= 0 || size.VCPU <= p.MaxVCPU) && (p.MaxMemoryMB <= 0 || size.MemoryMB <= p.MaxMemoryMB)
}

// planSize is the size of a new sandbox. Without a choice (""), it is the default, or the largest below it that the plan has.
// A size that somebody chose is refused when the plan doesn't have it.
func (s *Service) planSize(ctx context.Context, workspaceID, chosen string) (string, error) {
	id := firstNonEmpty(chosen, s.cfg.DefaultSize)
	b := s.plans()
	if b == nil || s.OwnService(workspaceID) {
		return id, nil
	}
	p, err := b.SandboxPlan(ctx, workspaceID)
	if err != nil {
		return id, &GateError{Code: protocol.CloudErrUnavailable, Err: fmt.Errorf("read the plan of the workspace: %w", err), transient: true}
	}
	want, ok := s.cfg.SizeByID(id)
	if !ok || p.has(want) {
		return id, nil
	}
	if chosen == "" {
		best := Size{}
		for _, size := range s.cfg.Sizes {
			if p.has(size) && size.MemoryMB <= want.MemoryMB && size.VCPU <= want.VCPU && (size.MemoryMB > best.MemoryMB || size.MemoryMB == best.MemoryMB && size.VCPU > best.VCPU) {
				best = size
			}
		}
		if best.ID != "" {
			return best.ID, nil
		}
	}
	return id, s.sizeRefused(ctx, b, p, want)
}

func (s *Service) sizeRefused(ctx context.Context, b PlanBilling, p PlanLimits, size Size) error {
	text := fmt.Sprintf("A sandbox with %d vCPU and %d GB of memory is larger than the %s plan allows (%d vCPU, %d GB)", size.VCPU, size.MemoryMB>>10, p.Name, p.MaxVCPU, p.MaxMemoryMB>>10)
	if name := b.PlanWithSize(ctx, size.VCPU, size.MemoryMB); name != "" {
		text += ". The " + name + " plan has it"
	}
	return &GateError{Code: protocol.CloudErrPlanSize, Err: planSizeError(text)}
}

type planSizeError string

func (e planSizeError) Error() string { return string(e) }

// fitsPlan leaves out the services whose size of that name is larger than the plan's largest.
func (s *Service) fitsPlan(ctx context.Context, workspaceID, sizeID string, all []*svcEntry) ([]*svcEntry, error) {
	b := s.plans()
	if b == nil || len(all) == 0 {
		return all, nil
	}
	p, err := b.SandboxPlan(ctx, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("read the plan of the workspace: %w", err)
	}
	var out []*svcEntry
	for _, e := range all {
		if e.row.WorkspaceID != "" || p.has(s.sizeAt(e, sizeID)) {
			out = append(out, e)
		}
	}
	if len(out) == 0 {
		return nil, s.sizeRefused(ctx, b, p, s.sizeAt(all[0], sizeID))
	}
	return out, nil
}

// --- a service of the workspace's own ---

// OwnService reports whether a workspace runs its sandboxes on a service of its own: with that service's limit, outside its plan
// and its bill.
func (s *Service) OwnService(workspaceID string) bool {
	if s == nil || workspaceID == "" {
		return false
	}
	for _, e := range s.entries() {
		if e != nil && e.row.Enabled && e.row.WorkspaceID == workspaceID {
			return true
		}
	}
	return false
}

// servesWorkspace: a workspace with an own service runs nowhere else, and nobody else runs there.
func (s *Service) servesWorkspace(e *svcEntry, workspaceID string) bool {
	if s.OwnService(workspaceID) {
		return e.row.WorkspaceID == workspaceID
	}
	return e.row.WorkspaceID == ""
}

func (s *Service) onOwnService(r db.CloudSandboxRow) bool {
	e := s.entry(r.ServiceID)
	return e != nil && e.row.WorkspaceID != ""
}

// --- no credits left ---

// unpaid is why nothing pays for r any more, and whether its turns have to stop too. A failed read stops nobody.
func (s *Service) unpaid(ctx context.Context, r db.CloudSandboxRow) (why string, atFloor bool) {
	b := s.plans()
	if b == nil || r.Kind != string(protocol.CloudSandboxKindThread) || s.onOwnService(r) {
		return "", false
	}
	why, atFloor, err := b.Stopped(ctx, r.WorkspaceID, r.OwnerUserID)
	if err != nil {
		s.logSandbox(r, "who pays for it: %v", err)
		return "", false
	}
	return why, atFloor
}
