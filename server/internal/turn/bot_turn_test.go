package turn_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// shellTarget runs ExecOnce scripts with sh under a temp $HOME, like a local target would.
type shellTarget struct {
	stubTarget
	home string
}

func (s *shellTarget) ExecOnce(ctx context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	if !req.Shell {
		return &target.ExecResult{}, nil
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", req.Command)
	cmd.Dir = s.home
	cmd.Env = append(os.Environ(), "HOME="+s.home)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if len(req.Stdin) > 0 {
		cmd.Stdin = bytes.NewReader(req.Stdin)
	}
	err := cmd.Run()
	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else if err != nil {
		return nil, err
	}
	return &target.ExecResult{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: code}, nil
}

func TestCoordinatorBotHomePreambleAndChangedPrefix(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	store := newMemStore()
	// An existing captain from before bots: no home yet, an old cwd its session is tied to.
	store.threads["cap-1"] = protocol.Thread{
		ID:                 "cap-1",
		WorkspaceID:        "default",
		TargetID:           "local-target",
		Cwd:                "/work/repo",
		Title:              "Ops",
		Harness:            protocol.HarnessClaudeCode,
		Effort:             protocol.EffortHigh,
		Status:             protocol.ThreadStatusIdle,
		IsCaptain:          true,
		CaptainDescription: "Watches deploys",
		HarnessSessionID:   "sess-1",
	}

	var reqs []harness.TurnRequest
	// onTurn runs inside the harness turn, like the bot editing its own files.
	var onTurn func()
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
			reqs = append(reqs, req)
			if onTurn != nil {
				onTurn()
			}
			return &harness.TurnOutcome{FinalText: "ok", SessionID: "sess-1"}, nil
		},
	})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &shellTarget{home: home}}}, reg, nil, nil)
	coord.SetCaptainConfig("http://127.0.0.1:8618", nil)

	run := func(msg string) harness.TurnRequest {
		t.Helper()
		if _, err := coord.StartTurn(ctx, "cap-1", turn.StartTurnInput{Message: msg}); err != nil {
			t.Fatalf("StartTurn: %v", err)
		}
		if err := coord.WaitThreadIdle(ctx, "cap-1"); err != nil {
			t.Fatalf("WaitThreadIdle: %v", err)
		}
		return reqs[len(reqs)-1]
	}

	first := run("hello")
	wantHome := filepath.Join(home, ".ton618", "bots", "ops-cap1")
	thread, _ := store.GetThread(ctx, "cap-1")
	if thread.BotHome != wantHome {
		t.Fatalf("bot_home = %q, want %q", thread.BotHome, wantHome)
	}
	if thread.Cwd != "/work/repo" || first.Cwd != "/work/repo" {
		t.Fatalf("existing captains keep their cwd: thread=%q turn=%q", thread.Cwd, first.Cwd)
	}
	soul, err := os.ReadFile(filepath.Join(wantHome, "SOUL.md"))
	if err != nil || string(soul) != "# Ops\n\nWatches deploys\n" {
		t.Fatalf("SOUL.md seeded from the description: %q err=%v", soul, err)
	}
	if !strings.HasPrefix(first.SystemInstructions, "You are Ops, a bot in ton618 (id `cap-1`). Your home is "+wantHome+".") ||
		!strings.Contains(first.SystemInstructions, "## SOUL.md\n\n# Ops\n\nWatches deploys") {
		t.Fatalf("bot preamble missing:\n%s", first.SystemInstructions)
	}
	if first.ExtraEnv["TON618_BOT_ID"] != "cap-1" {
		t.Fatalf("TON618_BOT_ID missing: %+v", first.ExtraEnv)
	}
	if first.Prompt != "hello" {
		t.Fatalf("first turn in this process gets no prefix, got %q", first.Prompt)
	}

	// The bot adds a memory line itself during its turn: not echoed back on the next one.
	onTurn = func() {
		_ = os.WriteFile(filepath.Join(wantHome, "MEMORY.md"), []byte("# Memory\n\n- 2026-12-10 own fact\n"), 0o644)
	}
	run("remember something")
	onTurn = nil
	if third := run("next"); third.Prompt != "next" {
		t.Fatalf("the bot's own edit must not come back as a prefix, got %q", third.Prompt)
	}

	// The owner rewrites SOUL.md between turns: the resumed session hears about it.
	_ = os.WriteFile(filepath.Join(wantHome, "SOUL.md"), []byte("# Ops\n\nNow also triages flaky tests.\n"), 0o644)
	coord.NoteBotFilesEdited("cap-1")
	fourth := run("status?")
	if !strings.HasPrefix(fourth.Prompt, turn.BotFilesChangedMarker+" Your SOUL.md changed") ||
		!strings.Contains(fourth.Prompt, "Now also triages flaky tests.") ||
		strings.Contains(fourth.Prompt, "## MEMORY.md") ||
		!strings.HasSuffix(fourth.Prompt, "status?") {
		t.Fatalf("changed prefix: %q", fourth.Prompt)
	}
	if fifth := run("again"); fifth.Prompt != "again" {
		t.Fatalf("a change is announced once, got %q", fifth.Prompt)
	}
}

func TestCoordinatorBotTurnSurvivesUnreachableHome(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	store.threads["cap-2"] = protocol.Thread{
		ID: "cap-2", WorkspaceID: "default", TargetID: "local-target", Cwd: "/tmp", Title: "Scout",
		Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, IsCaptain: true,
	}
	var got harness.TurnRequest
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		got = req
		return &harness.TurnOutcome{FinalText: "ok"}, nil
	}})
	// stubTarget's ExecOnce returns empty output: Ensure fails to parse it.
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	if _, err := coord.StartTurn(ctx, "cap-2", turn.StartTurnInput{Message: "hi"}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	if err := coord.WaitThreadIdle(ctx, "cap-2"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.SystemInstructions, "Your home folder could not be prepared this turn.") || got.Prompt != "hi" {
		t.Fatalf("turn should still run with a note: %q / %q", got.SystemInstructions, got.Prompt)
	}
}
