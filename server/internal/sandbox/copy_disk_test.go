package sandbox_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
	"github.com/SnowingFox/ton618/server/internal/savedwork"
	"github.com/SnowingFox/ton618/server/internal/savestore"
)

// copier stands in for the copy itself: it takes the real steps in the database.
type copier struct {
	store   *db.DB
	during  func(ctx context.Context) error // before the copy is staged
	err     error
	begun   atomic.Int32
	forgot  []string
	same    bool     // the disk is as it was: it returns the copy that is there
	emptied []string // what it says that the commits lack
}

func (c *copier) Ready(context.Context) (string, error) { return "", nil }
func (c *copier) Forget(ids []string)                   { c.forgot = append(c.forgot, ids...) }

func (c *copier) Stage(ctx context.Context, r db.CloudSandboxRow, _ string) (db.CloudSave, error) {
	c.begun.Add(1)
	s, err := c.store.BeginCloudSaveCopy(ctx, "sav_"+uuid.NewString(), r, 100, 1<<40, time.Hour)
	if err != nil {
		return s, err
	}
	if c.during != nil {
		if err := c.during(ctx); err != nil {
			return db.CloudSave{}, err
		}
	}
	if c.err != nil {
		return db.CloudSave{}, c.err
	}
	if kept, err := c.store.CloudSaves(ctx, r.ID); c.same && err == nil && len(kept) > 0 {
		if _, err := c.store.DropCloudSaveCopy(ctx, s.ID); err != nil {
			return db.CloudSave{}, err
		}
		was := kept[0]
		was.Use, was.Op, was.Unchanged = s.Use, s.Op, true
		return was, nil
	}
	s.Bytes, s.SHA256, s.Complete, s.Report.Emptied = 40, "ab", len(c.emptied) == 0, c.emptied
	return s, c.store.StageCloudSave(ctx, s)
}

// newCopyEnv has a used sandbox that sleeps, and a server that copies its disk.
func newCopyEnv(t *testing.T, mutate ...func(*sandbox.Config)) (*env, *copier, db.CloudSandboxRow) {
	t.Helper()
	e := newEnv(t, func(c *sandbox.Config) {
		sevenDays(c)
		c.CopyRest, c.IdleAction, c.CircuitAfter = 0, sandbox.IdlePause, 100
		c.CopyLimits.Runs, c.CopyLimits.Gap = 100, 0 // copy_limits_test.go is about the real ones
		for _, m := range mutate {
			m(c)
		}
	}, "a")
	c := &copier{store: e.store}
	e.svc.SetDiskCopier(c)
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	r := e.use(st)
	e.pauseByHand(r.ID)
	return e, c, e.get(r.ID)
}

func (e *env) copies(id string) (ids []string) {
	e.t.Helper()
	all, err := e.store.CloudSaves(context.Background(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, s := range all {
		ids = append(ids, s.ID)
	}
	return ids
}

// copyOnce makes one copy, which has to work, and returns it.
func (e *env) copyOnce(id string) string {
	e.t.Helper()
	e.svc.CopyDisks(context.Background())
	got, r := e.copies(id), e.get(id)
	if len(got) != 1 || r.State != protocol.CloudSandboxPaused || r.OpOpen || r.CopiedAt == nil {
		e.t.Fatalf("copies %q, sandbox %s, claimed %v; events %v", got, r.State, r.OpOpen, eventTypes(e.events(id)))
	}
	return got[0]
}

// The pause at the end of a copy never makes another one. A wake does, also one that is no use: programs may have changed files.
func TestADiskIsCopiedOnceForEachPause(t *testing.T) {
	ctx := context.Background()
	e, c, r := newCopyEnv(t)
	first := e.copyOnce(r.ID)
	e.svc.CopyDisks(ctx)
	if c.begun.Load() != 1 || !slices.Equal(e.copies(r.ID), []string{first}) {
		t.Fatalf("%d copies of an unchanged disk", c.begun.Load())
	}
	after := e.get(r.ID)
	if after.UseCount != r.UseCount || !after.PausedAt.Equal(*r.PausedAt) || !after.KeepUntil.Equal(*r.KeepUntil) || after.SaveOutcome == db.CloudSaveSaved {
		t.Errorf("a copy changed the sandbox: use %d, paused %v, date %v, save %q", after.UseCount, after.PausedAt, after.KeepUntil, after.SaveOutcome)
	}
	if types := eventTypes(e.events(r.ID)); !slices.Contains(types, protocol.CloudEventDiskCopied) || types[len(types)-1] != protocol.CloudEventDiskCopied {
		t.Errorf("events %v", types)
	}
	e.wake(r.ID)
	e.pauseByHand(r.ID)
	if second := e.copyOnce(r.ID); second == first || !slices.Equal(c.forgot, []string{first}) {
		t.Errorf("after a wake: copy %s, forgotten %q, want another one than %s", second, c.forgot, first)
	}
}

// A wake that has changed nothing leaves the copy that is there. It counts for the disk as it is now, and nobody hears about it.
func TestAnUnchangedDiskKeepsItsCopy(t *testing.T) {
	ctx := context.Background()
	e, c, r := newCopyEnv(t)
	first := e.copyOnce(r.ID)
	checked := e.get(r.ID).CopiedAt
	e.wake(r.ID)
	e.pauseByHand(r.ID)
	c.same = true
	told := len(e.events(r.ID))
	if again := e.copyOnce(r.ID); again != first || c.begun.Load() != 2 || len(c.forgot) != 0 {
		t.Fatalf("copy %s, want %s; %d looks, forgotten %q", again, first, c.begun.Load(), c.forgot)
	}
	if got := e.get(r.ID); !got.CopiedAt.After(*checked) || got.CopyFails != 0 || len(e.events(r.ID)) != told {
		t.Errorf("checked %v, before %v; %d fails; events %v", got.CopiedAt, checked, got.CopyFails, eventTypes(e.events(r.ID)))
	}
	if e.svc.CopyDisks(ctx); c.begun.Load() != 2 {
		t.Error("it looks again without a wake")
	}
}

// Whoever read the sandbox before it was woken and paused again gets no claim, and asks the provider for nothing (TH-2784).
func TestACopyOnlyOfExactlyThatPause(t *testing.T) {
	ctx := context.Background()
	for name, change := range map[string]func(e *env, r db.CloudSandboxRow){
		"woken and paused again": func(e *env, r db.CloudSandboxRow) { e.wake(r.ID); e.pauseByHand(r.ID) },
		"woken":                  func(e *env, r db.CloudSandboxRow) { e.wake(r.ID) },
		"a server publishes from it": func(e *env, r db.CloudSandboxRow) {
			e.sql(`UPDATE cloud_sandboxes SET publish_until = NOW() + INTERVAL '1 minute' WHERE id = $1`, r.ID)
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, _, r := newCopyEnv(t)
			change(e, r)
			before := e.get(r.ID)
			if _, err := e.store.AdmitCloudCopy(ctx, r, db.CloudServiceAdmission{ServiceID: r.ServiceID}, db.CloudLimits{}, e.cfg.CopyLimits); !errors.Is(err, db.ErrCloudStateConflict) {
				t.Errorf("claim: %v", err)
			}
			if got := e.get(r.ID); got.OpSeq != before.OpSeq || got.State != before.State {
				t.Errorf("sandbox %s, operation %d, want %s, %d", got.State, got.OpSeq, before.State, before.OpSeq)
			}
		})
	}
}

// A service whose start can run something that somebody wrote in the sandbox never gets a request for one (TH-2784).
func TestNoStartForACopyWhereAStartIsNotClean(t *testing.T) {
	e, c, r := newCopyEnv(t)
	d := fake.New(fake.Options{Record: true, MemoryPause: true, BootHooks: true})
	t.Cleanup(d.Close)
	if d.Capabilities().CleanStart {
		t.Fatal("setup")
	}
	e.drivers[r.ServiceID] = d
	e.sql(`UPDATE cloud_services SET config = '{"other": true}' WHERE id = $1`, r.ServiceID) // so that the new driver is taken
	if err := e.svc.LoadServices(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.svc.CopyDisks(context.Background())
	if got := e.get(r.ID); c.begun.Load() != 0 || got.OpSeq != r.OpSeq || got.State != protocol.CloudSandboxPaused {
		t.Errorf("%d copies begun, sandbox %s, operation %d", c.begun.Load(), got.State, got.OpSeq)
	}
}

// Everybody comes before a copy: it ends at once, its result counts for nothing, and the former one stays.
func TestSomebodyNeedsTheSandboxDuringACopy(t *testing.T) {
	for name, need := range map[string]func(e *env, r db.CloudSandboxRow) error{
		"a turn": func(e *env, r db.CloudSandboxRow) error { _, err := e.ensure(); return err },
		"a person wakes it": func(e *env, r db.CloudSandboxRow) error {
			_, err := e.svc.Resume(context.Background(), r.ID, person)
			return err
		},
		"a shell": func(e *env, r db.CloudSandboxRow) error {
			_, err := e.svc.ResumeForInteractive(context.Background(), r.ID, person)
			return err
		},
		"a person ends it":   func(e *env, r db.CloudSandboxRow) error { _, err := e.end(r.ID); return err },
		"another one's turn": func(e *env, r db.CloudSandboxRow) error { _, err := e.startOther("full"); return err },
		"another one's wake": nil, // set below
	} {
		t.Run(name, func(t *testing.T) {
			e, c, r := newCopyEnv(t)
			former := e.copyOnce(r.ID)
			e.wake(r.ID)
			e.pauseByHand(r.ID)
			var other *sandbox.Started
			if name == "another one's wake" {
				var err error
				if other, err = e.startOther("sleeps"); err != nil {
					t.Fatal(err)
				}
				e.pauseByHand(other.Row.ID)
				need = func(e *env, _ db.CloudSandboxRow) error {
					_, err := e.svc.Resume(context.Background(), other.Row.ID, person)
					return err
				}
			}
			if name == "another one's turn" || name == "another one's wake" {
				e.sql(`UPDATE cloud_services SET max_running = 1 WHERE id = $1`, r.ServiceID)
				if err := e.svc.LoadServices(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			needed := make(chan error, 1)
			c.during = func(ctx context.Context) error {
				if v := e.svc.View(e.get(r.ID)); v.State != protocol.CloudSandboxPaused || v.Display != protocol.CloudDisplayPaused {
					t.Errorf("during a copy everybody sees %s, %s", v.State, v.Display)
				}
				go func() { needed <- need(e, r) }()
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(20 * time.Second):
					return errors.New("nobody stopped it")
				}
			}
			e.svc.CopyDisks(context.Background())
			if err := <-needed; err != nil {
				t.Fatalf("whoever needs it: %v", err)
			}
			want := protocol.CloudSandboxRunning
			switch name {
			case "a person ends it":
				want = protocol.CloudSandboxKilled
			case "another one's turn", "another one's wake":
				want = protocol.CloudSandboxPaused
			}
			if got := e.get(r.ID); got.State != want || !slices.Equal(e.copies(r.ID), []string{former}) || got.CopyFails != 0 {
				t.Errorf("sandbox %s, want %s; copies %q, want the former one; %d failed", got.State, want, e.copies(r.ID), got.CopyFails)
			}
			if hasEvent(e.events(r.ID), protocol.CloudEventCopyFailed, nil) {
				t.Error("a stopped copy is no failure")
			}
		})
	}
}

// An operator who holds new turns waits until no sandbox starts any more.
func TestAHoldStopsACopy(t *testing.T) {
	ctx := context.Background()
	e, c, r := newCopyEnv(t)
	t.Cleanup(func() { _, _ = e.store.EndTurnHold(ctx, "test") })
	c.during = func(cctx context.Context) error {
		if _, err := e.store.StartTurnHold(ctx, "test", 5); err != nil {
			return err
		}
		select {
		case <-cctx.Done():
			return cctx.Err()
		case <-time.After(20 * time.Second):
			t.Error("the hold did not stop it")
			return nil
		}
	}
	e.svc.CopyDisks(ctx)
	if got := e.get(r.ID); got.State != protocol.CloudSandboxPaused || len(e.copies(r.ID)) != 0 {
		t.Errorf("sandbox %s, copies %q", got.State, e.copies(r.ID))
	}
	c.during = nil
	e.sql(`UPDATE cloud_sandboxes SET copy_next = NULL WHERE id = $1`, r.ID)
	if e.svc.CopyDisks(ctx); c.begun.Load() != 1 {
		t.Error("a copy began during the hold")
	}
}

// Without a clear answer to the last pause the sandbox may have run on. The new copy doesn't count, the former one stays, and
// another copy looks again (TH-2784).
func TestTheAnswerToTheLastPauseIsLost(t *testing.T) {
	ctx := context.Background()
	for name, asleep := range map[string]bool{"it sleeps all the same": true, "it runs on": false} {
		t.Run(name, func(t *testing.T) {
			e, c, r := newCopyEnv(t)
			former := e.copyOnce(r.ID)
			e.wake(r.ID)
			e.pauseByHand(r.ID)
			d := e.drivers[r.ServiceID]
			c.during = func(context.Context) error {
				d.FailNext("pause", &sandbox.ProviderError{Op: "pause", Kind: sandbox.ErrRetryable, Message: "no answer"})
				return nil
			}
			e.svc.CopyDisks(ctx)
			got := e.get(r.ID)
			if got.State != protocol.CloudSandboxResuming || got.OpOpen || !slices.Equal(e.copies(r.ID), []string{former}) {
				t.Fatalf("sandbox %s, claimed %v, copies %q, want the former one", got.State, got.OpOpen, e.copies(r.ID))
			}
			if asleep {
				if _, _, err := d.Pause(ctx, sandbox.CallMeta{}, r.ProviderRef); err != nil {
					t.Fatal(err)
				}
			}
			e.svc.Reconcile(ctx)
			if got = e.get(r.ID); got.State != protocol.CloudSandboxPaused || !slices.Equal(e.copies(r.ID), []string{former}) {
				t.Fatalf("settled: sandbox %s, copies %q", got.State, e.copies(r.ID))
			}
			c.during = nil
			e.sql(`UPDATE cloud_sandboxes SET copy_next = NULL WHERE id = $1`, r.ID)
			if next := e.copyOnce(r.ID); next == former {
				t.Error("no new look after it")
			}
		})
	}
}

// Another server settled the sandbox and somebody works there: the late end of a copy must not pause it.
func TestALateCopyPausesNobody(t *testing.T) {
	ctx := context.Background()
	e, c, r := newCopyEnv(t)
	c.during = func(context.Context) error {
		e.expireOperation(r.ID)
		e.svc.Reconcile(ctx)
		if _, err := e.ensure(); err != nil {
			t.Error(err)
		}
		return nil
	}
	e.svc.CopyDisks(ctx)
	if got := e.get(r.ID); got.State != protocol.CloudSandboxRunning || e.drivers[r.ServiceID].State(r.ProviderRef) != sandbox.ProviderRunning || len(e.copies(r.ID)) != 0 {
		t.Errorf("sandbox %s, provider %s, copies %q", got.State, e.drivers[r.ServiceID].State(r.ProviderRef), e.copies(r.ID))
	}
}

// A copy that fails is tried again later, a few times. When another try gives the same answer, only after the next use.
func TestAFailedCopyIsTriedAgain(t *testing.T) {
	ctx := context.Background()
	e, c, r := newCopyEnv(t)
	c.err = errors.New("connection lost")
	for n := int32(1); n <= db.CloudCopyTries+1; n++ {
		e.svc.CopyDisks(ctx)
		e.svc.CopyDisks(ctx) // not before its time
		if want := min(n, db.CloudCopyTries); c.begun.Load() != want || e.get(r.ID).State != protocol.CloudSandboxPaused {
			t.Fatalf("%d tries, want %d, sandbox %s", c.begun.Load(), want, e.get(r.ID).State)
		}
		e.sql(`UPDATE cloud_sandboxes SET copy_next = NOW() - INTERVAL '1 second' WHERE id = $1`, r.ID)
	}
	again := func(why error) int32 {
		t.Helper()
		st, err := e.ensure()
		if err != nil {
			t.Fatal(err)
		}
		e.use(st)
		e.pauseByHand(r.ID)
		c.err = why
		c.begun.Store(0)
		for range 2 {
			e.svc.CopyDisks(ctx)
			e.sql(`UPDATE cloud_sandboxes SET copy_next = NOW() - INTERVAL '1 second' WHERE id = $1`, r.ID)
		}
		return c.begun.Load()
	}
	if n := again(errors.Join(sandbox.ErrCopyPointless, savedwork.ErrSaveTooLarge)); n != 1 {
		t.Errorf("%d tries with a disk that is too large", n)
	}
	if !hasEvent(e.events(r.ID), protocol.CloudEventCopyFailed, func(ev db.CloudEventRow) bool { return ev.Data["error"] == savedwork.ErrSaveTooLarge.Error() }) {
		t.Error("no event says why")
	}
	if n := again(nil); n != 1 || len(e.copies(r.ID)) != 1 {
		t.Errorf("after the next use: %d tries, copies %q", n, e.copies(r.ID))
	}
}

// The whole way with real files: the agent lists and sends, the server stores, reads back and compares. A copy of a shared disk
// is one for everybody who worked there.
func TestACopyOfASharedDiskWithRealFiles(t *testing.T) {
	ctx := context.Background()
	f := newSharedEnv(t, 2)
	work := t.TempDir()
	for name, text := range map[string]string{"one/report.md": "of the first\n", "two/report.md": "of the second\n"} {
		if err := errors.Join(os.MkdirAll(filepath.Dir(filepath.Join(work, name)), 0o755), os.WriteFile(filepath.Join(work, name), []byte(text), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	agent := &cloudsync.Endpoint{ListWork: savedwork.WriteInventory, SaveWork: savedwork.PrepareSave}
	saves := filepath.Join(t.TempDir(), "saves")
	keeper := savestore.NewKeeper(f.store, savestore.Files{Dir: saves, Free: func(string) (int64, error) { return 1 << 50, nil }}, savedwork.Limits{Bytes: 1 << 20, FileBytes: 1 << 20}, 1<<40, time.Minute)
	f.svc.SetDiskCopier(savestore.Copier{Keeper: keeper, Folder: work, Agent: func(string) (cloudsync.Call, bool) {
		return func(ctx context.Context, q cloudsync.Request) (cloudsync.Response, error) {
			return agent.Handle(ctx, q, true)
		}, true
	}})
	f.rest()
	f.sql(`UPDATE cloud_sandboxes SET paused_at = NOW() - INTERVAL '1 hour', keep_for = INTERVAL '7 days' WHERE id = $1`, f.box.ID)
	f.svc.CopyDisks(ctx)
	all, err := f.store.CloudSaves(ctx, f.box.ID)
	want := slices.Sorted(slices.Values(f.crew))
	if err != nil || len(all) != 1 || !all[0].Complete || !slices.Equal(all[0].Threads, want) {
		t.Fatalf("%+v, %v; events %v", all, err, eventTypes(f.events(f.box.ID)))
	}
	back := t.TempDir()
	in, err := keeper.Files.Open(all[0].ID, all[0].Bytes, all[0].SHA256)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if _, err := savedwork.ReadSave(ctx, in, back, keeper.Limit); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(back, "two/report.md")); err != nil || string(b) != "of the second\n" {
		t.Errorf("%q, %v", b, err)
	}
	f.sql(`DELETE FROM threads WHERE id = $1`, f.crew[1])
	f.svc.SetCopySweep(keeper.Sweep)
	f.svc.CopiesDeleted(ctx)
	if left, _ := filepath.Glob(filepath.Join(saves, "*.save")); len(left) != 0 || len(f.copies(f.box.ID)) != 0 {
		t.Errorf("after one of them was deleted: files %q, copies %q", left, f.copies(f.box.ID))
	}
}

// What a copy leaves out is in the timeline. Where people's files are copied, or a copy is left, they can read about it.
func TestPeopleHearAboutCopies(t *testing.T) {
	ctx := context.Background()
	e, c, r := newCopyEnv(t)
	says := func(when string, want bool) {
		t.Helper()
		if got := e.svc.KeepsCopies(ctx); got != want || e.svc.ConfigView(ctx, r.WorkspaceID).Copies != want {
			t.Errorf("%s: %v, want %v", when, got, want)
		}
	}
	says("switched on", true)
	e.svc.SetDiskCopier(nil)
	says("switched off", false)
	e.svc.SetDiskCopier(c)
	c.emptied = []string{"app/.env"}
	e.copyOnce(r.ID)
	events := e.events(r.ID)
	i := slices.IndexFunc(events, func(ev db.CloudEventRow) bool { return ev.Type == protocol.CloudEventDiskCopied })
	if i < 0 || fmt.Sprint(events[i].Data["emptied"], events[i].Data["emptied_count"], events[i].Data["complete"]) != "[app/.env] 1 false" {
		t.Errorf("the timeline: %+v", events)
	}
	e.svc.SetDiskCopier(nil)
	says("off again, with a copy that is still there", true)
}
