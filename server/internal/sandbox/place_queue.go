package sandbox

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A turn that meets a limit of what runs at once waits for a place (TON-424). First its person's own idle sandboxes make
// room. When all of them really work, turns start in the order in which they came.

// FullPlace is what a start has to wait for, or nil when err is about something else.
func FullPlace(err error) *db.CloudPlace {
	var ge *GateError
	if !errors.As(err, &ge) || ge.Place == nil || ge.Place.Never() {
		return nil
	}
	return ge.Place
}

// placeErr is the refusal of a start for which there is no place now.
func placeErr(p *db.CloudPlace, r db.CloudSandboxRow) error {
	if !p.PauseHelps() {
		return &GateError{Code: protocol.CloudErrFull, RequestID: r.RequestID, SandboxID: r.ID, Err: ErrCloudFull, Place: p, transient: true}
	}
	return &GateError{Code: protocol.CloudErrLimitReached, RequestID: r.RequestID, SandboxID: r.ID, Err: placeFull(p.Text()), Place: p, transient: true}
}

// placeFull is ErrLimitReached in words for the person.
type placeFull string

func (e placeFull) Error() string        { return string(e) }
func (e placeFull) Is(target error) bool { return target == ErrLimitReached }

// noRoomPlace is what to wait for when the provider itself had no room, although we counted a place: something else runs
// there, or it is behind. serviceID "" is any service: the turn has tried them all. A lack of money or disk doesn't end by itself.
func noRoomPlace(err error, serviceID string) *db.CloudPlace {
	var pe *ProviderError
	if !errors.As(err, &pe) || !errors.Is(pe.Kind, ErrNoRoom) || !slices.Contains([]string{"memory", "cpu", "count"}, pe.Reason) {
		return nil
	}
	return &db.CloudPlace{Scope: protocol.CloudPlaceService, Unit: protocol.CloudPlaceMemory, ServiceID: serviceID}
}

// accountFull is the refusal of a start while the provider's disk or our balance is too low (TON-546). A turn waits: somebody
// tops it up, or old disks end.
func accountFull(req StartRequest, r db.CloudSandboxRow, err error) error {
	ge := &GateError{Code: protocol.CloudErrFull, RequestID: r.RequestID, SandboxID: r.ID, Err: err, transient: true}
	if req.Waits {
		ge.Place = &db.CloudPlace{Scope: protocol.CloudPlaceService, Unit: protocol.CloudPlaceCount, ServiceID: r.ServiceID, Account: true}
	}
	return ge
}

// PlaceWait is a turn's place in the queue. It lives in this server only: a restart ends the turns that wait.
type PlaceWait struct {
	s     *Service
	req   StartRequest
	place db.CloudPlace
	tried map[string]time.Time // sandboxes that could not make room, and when they were last active then
}

type placeQueue struct {
	mu   sync.Mutex
	line []*PlaceWait
}

// WaitForPlace puts the turn of req at the end of the queue. Leave ends it.
func (s *Service) WaitForPlace(req StartRequest, p db.CloudPlace) *PlaceWait {
	w := &PlaceWait{s: s, req: req, place: p, tried: map[string]time.Time{}}
	s.places.mu.Lock()
	s.places.line = append(s.places.line, w)
	s.places.mu.Unlock()
	return w
}

func (w *PlaceWait) Leave() {
	w.s.places.mu.Lock()
	w.s.places.line = slices.DeleteFunc(w.s.places.line, func(o *PlaceWait) bool { return o == w })
	w.s.places.mu.Unlock()
}

// Update is what the last try found full.
func (w *PlaceWait) Update(p db.CloudPlace) {
	w.s.places.mu.Lock()
	w.place = p
	w.s.places.mu.Unlock()
}

// First reports whether nobody who came earlier waits for the same place.
func (w *PlaceWait) First() bool {
	w.s.places.mu.Lock()
	defer w.s.places.mu.Unlock()
	return w.s.places.before(w.req, w.place.ServiceID, w.place.Kept) == nil
}

// before is somebody who came before the turn of req and waits for a place that it would take. service is where the turn
// has to run ("" = not decided), kept where it waits itself for the next sandbox that may be kept.
func (q *placeQueue) before(req StartRequest, service string, kept []string) *PlaceWait {
	for _, o := range q.line {
		switch {
		case o.req.TurnID == req.TurnID:
			return nil // the rest came later
		case o.place.Account: // when that ends, there is room for all of them
		case len(o.place.Kept) > 0: // it holds up only who waits for nothing else (keptTaken)
			if left := slices.DeleteFunc(slices.Clone(kept), func(id string) bool { return slices.Contains(o.place.Kept, id) }); len(left) < len(kept) {
				if kept = left; len(kept) == 0 {
					return o
				}
			}
		case o.place.Scope == protocol.CloudPlacePerson && o.req.OwnerUserID == req.OwnerUserID,
			o.place.Scope == protocol.CloudPlaceWorkspace && o.req.WorkspaceID == req.WorkspaceID,
			o.place.Scope == protocol.CloudPlaceService && (service == "" || o.place.ServiceID == "" || o.place.ServiceID == service):
			return o
		}
	}
	return nil
}

// keptTaken are the services where somebody who came before the turn of req waits for the next sandbox that may be kept. A wake
// needs no such place, and the admission tells somebody with own sandboxes that ending one helps.
func (s *Service) keptTaken(req StartRequest) (taken []string) {
	if !req.Waits {
		return nil
	}
	s.places.mu.Lock()
	defer s.places.mu.Unlock()
	for _, o := range s.places.line {
		if o.req.TurnID == req.TurnID {
			break // the rest came later
		}
		taken = append(taken, o.place.Kept...)
	}
	return taken
}

// notItsTurn refuses a turn that would overtake somebody who waits.
func (s *Service) notItsTurn(req StartRequest, r db.CloudSandboxRow) error {
	if !req.Waits {
		return nil
	}
	s.places.mu.Lock()
	defer s.places.mu.Unlock()
	if o := s.places.before(req, r.ServiceID, nil); o != nil {
		p := o.place
		return placeErr(&p, r)
	}
	return nil
}

// makeRoomTime is how long a sandbox has to save its work and pause.
const makeRoomTime = 5 * time.Minute

// MakeRoom saves and pauses one of the person's own sandboxes that nobody uses: the one that has been idle longest. It
// reports whether one was paused. It goes on when ctx ends, because a save that is cut would count as a failed one.
func (w *PlaceWait) MakeRoom(ctx context.Context) bool {
	done := make(chan bool, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), makeRoomTime)
		defer cancel()
		done <- w.makeRoom(ctx)
	}()
	select {
	case made := <-done:
		return made
	case <-ctx.Done():
		return false
	}
}

func (w *PlaceWait) makeRoom(ctx context.Context) bool {
	s := w.s
	person := strings.TrimSpace(w.req.OwnerUserID)
	s.places.mu.Lock()
	place := w.place
	s.places.mu.Unlock()
	if person == "" || !place.PauseHelps() {
		return false
	}
	rows, err := s.db.ListLiveCloudSandboxes(ctx)
	if err != nil {
		s.logf("cloud: make room: %v", err)
		return false
	}
	rows = slices.DeleteFunc(rows, func(r db.CloudSandboxRow) bool {
		return r.OwnerUserID != person || r.ThreadID == w.req.ThreadID ||
			(place.Scope == protocol.CloudPlacePerson && !r.RunsForPerson()) ||
			(place.Scope == protocol.CloudPlaceWorkspace && r.WorkspaceID != w.req.WorkspaceID) ||
			(place.Scope == protocol.CloudPlaceService && place.ServiceID != "" && r.ServiceID != place.ServiceID) || !s.idle(r)
	})
	slices.SortFunc(rows, func(a, b db.CloudSandboxRow) int {
		return cmp.Compare(idleSince(a).UnixNano(), idleSince(b).UnixNano())
	})
	for _, r := range rows {
		if at, ok := w.tried[r.ID]; ok && at.Equal(idleSince(r)) {
			continue
		}
		w.tried[r.ID] = idleSince(r)
		if s.pauseIdle(ctx, r) {
			return true
		}
	}
	return false
}

func idleSince(r db.CloudSandboxRow) time.Time {
	for _, t := range []*time.Time{r.LastActiveAt, r.LastRunningAt} {
		if t != nil {
			return *t
		}
	}
	return r.RequestedAt
}

// idle reports whether nobody uses a running sandbox, as far as this server knows. One that somebody asked to keep on for
// longer stays.
func (s *Service) idle(r db.CloudSandboxRow) bool {
	return r.State == protocol.CloudSandboxRunning && r.Kind == string(protocol.CloudSandboxKindThread) && r.ThreadID != "" && !r.Spare &&
		r.BusyHolder == "" && !s.Busy(r.ID) && !s.uses.open(r.ID, s.now()) && s.canPause(r) &&
		(r.ExpiresAt == nil || r.ExpiresAt.Sub(s.now()) <= s.cfg.IdleAfter+time.Minute)
}

// pauseIdle rests r when nothing runs in it.
func (s *Service) pauseIdle(ctx context.Context, r db.CloudSandboxRow) bool {
	unlock, err := s.tryLockThreads(ctx, r)
	if err != nil {
		return false // a turn is starting there
	}
	defer unlock()
	if r, err = s.db.GetCloudSandbox(ctx, r.ID); err != nil || !s.idle(r) || s.runsSomething(ctx, r) {
		return false
	}
	s.logSandbox(r, "idle: it makes room for another thread of the same person")
	s.restUnless(ctx, r, protocol.CloudEndIdle, func() bool { return s.uses.open(r.ID, s.now()) }) // opened while its work was saved
	out, err := s.db.GetCloudSandbox(ctx, r.ID)
	return err == nil && out.State != protocol.CloudSandboxRunning
}

// runsSomethingScript prints "idle" when no command of an agent and no terminal is left. An agent's commands inherit
// TON618_THREAD_ID, and the agent itself ends with its turn.
const runsSomethingScript = `ps -eo tty= 2>/dev/null | grep -q pts && { echo busy; exit 0; }
for e in /proc/[0-9]*/environ; do
  if tr '\0' '\n' < "$e" 2>/dev/null | grep -q '^TON618_THREAD_ID='; then echo busy; exit 0; fi
done
echo idle`

// runsSomething looks into the sandbox. Without a clear answer it is true.
func (s *Service) runsSomething(ctx context.Context, r db.CloudSandboxRow) bool {
	e := s.entry(r.ServiceID)
	if e == nil || e.driver == nil {
		return true
	}
	if e.driver.Capabilities().Isolation == IsolationNone {
		return false // its processes are this computer's own
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := e.driver.Exec(cctx, CallMeta{RequestID: r.RequestID}, s.conn(r), ExecSpec{Cmd: []string{"/bin/sh", "-c", runsSomethingScript}, User: "root", Cwd: "/", Timeout: 15 * time.Second})
	if err != nil {
		s.logSandbox(r, "does something run in it: %v", err)
	}
	return err != nil || out.ExitCode != 0 || strings.TrimSpace(out.Stdout) != "idle"
}

// openUses are the shells, desktops and previews that people have open through this server.
type openUses struct {
	mu   sync.Mutex
	n    map[string]int
	till map[string]time.Time // a preview has no end that we see
}

func (u *openUses) open(id string, now time.Time) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.n[id] > 0 || now.Before(u.till[id])
}

// Using marks a sandbox as open in a shell, a desktop or a preview, until the returned func is called and for grace after it.
func (s *Service) Using(id string, grace time.Duration) (done func()) {
	u := &s.uses
	u.mu.Lock()
	if u.n == nil {
		u.n, u.till = map[string]int{}, map[string]time.Time{}
	}
	u.n[id]++
	u.mu.Unlock()
	return sync.OnceFunc(func() {
		now := s.now()
		u.mu.Lock()
		defer u.mu.Unlock()
		if u.n[id]--; u.n[id] <= 0 {
			delete(u.n, id)
		}
		if grace > 0 {
			u.till[id] = now.Add(grace)
		}
		for k, t := range u.till {
			if !now.Before(t) {
				delete(u.till, k)
			}
		}
	})
}
