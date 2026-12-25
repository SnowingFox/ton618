package sandbox

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// We pay for copies, so they have limits (TH-74, 2026-12-25). Every start for a copy counts, also one that failed, was stopped or
// found nothing new, because it costs the same. The save before an end is no copy and has none of these limits.

// copyLimits are the limits with this much time a day for one service.
func copyLimits(perService time.Duration) db.CloudCopyLimits {
	return db.CloudCopyLimits{Runs: 4, Gap: 2 * time.Hour, PerSandbox: 30 * time.Minute, PerService: perService,
		Longest: copyTime, Tail: pauseTimeout + time.Minute}
}

// moneyForCopies: people's own work comes first, so there are none when the balance is low or can't be read.
func (s *Service) moneyForCopies(ctx context.Context, e *svcEntry) bool {
	usd, stop, known, reads := s.readBalance(ctx, e)
	return !reads || known && usd >= max(s.cfg.Person.BalanceLow, stop)
}

// CopyLimitsReached says why disks that wait for a copy get none now. For the operator, never for people.
func (s *Service) CopyLimitsReached(ctx context.Context) (out []protocol.CloudCopyLimit, err error) {
	if s.copier == nil {
		return nil, nil
	}
	took, err := s.db.CloudCopyTime(ctx)
	if err != nil {
		return nil, err
	}
	l := s.cfg.CopyLimits
	for _, e := range s.entries() {
		if !s.canCopy(e) {
			continue
		}
		at := protocol.CloudCopyLimit{ServiceName: firstNonEmpty(e.row.Name, e.row.ID)}
		if !s.moneyForCopies(ctx, e) {
			at.Reason = protocol.CloudCopyLimitBalance
			out = append(out, at)
		}
		if used := took[e.row.ID]; used+l.Tail+time.Minute > l.PerService {
			at.Reason, at.UsedSeconds, at.LimitSeconds = protocol.CloudCopyLimitService, int64(used/time.Second), int64(l.PerService/time.Second)
			out = append(out, at)
		}
		used, err := s.db.CloudCopiesUsedUp(ctx, []string{e.row.ID}, l)
		if err != nil {
			return nil, err
		}
		if len(used) > 0 {
			out = append(out, protocol.CloudCopyLimit{ServiceName: at.ServiceName, Reason: protocol.CloudCopyLimitSandbox, Sandboxes: len(used)})
		}
	}
	return out, nil
}

// sayCopyLimits writes the limits that are reached to the log, once for each change.
func (s *Service) sayCopyLimits(ctx context.Context) {
	reached, err := s.CopyLimitsReached(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.logf("cloud: limits for copies: %v", err)
		}
		return
	}
	var lines []string
	for _, l := range reached {
		switch l.Reason {
		case protocol.CloudCopyLimitBalance:
			lines = append(lines, fmt.Sprintf("service %s makes none, because its balance is low", l.ServiceName))
		case protocol.CloudCopyLimitService:
			lines = append(lines, fmt.Sprintf("service %s has used its %s of the last 24 hours", l.ServiceName, time.Duration(l.LimitSeconds)*time.Second))
		case protocol.CloudCopyLimitSandbox:
			lines = append(lines, fmt.Sprintf("%d sandboxes of service %s have used up theirs of the last 24 hours", l.Sandboxes, l.ServiceName))
		}
	}
	slices.Sort(lines)
	now := strings.Join(lines, "; ")
	switch last := s.copyLimitsSaid.Swap(&now); {
	case last == nil && now == "" || last != nil && *last == now:
	case now == "":
		s.logf("cloud: copies of disks: no limit is reached any more")
	default:
		s.logf("cloud: copies of disks: %s", now)
	}
}
