package envs_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/envs"
	"github.com/SnowingFox/ton618/server/internal/machineexec"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// fakeMachine is a scripted machine: it records every script it runs (the bash body inside
// `timeout ... bash -c`) and answers the boot probes from its state.
type fakeMachine struct {
	target.ExecutionTarget
	mu        sync.Mutex
	scripts   []string
	repos     map[string]string // path → "present"|"initialized"
	heads     map[string]string // path → HEAD
	afterPull map[string]string // path → HEAD after fast-forward
	failIn    map[string]int    // substring → exit code
	listenOn  map[int]int       // port → probes until listening (0 = never)
	exitTasks map[string]string // startup log base name → exit code text
	probes    map[string]int
}

func newFakeMachine() *fakeMachine {
	return &fakeMachine{repos: map[string]string{}, heads: map[string]string{}, afterPull: map[string]string{},
		failIn: map[string]int{}, listenOn: map[int]int{}, exitTasks: map[string]string{}, probes: map[string]int{}}
}

func (f *fakeMachine) recorded() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.scripts...)
}

func (f *fakeMachine) ExecStream(_ context.Context, req target.ExecRequest) (*target.StreamProcess, error) {
	script := req.Command + " " + strings.Join(req.Args, " ")
	if req.Command == "timeout" && len(req.Args) >= 5 {
		script = req.Args[len(req.Args)-1]
		if i := strings.Index(script, "\n} 2>&1 |"); i > 0 {
			script = strings.TrimPrefix(script[:i], "{\n")
		}
	}
	out, code := f.respond(req.Cwd, script)
	return target.NewStreamProcess(io.NopCloser(strings.NewReader(out)), io.NopCloser(strings.NewReader("")), nopWriteCloser{},
		func() error {
			if code != 0 {
				return fmt.Errorf("exit status %d", code)
			}
			return nil
		}, func() error { return nil }), nil
}

type nopWriteCloser struct{}

func (nopWriteCloser) Write(p []byte) (int, error) { return len(p), nil }
func (nopWriteCloser) Close() error                { return nil }

func (f *fakeMachine) respond(cwd, script string) (string, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	isProbe := strings.Contains(script, "echo STATE=")
	if !isProbe && script != "mkdir -p "+envs.LogDir {
		f.scripts = append(f.scripts, "["+cwd+"] "+script)
	}
	for sub, code := range f.failIn {
		if strings.Contains(script, sub) && !isProbe {
			return "boom: " + sub + "\n", code
		}
	}
	switch {
	case strings.Contains(script, "echo STATE=initialized"): // repo probe
		for p, st := range f.repos {
			if strings.Contains(script, "'"+p+"'/.git") {
				return fmt.Sprintf("STATE=%s\nHEAD=%s\n", st, f.heads[p]), 0
			}
		}
		return "STATE=missing\n", 0
	case strings.HasPrefix(script, "export GIT_TERMINAL_PROMPT=0 GIT_ALLOW_PROTOCOL=") && strings.Contains(script, "\nmkdir -p"): // clone
		fields := strings.Fields(script)
		p := strings.Trim(fields[len(fields)-1], "'")
		f.repos[p], f.heads[p] = "present", "h0"
		return "Cloning into...\n", 0
	case strings.Contains(script, "git fetch --quiet origin"):
		if h, ok := f.afterPull[cwd]; ok {
			f.heads[cwd] = h
		}
		return "HEAD=" + f.heads[cwd] + "\n", 0
	case strings.HasPrefix(script, ": > "): // init marker
		f.repos[cwd] = "initialized"
		return "", 0
	case strings.Contains(script, "setsid nohup"):
		return "PID=4242\n", 0
	case strings.Contains(script, "echo STATE=listening"): // startup probe
		for port, after := range f.listenOn {
			key := fmt.Sprintf("/dev/tcp/127.0.0.1/%d", port)
			if strings.Contains(script, key) {
				f.probes[key]++
				if after > 0 && f.probes[key] >= after {
					return "STATE=listening\n", 0
				}
				return "STATE=running\n", 0
			}
		}
		for name, code := range f.exitTasks {
			if strings.Contains(script, "/"+name+".exit") {
				return "LOG: last line of " + name + "\nSTATE=exited\nCODE=" + code + "\n", 0
			}
		}
		return "STATE=running\n", 0
	}
	return "", 0
}

type recSink struct {
	telemetry.NoopSink
	mu     sync.Mutex
	events []telemetry.Event
}

func (r *recSink) Event(ev telemetry.Event) {
	r.mu.Lock()
	r.events = append(r.events, ev)
	r.mu.Unlock()
}

func (r *recSink) byType(t string) []telemetry.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []telemetry.Event
	for _, e := range r.events {
		if e.Type == t {
			out = append(out, e)
		}
	}
	return out
}

type fakeRepos struct {
	mu      sync.Mutex
	heads   map[string]string // repoKey → commit
	files   map[string]string // repoKey → setup.json
	lsCalls int
}

func (f *fakeRepos) ResolveBranch(_ context.Context, url, branch string) (string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lsCalls++
	c, ok := f.heads[envs.RepoKey(url)]
	if !ok {
		return "", "", errors.New("no such repo")
	}
	if branch == "" {
		branch = "main"
	}
	if strings.HasPrefix(branch, "local-") {
		return "", "", fmt.Errorf("%w: %q", envs.ErrBranchNotFound, branch)
	}
	return branch, c, nil
}

func (f *fakeRepos) FetchSetupFile(_ context.Context, url, _ string) ([]byte, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, ok := f.files[envs.RepoKey(url)]
	return []byte(body), ok, nil
}

type fakeImages struct{ id string }

func (f fakeImages) ImageID(context.Context, machines.ProviderID, string) (string, error) {
	return f.id, nil
}

type fakeBuilder struct {
	mu     sync.Mutex
	calls  int
	fail   error
	block  chan struct{}
	specs  []machines.EnvironmentSpec
	sizes  []string
	refSeq atomic.Int32
}

func (f *fakeBuilder) RunBuild(ctx context.Context, spec machines.EnvironmentSpec, size machines.Size, _ machines.ProviderID, log func(string)) (string, error) {
	f.mu.Lock()
	f.calls++
	f.specs = append(f.specs, spec)
	f.sizes = append(f.sizes, size.ID)
	fail, block := f.fail, f.block
	f.mu.Unlock()
	log("building " + size.ID)
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	if fail != nil {
		return "", fail
	}
	return fmt.Sprintf("galaxia/prebuild:env-%d", f.refSeq.Add(1)), nil
}

// fakeProvider records snapshot deletions.
type fakeProvider struct {
	machines.Provider
	mu      sync.Mutex
	deleted []string
}

func (f *fakeProvider) ID() machines.ProviderID { return machines.ProviderDocker }
func (f *fakeProvider) DeleteSnapshot(_ context.Context, ref string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, ref)
	return nil
}

func (f *fakeProvider) deletedRefs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.deleted...)
}

type harness struct {
	store   *memStore
	svc     *envs.Service
	machine *fakeMachine
	repos   *fakeRepos
	builder *fakeBuilder
	sink    *recSink
	events  chan protocol.WorkspaceEvent
	prov    *fakeProvider
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{
		store:   newMemStore(),
		machine: newFakeMachine(),
		repos:   &fakeRepos{heads: map[string]string{"github.com/acme/app": "c1", "github.com/acme/api": "a1"}, files: map[string]string{}},
		builder: &fakeBuilder{},
		sink:    &recSink{},
		events:  make(chan protocol.WorkspaceEvent, 100),
		prov:    &fakeProvider{},
	}
	reg := machines.NewRegistry()
	reg.Register(h.prov)
	h.svc = envs.NewService(h.store, envs.Options{
		Providers:       reg,
		DefaultProvider: machines.ProviderDocker, // the fake provider's id (no default since TON-207)
		BaseImage:       "galaxia/machine:latest",
		Exec: machineexec.Func(func(context.Context, machines.Machine) (target.ExecutionTarget, error) {
			return h.machine, nil
		}),
		Repos:         h.repos,
		Images:        fakeImages{id: "sha256:base1"},
		Builder:       h.builder,
		Telemetry:     h.sink,
		Broadcast:     func(ev protocol.WorkspaceEvent) { h.events <- ev },
		ReadinessPoll: time.Millisecond,
	})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		h.svc.Stop(ctx)
	})
	return h
}

func (h *harness) project(t *testing.T, id string, spec machines.EnvironmentSpec) machines.Environment {
	t.Helper()
	h.store.projects[id] = db.ProjectRepoInfo{ProjectID: id, WorkspaceID: "default", Name: id}
	env, err := h.store.CreateEnvironment(context.Background(), machines.Environment{ProjectID: id, WorkspaceID: "default", Name: id, Spec: envs.Normalize(spec)}, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	return env
}
