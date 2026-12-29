package sandbox_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/gitperson"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

func TestOnlyUsers(t *testing.T) {
	for _, tc := range []struct {
		raw, user string
		want      bool
	}{
		{"", "usr-a", true}, {"", "", true}, {" , ", "usr-a", true}, // no list: as before
		{"usr-a", "usr-a", true}, {"usr-a, usr-b", "usr-b", true}, {"usr-a\n", "usr-a", true},
		{"usr-a", "usr-b", false}, {"usr-a", "", false}, {"usr-a", "usr", false}, {"usr-a", "USR-A", false},
		{"*", "usr-b", true}, {"*", "", true}, {"usr-a,*", "usr-b", true},
	} {
		if got := sandbox.ParseOnlyUsers(tc.raw).Allows(tc.user); got != tc.want {
			t.Errorf("%q allows %q: %v", tc.raw, tc.user, got)
		}
	}
}

// Agent37 spends a prepaid balance: a setting that is missing or wrong turns Cloud off, never on for everybody.
func TestAgent37Settings(t *testing.T) {
	load := func(more ...string) (sandbox.Config, error) {
		env := map[string]string{"TON618_CLOUD_PROVIDER": "agent37", "TON618_AGENT37_API_KEY": "k", "TON618_CLOUD_ONLY_USERS": "usr-a"}
		for i := 0; i < len(more); i += 2 {
			env[more[i]] = more[i+1]
		}
		return sandbox.LoadConfig(func(k string) string { return env[k] })
	}
	c, err := load()
	if err != nil || c.Provider != "agent37" || c.EnvAgent37.APIKey != "k" || c.DefaultSize != "small" || len(c.Sizes) != 1 || c.Sizes[0].DiskMB != 8192 || c.MaxRunningService != 0 || c.Person.Running != 16 || c.Person.MemoryMB != 200*1024 || c.MaxRunning != 0 || c.MaxKept != 0 || c.MaxKeptPerson != 0 || c.MaxKeptService != 60 || c.Person.BalanceLow != 1.5 || c.Person.BalanceStop != 0.75 {
		t.Fatalf("%+v %v", c, err)
	}
	if c.Person.FreeMaxRun != 2*time.Hour || c.MaxRun != 24*time.Hour {
		t.Errorf("longest run: %s on free time, %s for others", c.Person.FreeMaxRun, c.MaxRun)
	}
	if c, err := load("TON618_CLOUD_MAX_MEMORY_PERSON_GB", "0", "TON618_CLOUD_MAX_RUNNING_PERSON", "3"); err != nil || c.Person.MemoryMB != 0 || c.Person.Running != 3 {
		t.Errorf("a number instead of memory: %+v, %v", c.Person, err)
	}
	if c, err := load("TON618_CLOUD_MAX_RUNNING_PERSON", "0"); err != nil || c.Person.Running != 0 {
		t.Errorf("0 is no limit: %+v, %v", c.Person, err)
	}
	if c, err := load("TON618_CLOUD_MAX_RUNNING_PERSON", "sixteen", "TON618_CLOUD_MAX_MEMORY_PERSON_GB", "-1"); err == nil || c.Person.Running != 16 || c.Person.MemoryMB != 200*1024 {
		t.Errorf("wrong values never mean no limit: %+v, %v", c.Person, err)
	}
	if c, err := sandbox.LoadConfig(func(string) string { return "" }); err != nil || c.Person.Running != 0 || c.Person.MemoryMB != 0 {
		t.Errorf("elsewhere there is no limit: %+v, %v", c.Person, err)
	}
	if c, err := load("TON618_CLOUD_MAX_RUN_FREE", "45m"); err != nil || c.Person.FreeMaxRun != 45*time.Minute {
		t.Errorf("longest run on free time: %s, %v", c.Person.FreeMaxRun, err)
	}
	if c, err := load("TON618_CLOUD_MAX_RUN_FREE", "0"); err == nil || c.Person.FreeMaxRun != 2*time.Hour {
		t.Errorf("a wrong longest run: %s, %v", c.Person.FreeMaxRun, err)
	}
	if cents := c.CostMicros(3600, 2, 4096); cents < 5500 || cents > 6500 { // 6 dollars per 1000 hours
		t.Errorf("an hour of the small size costs %d micros", cents)
	}
	for _, more := range [][]string{
		{"TON618_CLOUD_ONLY_USERS", ""}, {"TON618_CLOUD_ONLY_USERS", " , "},
		{"TON618_CLOUD_SIZES", `[{"id":"x","vcpu":8,"memoryMb":16384,"diskMb":8192}]`}, {"TON618_CLOUD_SIZES", `[{"id":"x","vcpu":2,"memoryMb":4096,"diskMb":40960}]`},
	} {
		if c, err := load(more...); err == nil || c.Provider != "off" {
			t.Errorf("%v: provider %q, %v", more, c.Provider, err)
		}
	}
	if c, err := load("TON618_CLOUD_SIZES", `[{"id":"m","vcpu":4,"memoryMb":8192,"diskMb":20480}]`); err != nil || c.DefaultSize != "m" {
		t.Errorf("a size it has: %q %v", c.DefaultSize, err)
	}
	// Without its key there is no E2B service that could take its place.
	if c, _ := load("E2B_API_KEY", "other"); c.Provider != "agent37" {
		t.Errorf("provider %q", c.Provider)
	}
}

// Every way to start, wake or build asks who it is for.
func TestGateOnEveryStart(t *testing.T) {
	ctx, file := context.Background(), filepath.Join(t.TempDir(), "who")
	e := newEnv(t, func(c *sandbox.Config) {
		c.OnlyUsers, c.OnlyUsersFile = sandbox.ParseOnlyUsers("usr-owner"), file
		c.IdleAfter, c.PausedRetention = time.Hour, time.Hour
	}, "a")
	req := func(user string) sandbox.StartRequest {
		return sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: e.thread.ID, OwnerUserID: user, TurnID: "trn_1"}
	}
	person := func(id string) sandbox.Actor { return sandbox.Actor{Kind: protocol.CloudActorUser, ID: id} }
	refused := func(what string, err error) {
		t.Helper()
		var ge *sandbox.GateError
		if !errors.Is(err, sandbox.ErrNotForYou) || !errors.As(err, &ge) || ge.Code != protocol.CloudErrUnavailable {
			t.Errorf("%s: %v", what, err)
		}
	}
	for _, user := range []string{"usr-other", ""} {
		_, err := e.svc.Ensure(ctx, req(user))
		refused("start", err)
		_, err = e.svc.WakeForThread(ctx, req("usr-owner"), person(user))
		refused("wake a thread", err)
		_, err = e.svc.WakeForThread(ctx, req(user), person("usr-owner"))
		if user != "" { // "" takes the person who asks
			refused("wake for somebody else", err)
		}
	}
	st, err := e.svc.Ensure(ctx, req("usr-owner"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Pause(ctx, st.Row.ID, person("usr-owner"), "user"); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.Resume(ctx, st.Row.ID, person("usr-other"))
	refused("resume", err)
	_, err = e.svc.ResumeForInteractive(ctx, st.Row.ID, person("usr-other"))
	refused("open a shell", err)
	if got := e.get(st.Row.ID); got.State != protocol.CloudSandboxPaused {
		t.Fatalf("it is %s", got.State)
	}
	e.svc.SetSetupRunner(&scrubRunner{})
	repo := sandbox.RepoInfo{Repo: "github.com/acme/web", DefaultBranch: "main", Enabled: true}
	if snap, err := e.svc.RebuildSnapshot(gitperson.With(ctx, "usr-other"), projectOf(t, e, repo.Repo), e.ws, repo, ""); err == nil && snap.Status == string(protocol.CloudSnapshotQueued) {
		t.Error("a build was queued for somebody else")
	}
	// The list can change while the server runs. A file that is missing, empty or unreadable changes nothing.
	if e.svc.AllowsEverybody() || e.svc.Allows("usr-other") {
		t.Fatal("open without the file")
	}
	for _, step := range []struct {
		raw   string
		other bool
	}{{"", false}, {" \n", false}, {"*\n", true}, {"", true}, {"usr-owner", false}} {
		if err := os.WriteFile(file, []byte(step.raw), 0o600); err != nil {
			t.Fatal(err)
		}
		e.svc.ReadGateNow()
		if got := e.svc.Allows("usr-other"); got != step.other || !e.svc.Allows("usr-owner") {
			t.Errorf("after %q: other %v", step.raw, got)
		}
	}
	_ = os.Remove(file)
	e.svc.ReadGateNow()
	if e.svc.Allows("usr-other") {
		t.Error("a missing file opened it")
	}
	var none *sandbox.Service
	if none.Allows("usr-owner") {
		t.Error("no service, but allowed")
	}
}

// A provider without room is no failed start, and the person reads nothing about our balance.
func TestProviderWithoutRoomIsFull(t *testing.T) {
	e := newEnv(t, nil, "a")
	for _, d := range e.drivers {
		d.FailNext("create", &sandbox.ProviderError{Op: "create sandbox", Message: "no room at the provider right now", Kind: sandbox.ErrNoRoom, Reason: "balance"})
	}
	_, err := e.ensure()
	var ge *sandbox.GateError
	if !errors.As(err, &ge) || ge.Code != protocol.CloudErrFull || strings.Contains(err.Error(), "balance") {
		t.Fatalf("%v", err)
	}
}
