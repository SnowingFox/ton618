package turn

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// A Cloud turn that meets a limit of what runs at once waits for a place (TON-424), like one whose Git host is away: no
// sandbox and no agent has started for it, its messages are stored, and a stop of the server ends it with Retry.
var (
	placeWaitMax    = 30 * time.Minute
	placeWaitTry    = 3 * time.Second
	placeWaitNoRoom = 30 * time.Second // after the provider itself refused, although we counted a place
)

// checkoutStepPlace is the setup line's step while a turn waits. Only then has the status a Place.
const checkoutStepPlace = "sandbox_place_wait"

// waitForPlace makes room among the person's own idle sandboxes, or waits, until ensure gets a sandbox or fails for another
// reason. full is what the first try met.
func (c *Coordinator) waitForPlace(ctx context.Context, l turnLaunch, rep *checkoutReporter, svc *sandbox.Service, req sandbox.StartRequest, full *db.CloudPlace, ensure func() error) error {
	w := svc.WaitForPlace(req, *full)
	defer w.Leave()
	until := time.Now().Add(placeWaitMax)
	for pause := time.Duration(0); ; {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(min(pause, time.Until(until))): // the page shows until
		}
		pause = placeWaitTry
		if c.startsNoTurns(ctx) {
			return l.m.endWithServer()
		}
		if !time.Now().Before(until) {
			return &sandbox.GateError{Code: protocol.CloudErrLimitReached, Err: errors.New(placeWaitOver(*full))}
		}
		if !w.First() {
			rep.waitsForPlace(*full, until)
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
			return err
		}
		if errors.Is(err, sandbox.ErrNoRoom) || now.Account {
			pause = placeWaitNoRoom
		}
		full = now
		w.Update(*full)
		rep.waitsForPlace(*full, until)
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
func (r *checkoutReporter) waitsForPlace(p db.CloudPlace, until time.Time) {
	out := &protocol.CheckoutPlace{Scope: p.Scope, Unit: p.Unit, Until: until.UTC().Format(time.RFC3339)}
	line := "Waiting for one of your cloud threads to finish"
	switch {
	case p.Scope == protocol.CloudPlaceService:
		line = "Cloud is busy. Waiting for a place"
	case p.Unit == protocol.CloudPlaceMemory:
		out.UsedMB, out.LimitMB, out.NeedMB = p.Used, p.Limit, p.Need
	default:
		out.Used, out.Limit = p.Used, p.Limit
	}
	if p.Scope == protocol.CloudPlaceWorkspace {
		line = "Waiting for a cloud thread in this workspace to finish"
	}
	if out.Limit > 0 {
		line = fmt.Sprintf("%d of %d sandboxes running. %s", out.Used, out.Limit, line)
	}
	if r.showsPlace(*out) {
		return
	}
	r.cloudStep(checkoutStepPlace, line, protocol.CheckoutStepRunning, "", "", line)
	r.publish(func(st *protocol.ThreadCheckoutStatus, _ time.Time) { st.Place = out })
}

func (r *checkoutReporter) showsPlace(p protocol.CheckoutPlace) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cur != nil && r.cur.Place != nil && *r.cur.Place == p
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
