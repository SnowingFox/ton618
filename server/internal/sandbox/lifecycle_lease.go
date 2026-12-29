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
		cur, gerr = s.takeOver(ctx, cur, false)
	}
	hold := s.holdRow(st.Row.ID, tok, label)
	hold.Side = sideThread
	if gerr == nil {
		cur, gerr = s.db.TakeCloudHold(ctx, hold, cur.Kind == string(protocol.CloudSandboxKindThread))
		if gerr == nil && cur.State != protocol.CloudSandboxRunning { // ended or paused by force since
			gerr = fmt.Errorf("%w: sandbox is %s", db.ErrConflict, cur.State)
			s.dropHold(ctx, hold)
		}
	}
	if gerr != nil {
		return nil, gerr
	}
	s.emit(cur)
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
		go l.renew() // before the provider's answer, which can take longer than a hold lives without a sign of life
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
				l.giveBack(ctx, hold, db.CloudSandboxPatch{})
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
			exp := now.Add(s.cfg.TurnLeaseTTL)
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

// holdRenewEvery: a hold is dead after 30 s without a sign of life (db.cloudHoldLive), so two may fail in a row.
const (
	holdRenewEvery = 10 * time.Second
	holdRenewTime  = 5 * time.Second
)

func (s *Service) holdRow(id string, tok uint64, holder string) db.CloudHold {
	return db.CloudHold{SandboxID: id, Server: s.instance, Number: int64(tok), Holder: holder}
}

// renew shows that this server is alive and still holds the sandbox. Apart from the heartbeat, which waits for the provider.
func (l *sandboxLease) renew() {
	t := time.NewTicker(holdRenewEvery)
	defer t.Stop()
	for {
		select {
		case <-l.stopped:
			return
		case <-t.C:
			l.renewOnce()
		}
	}
}

func (l *sandboxLease) renewOnce() {
	var holds []db.CloudHold
	l.s.mu.Lock()
	if l.s.leases[l.id] == l {
		for tok, holder := range l.holders {
			holds = append(holds, l.s.holdRow(l.id, tok, holder))
		}
	}
	l.s.mu.Unlock()
	ctx, cancel := context.WithTimeout(l.ctx, holdRenewTime)
	defer cancel()
	if err := l.s.db.RenewCloudHolds(ctx, holds); err != nil && l.ctx.Err() == nil {
		l.s.logSandbox(db.CloudSandboxRow{ID: l.id}, "renew its hold: %v", err)
	}
}

// dropHold ends a hold that never got a lease here.
func (s *Service) dropHold(ctx context.Context, h db.CloudHold) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if _, _, err := s.db.GiveBackCloudHold(ctx, h, db.CloudSandboxPatch{}); err != nil {
		s.logSandbox(db.CloudSandboxRow{ID: h.SandboxID}, "drop a hold: %v (it ends by itself after 30 s)", err)
	}
}

// giveBack ends one hold of this lease, which is no longer in l.holders, whatever became of the turn's context.
func (l *sandboxLease) giveBack(ctx context.Context, h db.CloudHold, idle db.CloudSandboxPatch) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	row, _, err := l.s.db.GiveBackCloudHold(ctx, h, idle)
	if err != nil {
		l.s.logSandbox(db.CloudSandboxRow{ID: l.id}, "give back its hold: %v (it ends by itself after 30 s)", err)
		return
	}
	l.s.emit(row)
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
		asked := l.s.now() // the provider counts from a moment after this
		if _, err := e.driver.SetTimeout(ctx, CallMeta{RequestID: requestID}, r.ProviderRef, l.s.cfg.TurnLeaseTTL); err == nil {
			if l.ctx.Err() == nil && l.s.isLeaseCurrent(l) {
				// Broadcast the new deadline: the footer's "Ends in" follows the keep-alive
				// (TON-209; it used to be written silently and the popover froze).
				exp := asked.Add(l.s.cfg.TurnLeaseTTL)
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
	releasedHolder := l.holders[tok]
	delete(l.holders, tok)
	delete(l.sideHolders, tok)
	remaining := len(l.holders)
	hold := s.holdRow(l.id, tok, releasedHolder)
	if remaining == 0 {
		delete(s.leases, l.id)
		l.stopHeartbeat()
	}
	s.mu.Unlock()

	if remaining > 0 {
		// Another turn still holds this sandbox: keep heartbeat running, do NOT set idle timeout,
		// do NOT update last_active_at, and keep busy=true.
		l.giveBack(ctx, hold, db.CloudSandboxPatch{})
		if turnID != "" {
			evCtx, evCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			_ = s.db.AppendCloudSandboxEvent(evCtx, db.CloudEventRow{SandboxID: l.id, Type: protocol.CloudEventTurnEnded, ActorKind: protocol.CloudActorTurn, TurnID: turnID})
			evCancel()
		}
		return
	}

	// 1 -> 0 on this server. Read with a fresh bounded context, bound SetTimeout, then create a fresh write context after
	// SetTimeout so a stalled provider RPC never prevents giving back the hold. The idle clock starts in the same step,
	// and only when no other server holds the sandbox. Its heartbeat then sets the provider's timeout again.
	readCtx, readCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	r, err := s.db.GetCloudSandbox(readCtx, l.id)
	readCancel()
	if err != nil {
		return
	}
	now := s.now()
	patch := db.CloudSandboxPatch{LastActiveAt: &now}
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
			if serr != nil { // the deadline stays: the provider lets it run until then, or it sleeps already (TON-487)
				s.logSandbox(r, "set idle timeout: %v", serr)
			} else {
				exp := now.Add(s.cfg.IdleAfter)
				patch.ExpiresAt = timepp(&exp)
			}
		}
	}
	l.giveBack(ctx, hold, patch)
	writeCtx, writeCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer writeCancel()
	if turnID != "" {
		_ = s.db.AppendCloudSandboxEvent(writeCtx, db.CloudEventRow{SandboxID: r.ID, Type: protocol.CloudEventTurnEnded, ActorKind: protocol.CloudActorTurn, TurnID: turnID})
	}
}
