package sandbox_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// otherWorkspace makes a workspace and starts a thread of this person there.
func (e *env) otherWorkspace(t *testing.T, svc *sandbox.Service, user string) (*sandbox.Started, error) {
	t.Helper()
	ctx, id := context.Background(), sandbox.NewRequestID()[4:14]
	ws, err := e.store.CreateWorkspace(ctx, protocol.Workspace{Name: id, Slug: id})
	if err != nil {
		t.Fatal(err)
	}
	th, err := e.store.CreateThread(ctx, protocol.Thread{WorkspaceID: ws.ID, Title: id, Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE workspace_id = $1`, ws.ID)
		_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})
	return svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: ws.ID, ThreadID: th.ID, OwnerUserID: user, TurnID: "trn_1"})
}

func codeAndText(err error) (string, string) {
	var ge *sandbox.GateError
	if !errors.As(err, &ge) {
		return "", ""
	}
	return ge.Code, ge.Err.Error()
}

// A person has the same limits however many workspaces they make. The owner of the server has more.
func TestLimitsPerPersonOverAllWorkspaces(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, func(c *sandbox.Config) {
		c.Person = sandbox.PersonLimits{Running: 1, Owner: "usr-owner", OwnerRunning: 3, OwnerKept: 4}
		c.MaxKeptPerson, c.IdleAfter, c.PausedRetention = 2, time.Hour, time.Hour
	}, "a")
	person := sandbox.Actor{Kind: protocol.CloudActorUser, ID: "usr-a"}
	pause := func(st *sandbox.Started) {
		t.Helper()
		e.svc.Hold(ctx, st, "trn_1", "trn_1")(ctx) // used, so it is kept
		if _, err := e.svc.Pause(ctx, st.Row.ID, person, "user"); err != nil {
			t.Fatal(err)
		}
	}

	// Six at once, each in a workspace of its own: one gets in.
	var wg sync.WaitGroup
	var mu sync.Mutex
	var in []*sandbox.Started
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			st, err := e.otherWorkspace(t, e.svc, "usr-a")
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				in = append(in, st)
			} else if code, text := codeAndText(err); code != protocol.CloudErrKeptLimitReached || !strings.Contains(text, "Only one of your sandboxes can run") {
				t.Errorf("%s: %s", code, text)
			}
		}()
	}
	wg.Wait()
	if len(in) != 1 {
		t.Fatalf("%d run", len(in))
	}
	if _, err := e.otherWorkspace(t, e.svc, "usr-b"); err != nil {
		t.Fatalf("somebody else: %v", err)
	}
	if _, err := e.otherWorkspace(t, e.svc, ""); err == nil {
		t.Fatal("one of nobody has no limit")
	}

	// The second one may start once the first is paused, and then the first can't wake.
	pause(in[0])
	second, err := e.otherWorkspace(t, e.svc, "usr-a")
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.Resume(ctx, in[0].Row.ID, person)
	if code, text := codeAndText(err); code != protocol.CloudErrKeptLimitReached || !strings.Contains(text, "Only one of your sandboxes can run") {
		t.Fatalf("wake: %v", err)
	}
	if got := e.get(in[0].Row.ID); got.State != protocol.CloudSandboxPaused {
		t.Fatalf("it is %s", got.State)
	}
	pause(second)
	if _, err := e.svc.Resume(ctx, in[0].Row.ID, person); err != nil {
		t.Fatalf("wake with room: %v", err)
	}
	pause(in[0])
	_, err = e.otherWorkspace(t, e.svc, "usr-a")
	if code, text := codeAndText(err); code != protocol.CloudErrKeptLimitReached || !strings.Contains(text, "You have 2 sandboxes") {
		t.Fatalf("a third disk: %v", err)
	}

	for i := range 3 {
		if _, err := e.otherWorkspace(t, e.svc, "usr-owner"); err != nil {
			t.Fatalf("the owner's %d.: %v", i+1, err)
		}
	}
	if _, err := e.otherWorkspace(t, e.svc, "usr-owner"); err == nil {
		t.Fatal("the owner runs four")
	}
}

type paidDriver struct {
	*fake.Driver
	mu  sync.Mutex
	usd float64
	err error
}

func (d *paidDriver) set(usd float64, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.usd, d.err = usd, err
}

func (d *paidDriver) Balance(context.Context, sandbox.CallMeta) (sandbox.Balance, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return sandbox.Balance{USD: d.usd, PastDue: d.usd < 0, At: time.Now()}, d.err
}

// The balance runs low: first new sandboxes only for the owner, then for nobody. What is there goes on. People read that
// Cloud is full, and the log says why, once per change.
func TestBalanceGuard(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, nil, "a")
	cfg := e.cfg
	cfg.Person = sandbox.PersonLimits{Owner: "usr-owner", BalanceLow: 1.5, BalanceStop: 0.75}
	cfg.IdleAfter, cfg.PausedRetention, cfg.MaxRunning = time.Hour, time.Hour, 50
	var drv *paidDriver
	for _, d := range e.drivers {
		drv = &paidDriver{Driver: d, usd: 5}
	}
	var logged bytes.Buffer
	svc := sandbox.New(sandbox.Options{Store: e.store, Config: cfg, Scope: e.svc.Scope(), Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}}, ServerWSURL: "ws://test/ws/nodes",
		Logger: log.New(&logged, "", 0), Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
			if e.drivers[row.ID] == nil {
				return nil, errors.New("not this test's service")
			}
			return drv, nil
		}}})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	old, err := e.otherWorkspace(t, svc, "usr-a")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		usd           float64
		err           error
		person, owner bool
		log           string
	}{{1.5, nil, true, true, ""}, {1.49, nil, false, true, "below 1.50 USD"}, {0.75, nil, false, true, ""}, {0.74, nil, false, false, "TOP IT UP"},
		{-0.1, nil, false, false, ""}, {5, errors.New("away"), false, false, "can't be read"}, {5, nil, true, true, "is enough"}} {
		drv.set(tc.usd, tc.err)
		logged.Reset()
		for user, want := range map[string]bool{"usr-a": tc.person, "usr-owner": tc.owner} {
			_, err := e.otherWorkspace(t, svc, user)
			code, text := codeAndText(err)
			if (err == nil) != want || (!want && (code != protocol.CloudErrFull || strings.Contains(strings.ToLower(text), "balance"))) {
				t.Errorf("%.2f USD, %s: %v", tc.usd, user, err)
			}
		}
		if n := strings.Count(logged.String(), "the balance of service"); (tc.log != "" || n != 0) && (n > 1 || !strings.Contains(logged.String(), tc.log)) {
			t.Errorf("%.2f USD: the log says\n%s", tc.usd, logged.String())
		}
	}
	drv.set(0.1, nil)
	person := sandbox.Actor{Kind: protocol.CloudActorUser, ID: "usr-a"}
	if _, err := svc.Pause(ctx, old.Row.ID, person, "user"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Resume(ctx, old.Row.ID, person); err != nil {
		t.Errorf("what is there can't go on: %v", err)
	}
}

// "none" closes Cloud, also for the owner. Every change is one line in the log, without ids.
func TestGateWordNone(t *testing.T) {
	file := filepath.Join(t.TempDir(), "who")
	var logged bytes.Buffer
	svc := sandbox.New(sandbox.Options{Logger: log.New(&logged, "", 0), Config: sandbox.Config{OnlyUsers: sandbox.ParseOnlyUsers("usr-owner"), OnlyUsersFile: file, Person: sandbox.PersonLimits{Owner: "usr-owner"}}})
	for _, step := range []struct {
		raw          string
		owner, other bool
		log          string
	}{{"", true, false, "1 named people"}, {"usr-owner,usr-a", true, false, "2 named people"}, {"usr-a usr-owner", true, false, ""}, {"*", true, true, "everybody"}, {"none", false, false, "nobody"},
		{"", false, false, ""}, {"None *", false, false, ""}, {"usr-owner", true, false, "1 named people"}} {
		logged.Reset()
		if err := os.WriteFile(file, []byte(step.raw+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		svc.ReadGateNow()
		if svc.Allows("usr-owner") != step.owner || svc.Allows("usr-other") != step.other || svc.AllowsEverybody() != step.other {
			t.Errorf("after %q: owner %v, other %v", step.raw, svc.Allows("usr-owner"), svc.Allows("usr-other"))
		}
		if got := strings.TrimSpace(logged.String()); (step.log == "") != (got == "") || !strings.HasSuffix(got, step.log) || strings.Contains(got, "usr-") || strings.Count(got, "\n") > 0 {
			t.Errorf("after %q the log says %q", step.raw, got)
		}
	}
}

// The service row remembers a mark of the key as long as there are sandboxes from it, and never the key.
func TestAgent37KeyMark(t *testing.T) {
	ctx, store := context.Background(), openStore(t)
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, sandbox.EnvAgent37ServiceID)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, sandbox.EnvAgent37ServiceID)
	})
	changed := func(key string) (is bool) {
		t.Helper()
		cfg := sandbox.Config{Provider: "agent37", EnvAgent37: sandbox.EnvAgent37{APIKey: key}}
		svc := sandbox.New(sandbox.Options{Store: store, Config: cfg, Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderAgent37: func(row db.CloudServiceRow) (sandbox.Driver, error) {
			raw, _ := json.Marshal(row)
			if strings.Contains(string(raw), key) {
				t.Error("the key is in the row")
			}
			is = sandbox.Agent37KeyChanged(row, key)
			return fake.New(fake.Options{Record: true}), nil
		}}})
		if err := svc.LoadServices(ctx); err != nil {
			t.Fatal(err)
		}
		return is
	}
	if changed("first-key") || changed("second-key") {
		t.Fatal("a change counts although there is no sandbox")
	}
	if _, err := store.KeepCloudDisk(ctx, db.CloudDisk{ServiceID: sandbox.EnvAgent37ServiceID, Provider: "agent37", Ref: "in1", StartedAt: time.Now(), Kind: "thread", NewID: sandbox.NewSandboxID(), NewRequestID: "req_1"}); err != nil {
		t.Fatal(err)
	}
	if changed("second-key") || !changed("third-key") || !changed("third-key") || changed("second-key") {
		t.Fatal("the mark is not that of the sandbox's key")
	}
}
