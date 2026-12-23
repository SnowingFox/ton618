package sandbox

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// --- turn lease (refcounted multi-holder, TON-217) ---

// sandboxLease tracks all active turn holders (main + side threads) for one sandbox with a
// single shared heartbeat goroutine while len(holders) > 0.
type sandboxLease struct {
	s           *Service
	id          string
	holders     map[uint64]string // unique lease token → holder label (turn id)
	sideHolders map[uint64]bool   // subset of holders belonging to read-only side threads
	primary     string            // holder label currently stored in cloud_sandboxes.busy_holder
	ctx         context.Context
	cancel      context.CancelFunc
	tickMu      sync.Mutex
	tickCancel  context.CancelFunc
	once        sync.Once
	stopped     chan struct{}
}

func (l *sandboxLease) stopHeartbeat() {
	l.once.Do(func() {
		if l.cancel != nil {
			l.cancel()
		}
		l.cancelInflightTick()
		close(l.stopped)
	})
}

func (l *sandboxLease) setTickCancel(fn context.CancelFunc) {
	l.tickMu.Lock()
	l.tickCancel = fn
	l.tickMu.Unlock()
}

func (l *sandboxLease) cancelInflightTick() {
	l.tickMu.Lock()
	fn := l.tickCancel
	l.tickMu.Unlock()
	if fn != nil {
		fn()
	}
}

func (s *Service) isLeaseCurrent(l *sandboxLease) bool {
	s.mu.Lock()
	cur := s.leases[l.id] == l && len(l.holders) > 0
	s.mu.Unlock()
	return cur
}

func (s *Service) holdChecked(ctx context.Context, st *Started, holder, turnID string, sideThread bool) (release func(context.Context), err error) {
	unlockOp := s.lockSandboxOp(st.Row.ID)
	defer unlockOp()

	s.mu.Lock()
	s.leaseSeq++
	tok := s.leaseSeq
	s.mu.Unlock()
	label := strings.TrimSpace(holder)
	if label == "" {
		label = fmt.Sprintf("holder-%d", tok)
	}
	// The use and the lease in one step, or neither: the database refuses them during a pause and after the date.
	cur, gerr := s.db.GetCloudSandbox(ctx, st.Row.ID)
	if gerr == nil && cur.State != protocol.CloudSandboxRunning {
		gerr = fmt.Errorf("%w: sandbox is %s", db.ErrConflict, cur.State)
	}
	if gerr == nil {
		cur, gerr = s.countUse(ctx, cur, label)
		if gerr == nil && cur.State != protocol.CloudSandboxRunning { // ended or paused by force since
			gerr = fmt.Errorf("%w: sandbox is %s", db.ErrConflict, cur.State)
		}
	}
	if gerr != nil {
		return nil, gerr
	}
	st.Row = cur

	s.mu.Lock()
	l := s.leases[st.Row.ID]
	first := false
	if l == nil {
		hbCtx, hbCancel := context.WithCancel(context.Background())
		l = &sandboxLease{
			s:           s,
			id:          st.Row.ID,
			holders:     map[uint64]string{},
			sideHolders: map[uint64]bool{},
			primary:     label,
			ctx:         hbCtx,
			cancel:      hbCancel,
			stopped:     make(chan struct{}),
		}
		s.leases[st.Row.ID] = l
		first = true
	}
	l.holders[tok] = label
	if sideThread {
		l.sideHolders[tok] = true
	}
	s.mu.Unlock()

	if first {
		now := s.now()
		patch := db.CloudSandboxPatch{}
		// Refresh the provider lease TTL on 0 -> 1 so a fast-path attach whose previous holder
		// released (setting IdleAfter) before Hold ran never runs on a short idle deadline.
		if e := s.entry(cur.ServiceID); e != nil && e.driver != nil && cur.ProviderRef != "" && s.reachable(e, now) {
			tctx, tcancel := context.WithTimeout(ctx, 15*time.Second)
			_, serr := e.driver.SetTimeout(tctx, CallMeta{RequestID: cur.RequestID}, cur.ProviderRef, s.cfg.TurnLeaseTTL)
			tcancel()
			if serr != nil {
				// Roll back the newly added lease entry before returning.
				s.mu.Lock()
				if s.leases[st.Row.ID] == l {
					delete(s.leases, st.Row.ID)
				}
				s.mu.Unlock()
				l.stopHeartbeat()
				if cur.BusyHolder == label {
					_, _ = s.forceTransition(context.WithoutCancel(ctx), cur.ID, "", db.CloudSandboxPatch{BusyHolder: strp("")}, nil)
				}
				if errors.Is(serr, ErrNotFound) {
					unlockOp() // markGone takes it
					_, _ = s.markGone(context.WithoutCancel(ctx), cur, anyVersion, protocol.CloudEndLost, "", serr)
					return nil, fmt.Errorf("%w: sandbox %s is no longer at the provider", db.ErrConflict, cur.ID)
				}
				s.logSandbox(cur, "hold set timeout: %v", serr)
				fctx, fcancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				s.recordCallFailure(fctx, e, serr)
				fcancel()
				return nil, serr
			}
			exp := s.now().Add(s.cfg.TurnLeaseTTL)
			patch.ExpiresAt = timepp(&exp)
		}
		row, terr := s.forceTransition(ctx, st.Row.ID, "", patch, nil)
		if terr == nil {
			st.Row = row
		}
		go l.heartbeat(cur.RequestID)
	}
	if turnID != "" {
		_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: st.Row.ID, Type: protocol.CloudEventTurnStarted, ActorKind: protocol.CloudActorTurn, TurnID: turnID})
	}
	var releaseOnce sync.Once
	return func(ctx context.Context) {
		releaseOnce.Do(func() { s.release(ctx, l, tok, turnID) })
	}, nil
}

func (l *sandboxLease) heartbeat(requestID string) {
	t := time.NewTicker(l.s.cfg.TurnLeaseHeartbeat)
	defer t.Stop()
	for {
		select {
		case <-l.stopped:
			return
		case <-t.C:
			if !l.tick(requestID) {
				return
			}
		}
	}
}

// tick refreshes the provider TTL and DB ExpiresAt under lockSandboxOp so it can never race with
// or overwrite the idle deadline written by the final 1 -> 0 release.
func (l *sandboxLease) tick(requestID string) bool {
	unlockOp := l.s.lockSandboxOp(l.id)
	defer unlockOp()

	if !l.s.isLeaseCurrent(l) || l.ctx.Err() != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(l.ctx, 20*time.Second)
	l.setTickCancel(cancel)
	defer func() {
		l.setTickCancel(nil)
		cancel()
	}()
	r, err := l.s.db.GetCloudSandbox(ctx, l.id)
	if err != nil {
		// Never terminate the heartbeat loop on a cancelled per-tick ctx or transient DB error
		// while the lease is still current (another holder may have joined).
		return l.ctx.Err() == nil && l.s.isLeaseCurrent(l)
	}
	if r.State != protocol.CloudSandboxRunning {
		return false
	}
	l.s.endLongTurns(ctx, r)
	if e := l.s.entry(r.ServiceID); e != nil && e.driver != nil {
		if _, err := e.driver.SetTimeout(ctx, CallMeta{RequestID: requestID}, r.ProviderRef, l.s.cfg.TurnLeaseTTL); err == nil {
			if l.ctx.Err() == nil && l.s.isLeaseCurrent(l) {
				// Broadcast the new deadline: the footer's "Ends in" follows the keep-alive
				// (TON-209; it used to be written silently and the popover froze).
				exp := l.s.now().Add(l.s.cfg.TurnLeaseTTL)
				_, _ = l.s.forceTransition(ctx, l.id, "", db.CloudSandboxPatch{ExpiresAt: timepp(&exp)}, nil)
			}
		} else if !errors.Is(ctx.Err(), context.Canceled) && l.ctx.Err() == nil {
			l.s.logSandbox(r, "heartbeat: %v", err)
			fctx, fcancel := context.WithTimeout(context.WithoutCancel(l.ctx), 5*time.Second)
			l.s.recordCallFailure(fctx, e, err)
			fcancel()
		}
	}
	return true
}

func (s *Service) release(ctx context.Context, l *sandboxLease, tok uint64, turnID string) {
	// If this looks like the final 1 -> 0 release, cancel any in-flight heartbeat tick first so
	// release doesn't stall waiting for a slow heartbeat SetTimeout RPC before acquiring lockSandboxOp.
	s.mu.Lock()
	if s.leases[l.id] == l && len(l.holders) <= 1 {
		l.cancelInflightTick()
	}
	s.mu.Unlock()

	unlockOp := s.lockSandboxOp(l.id)
	defer unlockOp()

	s.mu.Lock()
	if s.leases[l.id] != l {
		// Lease was already force-cleared (Pause/Kill/retire).
		s.mu.Unlock()
		if turnID != "" {
			evCtx, evCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			_ = s.db.AppendCloudSandboxEvent(evCtx, db.CloudEventRow{SandboxID: l.id, Type: protocol.CloudEventTurnEnded, ActorKind: protocol.CloudActorTurn, TurnID: turnID})
			evCancel()
		}
		return
	}
	releasedHolder, existed := l.holders[tok]
	delete(l.holders, tok)
	delete(l.sideHolders, tok)
	remaining := len(l.holders)
	nextPrimary := ""
	if remaining == 0 {
		delete(s.leases, l.id)
		l.stopHeartbeat()
	} else if existed && releasedHolder == l.primary {
		// Check whether another active token still carries the same primary holder; otherwise pick
		// the oldest remaining holder (lowest token) so DB busy_holder stays live and accurate.
		stillPresent := false
		var minTok uint64
		for k, h := range l.holders {
			if h == l.primary {
				stillPresent = true
				break
			}
			if minTok == 0 || k < minTok {
				minTok = k
			}
		}
		if !stillPresent && minTok != 0 {
			l.primary = l.holders[minTok]
			nextPrimary = l.primary
		}
	}
	s.mu.Unlock()

	if remaining > 0 {
		// Another turn still holds this sandbox: keep heartbeat running, do NOT set idle timeout,
		// do NOT update last_active_at, and keep busy=true. Use a fresh non-cancelled context so
		// cancelling the primary turn still hands off busy_holder and records turn_ended.
		if nextPrimary != "" || turnID != "" {
			remCtx, remCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			if nextPrimary != "" {
				_, _ = s.forceTransition(remCtx, l.id, "", db.CloudSandboxPatch{BusyHolder: strp(nextPrimary)}, nil)
			}
			if turnID != "" {
				_ = s.db.AppendCloudSandboxEvent(remCtx, db.CloudEventRow{SandboxID: l.id, Type: protocol.CloudEventTurnEnded, ActorKind: protocol.CloudActorTurn, TurnID: turnID})
			}
			remCancel()
		}
		return
	}

	// 1 -> 0: last holder released. Read with a fresh bounded context, bound SetTimeout, then
	// create a fresh write context after SetTimeout so a stalled provider RPC never prevents DB
	// busy_holder clearance and idle ExpiresAt persistence.
	readCtx, readCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	r, err := s.db.GetCloudSandbox(readCtx, l.id)
	readCancel()
	if err != nil {
		return
	}
	now := s.now()
	patch := db.CloudSandboxPatch{BusyHolder: strp(""), LastActiveAt: &now}
	if r.UseCount > 0 {
		patch.LastUsedAt = &now
	}
	if r.State == protocol.CloudSandboxRunning {
		// The idle timer starts now. ton618 acts at IdleAfter (the reconciler saves uncommitted
		// work as a WIP commit, then kills or pauses); the provider's own timeout is set a
		// grace period later, so it only acts when ton618 could not (server down).
		if e := s.entry(r.ServiceID); e != nil && e.driver != nil && s.reachable(e, now) {
			tctx, tcancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			_, serr := e.driver.SetTimeout(tctx, CallMeta{RequestID: r.RequestID}, r.ProviderRef, s.cfg.IdleAfter+s.idleGrace())
			tcancel()
			if serr != nil {
				s.logSandbox(r, "set idle timeout: %v", serr)
			}
		}
		exp := now.Add(s.cfg.IdleAfter)
		patch.ExpiresAt = timepp(&exp)
	}
	writeCtx, writeCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer writeCancel()
	_, _ = s.forceTransition(writeCtx, r.ID, "", patch, nil)
	if turnID != "" {
		_ = s.db.AppendCloudSandboxEvent(writeCtx, db.CloudEventRow{SandboxID: r.ID, Type: protocol.CloudEventTurnEnded, ActorKind: protocol.CloudActorTurn, TurnID: turnID})
	}
}
