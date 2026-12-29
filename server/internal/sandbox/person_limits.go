package sandbox

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// What one person may have, and what our balance at the provider allows (TON-418). Sign-up is open and a new workspace is
// free to make, so these count a person over all their workspaces.

// PersonLimits bound how many sandboxes run and are kept (0 = no cap), for everybody and for the owner of the server.
type PersonLimits struct {
	Running                 int
	MemoryMB                int // of the running ones, added up
	OwnerRunning, OwnerKept int
	Owner                   string // user id
	// BalanceLow and BalanceStop, in USD: below the first only the owner gets a new sandbox, below the second nobody.
	BalanceLow, BalanceStop float64
	// FreeMinutes a month that every person has for nothing, in minutes of 1 vCPU / 4 GiB.
	FreeMinutes int
	// FreeMaxRun is how long a sandbox runs without a pause for somebody who has only those (0 = like everybody's).
	FreeMaxRun time.Duration
}

func (s *Service) isOwner(userID string) bool {
	o := s.cfg.Person.Owner
	return o != "" && strings.TrimSpace(userID) == o
}

// limitsFor are the limits for a sandbox of this person.
func (s *Service) limitsFor(userID string) db.CloudLimits {
	l := db.CloudLimits{WorkspaceRunning: s.cfg.MaxRunning, WorkspaceKept: s.cfg.MaxKept, ServiceKept: s.cfg.MaxKeptService,
		PersonRunning: s.cfg.Person.Running, PersonMemoryMB: s.cfg.Person.MemoryMB, PersonKept: s.cfg.MaxKeptPerson}
	if s.plans() != nil { // the memory of the plan instead (limitsIn). How many are kept stays limited
		l.WorkspaceRunning, l.PersonRunning, l.PersonMemoryMB = 0, 0, 0
	}
	if s.isOwner(userID) {
		if l.PersonRunning > 0 {
			l.PersonRunning = max(l.PersonRunning, s.cfg.Person.OwnerRunning)
		}
		if l.PersonKept > 0 {
			l.PersonKept = max(l.PersonKept, s.cfg.Person.OwnerKept)
		}
	}
	return l
}

// MostRunning is how many sandboxes of this person may run at once (0 = no limit).
func (s *Service) MostRunning(userID string) int {
	if s == nil {
		return 0
	}
	return s.limitsFor(userID).PersonRunning
}

// RunningOf is how many sandboxes of this person run now. nil: there is no limit, or nobody knows.
func (s *Service) RunningOf(ctx context.Context, userID string) *protocol.CloudRunning {
	most := s.MostRunning(userID)
	if most <= 0 || userID == "" {
		return nil
	}
	n, err := s.db.CountCloudSandboxesOfPerson(ctx, userID)
	if err != nil {
		s.logf("cloud: %v", err)
		return nil
	}
	return &protocol.CloudRunning{Running: n, Allowed: most}
}

// Balance is what is left of a prepaid account.
type Balance struct {
	USD     float64
	PastDue bool // it is below zero, and everything has stopped
	At      time.Time
	// MemoryMB is what the account lets run at once (0 = it doesn't say). DiskGBDayUSD is what a GB of a kept disk costs a day.
	MemoryMB     int
	DiskGBDayUSD float64
}

// BalanceReader is implemented by drivers that spend from one. The driver decides how often it really asks.
type BalanceReader interface {
	Balance(ctx context.Context, meta CallMeta) (Balance, error)
}

// balanceFor reports whether the balance allows a new sandbox for this person. A balance that can't be read allows none.
// Sandboxes that are there go on.
func (s *Service) balanceFor(ctx context.Context, e *svcEntry, userID string) bool {
	usd, stop, known, reads := s.readBalance(ctx, e)
	return !reads || (known && (usd >= max(s.cfg.Person.BalanceLow, stop) || (usd >= stop && s.isOwner(userID))))
}

// keptDays is for how many days the balance has to pay for the disks that are there when nothing new starts any more.
const keptDays = 3

// balanceStop is the setting, or what the kept disks and the snapshots cost in keptDays when that is more.
func (s *Service) balanceStop(ctx context.Context, e *svcEntry, b Balance) float64 {
	stop := s.cfg.Person.BalanceStop
	rows, err := s.db.ListLiveCloudSandboxes(ctx)
	if err != nil {
		s.logf("cloud: what the kept disks cost: %v", err)
		return stop
	}
	var diskMB int
	for _, r := range rows {
		if r.ServiceID == e.row.ID {
			diskMB += r.DiskMB
		}
	}
	_, snapshots, err := s.db.CloudSnapshotStorage(ctx, e.row.ID)
	if err != nil {
		s.logf("cloud: what the snapshots cost: %v", err)
	}
	return max(stop, (float64(diskMB)/1024+float64(snapshots)/(1<<30))*b.DiskGBDayUSD*keptDays)
}

func (s *Service) watchBalance(ctx context.Context, e *svcEntry) { _, _, _, _ = s.readBalance(ctx, e) }

// readBalance also learns how much memory the account allows, so nobody has to change a setting after a top-up. It says in the log when the balance passes a limit, so that somebody tops it up in time.
func (s *Service) readBalance(ctx context.Context, e *svcEntry) (usd, stop float64, known, reads bool) {
	br, ok := e.driver.(BalanceReader)
	if !ok {
		return 0, 0, false, false
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	b, err := br.Balance(cctx, CallMeta{RequestID: NewRequestID()})
	level := "can't be read: no new sandboxes"
	if p := s.cfg.Person; err == nil {
		stop = s.balanceStop(ctx, e, b)
		switch {
		case b.USD < stop || b.PastDue:
			level = fmt.Sprintf("is below %.2f USD: no new sandboxes. TOP IT UP: at zero everything stops, and 30 days later it is deleted", stop)
		case b.USD < p.BalanceLow:
			level = fmt.Sprintf("is below %.2f USD: new sandboxes only for the owner. Top it up", p.BalanceLow)
		default:
			level = "is enough"
		}
	}
	s.mu.Lock()
	said := e.balanceSaid
	e.balanceSaid = level
	if err == nil {
		e.balance = b
	}
	s.mu.Unlock()
	if said != level {
		s.logf("cloud: the balance of service %s (%.2f USD) %s", e.row.ID, b.USD, level)
	}
	if b.PastDue {
		return min(b.USD, -1), stop, err == nil, true
	}
	return b.USD, stop, err == nil, true
}
