package sandbox_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/agentkey"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// keyDriver is a provider whose sandbox user can't become root. It runs nothing and answers like a sandbox.
type keyDriver struct {
	*fake.Driver
	nodes *nodes
	apart bool
	agent string // what agentFileScript finds: a checksum, "template" or "none"
	key   sandbox.ExecResult

	mu     sync.Mutex
	specs  []sandbox.ExecSpec
	upload []string
	fail   func(what string) error // "probe", "upload", "prepare"
}

func (d *keyDriver) failed(what string) error {
	if d.fail == nil {
		return nil
	}
	return d.fail(what)
}

func (d *keyDriver) Capabilities() sandbox.Capabilities {
	c := d.Driver.Capabilities()
	c.Isolation, c.RootApart = sandbox.IsolationGVisor, d.apart
	return c
}
func (d *keyDriver) WriteFile(_ context.Context, _ sandbox.CallMeta, _ sandbox.Conn, path string, data []byte, user string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.failed("upload"); err != nil {
		return err
	}
	d.upload = append(d.upload, path+" "+user+" "+string(data))
	return nil
}
func (d *keyDriver) Exec(_ context.Context, _ sandbox.CallMeta, _ sandbox.Conn, spec sandbox.ExecSpec) (sandbox.ExecResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.specs = append(d.specs, spec)
	switch all := strings.Join(spec.Cmd, " "); {
	case spec.Background:
		d.nodes.set(spec.Env["TON618_NODE_ID"], true)
	case strings.Contains(all, agentkey.Command):
		return d.key, nil
	case strings.Contains(all, "sha256sum < "):
		return sandbox.ExecResult{Stdout: "x86_64\n" + d.agent + "\n"}, d.failed("probe")
	case strings.Contains(all, "credential.helper"):
		return sandbox.ExecResult{}, d.failed("prepare")
	}
	return sandbox.ExecResult{}, nil
}

type acceptedTokens struct {
	agentTokens
	accepted []string
	issued   int
}

func (k *acceptedTokens) AcceptSandboxNodeToken(_ context.Context, _, node, box string, _ int64, ttl time.Duration, tok string) error {
	if node != sandbox.NodeIDFor(box) || ttl <= 0 {
		return errors.New("for another sandbox")
	}
	k.accepted = append(k.accepted, tok)
	return nil
}
func (k *acceptedTokens) IssueSandboxNodeToken(ctx context.Context, ws, node, box string, n int64, ttl time.Duration) (string, error) {
	k.issued++
	return k.agentTokens.IssueSandboxNodeToken(ctx, ws, node, box, n, ttl)
}

func TestAgentGetsItsKey(t *testing.T) {
	token := agentkey.Prefix + strings.Repeat("k", agentkey.RandomLen)
	answer := func(tok, file, program string) sandbox.ExecResult {
		return sandbox.ExecResult{Stdout: fmt.Sprintf(`{"token":%q,"file":%q,"program":%q}`+"\n", tok, file, program)}
	}
	good := answer(token, "/run/ton618-key-1/key", "/opt/ton618/bin/ton618-daemon")
	build := []byte("the build of this server")
	sum := fmt.Sprintf("%x", sha256.Sum256(build))
	for name, tc := range map[string]struct {
		apart, pinned bool
		agent         string
		key           sandbox.ExecResult
		byKey, inEnv  bool // how the agent gets its token; neither: the start fails
		uploads       bool
	}{
		"the new way":                          {true, true, sum, good, true, false, false},
		"no agent yet":                         {true, true, "none", good, true, false, true},
		"an earlier build":                     {true, true, "0123", good, true, false, true},
		"an earlier build, and none is pinned": {true, false, "0123", good, true, false, false},
		"the agent of the template":            {true, true, "template", good, true, false, false},
		"an agent that knows no keys":          {true, true, "template", sandbox.ExecResult{ExitCode: 2, Stderr: "unknown command"}, false, true, false},
		"the user can become root":             {false, true, sum, good, false, true, false},
		"the key can't be made":                {true, true, sum, sandbox.ExecResult{ExitCode: 1, Stderr: "no space"}, false, false, false},
		"an answer that is none":               {true, true, sum, sandbox.ExecResult{Stdout: "hello"}, false, false, false},
		"a token that is none":                 {true, true, sum, answer("ton_nt_short", "/run/k/key", "/opt/x"), false, false, false},
		"a program without a path":             {true, true, sum, answer(token, "/run/k/key", "ton618-daemon"), false, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, func(c *sandbox.Config) { longLived(c) }, "one")
			up, tok := &nodes{}, &acceptedTokens{}
			var d *keyDriver
			for _, f := range e.drivers {
				d = &keyDriver{Driver: f, nodes: up, apart: tc.apart, agent: tc.agent, key: tc.key}
			}
			svc := sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Scope: e.svc.Scope(), Tokens: tok, Nodes: up, ServerWSURL: "ws://test/ws/nodes",
				AgentBinary: func(string) ([]byte, error) { return build, nil }, AgentPinned: tc.pinned,
				Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
					if e.drivers[r.ID] == nil {
						return nil, errors.New("another test")
					}
					return d, nil
				}}})
			if err := svc.LoadServices(t.Context()); err != nil {
				t.Fatal(err)
			}
			_, err := svc.Ensure(t.Context(), sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: e.thread.ID})
			if (err == nil) != (tc.byKey || tc.inEnv) {
				t.Fatalf("the start gave %v", err)
			}
			if err != nil && strings.Contains(err.Error(), token) {
				t.Error("the error holds the token")
			}
			if (len(d.upload) > 0) != tc.uploads || (tc.uploads && d.upload[0] != "/opt/ton618/bin/ton618-daemon root "+string(build)) {
				t.Errorf("uploads %q", d.upload)
			}
			started := false
			for _, s := range d.specs {
				if strings.Contains(fmt.Sprint(s.Cmd, s.Env), token) {
					t.Errorf("a command holds the token: %v", s.Cmd)
				}
				if !s.Background {
					continue
				}
				started = true
				byKey := slices.Equal(s.Cmd, []string{"/opt/ton618/bin/ton618-daemon", "sandbox", "--key", "/run/ton618-key-1/key", "--user", "1000"}) && s.User == "root" && s.UserEnv
				if byKey != tc.byKey || (s.Env["TON618_NODE_TOKEN"] != "") != tc.inEnv || (tc.inEnv && s.User != "") {
					t.Errorf("started %v as %q, token in the environment %v", s.Cmd, s.User, s.Env["TON618_NODE_TOKEN"] != "")
				}
			}
			if started != (tc.byKey || tc.inEnv) || slices.Equal(tok.accepted, []string{token}) != tc.byKey || (tok.issued == 1) != tc.inEnv {
				t.Errorf("started %v, accepted %d, issued %d", started, len(tok.accepted), tok.issued)
			}
		})
	}
}

type versionNodes struct {
	nodes
	is map[string]string
}

func (n *versionNodes) AgentVersion(id string) string {
	if !n.Connected(id) {
		return ""
	}
	return n.is[id]
}

// Drop: the agent is alive and comes back by itself.
func (n *versionNodes) Drop(id, reason string) {
	was := n.Connected(id)
	n.nodes.Drop(id, reason)
	if was {
		time.AfterFunc(100*time.Millisecond, func() { n.nodes.set(id, true) })
	}
}

// An agent of an earlier build is exchanged when its sandbox wakes, never while somebody works there.
func TestOldAgentIsExchangedAtAWake(t *testing.T) {
	e := newEnv(t, func(c *sandbox.Config) { longLived(c) }, "one")
	up, tok, wants := &versionNodes{is: map[string]string{}}, &acceptedTokens{}, "v1"
	var d *keyDriver
	for _, f := range e.drivers {
		d = &keyDriver{Driver: f, nodes: &up.nodes, apart: true, agent: "none",
			key: sandbox.ExecResult{Stdout: fmt.Sprintf(`{"token":%q,"file":"/run/k/key","program":"/opt/x"}`, agentkey.Prefix+strings.Repeat("k", agentkey.RandomLen))}}
	}
	svc := sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Scope: e.svc.Scope(), Tokens: tok, Nodes: up, ServerWSURL: "ws://test/ws/nodes",
		AgentBinary: func(string) ([]byte, error) { return []byte(wants), nil }, AgentPinned: true, AgentVersion: func() string { return wants },
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if e.drivers[r.ID] == nil {
				return nil, errors.New("another test")
			}
			return d, nil
		}}})
	if err := svc.LoadServices(t.Context()); err != nil {
		t.Fatal(err)
	}
	starts := func() (n int) {
		for _, s := range d.specs {
			if s.Background {
				n++
			}
		}
		return n
	}
	turn := func(want int, when string) *sandbox.Started {
		t.Helper()
		st, err := svc.Ensure(t.Context(), sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: e.thread.ID})
		if err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if starts() != want {
			t.Fatalf("%s: %d starts, want %d", when, starts(), want)
		}
		return st
	}
	st := turn(1, "the first turn")
	up.is[st.NodeID] = "v1"
	sleep := func() {
		t.Helper()
		if _, err := svc.Pause(t.Context(), st.Row.ID, sandbox.Actor{Kind: "user"}, "user"); err != nil {
			t.Fatal(err)
		}
	}
	sleep()
	turn(1, "a wake with the same build")
	wants = "v2"
	turn(1, "a new build, and the sandbox runs")
	sleep()
	turn(2, "a wake with a new build")
	up.is[st.NodeID] = "v2"
	sleep()
	turn(2, "the wake after that")
	wants = "v3"
	sleep()
	turn(3, "one more build")
	sleep()
	turn(3, "the agent stayed what it was: it is not tried again")
}

// An exchange that did not get through is tried again at the next wake, and only until it did.
func TestExchangeIsTriedAgain(t *testing.T) {
	for _, what := range []string{"read", "probe", "upload", "prepare"} {
		t.Run(what, func(t *testing.T) {
			e := newEnv(t, func(c *sandbox.Config) { longLived(c) }, "one")
			up, wants, broken := &versionNodes{is: map[string]string{}}, "v1", ""
			var d *keyDriver
			for _, f := range e.drivers {
				d = &keyDriver{Driver: f, nodes: &up.nodes, apart: true, agent: "0123", key: sandbox.ExecResult{ExitCode: 2}}
			}
			d.fail = func(w string) error {
				if w == broken {
					return errors.New("not now")
				}
				return nil
			}
			svc := sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Scope: e.svc.Scope(), Tokens: &acceptedTokens{}, Nodes: up, ServerWSURL: "ws://test/ws/nodes",
				AgentBinary: func(string) ([]byte, error) { return []byte(wants), d.fail("read") }, AgentPinned: true, AgentVersion: func() string { return wants },
				Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
					if e.drivers[r.ID] == nil {
						return nil, errors.New("another test")
					}
					return d, nil
				}}})
			if err := svc.LoadServices(t.Context()); err != nil {
				t.Fatal(err)
			}
			var id string
			wake := func() (uploads int, err error) {
				if r, err := e.store.GetCloudSandbox(t.Context(), id); err == nil && r.State == protocol.CloudSandboxRunning { // a failed wake pauses it itself
					if _, err := svc.Pause(t.Context(), id, sandbox.Actor{Kind: "user"}, "user"); err != nil {
						t.Fatal(err)
					}
				}
				before := len(d.upload)
				st, err := svc.Ensure(t.Context(), sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: e.thread.ID})
				if err == nil {
					id = st.Row.ID
				}
				return len(d.upload) - before, err
			}
			if _, err := wake(); err != nil {
				t.Fatal(err)
			}
			if err := svc.Use(t.Context(), id); err != nil { // an unused one is deleted when its wake fails
				t.Fatal(err)
			}
			up.is[sandbox.NodeIDFor(id)] = "v1"
			wants, broken = "v2", what
			_, err := wake()
			if (err != nil) != (what == "prepare") {
				t.Fatalf("the wake that went wrong: %v", err)
			}
			broken = ""
			if n, err := wake(); err != nil || n != 1 {
				t.Errorf("the next wake: %d uploads, %v; want one", n, err)
			}
			if n, err := wake(); err != nil || n != 0 {
				t.Errorf("the wake after that: %d uploads, %v; want none", n, err)
			}
		})
	}
}
