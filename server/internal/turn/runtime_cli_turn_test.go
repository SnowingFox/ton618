package turn

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/pem"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// laptopThread is a thread without a project on the person's computer m.
func laptopThread(t *testing.T, m target.ExecutionTarget, bundle string) (*checkoutTestStore, *reqRunner, *Coordinator) {
	t.Helper()
	store := newCheckoutTestStore()
	cfg := laptopCfg
	cfg.Status = protocol.TargetStatusOnline
	store.targets["laptop"] = cfg
	store.threads["thr"] = protocol.Thread{ID: "thr", WorkspaceID: "ws", TargetID: "laptop", Title: "t", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle}
	run := &reqRunner{}
	reg := harness.NewRegistry(nil)
	reg.Register(run)
	c := NewCoordinator(store, testNodes{rt: testNodeRuntime{tgt: m}}, reg, nil, nil)
	c.SetCLIBundlePath(bundle)
	return store, run, c
}

func runLaptopTurn(t *testing.T, c *Coordinator, run *reqRunner) harness.TurnRequest {
	t.Helper()
	if _, err := c.StartTurn(context.Background(), "thr", StartTurnInput{Message: "hi"}); err != nil {
		t.Fatal(err)
	}
	if err := c.WaitThreadIdle(context.Background(), "thr"); err != nil {
		t.Fatal(err)
	}
	return run.last(t)
}

func cliNotes(store *checkoutTestStore) []map[string]any {
	store.mu.Lock()
	defer store.mu.Unlock()
	var out []map[string]any
	for _, ev := range store.events {
		if ev.Type == "tool_call_started" && ev.Event.ToolName == protocol.RuntimeCLIToolName {

			out = append(out, ev.Event.Input)
		}
	}
	return out
}

func TestTurnOnAPersonsComputerRunsTheServersTon(t *testing.T) {
	m, _ := newLaptop(t)
	bundle := filepath.Join(t.TempDir(), "cli.js")
	writeBundle(t, bundle, testBundleV1)
	store, run, c := laptopThread(t, m, bundle)

	req := runLaptopTurn(t, c, run)
	copies := filepath.Join(m.home, ".ton618", "agent-cli") + "/"
	if !strings.HasPrefix(req.ExtraEnv["PATH"], copies) {
		t.Fatalf("PATH = %q, want the copy first", req.ExtraEnv["PATH"])
	}
	if notes := cliNotes(store); len(notes) != 0 {
		t.Fatalf("a working CLI needs no note: %v", notes)
	}
	// A side request without a turn (/btw, a title) uses the same copy.
	thr, _ := store.GetThread(context.Background(), "thr")
	if _, _, aux := c.BuildAuxTurnRequest(context.Background(), thr); aux.ExtraEnv["PATH"] != req.ExtraEnv["PATH"] {
		t.Fatalf("side request PATH = %q", aux.ExtraEnv["PATH"])
	}

	// A new server version reaches the next turn.
	writeBundle(t, bundle, testBundleV2)
	next := runLaptopTurn(t, c, run)
	out, err := exec.Command("sh", "-c", "PATH='"+next.ExtraEnv["PATH"]+"' ton").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ton v2" {
		t.Fatalf("ton after the update = %q %v", out, err)
	}
}

func TestTurnSaysOnceWhyThereIsNoCurrentTon(t *testing.T) {
	m, ownTon := newLaptop(t)
	tools, withNode := toolsWithout(t, nil), m.path
	m.path = filepath.Dir(ownTon) + ":" + tools
	bundle := filepath.Join(t.TempDir(), "cli.js")
	writeBundle(t, bundle, testBundleV1)
	store, run, c := laptopThread(t, m, bundle)

	for i := 0; i < 3; i++ {
		runLaptopTurn(t, c, run) // the turn runs anyway
	}
	notes := cliNotes(store)
	if len(notes) != 1 || notes[0]["reason"] != "Node.js 20.19 or later isn't installed on MacBook" || notes[0]["ownCli"] != false {
		t.Fatalf("notes = %v, want the reason once", notes)
	}
	// Fixed, then broken again: that is news.
	m.path = withNode
	runLaptopTurn(t, c, run)
	if n := len(cliNotes(store)); n != 1 {
		t.Fatalf("notes after the fix = %d", n)
	}
	copies, _ := filepath.Glob(filepath.Join(m.home, ".ton618", "agent-cli", "*", ".node"))
	for _, p := range copies {
		_ = os.Remove(p)
	}
	m.path = filepath.Dir(ownTon) + ":" + tools
	runLaptopTurn(t, c, run)
	if n := len(cliNotes(store)); n != 2 {
		t.Fatalf("notes after it broke again = %d, want 2", n)
	}
}

func TestTurnSaysWhenTheServerHasNoCopy(t *testing.T) {
	m, _ := newLaptop(t)
	store, run, c := laptopThread(t, m, filepath.Join(t.TempDir(), "missing.js"))
	if req := runLaptopTurn(t, c, run); req.ExtraEnv["PATH"] != "" {
		t.Fatalf("PATH = %q, want it left alone", req.ExtraEnv["PATH"])
	}
	if notes := cliNotes(store); len(notes) != 1 || notes[0]["ownCli"] != true {
		t.Fatalf("notes = %v", notes)
	}
}

// startShellSSHServer is an SSH host whose commands run with HOME=home.
func startShellSSHServer(t *testing.T, home string) (key []byte, cfg *protocol.SSHTargetConfig) {
	t.Helper()
	newKey := func() ([]byte, ssh.Signer) {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		block, err := ssh.MarshalPrivateKey(priv, "")
		if err != nil {
			t.Fatal(err)
		}
		signer, err := ssh.NewSignerFromKey(priv)
		if err != nil {
			t.Fatal(err)
		}
		return pem.EncodeToMemory(block), signer
	}
	key, _ = newKey()
	_, host := newKey()
	conf := &ssh.ServerConfig{PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) { return nil, nil }}
	conf.AddHostKey(host)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close(); target.CloseSSHConnections() })
	session := func(nc ssh.NewChannel) {
		ch, reqs, err := nc.Accept()
		if err != nil {
			return
		}
		defer ch.Close()
		for req := range reqs {
			if req.Type != "exec" {
				_ = req.Reply(false, nil)
				continue
			}
			_ = req.Reply(true, nil)
			cmd := exec.Command("sh", "-c", string(req.Payload[4:]))
			cmd.Dir, cmd.Env = home, []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
			cmd.Stdin, cmd.Stdout, cmd.Stderr = ch, ch, ch.Stderr()
			status := make([]byte, 4)
			if err := cmd.Run(); err != nil {
				binary.BigEndian.PutUint32(status, 1)
			}
			_, _ = ch.SendRequest("exit-status", false, status)
			return
		}
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				_, chans, reqs, err := ssh.NewServerConn(conn, conf)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for nc := range chans {
					go session(nc)
				}
			}()
		}
	}()
	h, p, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(p)
	return key, &protocol.SSHTargetConfig{Host: h, Port: port, User: "dev", HostKey: target.MarshalHostKey(host.PublicKey())}
}

func TestRuntimeCLIOnAnSSHHost(t *testing.T) {
	m, ownTon := newLaptop(t)
	// The host's login shell puts the person's own ton first. /etc/profile may reset PATH, so it
	// also has to name this machine's Node.js.
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	tools := t.TempDir()
	if err := os.Symlink(nodeBin, filepath.Join(tools, "node")); err != nil {
		t.Fatal(err)
	}
	writeBundle(t, filepath.Join(m.home, ".profile"), "export PATH="+filepath.Dir(ownTon)+":"+tools+":$PATH\n")
	key, cfg := startShellSSHServer(t, m.home)
	host, err := target.NewSSHTarget(cfg, key, m.home, nil)
	if err != nil {
		t.Fatal(err)
	}
	env, installed, cerr := ensureCLI(t, serverWithCLI(t, testBundleV1), host)
	if cerr != nil || !installed {
		t.Fatalf("installed=%v err=%v", installed, cerr)
	}
	vars := map[string]string{}
	env.apply(protocol.HarnessClaudeCode, vars)
	agent, err := host.ExecOnce(context.Background(), target.ExecRequest{Command: "ton", Shell: true, Env: vars})
	if err != nil || strings.TrimSpace(agent.Stdout) != "ton v1" {
		t.Fatalf("the agent's ton = %+v %v", agent, err)
	}
	own, err := host.ExecOnce(context.Background(), target.ExecRequest{Command: "ton", Shell: true})
	if err != nil || strings.TrimSpace(own.Stdout) != "own dev build" {
		t.Fatalf("the person's ton = %+v %v", own, err)
	}
}
