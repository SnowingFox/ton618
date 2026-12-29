package turn

import (
	"context"
	"errors"
	"fmt"
	"log"
	"reflect"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// A Cloud turn that meets a limit of what runs at once waits for a place (TON-424), like one whose Git host is away: no
// sandbox and no agent has started for it, and its messages are stored. A stop of the server ends it, and the next server starts
// it again in the same place of the line (TON-621).
var (
	placeWaitMax    = 30 * time.Minute // on a server without plans
	placeWaitTry    = 3 * time.Second
	placeWaitNoRoom = 30 * time.Second // after the provider itself refused, although we counted a place
	placeWaitMoney  = 15 * time.Second // each refusal is an event of the billing
)

// checkoutStepPlace is the setup line's step while a turn waits. Only then has the status a Place.
const checkoutStepPlace = "sandbox_place_wait"

// waitForPlace makes room among idle sandboxes, or waits, until ensure gets a sandbox or fails for another reason. full is what
// the first try met.
func (c *Coordinator) waitForPlace(ctx context.Context, l turnLaunch, rep *checkoutReporter, svc *sandbox.Service, req sandbox.StartRequest, full *db.CloudPlace, ensure func() error) (err error) {
	w := svc.WaitForPlace(req, *full)
	defer func() {
		// With a sandbox its agent may begin, also while the server stops. Then it must not start again by itself.
		if err != nil && l.m.shutdown.Load() {
			w.Keep()
		} else {
			w.Leave()
		}
	}()
	var until time.Time
	if !svc.PlansApply() {
		until = time.Now().Add(placeWaitMax)
	}
	paid := false
	for pause := time.Duration(0); ; {
		wait := pause
		if !until.IsZero() {
			wait = min(wait, time.Until(until)) // the page shows until
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		pause = placeWaitTry
		if c.startsNoTurns(ctx) {
			return l.m.endWithServer()
		}
		if !until.IsZero() && !time.Now().Before(until) {
			return &sandbox.GateError{Code: protocol.CloudErrLimitReached, Err: errors.New(placeWaitOver(*full))}
		}
		if full.Scope == protocol.CloudPlaceCredits {
			paid = true
			c.waitsForCredits(ctx, l, rep, req, *full)
		} else if ahead := w.Ahead(); ahead > 0 {
			rep.waitsForPlace(*full, ahead, until)
			continue
		}
		if err := c.checkWaitingSender(ctx, l); err != nil {
			return err
		}
		w.MakeRoom(ctx)
		if c.startsNoTurns(ctx) { // last, right before a sandbox is asked for
			return l.m.endWithServer()
		}
		err := ensure()
		now := sandbox.FullPlace(err)
		if now == nil || ctx.Err() != nil {
			if err == nil && paid {
				c.noteCredits(ctx, l, req)
			}
			return err
		}
		if errors.Is(err, sandbox.ErrNoRoom) || now.Account {
			pause = placeWaitNoRoom
		} else if now.Scope == protocol.CloudPlaceCredits {
			pause = placeWaitMoney
		}
		full = now
		w.Update(*full)
		if full.Scope != protocol.CloudPlaceCredits {
			rep.waitsForPlace(*full, w.Ahead(), until)
		}
	}
}

func placeWaitOver(p db.CloudPlace) string {
	switch p.Scope {
	case protocol.CloudPlacePerson:
		return "Your other cloud threads kept working for 30 minutes, so this one didn't start. Try again when one of them is done"
	case protocol.CloudPlaceWorkspace:
		return "The other cloud threads in this workspace kept working for 30 minutes, so this one didn't start. Try again when one of them is done"
	}
	return "Cloud stayed busy for 30 minutes, so this one didn't start. Try again later"
}

// waitsForPlace shows what the turn waits for. The numbers of a service are the operator's own.
func (r *checkoutReporter) waitsForPlace(p db.CloudPlace, ahead int, until time.Time) {
	out := &protocol.CheckoutPlace{Scope: p.Scope, Unit: p.Unit, Ahead: &ahead}
	if !until.IsZero() {
		out.Until = until.UTC().Format(time.RFC3339)
	}
	switch {
	case p.Scope == protocol.CloudPlaceService:
	case p.Unit == protocol.CloudPlaceMemory:
		out.UsedMB, out.LimitMB, out.NeedMB = p.Used, p.Limit, p.Need
	default:
		out.Used, out.Limit = p.Used, p.Limit
	}
	line := "Waiting for a machine"
	if ahead > 0 {
		line += fmt.Sprintf(" · %d ahead of you", ahead)
	}
	r.showPlace(out, line)
}

// waitsForCredits shows why nothing pays for the sandbox, with who can change that.
func (c *Coordinator) waitsForCredits(ctx context.Context, l turnLaunch, rep *checkoutReporter, req sandbox.StartRequest, p db.CloudPlace) {
	why := p.Pause
	if view, _, err := c.cloudPause(ctx, l, req); err == nil && view != nil {
		why = view
	}
	if why != nil {
		rep.showPlace(&protocol.CheckoutPlace{Scope: p.Scope, Unit: protocol.CloudPlaceCount, Pause: why}, why.Message)
	}
}

func (c *Coordinator) cloudPause(ctx context.Context, l turnLaunch, req sandbox.StartRequest) (*protocol.WorkPause, bool, error) {
	c.cfgMu.RLock()
	fn := c.workPauseFn
	c.cfgMu.RUnlock()
	if fn == nil {
		return nil, false, nil
	}
	return fn(ctx, PausedWork{WorkspaceID: req.WorkspaceID, UserID: l.m.actingUser, SandboxOwner: req.OwnerUserID, Cloud: true, RouteID: l.turnRecord.RouteID, ModelKey: l.turnRecord.ModelKey})
}

// noteCredits: the turn waited for credits and has them now, so its model calls may finish below zero like those of any other.
func (c *Coordinator) noteCredits(ctx context.Context, l turnLaunch, req sandbox.StartRequest) {
	st, ok := c.store.(interface {
		SetTurnOnCredits(ctx context.Context, turnID string, on bool) error
	})
	if !ok {
		return
	}
	pause, on, err := c.cloudPause(ctx, l, req)
	if err == nil {
		err = st.SetTurnOnCredits(ctx, l.turnRecord.ID, on && pause == nil)
	}
	if err != nil {
		log.Printf("turn %s: its credits: %s", l.turnRecord.ID, errkind.Of(err))
	}
}

func (r *checkoutReporter) showPlace(p *protocol.CheckoutPlace, line string) {
	r.mu.Lock()
	same := r.cur != nil && reflect.DeepEqual(r.cur.Place, p)
	r.mu.Unlock()
	if same {
		return
	}
	step := r.stepChange(checkoutStepPlace, line, protocol.CheckoutStepRunning, "", "", line)
	r.publish(func(st *protocol.ThreadCheckoutStatus, now time.Time) { // in one go: the page never shows the line without its place
		step(st, now)
		st.Place = p
	})
}

// placeOver drops the place once the turn waits for it no longer. It reports whether that changed something, or a new one
// came: then it is stored at once, for a page that is opened now.
func placeOver(st *protocol.ThreadCheckoutStatus, before *protocol.CheckoutPlace) (changed bool) {
	waits := false
	for _, s := range st.Steps {
		waits = waits || (s.ID == checkoutStepPlace && s.Status == protocol.CheckoutStepRunning)
	}
	if !waits {
		st.Place = nil
	}
	return st.Place != before
}

// --- after a restart ---

// placeStore is the optional Store extension (satisfied by *db.DB) that knows the turns in the line.
type placeStore interface {
	EndedPlaceWaits(ctx context.Context) ([]db.EndedPlaceWait, error)
}

// placeStartsAtOnce is how many cut turns one sweep puts back. They only go on waiting.
const placeStartsAtOnce = 5

// goOnWaiting starts the turns again that waited for a sandbox when their server stopped. No agent had begun in them, so nothing
// is done twice. They keep their place in the line, and what was sent meanwhile stays behind them.
func (c *Coordinator) goOnWaiting(ctx context.Context) {
	svc, _ := c.cloudService()
	ps, ok := c.store.(placeStore)
	if svc == nil || !ok || !svc.Enabled() {
		return
	}
	if err := svc.RestorePlaces(ctx); err != nil {
		log.Printf("cloud: the line for a sandbox: %s", errkind.Of(err))
		return
	}
	waits, err := ps.EndedPlaceWaits(ctx)
	if err != nil {
		log.Printf("cloud: the line for a sandbox: %s", errkind.Of(err))
		return
	}
	started := 0
	for _, w := range waits {
		if started == placeStartsAtOnce || ctx.Err() != nil {
			return
		}
		if w.Cut {
			started++
			if !c.startAgain(ctx, w) {
				continue
			}
		}
		if err := svc.LeavePlace(ctx, w.ThreadID, w.TurnID); err != nil { // nothing when the turn has started again
			log.Printf("cloud: the line for a sandbox: %s", errkind.Of(err))
		}
	}
}

// startAgain reports whether that is settled. Else the next sweep tries again.
func (c *Coordinator) startAgain(ctx context.Context, w db.EndedPlaceWait) (settled bool) {
	unlock, err := lockThreadQueue(ctx, w.ThreadID)
	if err != nil {
		return false
	}
	defer unlock()
	old, err := c.store.GetTurn(ctx, w.TurnID)
	if err != nil {
		return errors.Is(err, db.ErrNotFound)
	}
	thread, err := c.store.GetThread(ctx, w.ThreadID)
	if err != nil || thread.Archived {
		return thread.Archived || errors.Is(err, db.ErrNotFound)
	}
	input := asRetry(thread, old, StartTurnInput{UserID: old.UserID, Attachments: old.Attachments, Source: old.Source, Intent: old.Intent, AutoWake: !old.Source.FromPerson(), dropWork: true})
	input.PromptPrefix = "" // no agent has read it
	if err = c.checkQueuedSender(ctx, thread, input); err == nil {
		_, err = c.StartTurn(ctx, w.ThreadID, input)
	}
	switch {
	case err == nil:
		queuedRetries.Delete(w.TurnID)
		return true
	case isPaused(err): // it waits like a new message
		if qs, ok := c.queueStore(); ok {
			if _, qerr := c.enqueue(ctx, qs, thread, input, err); qerr == nil {
				c.broadcastThreadSnapshot(ctx, w.ThreadID)
				return true
			}
		}
	case errors.Is(err, db.ErrTurnsHeld), errors.Is(err, ErrTurnAlreadyActive), errors.Is(err, db.ErrThreadBusy):
		return false
	case errors.Is(err, db.ErrNotLastTurn), queuedRunUnsendable(err): // something newer came, or it can't start as it was sent: Retry stays
		return true
	}
	log.Printf("thread %s: its turn that waited for a sandbox didn't start again: %s", w.ThreadID, errkind.Of(err))
	return noteQueuedRetry(w.TurnID) > maxQueuedRunRetries
}
