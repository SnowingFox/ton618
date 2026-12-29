package sandbox

import (
	"context"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	// Output right after a screen was opened or changed its size is only the picture drawn again.
	screenSettles = 10 * time.Second
	// So long before a pause can begin, input is counted before it goes on. The servers' clocks differ.
	screenRisk = 5 * time.Second
	// A desktop always draws something: its clock, a cursor that blinks. This much in a minute is more than that.
	desktopOutput = 64 << 10
)

// ScreenNews is what the people in front of a screen have to know.
type ScreenNews struct {
	Asleep   bool
	SleepsIn time.Duration // 0 = it stays awake
	Final    bool          // no input changes that
	Ends     bool          // what runs in it ends then
}

// ScreenOptions describe one open terminal or desktop.
type ScreenOptions struct {
	Desktop bool
	Asked   bool          // somebody clicked for it. A page that connects by itself is no input
	Grace   time.Duration // how long it counts as open after its end
	Tell    func(ScreenNews)
}

// Screen is one open terminal or desktop. It keeps the sandbox awake for as long as ScreenLimits say.
type Screen struct {
	s    *Service
	ctx  context.Context
	id   string
	o    ScreenOptions
	kick chan struct{}

	mu            sync.Mutex
	input, active time.Time
	settled       time.Time
	minute        time.Time // of a desktop's output
	bytes         int
	told          ScreenNews
	safe          time.Time // until then no pause begins by itself
	last          time.Time // from here on no input keeps it (zero = not known)

	looks    sync.Mutex // guards what follows
	sleepsAt time.Time  // as told
	due      time.Time  // the end that was ahead at the last look
	looked   time.Time  // the end for which the foreground was looked at
	using    func()     // set while it holds the sandbox
	letGo    bool       // a save may have begun since
}

// OpenScreen starts to look after a screen until ctx ends.
func (s *Service) OpenScreen(ctx context.Context, id string, o ScreenOptions) *Screen {
	now := s.now()
	c := &Screen{s: s, ctx: ctx, id: id, o: o, kick: make(chan struct{}, 1), settled: now.Add(screenSettles)}
	if o.Asked {
		c.input = now
	}
	c.using = s.Using(id, o.Grace)
	go func() {
		defer func() {
			c.looks.Lock()
			defer c.looks.Unlock()
			if c.using != nil {
				c.using()
			}
		}()
		t := time.NewTicker(max(min(s.cfg.ScreenEvery, s.cfg.IdleAfter/10, s.cfg.Screens.Idle/20), 20*time.Millisecond))
		defer t.Stop()
		for c.look(ctx) {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			case <-c.kick:
			}
		}
	}()
	return c
}

// Input says that somebody typed or moved the pointer, before it goes to the sandbox. false: it must not go there any more,
// because the sandbox is about to sleep.
func (c *Screen) Input() bool {
	now := c.s.now()
	c.mu.Lock()
	c.input = now
	safe, last := now.Before(c.safe), c.last
	soon := !safe || c.told.SleepsIn > 0 && !c.told.Final
	c.mu.Unlock()
	taken := safe || c.claim(now, last)
	if soon {
		select {
		case c.kick <- struct{}{}:
		default:
		}
	}
	return taken
}

// claim counts input as a use while a save may run, so that this save doesn't permit the pause. Whichever is first in the
// database wins.
func (c *Screen) claim(now, last time.Time) bool {
	ctx, cancel := context.WithTimeout(c.ctx, 10*time.Second)
	defer cancel()
	r, err := c.s.db.GetCloudSandbox(ctx, c.id)
	if err != nil || r.ShownState() != protocol.CloudSandboxRunning {
		return false
	}
	if r.BusyHolder != "" || c.s.Busy(c.id) {
		return true
	}
	if !last.IsZero() && !now.Before(last) {
		return false
	}
	return c.s.Use(ctx, c.id) == nil
}

// Redrawn says that the screen changed its size.
func (c *Screen) Redrawn() {
	c.mu.Lock()
	c.settled = c.s.now().Add(screenSettles)
	c.mu.Unlock()
}

// Output says that the sandbox sent n bytes.
func (c *Screen) Output(n int) {
	now := c.s.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if n <= 0 || now.Before(c.settled) {
		return
	}
	if c.o.Desktop {
		if now.Sub(c.minute) >= time.Minute {
			c.minute, c.bytes = now, 0
		}
		if c.bytes += n; c.bytes < desktopOutput {
			return
		}
	}
	c.active = now
}

// look applies the rule once. false: the sandbox sleeps, and there is nothing left to look after.
func (c *Screen) look(ctx context.Context) bool {
	c.looks.Lock()
	defer c.looks.Unlock()
	if ctx.Err() != nil {
		return true
	}
	s, now := c.s, c.s.now()
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	r, err := s.db.GetCloudSandbox(ctx, c.id)
	if err != nil {
		return true
	}
	if r.ShownState() == protocol.CloudSandboxPaused {
		c.tell(ScreenNews{Asleep: true})
		return false
	}
	if r.State != protocol.CloudSandboxRunning || r.LastRunningAt == nil {
		return true
	}
	c.mu.Lock()
	input, active := c.input, c.active
	c.mu.Unlock()
	end, err := c.end(ctx, r, input, active)
	if err != nil {
		s.logSandbox(r, "%v", err)
		return true
	}
	held := r.BusyHolder != "" || s.Busy(r.ID)
	// The look in these last minutes can be missed, or its answer not stored: an end that was ahead a look ago is still asked about.
	ahead := now.Before(end.At) || c.due.Equal(end.At)
	if !held && !end.Final && !now.Before(end.At.Add(-s.cfg.Screens.warning())) && ahead && !c.looked.Equal(end.At) {
		looked := end.At
		if s.runsInFront(ctx, r, !c.o.Desktop) {
			if end, err = c.end(ctx, r, input, now); err != nil {
				return true // asked again at the next look
			}
		}
		c.looked = looked
	}

	awake := now.Before(end.At)
	if awake {
		c.due = end.At
	}
	c.hold(awake || held)
	// Once its time was over a save may have begun. What is typed now is new work, and that save doesn't have it.
	if expired := r.ExpiresAt != nil && !now.Before(*r.ExpiresAt); awake && !held && (c.letGo || expired) {
		if err := s.Use(ctx, r.ID); err != nil {
			s.logSandbox(r, "somebody uses it again: %v", err)
			return true
		}
	}
	c.letGo = !awake
	if awake && !held {
		want := now.Add(s.cfg.IdleAfter)
		if want.After(end.At) {
			want = end.At
		}
		// Not at every look: whatever changes the row stops a save that runs.
		if left := now.Add(s.cfg.IdleAfter * 3 / 5); r.ExpiresAt == nil || r.ExpiresAt.Before(want) && !r.ExpiresAt.After(left) {
			if err := s.touchUntil(ctx, r.ID, end.At); err == nil {
				if fresh, err := s.db.GetCloudSandbox(ctx, r.ID); err == nil {
					if fresh.SaveRuns && !r.SaveRuns { // it began in between
						_ = s.Use(ctx, r.ID)
					}
					r = fresh
				}
			}
		}
	}
	c.plan(ctx, r, end, held, now)
	c.warn(ctx, r, end, held, now)
	return true
}

// plan notes until when input can go on without a look into the database.
func (c *Screen) plan(ctx context.Context, r db.CloudSandboxRow, end ScreenEnd, held bool, now time.Time) {
	idle := c.s.cfg.IdleAfter
	var safe, last time.Time
	if held { // the idle clock begins when the turn ends
		safe = now.Add(idle)
	} else if r.ExpiresAt != nil && c.using != nil {
		safe = *r.ExpiresAt
	}
	if end.Final && !held {
		last = end.At
	}
	if _, _, near := c.s.ranTooLong(ctx, r, now.Add(idle)); near {
		limit := r.LastRunningAt.Add(c.s.longestRun(ctx, r).Max)
		if safe.After(limit) {
			safe = limit
		}
		if last.IsZero() || limit.Before(last) {
			last = limit
		}
	}
	c.mu.Lock()
	c.safe, c.last = safe.Add(-min(screenRisk, idle/10)), last
	c.mu.Unlock()
}

// end merges what this screen saw with what the others did.
func (c *Screen) end(ctx context.Context, r db.CloudSandboxRow, input, active time.Time) (ScreenEnd, error) {
	input, active, err := c.s.db.SeeCloudScreens(ctx, r.ID, input, active)
	if err != nil {
		return ScreenEnd{}, err
	}
	if input.Before(*r.LastRunningAt) { // before it last slept
		input = time.Time{}
	}
	u := ScreenUse{Input: input, Active: active, Alone: *r.LastRunningAt}
	end := c.s.cfg.Screens.End(u)
	if end.Final { // only then it matters when the last turn was
		turn, err := c.s.db.LastCloudTurn(ctx, r.ID)
		if err != nil {
			return ScreenEnd{}, err
		}
		if turn.After(u.Alone) {
			u.Alone = turn
			end = c.s.cfg.Screens.End(u)
		}
	}
	return end, nil
}

// hold marks the sandbox as open, or lets go of it.
func (c *Screen) hold(yes bool) {
	switch {
	case yes && c.using == nil:
		c.using = c.s.Using(c.id, c.o.Grace)
	case !yes && c.using != nil:
		c.using()
		c.using = nil
	}
}

// warn says when the sandbox sleeps, shortly before, and takes that back when it doesn't.
func (c *Screen) warn(ctx context.Context, r db.CloudSandboxRow, end ScreenEnd, held bool, now time.Time) {
	at, final, before := end.At, end.Final, c.s.cfg.Screens.warning()
	if r.ExpiresAt != nil && r.ExpiresAt.After(at) { // a turn has just ended, or somebody asked for more time
		at, final = *r.ExpiresAt, false
	}
	if _, _, near := c.s.ranTooLong(ctx, r, now.Add(before)); near {
		if limit := r.LastRunningAt.Add(c.s.longestRun(ctx, r).Max); limit.Before(at) {
			at, final = limit, true
		}
	}
	if held || now.Before(at.Add(-before)) {
		c.sleepsAt = time.Time{}
		c.tell(ScreenNews{})
		return
	}
	if c.sleepsAt.Equal(at) {
		return
	}
	c.sleepsAt = at
	c.tell(ScreenNews{SleepsIn: max(at.Sub(now), time.Second), Final: final, Ends: !c.s.KeepsShell(r)})
}

func (c *Screen) tell(n ScreenNews) {
	c.mu.Lock()
	same := c.told == n
	c.told = n
	c.mu.Unlock()
	if !same && c.o.Tell != nil {
		c.o.Tell(n)
	}
}

// KeepsShell reports whether a shell goes on after the sandbox slept. It does only when the sandbox sleeps with its memory and
// the provider runs the shell: that of our agent ends with the agent's connection.
func (s *Service) KeepsShell(r db.CloudSandboxRow) bool {
	pr, _, err := s.ptyOf(r)
	return err == nil && pr != nil && s.entry(r.ServiceID).driver.Capabilities().MemoryPause
}
