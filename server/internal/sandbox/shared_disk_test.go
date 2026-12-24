package sandbox_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// threadSaver answers for each thread, and notes who was saved where.
type threadSaver struct {
	mu      sync.Mutex
	during  func(thread string) // while its work is saved
	answers map[string]fixedSaver
	asked   []string
	folders map[string]string
}

func (s *threadSaver) SaveWork(ctx context.Context, _ *sandbox.Started, thread string) (sandbox.SavedWork, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, thread)
	s.folders[thread] = sandbox.CheckoutHint(ctx)
	if s.during != nil {
		s.during(thread)
	}
	if a, ok := s.answers[thread]; ok {
		return a.saved, a.err
	}
	return sandbox.SavedWork{Complete: true}, nil
}

func (s *threadSaver) reset() (asked []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	asked, s.asked = s.asked, nil
	return asked
}

type sharedEnv struct {
	*env
	saver *threadSaver
	box   db.CloudSandboxRow
	st    *sandbox.Started
	crew  []string // the first one is the thread the sandbox was made for
}

// newSharedEnv has a running sandbox that n crew threads of one captain work in, used once and idle.
func newSharedEnv(t *testing.T, n int) *sharedEnv {
	t.Helper()
	f := &sharedEnv{env: newEnv(t, func(c *sandbox.Config) { longLived(c); c.IdleAction = sandbox.IdlePause; c.SaveRetryGap = 1 }, "a"),
		saver: &threadSaver{answers: map[string]fixedSaver{}, folders: map[string]string{}}}
	ctx := context.Background()
	f.svc.SetWorkSaver(f.saver)
	person := f.addPerson()
	captain, err := f.store.CreateThread(ctx, protocol.Thread{WorkspaceID: f.ws, Title: "captain", Harness: protocol.HarnessClaudeCode, CreatedByUserID: person, IsCaptain: true})
	if err != nil {
		t.Fatal(err)
	}
	for range n {
		th, err := f.store.CreateThread(ctx, protocol.Thread{WorkspaceID: f.ws, Title: "crew", Harness: protocol.HarnessClaudeCode, CreatedByUserID: person, CaptainID: captain.ID})
		if err != nil {
			t.Fatal(err)
		}
		f.crew = append(f.crew, th.ID)
	}
	if f.st, err = f.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: f.ws, ThreadID: f.crew[0], OwnerUserID: person}); err != nil {
		t.Fatal(err)
	}
	f.sql(`UPDATE cloud_sandboxes SET settings_version = 1 WHERE id = $1`, f.st.Row.ID)
	for _, id := range f.crew[1:] {
		if err := f.store.JoinCloudSandbox(ctx, f.st.Row.ID, id, n); err != nil {
			t.Fatal(err)
		}
	}
	f.box = f.use(f.st)
	return f
}

func (e *env) addPerson() string {
	e.t.Helper()
	id := "usr_" + uuid.NewString()[:8]
	e.sql(`INSERT INTO users (id, workspace_id, email, name) VALUES ($1, $2, $1 || '@example.com', 'Ada')`, id, e.ws)
	return id
}

// deletedUnsaved puts a member into the state that an older version left: its thread is deleted, and its work was never proven
// saved. No deletion does that any more, and such a disk still must not end by its date.
func (f *sharedEnv) deletedUnsaved(thread string) {
	f.t.Helper()
	f.sql(`UPDATE cloud_sandboxes SET thread_id = (SELECT m.thread_id FROM cloud_sandbox_members m WHERE m.sandbox_id = $1 AND m.thread_id <> $2 AND m.left_at IS NULL
		ORDER BY m.joined_at, m.thread_id LIMIT 1) WHERE id = $1 AND thread_id = $2`, f.box.ID, thread)
	f.sql(`UPDATE cloud_sandbox_members SET left_at = COALESCE(left_at, NOW()), deleted_at = NOW(), saved_at = NULL WHERE sandbox_id = $1 AND thread_id = $2`, f.box.ID, thread)
	f.sql(`DELETE FROM threads WHERE id = $1`, thread)
	if m := f.member(thread); m.DeletedAt == nil || m.LeftAt == nil || m.SavedAt != nil {
		f.t.Fatalf("setup: %+v", m)
	}
}

func (f *sharedEnv) member(thread string) db.CloudMember {
	f.t.Helper()
	all, err := f.store.CloudSandboxMembers(context.Background(), f.box.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	i := slices.IndexFunc(all, func(m db.CloudMember) bool { return m.ThreadID == thread })
	if i < 0 {
		f.t.Fatalf("%s is no member of %+v", thread, all)
	}
	return all[i]
}

// rest lets the sandbox go idle, so that it is saved and paused.
func (f *sharedEnv) rest() db.CloudSandboxRow {
	f.t.Helper()
	f.idle(f.box.ID)
	f.svc.Reconcile(context.Background())
	return f.get(f.box.ID)
}

func TestASharedDiskIsSavedOnlyWhenEverybodysWorkIs(t *testing.T) {
	doubt := fixedSaver{saved: sandbox.SavedWork{Doubt: "a stash"}}
	for name, tc := range map[string]struct {
		answer fixedSaver
		want   db.CloudSaveOutcome
	}{
		"all saved":              {fixedSaver{saved: sandbox.SavedWork{Complete: true}}, db.CloudSaveSaved},
		"one is refused":         {fixedSaver{err: sandbox.ErrNoAccess}, db.CloudSaveRefused},
		"one has a secret file":  {fixedSaver{saved: sandbox.SavedWork{Complete: true, NotSaved: []string{".env"}}}, db.CloudSaveRefused},
		"one is not proven":      {doubt, db.CloudSaveUnproven},
		"one can be tried again": {fixedSaver{err: errors.New("connection lost")}, db.CloudSaveNoResult},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSharedEnv(t, 3)
			f.saver.answers[f.crew[1]] = tc.answer
			got := f.rest()
			if got.State != protocol.CloudSandboxPaused || got.SaveOutcome != tc.want || (got.SaveFailedAt != nil) != (tc.want == db.CloudSaveRefused || tc.want == db.CloudSaveNoResult) {
				t.Fatalf("sandbox is %s, save %q, want paused with %q", got.State, got.SaveOutcome, tc.want)
			}
			if asked := f.saver.reset(); !slices.Equal(asked[:3], f.crew) {
				t.Fatalf("saved %v, want everybody: %v", asked, f.crew)
			}
		})
	}
}

func TestAThreadThatLeavesDoesNotStopTheOthers(t *testing.T) {
	ctx := context.Background()
	for _, i := range []int{0, 1} { // the thread it was made for, and one that joined
		f := newSharedEnv(t, 2)
		gone, stays := f.crew[i], f.crew[1-i]
		release, err := f.svc.HoldChecked(ctx, f.st, "turn", "")
		if err != nil {
			t.Fatal(err)
		}
		f.svc.EndThread(ctx, gone, protocol.CloudEndRequest)
		got := f.get(f.box.ID)
		if got.State != protocol.CloudSandboxRunning || got.BusyHolder != "turn" || got.ThreadID != stays {
			t.Fatalf("sandbox of %s is %s, held by %q", got.ThreadID, got.State, got.BusyHolder)
		}
		if asked := f.saver.reset(); !slices.Equal(asked, []string{gone}) {
			t.Fatalf("saved %v, want only %s: a turn of the other one runs", asked, gone)
		}
		if m := f.member(gone); m.LeftAt == nil || m.SavedAt == nil {
			t.Fatalf("member %+v", m)
		}
		if _, err := f.store.GetLiveThreadSandbox(ctx, gone); !errors.Is(err, db.ErrNotFound) {
			t.Fatalf("it still has the sandbox: %v", err)
		}
		release(ctx)
		f.svc.EndThread(ctx, stays, protocol.CloudEndRequest)
		if got := f.get(f.box.ID); got.State != protocol.CloudSandboxPaused {
			t.Fatalf("after the last one left: %s", got.State)
		}
	}
}

// Its thread moved to a device, so nothing but the member row says where its work is.
func TestWorkOfAFormerMemberIsNotForgotten(t *testing.T) {
	ctx := context.Background()
	f := newSharedEnv(t, 2)
	gone, stays := f.crew[1], f.crew[0]
	f.saver.answers[gone] = fixedSaver{err: sandbox.ErrNoAccess}
	f.svc.EndThread(sandbox.WithCheckoutHint(ctx, "/workspace/wt/gone"), gone, protocol.CloudEndMoved)
	if m := f.member(gone); m.LeftAt == nil || m.SavedAt != nil || m.Folder != "/workspace/wt/gone" {
		t.Fatalf("member %+v", m)
	}
	f.saver.reset()
	if got := f.rest(); got.SaveOutcome != db.CloudSaveRefused {
		t.Fatalf("the disk counts as %q", got.SaveOutcome)
	}
	if asked := f.saver.reset(); !slices.Equal(asked, []string{stays, gone}) || f.saver.folders[gone] != "/workspace/wt/gone" {
		t.Fatalf("saved %v in %q", asked, f.saver.folders[gone])
	}
	// The reason is gone: the next save settles it for good.
	delete(f.saver.answers, gone)
	st, err := f.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: f.ws, ThreadID: stays})
	if err != nil {
		t.Fatal(err)
	}
	f.use(st)
	if got := f.rest(); got.SaveOutcome != db.CloudSaveSaved || f.member(gone).SavedAt == nil || f.member(stays).SavedAt != nil {
		t.Fatalf("save %q, members %+v and %+v", got.SaveOutcome, f.member(gone), f.member(stays))
	}
}

// Somebody may see one of the threads now, but not the others. Asked before every turn.
func TestAThreadMovesOutOfADiskThatNoLongerFits(t *testing.T) {
	ctx := context.Background()
	f := newSharedEnv(t, 2)
	owner, other := f.crew[0], f.crew[1]
	ensure := func(thread string) (db.CloudSandboxRow, error) {
		st, err := f.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: f.ws, ThreadID: thread, OwnerUserID: f.box.OwnerUserID})
		if err != nil {
			return db.CloudSandboxRow{}, err
		}
		return st.Row, nil
	}
	if r, err := ensure(other); err != nil || r.ID != f.box.ID {
		t.Fatalf("before the change: %s, %v", r.ID, err)
	}
	f.sql(`UPDATE threads SET editor_user_ids = '{somebody}' WHERE id = $1`, other)

	f.saver.answers[other] = fixedSaver{err: sandbox.ErrNoAccess}
	var ge *sandbox.GateError
	if _, err := ensure(other); !errors.As(err, &ge) || ge.Code != protocol.CloudErrWorkElsewhere {
		t.Fatalf("its work can't be saved: %v", err)
	}
	if m := f.member(other); m.LeftAt != nil {
		t.Fatalf("it left without its work: %+v", m)
	}

	delete(f.saver.answers, other)
	moved, err := ensure(other) // Retry
	if err != nil || moved.ID == f.box.ID {
		t.Fatalf("after the save: %s, %v", moved.ID, err)
	}
	if r := f.get(f.box.ID); r.State != protocol.CloudSandboxRunning || r.ThreadID != owner {
		t.Fatalf("the old sandbox of %q is %s", r.ThreadID, r.State)
	}
	// What other made is still on the old disk, so the last one leaves it as well, and the disk stays.
	last, err := ensure(owner)
	if err != nil || last.ID == f.box.ID || last.ID == moved.ID {
		t.Fatalf("the last one: %s, %v", last.ID, err)
	}
	if r := f.get(f.box.ID); r.State.Terminal() || r.ThreadID != "" {
		t.Fatalf("the old disk of %q is %s", r.ThreadID, r.State)
	}
}

// The rule of TON-451 for a disk with several threads: when the reservation moved, the work may have changed.
func TestASharedSaveDoesNotCountWhenTheWorkMayHaveChanged(t *testing.T) {
	for i, name := range []string{"while the first is saved", "while the last is saved"} {
		t.Run(name, func(t *testing.T) {
			f := newSharedEnv(t, 2)
			gone := f.crew[1]
			if _, err := f.store.LeaveCloudSandbox(context.Background(), f.box.ID, gone, "", false); err != nil {
				t.Fatal(err)
			}
			f.saver.during = func(thread string) {
				if thread == f.crew[i] {
					f.sql(`UPDATE cloud_sandboxes SET save_until = save_until + INTERVAL '1 second' WHERE id = $1`, f.box.ID)
				}
			}
			if got := f.rest(); got.SaveOutcome != db.CloudSaveNoResult || f.member(gone).SavedAt != nil {
				t.Fatalf("save %q, member %+v", got.SaveOutcome, f.member(gone))
			}
		})
	}
}

// Its old sandbox was asleep. It is woken only to save the work, and nobody uses it after that: it goes to rest again, and
// the disk stays, whoever it belonged to.
func TestADiskWokenForAMoveRestsAgain(t *testing.T) {
	ctx := context.Background()
	f := newSharedEnv(t, 2)
	if got := f.rest(); got.State != protocol.CloudSandboxPaused {
		t.Fatalf("setup: %s", got.State)
	}
	f.sql(`UPDATE threads SET visibility = 'private' WHERE id = $1`, f.crew[1])
	for _, thread := range f.crew {
		st, err := f.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: f.ws, ThreadID: thread, OwnerUserID: f.box.OwnerUserID})
		if err != nil || st.Row.ID == f.box.ID {
			t.Fatalf("move: %v", err)
		}
		old := f.get(f.box.ID)
		if old.State == protocol.CloudSandboxRunning && (old.ExpiresAt == nil || time.Until(*old.ExpiresAt) > f.cfg.IdleAfter+time.Minute) {
			t.Fatalf("nobody works there, and it runs until %v", old.ExpiresAt)
		}
	}
	if got := f.rest(); got.State != protocol.CloudSandboxPaused || got.ThreadID != "" {
		t.Fatalf("the old disk of %q is %s", got.ThreadID, got.State)
	}
	f.sql(`UPDATE cloud_sandboxes SET last_used_at = NOW() - INTERVAL '60 days', paused_at = NOW() - INTERVAL '60 days', expires_at = NOW() - INTERVAL '30 days' WHERE id = $1`, f.box.ID)
	for range 3 {
		f.svc.Reconcile(ctx)
	}
	if got := f.get(f.box.ID); got.State.Terminal() && got.SaveOutcome != db.CloudSaveSaved {
		t.Fatalf("a disk without a proof ended: %s, save %q", got.State, got.SaveOutcome)
	}
}

// Found by TH-2784 in the review of #434: a refusal is the last word about one thread's work, and its person is warned about
// that. It must not cover that nobody can tell about the work of another one: then the disk never ends by itself.
func TestARefusalNeverHidesTheDoubtAboutAnotherThread(t *testing.T) {
	refused := fixedSaver{err: sandbox.ErrProtectedBranch}
	for name, tc := range map[string]struct {
		other   fixedSaver
		deleted bool
		want    db.CloudSaveOutcome
		again   bool // it is tried again
	}{
		"a stash":                    {fixedSaver{saved: sandbox.SavedWork{Doubt: "there is a stash"}}, false, db.CloudSaveUnproven, false},
		"a deleted thread":           {fixedSaver{}, true, db.CloudSaveUnproven, false},
		"the connection was lost":    {fixedSaver{err: errors.New("connection lost")}, false, db.CloudSaveNoResult, true},
		"another refusal":            {fixedSaver{err: sandbox.ErrNoAccess}, false, db.CloudSaveRefused, false},
		"a secret file is left out":  {fixedSaver{saved: sandbox.SavedWork{Complete: true, NotSaved: []string{".env"}}}, false, db.CloudSaveRefused, false},
		"everything of it is on Git": {fixedSaver{saved: sandbox.SavedWork{Complete: true}}, false, db.CloudSaveRefused, false},
	} {
		for _, first := range []int{0, 1} { // in either order
			t.Run(name+map[int]string{0: ", refusal first", 1: ", refusal last"}[first], func(t *testing.T) {
				f := newSharedEnv(t, 3)
				a, b := f.crew[1], f.crew[2]
				if first == 1 {
					a, b = b, a
				}
				f.saver.answers[a] = refused
				f.saver.answers[b] = tc.other
				if tc.deleted {
					if _, err := f.store.LeaveCloudSandbox(context.Background(), f.box.ID, b, "", false); err != nil {
						t.Fatal(err)
					}
					f.deletedUnsaved(b)
				}
				got := f.rest()
				if got.SaveOutcome != tc.want || got.State != protocol.CloudSandboxPaused {
					t.Fatalf("sandbox %s, save %q, why %q, want %q", got.State, got.SaveOutcome, got.Error, tc.want)
				}
				if tc.want != db.CloudSaveUnproven {
					return
				}
				if !strings.Contains(got.Error, sandbox.ErrProtectedBranch.Error()) {
					t.Errorf("the person does not hear about the refusal: %q", got.Error)
				}
				// Long after the warning and its date, with every last save made.
				for range 4 {
					f.sql(`UPDATE cloud_sandboxes SET last_used_at = NOW() - INTERVAL '40 days', paused_at = NOW() - INTERVAL '30 days', expires_at = NOW() - INTERVAL '20 days',
						warned_at = NOW() - INTERVAL '10 days', save_until = NOW() - INTERVAL '1 day' WHERE id = $1`, f.box.ID)
					f.svc.Reconcile(context.Background())
				}
				if r := f.get(f.box.ID); r.State.Terminal() || r.State == protocol.CloudSandboxKilling {
					t.Fatalf("the disk ended with permit %q, although nobody can tell about one thread's work", r.EndPermit)
				}
			})
		}
	}
}

// A person ends a shared sandbox that sleeps (TON-451): it is woken, and the work of everybody is saved before it goes.
// When one thread's can't be saved, it stays.
func TestEndSavesTheWorkOfEveryThreadFirst(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		answer fixedSaver
		ends   bool
	}{
		"all can be saved":  {fixedSaver{saved: sandbox.SavedWork{Complete: true}}, true},
		"one is refused":    {fixedSaver{err: sandbox.ErrNoAccess}, false},
		"one is not proven": {fixedSaver{saved: sandbox.SavedWork{Doubt: "there is a stash"}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSharedEnv(t, 3)
			f.rest()
			f.sql(`UPDATE cloud_sandboxes SET save_outcome = '', save_tries = 0, save_until = NULL WHERE id = $1`, f.box.ID) // it sleeps, and no save counts
			paused := f.get(f.box.ID)
			if paused.State != protocol.CloudSandboxPaused || paused.SaveFailure != 0 {
				t.Fatalf("setup: %s, save %q", paused.State, paused.SaveOutcome)
			}
			f.saver.reset()
			f.saver.answers[f.crew[1]] = tc.answer
			out, err := f.svc.Kill(ctx, f.box.ID, sandbox.Seen{Disk: paused.Disk()}, sandbox.Actor{Kind: protocol.CloudActorUser, ID: f.box.OwnerUserID}, protocol.CloudEndRequest)
			if asked := f.saver.reset(); len(asked) < 3 || !slices.Equal(asked[:3], f.crew) {
				t.Fatalf("saved %v before the end, want everybody: %v", asked, f.crew)
			}
			if got := f.get(f.box.ID); got.State.Terminal() != tc.ends || (err == nil) != tc.ends {
				t.Fatalf("sandbox %s (answer %s, %v), want ended %v", got.State, out.State, err, tc.ends)
			}
		})
	}
}

// Before a disk may end, its person is warned. The warning names what is lost of every thread, not only of the first one.
func TestTheWarningNamesWhatEveryThreadLoses(t *testing.T) {
	f := newSharedEnv(t, 3)
	f.saver.answers[f.crew[0]] = fixedSaver{err: sandbox.ErrProtectedBranch}
	f.saver.answers[f.crew[1]] = fixedSaver{err: sandbox.ErrNoAccess}
	f.saver.answers[f.crew[2]] = fixedSaver{saved: sandbox.SavedWork{Complete: true, NotSaved: []string{"deploy/.env"}}}
	got := f.rest()
	if got.SaveOutcome != db.CloudSaveRefused {
		t.Fatalf("save %q", got.SaveOutcome)
	}
	for _, want := range []string{sandbox.ErrProtectedBranch.Error(), sandbox.ErrNoAccess.Error(), "deploy/.env"} {
		if !strings.Contains(got.Error, want) {
			t.Errorf("%q is not in the warning %q", want, got.Error)
		}
	}
}
