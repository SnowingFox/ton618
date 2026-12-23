//go:build unix

package node

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func waitForPTYOutput(t *testing.T, sess PTYSession, needle string, timeout time.Duration) (string, *PTYEvent) {
	t.Helper()
	var buf strings.Builder
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case ev, ok := <-sess.Events():
			if !ok {
				if needle != "" && !strings.Contains(buf.String(), needle) {
					t.Fatalf("pty closed before %q; output=%q err=%v", needle, buf.String(), sess.Err())
				}
				return buf.String(), nil
			}
			if len(ev.Data) > 0 {
				buf.Write(ev.Data)
				if needle != "" && strings.Contains(buf.String(), needle) {
					return buf.String(), nil
				}
			}
			if ev.Exited {
				if needle != "" && !strings.Contains(buf.String(), needle) {
					t.Fatalf("pty exited (%+v) before %q; output=%q", ev, needle, buf.String())
				}
				cp := ev
				return buf.String(), &cp
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for %q; output=%q", needle, buf.String())
		}
	}
}

func startTestDaemonOnHub(t *testing.T, cfg DaemonConfig) (*NodeHub, *DaemonClient, *RemoteDaemonNode) {
	t.Helper()
	connected := make(chan protocol.NodeInfo, 4)
	hub := NewNodeHub("ws-test", func(info protocol.NodeInfo) {
		if info.Status == protocol.NodeStatusOnline {
			select {
			case connected <- info:
			default:
			}
		}
	})
	r := chi.NewRouter()
	hub.Mount(r)
	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)

	cfg.ServerWSURL = "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/nodes"
	if cfg.NodeID == "" {
		cfg.NodeID = "dev-pty-1"
	}
	if cfg.WorkspaceID == "" {
		cfg.WorkspaceID = "ws-test"
	}
	if cfg.Logger == nil {
		cfg.Logger = log.New(io.Discard, "", 0)
	}
	client := NewDaemonClient(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = client.RunOnce(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	})

	select {
	case info := <-connected:
		rt, ok := hub.GetNode(info.ID)
		if !ok {
			t.Fatalf("node %s missing from hub after connect", info.ID)
		}
		return hub, client, rt.(*RemoteDaemonNode)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for daemon registration")
		return nil, nil, nil
	}
}

func waitForPIDGone(t *testing.T, pid uint32, timeout time.Duration) {
	t.Helper()
	if pid == 0 {
		return
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		err := syscall.Kill(int(pid), 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("process pid %d still alive after %s", pid, timeout)
}

func TestRemoteDaemonPTYRoundTripResizeSanitizeAndNoKeystrokeLog(t *testing.T) {
	// Ensure server private vars do not leak into the spawned PTY.
	t.Setenv("TON618_NODE_TOKEN", "ton_nt_super_secret_should_not_leak")
	t.Setenv("DATABASE_URL", "postgres://secret@127.0.0.1/live")

	workDir := t.TempDir()
	// Resolve symlinks (macOS /var -> /private/var) so pwd comparison matches.
	realWorkDir, err := filepath.EvalSymlinks(workDir)
	if err != nil {
		realWorkDir = workDir
	}

	var logBuf bytes.Buffer
	_, client, remote := startTestDaemonOnHub(t, DaemonConfig{
		Logger: log.New(&logBuf, "", 0),
	})

	if !remote.SupportsPTY() {
		t.Fatalf("expected daemon to advertise pty capability, got %v", remote.Info().Capabilities)
	}

	ctx := context.Background()
	sess, err := remote.StartPTY(ctx, PTYSpec{
		Cwd:  workDir,
		Cols: 80,
		Rows: 24,
		Env: map[string]string{
			"TERM":       "xterm-256color",
			"LD_PRELOAD": "/tmp/evil.so",
			"BASH_ENV":   "/tmp/evil.sh",
			"PATH":       "/tmp/evil-path",
		},
	})
	if err != nil {
		t.Fatalf("StartPTY: %v", err)
	}
	defer sess.Close()

	if sess.PID() == 0 {
		t.Fatal("expected non-zero PTY PID")
	}
	if client.ActiveWork() < 1 {
		t.Fatalf("expected ActiveWork >= 1 while PTY is open, got %d", client.ActiveWork())
	}

	// Verify cwd, sanitized env, and non-logged secret keystrokes.
	const secretInput = "KEYSTROKE_SECRET_99182736"
	cmd := fmt.Sprintf("echo CWD=$(pwd -P) TOK=\"${TON618_NODE_TOKEN:-NONE}\" DB=\"${DATABASE_URL:-NONE}\" LDP=\"${LD_PRELOAD:-NONE}\" TERM=\"$TERM\" && echo \"DONE_\"\"%s\"\n", secretInput)
	if err := sess.Write(ctx, []byte(cmd)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	out, _ := waitForPTYOutput(t, sess, "DONE_"+secretInput, 8*time.Second)
	if !strings.Contains(out, "CWD="+realWorkDir) {
		t.Fatalf("expected cwd %q in output, got %q", realWorkDir, out)
	}
	if !strings.Contains(out, "TOK=NONE") || !strings.Contains(out, "DB=NONE") || !strings.Contains(out, "LDP=NONE") {
		t.Fatalf("expected private/disallowed env stripped, got %q", out)
	}
	if !strings.Contains(out, "TERM=xterm-256color") {
		t.Fatalf("expected TERM=xterm-256color, got %q", out)
	}

	// Resize PTY and confirm kernel winsize updated via stty size.
	if err := sess.Resize(ctx, 117, 39); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if err := sess.Write(ctx, []byte("stty size && exit 42\n")); err != nil {
		t.Fatalf("Write resize check: %v", err)
	}
	out2, exitEv := waitForPTYOutput(t, sess, "", 8*time.Second)
	if !strings.Contains(out2, "39 117") {
		t.Fatalf("expected stty size '39 117', got %q", out2)
	}
	if exitEv == nil || !exitEv.Exited || exitEv.ExitCode != 42 {
		t.Fatalf("expected exit code 42, got %+v", exitEv)
	}

	waitForPIDGone(t, sess.PID(), 3*time.Second)

	// Daemon logs must NEVER contain user keystrokes or output.
	if strings.Contains(logBuf.String(), secretInput) {
		t.Fatalf("daemon logs leaked keystroke secret! logs=%q", logBuf.String())
	}

	// ActiveWork drops back to 0 after exit.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && client.ActiveWork() != 0 {
		time.Sleep(20 * time.Millisecond)
	}
	if client.ActiveWork() != 0 {
		t.Fatalf("expected ActiveWork == 0 after PTY exit, got %d", client.ActiveWork())
	}
}

func TestRemoteDaemonLegacyNoPTYCapability(t *testing.T) {
	_, _, remote := startTestDaemonOnHub(t, DaemonConfig{
		Capabilities: []string{"local", "ssh", "docker", "magpie", "worktrees"},
	})
	if remote.SupportsPTY() {
		t.Fatal("legacy daemon without 'pty' capability should report SupportsPTY() == false")
	}
	if _, err := remote.StartPTY(context.Background(), PTYSpec{}); !errors.Is(err, ErrPTYUnsupported) {
		t.Fatalf("expected ErrPTYUnsupported, got %v", err)
	}
}

func TestRemoteDaemonPTYSessionCapAndIdleTimeout(t *testing.T) {
	_, _, remote := startTestDaemonOnHub(t, DaemonConfig{
		MaxPTYSessions: 2,
		PTYIdleTimeout: 350 * time.Millisecond,
	})
	ctx := context.Background()
	s1, err := remote.StartPTY(ctx, PTYSpec{Cwd: t.TempDir()})
	if err != nil {
		t.Fatalf("StartPTY 1: %v", err)
	}
	defer s1.Close()

	s2, err := remote.StartPTY(ctx, PTYSpec{Cwd: t.TempDir()})
	if err != nil {
		t.Fatalf("StartPTY 2: %v", err)
	}
	defer s2.Close()

	// 3rd concurrent PTY exceeds daemon cap.
	if s3, err := remote.StartPTY(ctx, PTYSpec{Cwd: t.TempDir()}); err == nil {
		_ = s3.Close()
		t.Fatal("expected 3rd PTY to fail with daemon session cap")
	} else if !strings.Contains(err.Error(), ErrPTYSessionCap.Error()) {
		t.Fatalf("expected session cap error, got %v", err)
	}

	// Keep s1 alive past 350ms by sending activity while letting s2 time out.
	doneKeep := make(chan struct{})
	go func() {
		defer close(doneKeep)
		ticker := time.NewTicker(120 * time.Millisecond)
		defer ticker.Stop()
		for i := 0; i < 4; i++ {
			<-ticker.C
			_ = s1.Resize(ctx, uint16(80+i), 24)
		}
	}()

	_, exit2 := waitForPTYOutput(t, s2, "", 3*time.Second)
	if exit2 == nil || exit2.Status != "idle_timeout" {
		t.Fatalf("expected s2 idle_timeout exit, got %+v (err=%v)", exit2, s2.Err())
	}
	waitForPIDGone(t, s2.PID(), 3*time.Second)

	<-doneKeep
	// s1 should still be alive right after activity kept it warm.
	if err := s1.Write(ctx, []byte("echo STILL_ALIVE\n")); err != nil {
		t.Fatalf("s1 Write after keepalive: %v", err)
	}
	waitForPTYOutput(t, s1, "STILL_ALIVE", 3*time.Second)
	_ = s1.Close()
	waitForPIDGone(t, s1.PID(), 3*time.Second)
}

func TestForegroundGroup(t *testing.T) {
	for stat, want := range map[string]int32{
		"22 (bash) S 21 22 22 34816 26 0 0 0":    26, // as a gVisor sandbox writes it
		"22 (a) b (c) S 21 22 22 34816 26 0 0 0": 26,
		"22 (bash) S 21 22 22 0 -1 0 0 0":        -1, // no terminal
		"22 (bash) S 21 22":                      0, "22 (bash)": 0, "": 0, "no such": 0,
	} {
		if got := foregroundGroup(stat); got != want {
			t.Errorf("%q: %d, want %d", stat, got, want)
		}
	}
}

// The idle timeout of a sandbox's terminal waits for the program in front of the shell, and not for one in the background.
// Programs inherit an ignored SIGHUP, for example from nohup. The end of the shell is reported all the same.
func TestIdleTimeoutWaitsForAProgram(t *testing.T) {
	t.Run("hang-up as usual", func(t *testing.T) {
		signal.Reset(syscall.SIGHUP)
		idleTimeoutCases(t)
	})
	t.Run("hang-up ignored", func(t *testing.T) {
		signal.Ignore(syscall.SIGHUP)
		defer signal.Reset(syscall.SIGHUP)
		idleTimeoutCases(t)
	})
}

// The same for a shell without a daemon in between: Close comes back, and the shell and our end of its terminal are gone.
func TestCloseWithAProgramThatStays(t *testing.T) {
	signal.Ignore(syscall.SIGHUP)
	defer signal.Reset(syscall.SIGHUP)
	s, err := StartLocalPTY(t.Context(), PTYSpec{Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Write(t.Context(), []byte("sleep 15 &\necho RE''ADY\n")); err != nil {
		t.Fatal(err)
	}
	waitForPTYOutput(t, s, "READY", 5*time.Second)
	if err := s.Resize(t.Context(), 100, 30); err != nil {
		t.Fatal(err)
	}
	closed := make(chan struct{})
	go func() { defer close(closed); _ = s.Close() }()
	select {
	case <-closed:
	case <-time.After(6 * time.Second):
		t.Fatal("Close waits for the program")
	}
	waitForPIDGone(t, s.PID(), 3*time.Second)
	for open := true; open; {
		select {
		case _, open = <-s.Events():
		case <-time.After(3 * time.Second):
			t.Fatal("the events don't end")
		}
	}
}

func idleTimeoutCases(t *testing.T) {
	const idle = 1200 * time.Millisecond
	_, _, remote := startTestDaemonOnHub(t, DaemonConfig{PTYIdleTimeout: idle})
	for name, tc := range map[string]struct {
		keep    bool
		command string
		atLeast time.Duration
	}{
		"a program in front":       {true, "sleep 3\n", 3 * time.Second},
		"one in the background":    {true, "sleep 30 &\n", 0},
		"one that ignores the end": {true, "(trap '' HUP; exec sleep 15) &\n", 0},
		"a computer's own shell":   {false, "sleep 30\n", 0},
		"nothing runs in a shell":  {true, "true\n", 0},
	} {
		t.Run(name, func(t *testing.T) {
			s, err := remote.StartPTY(t.Context(), PTYSpec{Cwd: t.TempDir(), KeepWhileRunning: tc.keep})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if err := s.Write(t.Context(), []byte("echo RE''ADY\n")); err != nil { // a login shell can take longer to start than idle
				t.Fatal(err)
			}
			waitForPTYOutput(t, s, "READY", 5*time.Second)
			begun := time.Now()
			if err := s.Write(t.Context(), []byte(tc.command)); err != nil {
				t.Fatal(err)
			}
			_, exit := waitForPTYOutput(t, s, "", 10*time.Second)
			took := time.Since(begun)
			if exit == nil || exit.Status != "idle_timeout" {
				t.Fatalf("ended with %+v", exit)
			}
			if took < tc.atLeast || (tc.atLeast == 0 && took > 3*time.Second) {
				t.Errorf("closed after %v", took)
			}
		})
	}
}

func TestRemoteDaemonDisconnectKillsActivePTY(t *testing.T) {
	origGrace := localPTYKillGrace
	localPTYKillGrace = 100 * time.Millisecond
	t.Cleanup(func() { localPTYKillGrace = origGrace })

	_, _, remote := startTestDaemonOnHub(t, DaemonConfig{})
	sess, err := remote.StartPTY(context.Background(), PTYSpec{Cwd: t.TempDir()})
	if err != nil {
		t.Fatalf("StartPTY: %v", err)
	}
	pid := sess.PID()
	if pid == 0 {
		t.Fatal("expected non-zero PID")
	}

	// Drop the daemon connection; the daemon must terminate the shell process immediately.
	_ = remote.Close()
	waitForPIDGone(t, pid, 3*time.Second)

	// Server-side PTY events channel must also close promptly with an error.
	select {
	case _, ok := <-sess.Events():
		if ok {
			// Drain any buffered output until close.
			for range sess.Events() {
			}
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for remotePTY Events channel to close after disconnect")
	}
	if sess.Err() == nil {
		t.Fatal("expected disconnect error on remotePTY")
	}
}

func TestEmbeddedLocalNodePTY(t *testing.T) {
	home := t.TempDir()
	workDir := filepath.Join(home, "proj")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	realWorkDir, err := filepath.EvalSymlinks(workDir)
	if err != nil {
		realWorkDir = workDir
	}

	emb := NewEmbeddedLocalNode("local-node", "ws-1", t.TempDir(), t.TempDir())
	emb.SetHomeDirOverride(home)
	if !emb.SupportsPTY() || !HasCapability(emb.Info(), CapabilityPTY) {
		t.Fatalf("expected EmbeddedLocalNode to support pty, caps=%v", emb.Info().Capabilities)
	}

	sess, err := emb.StartPTY(context.Background(), PTYSpec{Cwd: "~/proj", Cols: 90, Rows: 30})
	if err != nil {
		t.Fatalf("StartPTY: %v", err)
	}
	defer sess.Close()

	if err := sess.Write(context.Background(), []byte("pwd -P && exit 0\n")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	out, ev := waitForPTYOutput(t, sess, "", 5*time.Second)
	if !strings.Contains(out, realWorkDir) {
		t.Fatalf("expected %q in output, got %q", realWorkDir, out)
	}
	if ev == nil || ev.ExitCode != 0 {
		t.Fatalf("expected exit 0, got %+v", ev)
	}
	waitForPIDGone(t, sess.PID(), 3*time.Second)
}

func TestEmbeddedLocalNodePTYSessionCapAndCleanup(t *testing.T) {
	home := t.TempDir()
	emb := NewEmbeddedLocalNode("local-node", "ws-1", t.TempDir(), t.TempDir())
	emb.SetHomeDirOverride(home)

	ctx := context.Background()
	sessions := make([]PTYSession, 0, MaxDaemonPTYSessions)
	t.Cleanup(func() {
		for _, s := range sessions {
			_ = s.Close()
		}
	})

	for i := 0; i < MaxDaemonPTYSessions; i++ {
		sess, err := emb.StartPTY(ctx, PTYSpec{Cwd: home})
		if err != nil {
			t.Fatalf("StartPTY %d/%d: %v", i+1, MaxDaemonPTYSessions, err)
		}
		sessions = append(sessions, sess)
	}

	// Opening one more past MaxDaemonPTYSessions MUST fail with ErrPTYSessionCap.
	if extra, err := emb.StartPTY(ctx, PTYSpec{Cwd: home}); err == nil {
		_ = extra.Close()
		t.Fatalf("expected %dth embedded PTY to fail with ErrPTYSessionCap", MaxDaemonPTYSessions+1)
	} else if !errors.Is(err, ErrPTYSessionCap) {
		t.Fatalf("expected ErrPTYSessionCap, got %v", err)
	}

	// Closing one session frees a slot immediately and kills its process.
	closedPID := sessions[0].PID()
	_ = sessions[0].Close()
	waitForPIDGone(t, closedPID, 3*time.Second)

	replacement, err := emb.StartPTY(ctx, PTYSpec{Cwd: home})
	if err != nil {
		t.Fatalf("StartPTY after closing one slot: %v", err)
	}
	sessions[0] = replacement
}

func TestEmbeddedLocalNodePTYClosedOnBeginDrain(t *testing.T) {
	origGrace := localPTYKillGrace
	localPTYKillGrace = 100 * time.Millisecond
	t.Cleanup(func() { localPTYKillGrace = origGrace })

	home := t.TempDir()
	hub := NewNodeHub("ws-1", nil)
	emb := NewEmbeddedLocalNode("local-node", "ws-1", t.TempDir(), t.TempDir())
	emb.SetHomeDirOverride(home)
	hub.RegisterEmbedded(emb)

	sess, err := emb.StartPTY(context.Background(), PTYSpec{Cwd: home})
	if err != nil {
		t.Fatalf("StartPTY: %v", err)
	}
	pid := sess.PID()
	if pid == 0 {
		t.Fatal("expected non-zero PID")
	}

	// BeginDrain (hot-reload handoff) MUST close embedded local PTYs promptly so no orphan shell survives.
	hub.BeginDrain()
	waitForPIDGone(t, pid, 2*time.Second)
}

func TestResolveLocalShellPrefersZshWhenShellUnset(t *testing.T) {
	t.Setenv("SHELL", "")
	shellPath, args := resolveLocalShell()
	hasZsh := false
	for _, p := range []string{"/bin/zsh", "/usr/bin/zsh"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			hasZsh = true
			break
		}
	}
	if hasZsh {
		if filepath.Base(shellPath) != "zsh" {
			t.Fatalf("expected zsh when installed and SHELL unset, got %q", shellPath)
		}
		if len(args) != 1 || args[0] != "-l" {
			t.Fatalf("expected login flag [-l] for zsh, got %v", args)
		}
	}
}
