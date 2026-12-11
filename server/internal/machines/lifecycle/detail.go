package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// Display statuses (JSON: @ton618/core/protocol MachineDisplayStatus).
const (
	DisplayStarting   = "starting"
	DisplayActive     = "active"
	DisplayIdle       = "idle"
	DisplaySaving     = "saving"
	DisplaySleeping   = "sleeping"
	DisplayHibernated = "hibernated"
	DisplayReclaimed  = "reclaimed"
	DisplayWaking     = "waking"
	DisplayError      = "error"
	DisplayDeleting   = "deleting"
)

// MachineDetail is a machine with its derived status (JSON: @ton618/core/protocol
// MachineDetail). Instances and Checkpoints are only set by Detail(full=true).
type MachineDetail struct {
	machines.Machine
	DisplayStatus string                `json:"displayStatus"`
	ActiveLeases  []machines.Lease      `json:"activeLeases"`
	Instance      *machines.Instance    `json:"instance,omitempty"`
	Instances     []machines.Instance   `json:"instances,omitzero"`
	Checkpoints   []machines.Checkpoint `json:"checkpoints,omitzero"`
	// SleepsInSeconds counts down to idle sleep; null while a lease holds the machine awake
	// or when it is not ready.
	SleepsInSeconds *int64                  `json:"sleepsInSeconds"`
	HibernatesAt    *time.Time              `json:"hibernatesAt,omitempty"`
	ReclaimsAt      *time.Time              `json:"reclaimsAt,omitempty"`
	ThreadIDs       []string                `json:"threadIds"`
	LatestMetrics   *telemetry.MetricSample `json:"latestMetrics,omitempty"`
	// Per-thread sandboxes: the thread this sandbox runs, its current checkpoint and when that
	// checkpoint expires (set for machines bound to a thread).
	ThreadTitle          string               `json:"threadTitle,omitempty"`
	ThreadLastActivityAt *time.Time           `json:"threadLastActivityAt,omitempty"`
	Checkpoint           *machines.Checkpoint `json:"checkpoint,omitempty"`
	CheckpointExpiresAt  *time.Time           `json:"checkpointExpiresAt,omitempty"`
}

// DisplayStatus derives the user-facing status: awake machines are active while any lease
// holds them, idle otherwise.
func DisplayStatus(s machines.State, activeLeases int) string {
	switch s {
	case machines.StateProvisioning, machines.StateBooting:
		return DisplayStarting
	case machines.StateReady:
		if activeLeases > 0 {
			return DisplayActive
		}
		return DisplayIdle
	case machines.StateCheckpointing, machines.StateStopping:
		return DisplaySaving
	case machines.StateSleeping:
		return DisplaySleeping
	case machines.StateHibernated:
		return DisplayHibernated
	case machines.StateReclaimed:
		return DisplayReclaimed
	case machines.StateWaking:
		return DisplayWaking
	case machines.StateDeleting, machines.StateDeleted:
		return DisplayDeleting
	}
	return DisplayError
}

// detailOf builds the derived fields of a machine's detail.
func (c *Controller) detailOf(m machines.Machine, leases []machines.Lease, threads []string, now time.Time) MachineDetail {
	if leases == nil {
		leases = []machines.Lease{}
	}
	if threads == nil {
		threads = []string{}
	}
	d := MachineDetail{Machine: m, ActiveLeases: leases, ThreadIDs: threads, DisplayStatus: DisplayStatus(m.State, len(leases))}
	if m.State == machines.StateReady && len(leases) == 0 {
		left := int64((c.policy.IdleSleepAfter - now.Sub(m.LastActiveAt)).Round(time.Second) / time.Second)
		if left < 0 {
			left = 0
		}
		d.SleepsInSeconds = &left
	}
	if m.SleptAt != nil && (m.State == machines.StateSleeping || m.State == machines.StateHibernated) {
		if m.State == machines.StateSleeping {
			d.HibernatesAt = timePtr(m.SleptAt.Add(c.policy.HibernateAfter).UTC())
		}
		d.ReclaimsAt = timePtr(m.SleptAt.Add(c.policy.ReclaimAfter).UTC())
	}
	if c.latestMetrics != nil {
		d.LatestMetrics = c.latestMetrics(m.ID)
	}
	return d
}

// Detail returns a machine's detail; full adds its instances and checkpoints.
func (c *Controller) Detail(ctx context.Context, id string, full bool) (MachineDetail, error) {
	m, err := c.get(ctx, id)
	if err != nil {
		return MachineDetail{}, err
	}
	now := c.now()
	leases, err := c.store.ActiveLeases(ctx, id, now)
	if err != nil {
		return MachineDetail{}, err
	}
	threads, err := c.store.ListThreadIDsForMachine(ctx, id)
	if err != nil {
		return MachineDetail{}, err
	}
	d := c.detailOf(m, leases, threads, now)
	limit := 1
	if full {
		limit = 20
	}
	insts, err := c.store.ListInstances(ctx, id, limit)
	if err != nil {
		return MachineDetail{}, err
	}
	if len(insts) > 0 {
		cur := insts[0]
		d.Instance = &cur
	}
	if full {
		if insts == nil {
			insts = []machines.Instance{}
		}
		d.Instances = insts
		cps, err := c.cps.List(ctx, machines.CheckpointKey(m), 20)
		if err != nil || cps == nil {
			cps = []machines.Checkpoint{}
		}
		d.Checkpoints = cps
	}
	one := []MachineDetail{d}
	c.attachThreads(ctx, one)
	return one[0], nil
}

// List returns the non-deleted machines of a workspace ("" = all), optionally one project's,
// in creation order. Leases and threads are loaded in batches.
func (c *Controller) List(ctx context.Context, workspaceID, projectID string) ([]MachineDetail, error) {
	list, err := c.store.ListMachines(ctx, workspaceID, projectID)
	if err != nil {
		return nil, err
	}
	out := make([]MachineDetail, 0, len(list))
	if len(list) == 0 {
		return out, nil
	}
	ids := make([]string, len(list))
	for i, m := range list {
		ids[i] = m.ID
	}
	now := c.now()
	leases, err := c.store.ActiveLeasesFor(ctx, ids, now)
	if err != nil {
		return nil, err
	}
	threads, err := c.store.ListThreadIDsForMachines(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, m := range list {
		d := c.detailOf(m, leases[m.ID], threads[m.ID], now)
		if inst, ok := c.currentInstance(ctx, m.ID); ok {
			d.Instance = &inst
		}
		out = append(out, d)
	}
	c.attachThreads(ctx, out)
	return out, nil
}

// --- config view (GET /api/machines/config) ---

// SizeView is a size with its lock for the workspace (JSON: MachineSize).
type SizeView struct {
	machines.Size
	Locked       bool   `json:"locked,omitempty"`
	LockedReason string `json:"lockedReason,omitempty"`
}

// ProviderInfo describes a configured provider (JSON: MachineProviderInfo).
type ProviderInfo struct {
	ID           machines.ProviderID   `json:"id"`
	Available    bool                  `json:"available"`
	Error        string                `json:"error,omitempty"`
	Capabilities machines.Capabilities `json:"capabilities"`
	IsDefault    bool                  `json:"isDefault"`
}

// PolicyView is the lifecycle policy in seconds (JSON: MachinePolicy).
type PolicyView struct {
	IdleSleepAfterSeconds  int64 `json:"idleSleepAfterSeconds"`
	WindDownSeconds        int64 `json:"windDownSeconds"`
	HibernateAfterSeconds  int64 `json:"hibernateAfterSeconds"`
	ReclaimAfterSeconds    int64 `json:"reclaimAfterSeconds"`
	ManualKeepAwakeSeconds int64 `json:"manualKeepAwakeSeconds"`
	RunLeaseMaxSeconds     int64 `json:"runLeaseMaxSeconds"`
	// CheckpointTTLSeconds: a cloud thread's checkpoint is kept this long after its last activity.
	CheckpointTTLSeconds int64 `json:"checkpointTtlSeconds"`
}

// MachinesConfigView is GET /api/machines/config (JSON: MachinesConfig).
type MachinesConfigView struct {
	Enabled         bool                `json:"enabled"`
	Sizes           []SizeView          `json:"sizes"`
	Providers       []ProviderInfo      `json:"providers"`
	Policy          PolicyView          `json:"policy"`
	DefaultProvider machines.ProviderID `json:"defaultProvider"`
}

// accountReader is implemented by billing.Ledger. Config uses it to show size locks without
// running admission (which records a billing.admission_denied event per locked size).
type accountReader interface {
	GetAccount(ctx context.Context, workspaceID string) (billing.AccountView, error)
}

var planRanks = map[string]int{"free": 0, "lite": 1, "pro": 2, "max": 3, "enterprise": 4}

// Config returns the sizes (locked for the workspace's plan or when no provider offers them),
// the providers with their availability and capabilities, and the lifecycle policy.
func (c *Controller) Config(ctx context.Context, workspaceID string) MachinesConfigView {
	if workspaceID == "" {
		workspaceID = defaultWorkspaceID
	}
	def := c.defaultProvider()
	provs := c.reg.List()
	view := MachinesConfigView{
		Enabled: c.cfg.Machines.Enabled || len(provs) > 0, Sizes: []SizeView{}, Providers: []ProviderInfo{},
		DefaultProvider: def,
		Policy: PolicyView{
			IdleSleepAfterSeconds: secs(c.policy.IdleSleepAfter), WindDownSeconds: secs(c.policy.WindDown),
			HibernateAfterSeconds: secs(c.policy.HibernateAfter), ReclaimAfterSeconds: secs(c.policy.ReclaimAfter),
			ManualKeepAwakeSeconds: secs(c.policy.ManualKeepAwake), RunLeaseMaxSeconds: secs(c.policy.RunLeaseMax),
			CheckpointTTLSeconds: secs(c.policy.CheckpointTTL),
		},
	}
	for _, p := range provs {
		info := ProviderInfo{ID: p.ID(), Available: true, Capabilities: p.Capabilities(), IsDefault: p.ID() == def}
		actx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if err := p.Available(actx); err != nil {
			info.Available, info.Error = false, err.Error()
		}
		cancel()
		view.Providers = append(view.Providers, info)
	}
	var acct *billing.AccountView
	if ar, ok := c.billing.(accountReader); ok {
		if a, err := ar.GetAccount(ctx, workspaceID); err == nil {
			acct = &a
		}
	}
	for _, s := range machines.Sizes {
		sv := SizeView{Size: s}
		if acct != nil {
			sv.Locked, sv.LockedReason = planSizeLock(*acct, s)
		} else if adm := c.billing.AdmitMachine(ctx, workspaceID, s.ID, 0); !adm.Allowed &&
			(adm.Code == "plan_size_locked" || adm.Code == "no_plan" || adm.Code == "memory_cap") {
			sv.Locked, sv.LockedReason = true, adm.Message
		}
		if !sv.Locked && len(provs) > 0 {
			fits := false
			for _, p := range provs {
				if p.Capabilities().Fits(s) {
					fits = true
					break
				}
			}
			if !fits {
				sv.Locked, sv.LockedReason = true, fmt.Sprintf("No configured machine provider offers the %s size", s.Label)
			}
		}
		view.Sizes = append(view.Sizes, sv)
	}
	return view
}

// planSizeLock mirrors billing admission's plan checks (plan, size rank, max size, memory cap)
// without its credit check or its telemetry.
func planSizeLock(a billing.AccountView, s machines.Size) (bool, string) {
	rank, memCap, maxSize := planRanks[a.PlanID], a.Plan.MemoryCapGB, a.Plan.MaxSize
	if a.PlanID == "free" {
		if a.BalanceMicros <= 0 {
			return true, "Choose a plan or add balance to start cloud machines"
		}
		rank, memCap, maxSize = planRanks["lite"], billing.BalanceOnlyMemoryCapGB, ""
	}
	if min, ok := planRanks[s.MinPlan]; !ok || min > rank {
		return true, fmt.Sprintf("The %s size needs the %s plan or higher", s.Label, titleCase(s.MinPlan))
	}
	if maxSize != "" {
		maxIdx, idx := -1, -1
		for i, x := range machines.Sizes {
			if x.ID == maxSize {
				maxIdx = i
			}
			if x.ID == s.ID {
				idx = i
			}
		}
		if maxIdx >= 0 && idx > maxIdx {
			return true, fmt.Sprintf("The %s size is above your plan's largest size", s.Label)
		}
	}
	if memCap > 0 && s.MemoryGB > memCap {
		return true, fmt.Sprintf("The %s size needs %d GB; your plan allows %d GB of awake machines", s.Label, s.MemoryGB, memCap)
	}
	return false, ""
}

func titleCase(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func secs(d time.Duration) int64 { return int64(d / time.Second) }

// isNotFound reports a missing machine.
func isNotFound(err error) bool { return errors.Is(err, machines.ErrMachineNotFound) }
