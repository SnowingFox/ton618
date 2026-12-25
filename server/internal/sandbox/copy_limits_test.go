package sandbox_test

import (
	"bytes"
	"context"
	"errors"
	"log"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// newLimitEnv is newCopyEnv with the limits of a real server, a prepaid account and a log.
func newLimitEnv(t *testing.T) (*env, *copier, db.CloudSandboxRow, *paidDriver, *bytes.Buffer) {
	t.Helper()
	e, c, r := newCopyEnv(t)
	cfg, err := sandbox.LoadConfig(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	e.cfg.CopyLimits, e.cfg.Person.BalanceLow, e.cfg.Person.BalanceStop = cfg.CopyLimits, 1.5, 0.75
	paid, logged := &paidDriver{Driver: e.drivers[r.ServiceID], usd: 5}, &bytes.Buffer{}
	e.svc = sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Billing: e.bill, Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}}, Scope: e.svc.Scope(), ServerWSURL: "ws://test/ws/nodes",
		Logger: log.New(logged, "", 0), Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
			if row.ID != r.ServiceID {
				return nil, sandbox.ErrUnsupported
			}
			return paid, nil
		}}})
	if err := e.svc.LoadServices(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.svc.SetDiskCopier(c)
	e.svc.SetWorkSaver(proven)
	t.Cleanup(func() { e.sql(`DELETE FROM cloud_copy_runs WHERE service_id = $1`, r.ServiceID) })
	return e, c, r, paid, logged
}

// ran notes a run of a copy that ended so long ago.
func (e *env) ran(sandboxID, serviceID string, took, ago time.Duration) {
	e.t.Helper()
	e.sql(`INSERT INTO cloud_copy_runs (sandbox_id, op_seq, service_id, began_at, ended_at, seconds)
		VALUES ($1, -(SELECT COUNT(*) FROM cloud_copy_runs) - 1, $2, NOW() - make_interval(secs => $3::float8 + $4::float8), NOW() - make_interval(secs => $4::float8), $3::int)`,
		sandboxID, serviceID, int(took.Seconds()), ago.Seconds())
}

// again wakes and pauses the sandbox, so that its disk may have changed, and lets the server look for copies.
func (e *env) again(id string) {
	e.t.Helper()
	e.wake(id)
	e.pauseByHand(id)
	e.svc.CopyDisks(context.Background())
}

func (e *env) reached() (out []string) {
	e.t.Helper()
	all, err := e.svc.CopyLimitsReached(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	for _, l := range all {
		out = append(out, l.Reason)
	}
	return out
}

// At most 4 copies of a sandbox in 24 hours, 2 hours apart. Failed ones count too.
func TestCopiesOfASandboxInADay(t *testing.T) {
	e, c, r, _, _ := newLimitEnv(t)
	want := func(n int32, when string) {
		t.Helper()
		if got := c.begun.Load(); got != n {
			t.Fatalf("%s: %d copies, want %d", when, got, n)
		}
	}
	later := func(by string) {
		e.sql(`UPDATE cloud_copy_runs SET began_at = began_at - $2::interval, ended_at = ended_at - $2::interval WHERE sandbox_id = $1`, r.ID, by)
		e.sql(`UPDATE cloud_sandboxes SET copy_next = NULL WHERE id = $1`, r.ID)
	}
	e.svc.CopyDisks(context.Background())
	want(1, "the first")
	e.again(r.ID)
	want(1, "right after it")
	if got := e.reached(); len(got) != 0 {
		t.Errorf("a gap is no limit that an operator reads about: %q", got)
	}
	later("1 hour 59 minutes")
	e.again(r.ID)
	want(1, "a minute too early")
	later("1 minute")
	c.err = errors.New("no")
	e.again(r.ID)
	want(2, "after two hours")
	c.err = nil
	later("2 hours")
	e.again(r.ID)
	later("2 hours")
	e.again(r.ID)
	want(4, "the fourth")
	later("2 hours")
	e.again(r.ID)
	want(4, "a fifth on the same day")
	if got := e.reached(); len(got) != 1 || got[0] != protocol.CloudCopyLimitSandbox {
		t.Errorf("the operator reads %q", got)
	}
	later("16 hours") // the first one is a day ago now
	e.again(r.ID)
	want(5, "the next day")
}

// What is left of the day decides how long a copy may work, or whether there is one at all.
func TestTheTimeOfCopiesInADay(t *testing.T) {
	const long = 3 * time.Hour
	for name, tc := range map[string]struct {
		mine, others time.Duration // used in the last 24 hours, by this sandbox and by the rest of the service
		copies       int32
		reserved     time.Duration
		limit        string
	}{
		"nothing used":                         {0, 0, 1, 28 * time.Minute, ""},
		"10 minutes left for the sandbox":      {20 * time.Minute, 0, 1, 10 * time.Minute, ""},
		"3 minutes left are only for a pause":  {27 * time.Minute, 0, 0, 0, protocol.CloudCopyLimitSandbox},
		"15 minutes left for the service":      {0, 4*time.Hour + 45*time.Minute, 1, 15 * time.Minute, ""},
		"3 minutes left for the whole service": {0, 4*time.Hour + 57*time.Minute, 0, 0, protocol.CloudCopyLimitService},
	} {
		t.Run(name, func(t *testing.T) {
			e, c, r, _, logged := newLimitEnv(t)
			if tc.mine > 0 {
				e.ran(r.ID, r.ServiceID, tc.mine, long)
			}
			if tc.others > 0 {
				e.ran("sbx_other", r.ServiceID, tc.others, long)
			}
			e.ran("sbx_other", "svc_other", 20*time.Hour, long)         // another service
			e.ran("sbx_other", r.ServiceID, 20*time.Hour, 25*time.Hour) // yesterday
			t.Cleanup(func() { e.sql(`DELETE FROM cloud_copy_runs WHERE service_id = 'svc_other'`) })
			var reserved int64
			c.during = func(ctx context.Context) error {
				info, err := e.drivers[r.ServiceID].Info(ctx, sandbox.CallMeta{}, r.ProviderRef)
				if left := time.Until(info.EndAt); err != nil || left > tc.reserved || left < tc.reserved-time.Minute {
					t.Errorf("the provider lets it run for %v, noted are %v: %v", left, tc.reserved, err)
				}
				return e.store.Pool().QueryRow(ctx, `SELECT seconds FROM cloud_copy_runs WHERE sandbox_id = $1 AND ended_at IS NULL`, r.ID).Scan(&reserved)
			}
			e.svc.CopyDisks(context.Background())
			e.svc.CopyDisks(context.Background())
			if c.begun.Load() != tc.copies || time.Duration(reserved)*time.Second != tc.reserved {
				t.Errorf("%d copies with %d seconds, want %d with %v", c.begun.Load(), reserved, tc.copies, tc.reserved)
			}
			said := strings.Count(logged.String(), "copies of disks:")
			if got := strings.Join(e.reached(), " "); got != tc.limit || said != map[bool]int{true: 1}[tc.limit != ""] {
				t.Errorf("the operator reads %q, and the log says it %d times:\n%s", got, said, logged)
			}
			if tc.copies == 0 { // people read nothing about it
				if got := e.get(r.ID); got.State != protocol.CloudSandboxPaused || got.Error != "" || hasEvent(e.events(r.ID), protocol.CloudEventCopyFailed, nil) {
					t.Errorf("%s, %q, events %v", got.State, got.Error, eventTypes(e.events(r.ID)))
				}
			}
			var left int64
			if err := e.store.Pool().QueryRow(context.Background(), `SELECT COALESCE(SUM(seconds), 0) FROM cloud_copy_runs WHERE sandbox_id = $1 AND began_at > NOW() - INTERVAL '1 minute'`, r.ID).Scan(&left); err != nil || left > 60 {
				t.Errorf("a finished copy still takes %d seconds: %v", left, err)
			}
		})
	}
}

// The money is for people's own work first.
func TestNoCopiesWhenTheBalanceIsLow(t *testing.T) {
	for name, tc := range map[string]struct {
		usd    float64
		err    error
		copies int32
	}{"enough": {1.5, nil, 1}, "low": {1.49, nil, 0}, "below the stop": {0.5, nil, 0}, "past due": {-1, nil, 0}, "it can't be read": {5, errors.New("away"), 0}} {
		t.Run(name, func(t *testing.T) {
			e, c, r, paid, logged := newLimitEnv(t)
			paid.set(tc.usd, tc.err)
			e.svc.CopyDisks(context.Background())
			if c.begun.Load() != tc.copies || e.get(r.ID).State != protocol.CloudSandboxPaused {
				t.Errorf("%d copies, want %d", c.begun.Load(), tc.copies)
			}
			if low := strings.Join(e.reached(), " ") == protocol.CloudCopyLimitBalance; low != (tc.copies == 0) || low != strings.Contains(logged.String(), "because its balance is low") {
				t.Errorf("the operator reads %q; the log:\n%s", e.reached(), logged)
			}
			paid.set(5, nil)
			logged.Reset()
			e.svc.CopyDisks(context.Background())
			if c.begun.Load() != 1 || tc.copies == 0 && !strings.Contains(logged.String(), "no limit is reached any more") {
				t.Errorf("after a top-up: %d copies; the log:\n%s", c.begun.Load(), logged)
			}
		})
	}
}

// What a run has taken when it didn't end as it should.
func TestTheTimeOfACopyThatWentWrong(t *testing.T) {
	ctx := context.Background()
	const full = 28 * 60
	later := func() {}
	for name, tc := range map[string]struct {
		set      func(e *env, c *copier, r db.CloudSandboxRow)
		rows     int
		min, max int64
	}{
		"the start is refused": {func(e *env, _ *copier, r db.CloudSandboxRow) {
			e.drivers[r.ServiceID].FailNext("connect", &sandbox.ProviderError{Op: "start", Status: 400, Message: "no"})
		}, 0, 0, 0},
		"it fails": {func(_ *env, c *copier, _ db.CloudSandboxRow) { c.err = errors.New("no") }, 1, 1, 60},
		"the last pause has no answer": {func(e *env, _ *copier, r db.CloudSandboxRow) {
			e.drivers[r.ServiceID].FailNext("pause", noAnswer())
		}, 1, full, full},
		"that, and a later pass finds it asleep": {func(e *env, c *copier, r db.CloudSandboxRow) {
			e.drivers[r.ServiceID].FailNext("pause", noAnswer())
			later = func() {
				e.expireOperation(r.ID)
				e.svc.Reconcile(ctx)
			}
		}, 1, 1, 60},
		"its server died, and the thread is deleted": {func(e *env, c *copier, r db.CloudSandboxRow) {
			e.drivers[r.ServiceID].FailNext("pause", noAnswer())
			later = func() {
				e.deleteThread(r)
				e.sql(`UPDATE cloud_copy_runs SET began_at = NOW() - INTERVAL '3 hours' WHERE sandbox_id = $1`, r.ID)
			}
		}, 1, full, full},
		"its thread is deleted, and the provider doesn't delete it": {func(e *env, c *copier, r db.CloudSandboxRow) {
			e.drivers[r.ServiceID].FailNext("kill", noAnswer())
			c.during = func(context.Context) error { e.deleteThread(r); return errors.New("deleted") }
		}, 1, full, full},
		"that after a pause without an answer": {func(e *env, _ *copier, r db.CloudSandboxRow) {
			e.drivers[r.ServiceID].FailNext("pause", noAnswer())
			e.drivers[r.ServiceID].FailNext("kill", noAnswer())
			later = func() { e.deleteThread(r) }
		}, 1, full, full},
		"that, and a later pass deletes it": {func(e *env, c *copier, r db.CloudSandboxRow) {
			e.drivers[r.ServiceID].FailNext("kill", noAnswer())
			c.during = func(context.Context) error { e.deleteThread(r); return errors.New("deleted") }
			later = func() { e.svc.Reconcile(ctx) }
		}, 1, 1, 60},
		"that, and its time is over": {func(e *env, c *copier, r db.CloudSandboxRow) {
			e.drivers[r.ServiceID].FailNext("kill", noAnswer())
			c.during = func(context.Context) error { e.deleteThread(r); return errors.New("deleted") }
			later = func() {
				e.sql(`UPDATE cloud_copy_runs SET began_at = NOW() - INTERVAL '3 hours' WHERE sandbox_id = $1`, r.ID)
				if err := e.store.SettleCloudCopyRuns(ctx); err != nil {
					e.t.Fatal(err)
				}
				var ago float64 // it ended when its time was over, not when somebody looked
				if err := e.store.Pool().QueryRow(ctx, `SELECT EXTRACT(EPOCH FROM NOW() - ended_at)::float8 FROM cloud_copy_runs WHERE sandbox_id = $1`, r.ID).Scan(&ago); err != nil || ago < 9000 {
					e.t.Errorf("it ended %.0f s ago: %v", ago, err)
				}
			}
		}, 1, full, full},
		"its row went with the workspace": {func(e *env, _ *copier, r db.CloudSandboxRow) {
			e.drivers[r.ServiceID].FailNext("pause", noAnswer())
			later = func() { e.sql(`DELETE FROM cloud_sandboxes WHERE id = $1`, r.ID) }
		}, 1, full, full},
		"a person takes it over": {func(e *env, _ *copier, r db.CloudSandboxRow) {
			refused := &sandbox.ProviderError{Op: "pause sandbox", Status: 400, Message: "no"}
			e.drivers[r.ServiceID].FailNext("pause", refused, refused)
			later = func() {
				e.expireOperation(r.ID)
				e.svc.Reconcile(ctx)
				if left := e.get(r.ID); left.State != protocol.CloudSandboxRunning || left.CopyOp == 0 {
					e.t.Fatalf("setup: %s, copy %d", left.State, left.CopyOp)
				}
				if err := e.svc.Use(ctx, r.ID); err != nil {
					e.t.Fatal(err)
				}
			}
		}, 1, 1, 60},
		"while it runs, all its time is taken": {func(e *env, c *copier, r db.CloudSandboxRow) {
			c.during = func(context.Context) error {
				var ended *time.Time
				var seconds int64
				err := e.store.Pool().QueryRow(ctx, `SELECT ended_at, seconds FROM cloud_copy_runs WHERE sandbox_id = $1`, r.ID).Scan(&ended, &seconds)
				if err != nil || ended != nil || seconds != full {
					e.t.Errorf("while it runs: %v, %d, %v", ended, seconds, err)
				}
				return nil
			}
		}, 1, 1, 60},
	} {
		t.Run(name, func(t *testing.T) {
			e, c, r, _, _ := newLimitEnv(t)
			later = func() {}
			tc.set(e, c, r)
			e.svc.CopyDisks(ctx)
			later()
			begun := c.begun.Load()
			e.svc.CopyDisks(ctx) // every look for copies settles what is open first
			if c.begun.Load() != begun {
				t.Fatal("another copy began")
			}
			var n int
			var seconds int64
			if err := e.store.Pool().QueryRow(ctx, `SELECT COUNT(*), COALESCE(SUM(seconds), 0) FROM cloud_copy_runs WHERE sandbox_id = $1`, r.ID).Scan(&n, &seconds); err != nil {
				t.Fatal(err)
			}
			if n != tc.rows || seconds < tc.min || seconds > tc.max {
				t.Errorf("%d runs with %d seconds, want %d with %d to %d", n, seconds, tc.rows, tc.min, tc.max)
			}
		})
	}
}

// Two servers begin copies of two sandboxes at the same moment, and the service has time left for one.
func TestTwoServersShareTheTimeForCopies(t *testing.T) {
	ctx := context.Background()
	e, _, r, _, _ := newLimitEnv(t)
	st, err := e.otherWorkspace(t, e.svc, "") // in one workspace they wait for each other anyway
	if err != nil {
		t.Fatal(err)
	}
	two := e.use(st)
	e.pauseByHand(two.ID)
	e.ran("sbx_other", r.ServiceID, 4*time.Hour+30*time.Minute, 3*time.Hour) // 30 minutes are left, and one copy takes 28
	// Nobody can note a run until both have looked at what is left, or wait for each other.
	hold, err := e.store.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(context.Background()) }()
	if _, err := hold.Exec(ctx, `LOCK TABLE cloud_copy_runs IN SHARE MODE`); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make([]error, 2)
	for i, id := range []string{r.ID, two.ID} {
		row := e.get(id)
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, results[i] = e.store.AdmitCloudCopy(ctx, row, db.CloudServiceAdmission{ServiceID: r.ServiceID}, db.CloudLimits{}, e.cfg.CopyLimits)
		}()
	}
	for waiting, tries := 0, 0; waiting < 2; tries++ {
		if err := e.store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM pg_stat_activity WHERE datname = current_database() AND cardinality(pg_blocking_pids(pid)) > 0`).Scan(&waiting); err != nil || tries > 500 {
			t.Fatalf("%d of 2 wait: %v", waiting, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := hold.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	refused := 0
	for _, err := range results {
		if errors.Is(err, db.ErrCloudCopyLimit) {
			refused++
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if took, err := e.store.CloudCopyTime(ctx); err != nil || refused != 1 || took[r.ServiceID] > 5*time.Hour {
		t.Errorf("%d refused, %v taken: %v", refused, took[r.ServiceID], err)
	}
}

// The save before an end is no copy: it works when every limit is reached.
func TestTheSaveBeforeAnEndHasNoLimit(t *testing.T) {
	e, c, r, paid, _ := newLimitEnv(t)
	e.ran(r.ID, r.ServiceID, 30*time.Minute, time.Minute)
	e.ran("sbx_other", r.ServiceID, 5*time.Hour, time.Minute)
	paid.set(0.1, nil)
	saves := &countingSaver{saved: proven.saved}
	e.svc.SetWorkSaver(saves)
	e.svc.CopyDisks(context.Background())
	got, err := e.end(r.ID)
	if err != nil || got.State != protocol.CloudSandboxKilled || saves.count() == 0 || c.begun.Load() != 0 {
		t.Errorf("%s after %d saves and %d copies: %v", got.State, saves.count(), c.begun.Load(), err)
	}
}

// The time for a service is a setting. A wrong one is an error, not "no limit".
func TestTheSettingForTheTimeOfCopies(t *testing.T) {
	for raw, want := range map[string]time.Duration{"": 5 * time.Hour, "90m": 90 * time.Minute, "1s": time.Minute, "0": 0, "much": 0} {
		c, err := sandbox.LoadConfig(func(k string) string {
			if k == "TON618_CLOUD_COPY_TIME_PER_DAY" {
				return raw
			}
			return ""
		})
		if (err != nil) != (want == 0) || want != 0 && c.CopyLimits.PerService != want {
			t.Errorf("%q: %v, %v", raw, c.CopyLimits.PerService, err)
		}
	}
}
