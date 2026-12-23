package sandbox

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// What one person may have, and what our balance at the provider allows (TON-418). Sign-up is open and a new workspace is
// free to make, so these count a person over all their workspaces.

// PersonLimits bound how many sandboxes run and are kept (0 = no cap), for everybody and for the owner of the server.
type PersonLimits struct {
	Running                 int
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
		PersonRunning: s.cfg.Person.Running, PersonKept: s.cfg.MaxKeptPerson}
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

// Balance is what is left of a prepaid account.
type Balance struct {
	USD     float64
	PastDue bool // it is below zero, and everything has stopped
	At      time.Time
}

// BalanceReader is implemented by drivers that spend from one. The driver decides how often it really asks.
type BalanceReader interface {
	Balance(ctx context.Context, meta CallMeta) (Balance, error)
}

// balanceFor reports whether the balance allows a new sandbox for this person. A balance that can't be read allows none.
// Sandboxes that are there go on.
func (s *Service) balanceFor(ctx context.Context, e *svcEntry, userID string) bool {
	usd, known, reads := s.readBalance(ctx, e)
	p := s.cfg.Person
	return !reads || (known && (usd >= p.BalanceLow || (usd >= p.BalanceStop && s.isOwner(userID))))
}

func (s *Service) watchBalance(ctx context.Context, e *svcEntry) { _, _, _ = s.readBalance(ctx, e) }

// readBalance also says in the log when the balance passes a limit, so that somebody tops it up in time.
func (s *Service) readBalance(ctx context.Context, e *svcEntry) (usd float64, known, reads bool) {
	br, ok := e.driver.(BalanceReader)
	if !ok {
		return 0, false, false
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	b, err := br.Balance(cctx, CallMeta{RequestID: NewRequestID()})
	level := "can't be read: no new sandboxes"
	if p := s.cfg.Person; err == nil {
		switch {
		case b.USD < p.BalanceStop || b.PastDue:
			level = fmt.Sprintf("is below %.2f USD: no new sandboxes. TOP IT UP: at zero everything stops, and 30 days later it is deleted", p.BalanceStop)
		case b.USD < p.BalanceLow:
			level = fmt.Sprintf("is below %.2f USD: new sandboxes only for the owner. Top it up", p.BalanceLow)
		default:
			level = "is enough"
		}
	}
	s.mu.Lock()
	said := e.balanceSaid
	e.balanceSaid = level
	s.mu.Unlock()
	if said != level {
		s.logf("cloud: the balance of service %s (%.2f USD) %s", e.row.ID, b.USD, level)
	}
	if b.PastDue {
		return min(b.USD, -1), err == nil, true
	}
	return b.USD, err == nil, true
}
