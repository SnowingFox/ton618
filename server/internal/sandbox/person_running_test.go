package sandbox_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

func (e *env) runningOf(user string) int {
	e.t.Helper()
	n, err := e.store.CountCloudSandboxesOfPerson(context.Background(), user)
	if err != nil {
		e.t.Fatal(err)
	}
	return n
}

// 15 of a person's sandboxes run. New starts and wakes come at the same moment, at two servers: one gets the 16th place, and the
// others wait. The owner of the server has the same limit, not the smaller one of their own setting (TON-495).
func TestTheSixteenthPlace(t *testing.T) {
	ctx := context.Background()
	for _, user := range []string{"usr-a", "usr-owner"} {
		t.Run(user, func(t *testing.T) {
			e := newPlaceEnv(t, func(c *sandbox.Config) {
				c.Person = sandbox.PersonLimits{Running: 16, Owner: "usr-owner", OwnerRunning: 3, OwnerKept: 5}
			})
			second := sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Scope: e.svc.Scope(), Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}}, ServerWSURL: "ws://test/ws/nodes",
				Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
					if e.drivers[r.ID] == nil {
						return nil, errors.New("not this test's service")
					}
					return e.drv, nil
				}}})
			if err := second.LoadServices(ctx); err != nil {
				t.Fatal(err)
			}
			var reqs []sandbox.StartRequest
			for i := range 3 { // three that sleep, and three new ones
				r, end := e.used(user, fmt.Sprintf("asleep-%d", i))
				end()
				e.pauseByHand(r.ID)
				reqs = append(reqs, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: r.ThreadID, OwnerUserID: user, TurnID: fmt.Sprintf("wake-%d", i), Waits: true}, e.req(user, fmt.Sprintf("new-%d", i)))
			}
			before := map[string]protocol.CloudSandboxState{}
			for i := range 15 {
				r, end := e.used(user, fmt.Sprintf("works-%d", i))
				defer end()
				before[r.ID] = protocol.CloudSandboxRunning
			}
			if n := e.runningOf(user); n != 15 {
				t.Fatalf("%d run, want 15", n)
			}
			begin, done := make(chan struct{}), make(chan error, len(reqs))
			for i, req := range reqs {
				svc := []*sandbox.Service{e.svc, second}[i/2%2]
				go func() { <-begin; _, err := svc.Ensure(ctx, req); done <- err }()
			}
			close(begin)
			started := 0
			for range reqs {
				if err := <-done; err == nil {
					started++
				} else if p := sandbox.FullPlace(err); p == nil || p.Scope != "person" || p.Unit != "count" || p.Used != 16 || p.Limit != 16 {
					t.Errorf("what is full: %+v (%v)", p, err)
				}
			}
			if n := e.runningOf(user); started != 1 || n != 16 {
				t.Errorf("%d started and %d run, want 1 and 16", started, n)
			}
			e.states(before) // nobody's sandbox that works was stopped for it
			if _, err := e.svc.Ensure(ctx, e.req("usr-b", "other")); err != nil {
				t.Errorf("somebody else: %v", err)
			}
			if got := e.svc.RunningOf(ctx, user); got == nil || *got != (protocol.CloudRunning{Running: 16, Allowed: 16}) {
				t.Errorf("the person's number: %+v", got)
			}
		})
	}
}

// One place, and a sandbox of the person in every state: what counts against it.
func TestWhatCountsAsRunningForAPerson(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		set    string
		counts bool
	}{
		"requested":            {"state = 'requested'", true},
		"creating":             {"state = 'creating'", true},
		"running":              {"state = 'running'", true},
		"pausing":              {"state = 'pausing'", true},
		"resuming":             {"state = 'resuming'", true},
		"paused":               {"state = 'paused'", false},
		"a spare one":          {"spare = TRUE", false},
		"a snapshot build":     {"kind = 'prebuild'", false},
		"a copy starts it":     {"state = 'resuming', op_seq = 7, copy_op = 7, op_until = NOW() + INTERVAL '1 minute'", false},
		"a copy is stopped":    {"state = 'resuming', op_seq = 7, copy_op = -7, op_until = NOW() + INTERVAL '1 minute'", false},
		"a copy left it awake": {"state = 'running', op_seq = 7, copy_op = 7", true}, // a turn gets in without asking for a place
	} {
		t.Run(name, func(t *testing.T) {
			e := newPlaceEnv(t, func(c *sandbox.Config) { c.Person.Running = 1 })
			r, end := e.used("usr-a", "first")
			end()
			e.sql(`UPDATE cloud_sandboxes SET `+tc.set+` WHERE id = $1`, r.ID)
			want := map[bool]int{true: 1}[tc.counts]
			if n, one := e.runningOf("usr-a"), e.get(r.ID).RunsForPerson(); n != want || one != tc.counts {
				t.Errorf("the database counts %d and the row says %v, want %d", n, one, want)
			}
			view, _, err := e.svc.MemoryView(ctx, "usr-a", false)
			if err != nil || view.Running != want || view.AllowedRunning != 1 || view.UsedMB != 4096*want {
				t.Errorf("the page says %d of %d and %d MB, %v", view.Running, view.AllowedRunning, view.UsedMB, err)
			}
			_, err = e.svc.Ensure(ctx, e.req("usr-a", "second"))
			if full := sandbox.FullPlace(err) != nil; full != tc.counts || !full && err != nil {
				t.Errorf("a new one: %v", err)
			}
		})
	}
}

// Crew that share a sandbox take one place, and one more of them needs none.
func TestASharedSandboxTakesOnePlace(t *testing.T) {
	f := newSharedEnv(t, 3)
	if n := f.runningOf(f.box.OwnerUserID); n != 1 {
		t.Errorf("three crew threads in one sandbox take %d places", n)
	}
}

// The server's copy of a disk needs none of the person's places, and it takes none from them.
func TestACopyIsNoRunOfItsPerson(t *testing.T) {
	ctx := context.Background()
	e, c, r := newCopyEnv(t, func(c *sandbox.Config) { c.Person.Running, c.Person.MemoryMB = 0, 0 })
	e.sql(`UPDATE cloud_sandboxes SET owner_user_id = 'usr-a' WHERE id = $1`, r.ID)
	e.cfg.Person.Running = 1
	svc, _ := e.sweeper(e.store)
	svc.SetDiskCopier(c)
	start := func(title string) error {
		th, err := e.store.CreateThread(ctx, protocol.Thread{WorkspaceID: e.ws, Title: title, Harness: protocol.HarnessClaudeCode})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = e.store.DeleteThread(context.Background(), th.ID) })
		_, err = svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: th.ID, OwnerUserID: "usr-a", TurnID: "t-" + title, Waits: true})
		return err
	}
	copied := 0
	c.during = func(cctx context.Context) error {
		copied++
		if err := start("first"); err != nil { // the only place is free
			t.Errorf("a start during a copy: %v", err)
		}
		if err := start("second"); sandbox.FullPlace(err) == nil {
			t.Errorf("one too many: %v", err)
		}
		select {
		case <-cctx.Done():
			t.Error("the copy was stopped for a place that it doesn't have")
		case <-time.After(2500 * time.Millisecond): // a copy looks every second
		}
		return nil
	}
	svc.CopyDisks(ctx)
	if got := e.get(r.ID); copied != 1 || got.State != protocol.CloudSandboxPaused || len(e.copies(r.ID)) != 1 {
		t.Fatalf("%d copies ran, sandbox %s, stored %q", copied, got.State, e.copies(r.ID))
	}
	// The person's only place is taken now, and the next copy goes on all the same.
	e.sql(`UPDATE cloud_sandboxes SET op_seq = op_seq + 1 WHERE id = $1`, r.ID)
	c.during = func(context.Context) error { copied++; return nil }
	svc.CopyDisks(ctx)
	if copied != 2 || e.get(r.ID).State != protocol.CloudSandboxPaused {
		t.Errorf("%d copies ran beside the person's running sandbox, want 2", copied)
	}
}
