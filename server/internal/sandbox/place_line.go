package sandbox

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// The line of the turns that wait for a place: first come, first served. It is stored too (cloud_place_queue), so a restart takes
// nobody's place (TON-621).

// PlaceWait is a turn's place in the line. Its thread keeps it when a stop of the server cuts the turn: until the turn runs again
// here, nobody is behind it (restored).
type PlaceWait struct {
	s        *Service
	req      StartRequest
	pool     string // the workspace whose own services it needs, "" = ton618's
	place    db.CloudPlace
	restored bool
	tried    map[string]time.Time // sandboxes that could not make room, and when they were last active then
}

type placeQueue struct {
	mu   sync.Mutex
	line []*PlaceWait
}

// waits is the thread that has the place.
func (r StartRequest) waits() string { return firstNonEmpty(r.WaitThread, r.ThreadID) }

func (s *Service) servicePool(workspaceID string) string {
	if s.OwnService(workspaceID) {
		return workspaceID
	}
	return ""
}

// creditsErr is the refusal of a start that nothing pays for. A turn waits for credits.
func creditsErr(code string, r db.CloudSandboxRow, err error) error {
	ge := &GateError{Code: code, RequestID: r.RequestID, SandboxID: r.ID, Err: err, transient: true}
	if code != protocol.CloudErrUnavailable {
		ge.Place = &db.CloudPlace{Scope: protocol.CloudPlaceCredits,
			Pause: &protocol.WorkPause{Code: code, Message: strings.TrimPrefix(err.Error(), ErrOutOfCredits.Error()+": ")}}
	}
	return ge
}

const placeStoreTime = 5 * time.Second

func (s *Service) storePlace(what string, do func(ctx context.Context) error) {
	ctx, cancel := context.WithTimeout(context.Background(), placeStoreTime)
	defer cancel()
	if err := do(ctx); err != nil {
		s.logf("cloud: %s: %v", what, err)
	}
}

func (w *PlaceWait) store() {
	w.s.places.mu.Lock()
	row := db.CloudPlaceWait{ThreadID: w.req.waits(), TurnID: w.req.TurnID, WorkspaceID: w.req.WorkspaceID, OwnerUserID: w.req.OwnerUserID,
		Scope: w.place.Scope, Unit: w.place.Unit, ServiceID: w.place.ServiceID}
	w.s.places.mu.Unlock()
	if row.ThreadID != "" {
		w.s.storePlace("store a place in the line", func(ctx context.Context) error { return w.s.db.PutCloudPlaceWait(ctx, row) })
	}
}

// WaitForPlace puts the turn of req at the end of the line, or in the place that its thread had before a restart. Leave ends it.
func (s *Service) WaitForPlace(req StartRequest, p db.CloudPlace) *PlaceWait {
	w := &PlaceWait{s: s, req: req, pool: s.servicePool(req.WorkspaceID), place: p, tried: map[string]time.Time{}}
	s.places.mu.Lock()
	if i := slices.IndexFunc(s.places.line, func(o *PlaceWait) bool { return o.restored && o.req.waits() == req.waits() }); i >= 0 {
		s.places.line[i] = w
	} else {
		s.places.line = append(s.places.line, w)
	}
	s.places.mu.Unlock()
	w.store()
	return w
}

func (w *PlaceWait) out() {
	w.s.places.mu.Lock()
	w.s.places.line = slices.DeleteFunc(w.s.places.line, func(o *PlaceWait) bool { return o == w })
	w.s.places.mu.Unlock()
}

// Leave: it has a sandbox, or needs none any more.
func (w *PlaceWait) Leave() {
	w.out()
	w.s.storePlace("leave the line", func(ctx context.Context) error { return w.s.db.LeaveCloudPlaceQueue(ctx, w.req.waits(), w.req.TurnID) })
}

// Keep: this server stops, and the next one goes on from the same place.
func (w *PlaceWait) Keep() { w.out() }

// LeavePlace is for a thread whose turn ended without a server that knew of it.
func (s *Service) LeavePlace(ctx context.Context, threadID, turnID string) error {
	s.places.mu.Lock()
	s.places.line = slices.DeleteFunc(s.places.line, func(o *PlaceWait) bool { return o.restored && o.req.waits() == threadID })
	s.places.mu.Unlock()
	return s.db.LeaveCloudPlaceQueue(ctx, threadID, turnID)
}

// RestorePlaces brings the line of this server in the stored order, and adds who is not here yet: a server before this one had
// them, and their turns start again soon.
func (s *Service) RestorePlaces(ctx context.Context) error {
	rows, err := s.db.ListCloudPlaceWaits(ctx)
	if err != nil {
		return err
	}
	pools := map[string]string{}
	for _, r := range rows {
		pools[r.WorkspaceID] = s.servicePool(r.WorkspaceID)
	}
	s.places.mu.Lock()
	defer s.places.mu.Unlock()
	was, line := s.places.line, make([]*PlaceWait, 0, len(rows))
	for _, r := range rows {
		i := slices.IndexFunc(was, func(o *PlaceWait) bool { return o.req.waits() == r.ThreadID })
		if i >= 0 {
			line = append(line, was[i])
			continue
		}
		line = append(line, &PlaceWait{s: s, restored: true, pool: pools[r.WorkspaceID], place: db.CloudPlace{Scope: r.Scope, Unit: r.Unit, ServiceID: r.ServiceID},
			req: StartRequest{WorkspaceID: r.WorkspaceID, OwnerUserID: r.OwnerUserID, ThreadID: r.ThreadID, TurnID: r.TurnID}})
	}
	for _, o := range was {
		if !o.restored && !slices.Contains(line, o) { // it has just come, or its row could not be stored
			line = append(line, o)
		}
	}
	s.places.line = line
	return nil
}

// Update is what the last try found full.
func (w *PlaceWait) Update(p db.CloudPlace) {
	w.s.places.mu.Lock()
	same := w.place.Scope == p.Scope && w.place.Unit == p.Unit && w.place.ServiceID == p.ServiceID
	w.place = p
	w.s.places.mu.Unlock()
	if !same {
		w.store()
	}
}

// First reports whether nobody who came earlier waits for the same place.
func (w *PlaceWait) First() bool { return w.Ahead() == 0 }

// Ahead is how many came earlier and wait for the same place.
func (w *PlaceWait) Ahead() (n int) {
	w.s.places.mu.Lock()
	defer w.s.places.mu.Unlock()
	kept := w.place.Kept
	for _, o := range w.s.places.line {
		if o == w {
			break
		}
		var blocks bool
		if blocks, kept = o.blocks(w.req, w.pool, w.place.ServiceID, kept); blocks {
			n++
		}
	}
	return n
}

// blocks reports whether o, who came earlier, waits for a place that req would take, and what is left of kept: the services where
// req waits itself for the next sandbox that may be kept. service is where it has to run ("" = not decided).
func (o *PlaceWait) blocks(req StartRequest, pool, service string, kept []string) (bool, []string) {
	switch {
	case o.place.Account, o.place.Scope == protocol.CloudPlaceCredits: // when that ends, there is room for all of them
	case len(o.place.Kept) > 0: // it holds up only who waits for nothing else (keptTaken)
		if left := slices.DeleteFunc(slices.Clone(kept), func(id string) bool { return slices.Contains(o.place.Kept, id) }); len(left) < len(kept) {
			return len(left) == 0, left
		}
	case o.place.Scope == protocol.CloudPlacePerson:
		return o.req.OwnerUserID == req.OwnerUserID, kept
	case o.place.Scope == protocol.CloudPlaceWorkspace:
		return o.req.WorkspaceID == req.WorkspaceID, kept
	case o.place.Scope == protocol.CloudPlaceService:
		return o.pool == pool && (service == "" || o.place.ServiceID == "" || o.place.ServiceID == service), kept
	}
	return false, kept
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
		if o.req.waits() == req.waits() {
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
	pool := s.servicePool(req.WorkspaceID)
	s.places.mu.Lock()
	defer s.places.mu.Unlock()
	for _, o := range s.places.line {
		if o.req.waits() == req.waits() {
			return nil // the rest came later
		}
		if blocks, _ := o.blocks(req, pool, r.ServiceID, nil); blocks {
			p := o.place
			return placeErr(&p, r)
		}
	}
	return nil
}
