package turn_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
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

// prepareBotTurn fills "Your setup" from the bot's project and target, and crew of a bot that
// opens draft PRs are told to.
func TestCoordinatorBotSetupAndCrewDraftNote(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	draft := true
	store.projects["p-skills"] = protocol.Project{ID: "p-skills", Name: "skills", TargetID: "local-target", Cwd: "/work/skills", DefaultBranch: "main"}
	store.threads["bot-s"] = protocol.Thread{
		ID: "bot-s", WorkspaceID: "default", ProjectID: "p-skills", TargetID: "local-target", Cwd: "/tmp", Title: "Skills",
		Harness: protocol.HarnessClaudeCode, ModelKey: "claude-opus-5-5", Status: protocol.ThreadStatusIdle, IsCaptain: true,
		BotConfig: &protocol.BotConfig{MaxConcurrentCrew: 2, PRDefaultDraft: &draft},
	}
	store.threads["crew-s"] = protocol.Thread{
		ID: "crew-s", WorkspaceID: "default", ProjectID: "p-skills", TargetID: "local-target", Title: "Piece", TitleSource: "user",
		Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CaptainID: "bot-s",
	}
	reqs := make(map[string]harness.TurnRequest)
	var mu sync.Mutex
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		mu.Lock()
		reqs[req.ThreadID] = req
		mu.Unlock()
		return &harness.TurnOutcome{FinalText: "ok"}, nil
	}})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	defer coord.Shutdown(context.Background())
	for _, id := range []string{"bot-s", "crew-s"} {
		if _, err := coord.StartTurn(ctx, id, turn.StartTurnInput{Message: "go"}); err != nil {
			t.Fatal(err)
		}
		if err := coord.WaitThreadIdle(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	bot := reqs["bot-s"].SystemInstructions
	for _, want := range []string{
		"## Your setup",
		"- Project: skills (`p-skills`), default branch `main`. Its checkout where you run: `/work/skills` (`$TON618_PROJECT_DIR`)",
		"- You run on: local target \"Local\" (`local-target`).",
		"project skills, run where you run, model `claude-opus-5-5` (yours), PRs as drafts",
		"- maxConcurrentCrew: 2 live crew threads.",
		"Work only in your project (skills)",
	} {
		if !strings.Contains(bot, want) {
			t.Errorf("bot preamble missing %q:\n%s", want, bot)
		}
	}
	crew := reqs["crew-s"].SystemInstructions
	if !strings.Contains(crew, turn.CrewPRDraftNote) || !strings.Contains(crew, "You are crew of bot `bot-s`") {
		t.Errorf("crew instructions missing the draft note or crew line:\n%s", crew)
	}
	if strings.Contains(crew, "## Your setup") {
		t.Errorf("crew threads don't get the bot setup block")
	}
}

type issueMemStore struct {
	*memStore
	issuesByThread map[string][]protocol.Issue
}

func (s *issueMemStore) ListIssuesForThread(_ context.Context, _ string, threadID string) ([]protocol.Issue, error) {
	return append([]protocol.Issue(nil), s.issuesByThread[threadID]...), nil
}

// These fixtures have one fixed assignment per crew, unchanged across turns.
func (s *issueMemStore) CrewTurnIssue(ctx context.Context, threadID, turnID string) (protocol.Issue, error) {
	if tr, err := s.GetTurn(ctx, turnID); err == nil && tr.ThreadID == threadID {
		issues, _ := s.ListIssuesForThread(ctx, "", threadID)
		issues = slices.DeleteFunc(issues, func(iss protocol.Issue) bool { return iss.AssignedThreadID != threadID })
		if len(issues) == 1 {
			return issues[0], nil
		}
	}
	return protocol.Issue{}, errRowNotFound
}

func TestCoordinatorBotFourFileReloadAndCrewInjection(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	baseStore := newMemStore()
	store := &issueMemStore{
		memStore: baseStore,
		issuesByThread: map[string][]protocol.Issue{
			"crew-1": {
				{
					ID:               "iss-7",
					Code:             "TON-7",
					Title:            "Fix race in worker",
					Description:      "Guard map access with mutex",
					Status:           protocol.IssueStatusInProgress,
					Priority:         protocol.IssuePriorityHigh,
					AssignedThreadID: "crew-1",
				},
			},
		},
	}

	autoWakeOff := false
	store.threads["cap-4f"] = protocol.Thread{
		ID:                 "cap-4f",
		WorkspaceID:        "default",
		TargetID:           "local-target",
		Cwd:                "/work/repo",
		Title:              "Ops",
		Harness:            protocol.HarnessClaudeCode,
		Effort:             protocol.EffortHigh,
		Status:             protocol.ThreadStatusIdle,
		IsCaptain:          true,
		CaptainDescription: "Leads engineering crew",
		HarnessSessionID:   "sess-4f",
		BotConfig: &protocol.BotConfig{
			AutoWakeOnCrewDone: &autoWakeOff,
			EnvVars: map[string]string{
				"CUSTOM_FLAG":    "on",
				"TON618_API_URL": "http://malicious.invalid",
			},
		},
	}

	var (
		mu       sync.Mutex
		reqs     []harness.TurnRequest
		onTurnFn func()
	)
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
			mu.Lock()
			reqs = append(reqs, req)
			fn := onTurnFn
			mu.Unlock()
			if fn != nil {
				fn()
			}
			return &harness.TurnOutcome{FinalText: "ok", SessionID: "sess-4f"}, nil
		},
	})

	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &shellTarget{home: home}}}, reg, nil, nil)
	defer coord.Shutdown(context.Background())
	coord.SetCaptainConfig("http://127.0.0.1:8618", nil)

	runThread := func(tid, msg string) harness.TurnRequest {
		t.Helper()
		if _, err := coord.StartTurn(ctx, tid, turn.StartTurnInput{Message: msg}); err != nil {
			t.Fatalf("StartTurn %s: %v", tid, err)
		}
		if err := coord.WaitThreadIdle(ctx, tid); err != nil {
			t.Fatalf("WaitThreadIdle %s: %v", tid, err)
		}
		mu.Lock()
		defer mu.Unlock()
		return reqs[len(reqs)-1]
	}

	// First bot turn prepares home and records initial hashes for all 4 files.
	_ = runThread("cap-4f", "init")
	botThread, _ := store.GetThread(ctx, "cap-4f")
	botHome := botThread.BotHome

	// Bot edits NOTES.md itself during a turn -> absorbed, not echoed back.
	mu.Lock()
	onTurnFn = func() {
		_ = os.WriteFile(filepath.Join(botHome, "NOTES.md"), []byte("# Notes\n\nBot own note.\n"), 0o644)
	}
	mu.Unlock()
	_ = runThread("cap-4f", "take note")
	mu.Lock()
	onTurnFn = nil
	mu.Unlock()
	if afterOwn := runThread("cap-4f", "next"); afterOwn.Prompt != "next" {
		t.Fatalf("bot's own NOTES.md edit should be absorbed, got %q", afterOwn.Prompt)
	}

	// Owner edits CREW.md and NOTES.md -> resumed bot receives both in prompt prefix.
	_ = os.WriteFile(filepath.Join(botHome, "CREW.md"), []byte("# Crew Rules\n\nAlways run race detector.\n"), 0o644)
	_ = os.WriteFile(filepath.Join(botHome, "NOTES.md"), []byte("# Notes\n\nOwner updated plan.\n"), 0o644)
	coord.NoteBotFilesEdited("cap-4f")
	reloaded := runThread("cap-4f", "proceed")
	if !strings.Contains(reloaded.Prompt, "Your CREW.md and NOTES.md changed") ||
		!strings.Contains(reloaded.Prompt, "## CREW.md\n\n# Crew Rules\n\nAlways run race detector.") ||
		!strings.Contains(reloaded.Prompt, "## NOTES.md\n\n# Notes\n\nOwner updated plan.") ||
		!strings.HasSuffix(reloaded.Prompt, "proceed") {
		t.Fatalf("expected CREW.md and NOTES.md reload prefix, got %q", reloaded.Prompt)
	}

	// Crew thread receives CREW.md, Assigned Issues, TON618_ISSUE_CODE, and non-TON618 EnvVars.
	store.threads["crew-1"] = protocol.Thread{
		ID:          "crew-1",
		Code:        "TH-99",
		WorkspaceID: "default",
		TargetID:    "local-target",
		Cwd:         "/work/repo",
		Branch:      "ton618/ton-7-fix-race",
		Title:       "Fix race",
		TitleSource: "user",
		Harness:     protocol.HarnessClaudeCode,
		Effort:      protocol.EffortHigh,
		Status:      protocol.ThreadStatusIdle,
		CaptainID:   "cap-4f",
	}
	crewReq := runThread("crew-1", "start")
	if !strings.Contains(crewReq.SystemInstructions, "## Crew Rules (from Ops)\n\n# Crew Rules\n\nAlways run race detector.") {
		t.Fatalf("crew missing CREW.md injection:\n%s", crewReq.SystemInstructions)
	}
	if !strings.Contains(crewReq.SystemInstructions, "## Assigned Issues") || !strings.Contains(crewReq.SystemInstructions, "`TON-7`") {
		t.Fatalf("crew missing Assigned Issues section:\n%s", crewReq.SystemInstructions)
	}
	if !strings.Contains(crewReq.SystemInstructions, turn.CrewIssueWorkflow("TON-7")) ||
		!strings.Contains(crewReq.SystemInstructions, "ton issues ask $TON618_ISSUE_CODE") {
		t.Fatalf("crew missing the issue workflow under Assigned Issues:\n%s", crewReq.SystemInstructions)
	}
	if crewReq.ExtraEnv["TON618_ISSUE_CODE"] != "TON-7" || crewReq.ExtraEnv["TON618_THREAD_CODE"] != "TH-99" {
		t.Fatalf("crew missing issue/thread code env: %+v", crewReq.ExtraEnv)
	}
	if crewReq.ExtraEnv["CUSTOM_FLAG"] != "on" {
		t.Fatalf("crew missing BotConfig.EnvVars CUSTOM_FLAG: %+v", crewReq.ExtraEnv)
	}
	if crewReq.ExtraEnv["TON618_API_URL"] != "http://127.0.0.1:8618" {
		t.Fatalf("BotConfig.EnvVars must not overwrite TON618_API_URL: %+v", crewReq.ExtraEnv)
	}
}

// The bot hears which issue a crew thread works on and its status, read when the wake is queued.
func TestCoordinatorCrewWakeNamesAssignedIssue(t *testing.T) {
	ctx := context.Background()
	store := &issueMemStore{memStore: newMemStore(), issuesByThread: map[string][]protocol.Issue{
		"crew-40": {
			{ID: "iss-11", Code: "TON-11", Title: "Parent", Status: protocol.IssueStatusInProgress, AssignedThreadID: "someone-else"},
			{ID: "iss-12", Code: "TON-12", Title: "Fix auth", Status: protocol.IssueStatusInReview, AssignedThreadID: "crew-40"},
		},
	}}
	store.threads["bot-i"] = protocol.Thread{ID: "bot-i", WorkspaceID: "default", TargetID: "local-target", Title: "Lead", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, IsCaptain: true}
	store.threads["crew-40"] = protocol.Thread{ID: "crew-40", Code: "TH-40", WorkspaceID: "default", TargetID: "local-target", Title: "Fix auth", TitleSource: "user", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CaptainID: "bot-i"}

	botPrompts := make(chan string, 4)
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		if req.ThreadID == "bot-i" {
			botPrompts <- req.Prompt
			return &harness.TurnOutcome{FinalText: "ack"}, nil
		}
		return &harness.TurnOutcome{FinalText: "opened PR https://github.com/acme/app/pull/7"}, nil
	}})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	defer coord.Shutdown(context.Background())
	coord.SetCrewWakeDebounce(20 * time.Millisecond)

	if _, err := coord.StartTurn(ctx, "crew-40", turn.StartTurnInput{Message: "go"}); err != nil {
		t.Fatal(err)
	}
	_ = coord.WaitThreadIdle(ctx, "crew-40")
	select {
	case msg := <-botPrompts:
		if want := `- TH-40 "Fix auth" [completed] TON-12 in_review — opened PR https://github.com/acme/app/pull/7`; !strings.Contains(msg, want) {
			t.Fatalf("wake missing %q:\n%s", want, msg)
		}
		if strings.Contains(msg, "TON-11") {
			t.Fatalf("only the assigned issue belongs on the line:\n%s", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the crew wake")
	}
	_ = coord.WaitThreadIdle(ctx, "bot-i")
}

// A gate names the live TurnID. The durable end of that turn names its UpdateID,
// even when a different server takes over after another issue was assigned.
func TestCrewTurnIssueSurvivesHandoff(t *testing.T) {
	e := newHoldEnv(t)
	ctx := t.Context()
	bot, crew := e.crew()
	assign := func(title string) protocol.Issue {
		t.Helper()
		iss, err := e.store.CreateIssue(ctx, protocol.Issue{WorkspaceID: e.ws, CaptainID: bot.ID, AssignedThreadID: crew.ID, Title: title})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = e.store.DeleteIssue(context.Background(), e.ws, iss.ID) })
		return iss
	}
	a := assign("First job")
	c := e.server()
	c.SetCrewWakeDebounce(time.Hour)
	tr, err := c.StartTurn(ctx, crew.ID, turn.StartTurnInput{Message: "Check", UserID: db.DefaultUserID})
	if err != nil {
		t.Fatal(err)
	}
	e.waitStarted()
	assign("Later job")
	e.hold(c)
	c.ReportCrewProgress(ctx, bot.ID, tr, "question_requested")
	c.FlushPendingCrewWakes()
	check := func(server *turn.Coordinator, n int, live, ended string) {
		t.Helper()
		q := server.QueuedMessages(ctx, bot.ID)
		if len(q) != n || q[n-1].Source == nil || len(q[n-1].Source.Items) != 1 {
			t.Fatalf("wanted %d crew updates, got %+v", n, q)
		}
		it := q[n-1].Source.Items[0]
		if it.TurnID != live || it.UpdateID != ended || it.IssueCode != a.Code || it.IssueStatus != string(a.Status) {
			t.Fatalf("update = %+v, want %s %s", it, a.Code, a.Status)
		}
	}
	check(c, 1, tr.ID, "")
	e.endTurn(c, crew.ID)
	a.Status = protocol.IssueStatusDone
	if _, err := e.store.UpdateIssue(ctx, a); err != nil {
		t.Fatal(err)
	}
	e.age(crew.ID)
	next := e.server()
	next.SendLeftCrewUpdates(ctx)
	next.FlushPendingCrewWakes()
	c.FlushPendingCrewWakes() // the original server cannot deliver it twice
	check(next, 2, "", tr.ID)
}

func TestCoordinatorCrewAutoWakeSteerAndSkipCancel(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	store.threads["bot-w"] = protocol.Thread{
		ID:          "bot-w",
		WorkspaceID: "default",
		TargetID:    "local-target",
		Title:       "Conductor",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusIdle,
		IsCaptain:   true,
	}
	store.threads["crew-ok"] = protocol.Thread{
		ID:          "crew-ok",
		Code:        "TH-21",
		WorkspaceID: "default",
		TargetID:    "local-target",
		Title:       "Ship feature",
		TitleSource: "user",
		Branch:      "feat/ship",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusIdle,
		CaptainID:   "bot-w",
	}
	store.threads["crew-cancel"] = protocol.Thread{
		ID:          "crew-cancel",
		Code:        "TH-22",
		WorkspaceID: "default",
		TargetID:    "local-target",
		Title:       "Cancelled job",
		TitleSource: "user",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusIdle,
		CaptainID:   "bot-w",
	}

	var (
		mu          sync.Mutex
		botPrompts  = make(chan string, 8)
		botHold     chan struct{}
		activeBotFT *steerableFakeTurn
		crewStarted = make(chan struct{}, 2)
	)
	reg := harness.NewRegistry(nil)
	reg.Register(&steerableFakeRunner{
		id: protocol.HarnessClaudeCode,
		onTurn: func(turnCtx context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn {
			ft := &steerableFakeTurn{
				steers:   map[string]string{},
				consumed: map[string]bool{},
				cb:       cb,
				turnID:   req.TurnID,
				done:     make(chan struct{}),
			}
			switch req.ThreadID {
			case "bot-w":
				mu.Lock()
				hold := botHold
				activeBotFT = ft
				mu.Unlock()
				botPrompts <- req.Prompt
				go func() {
					if hold != nil {
						<-hold
					}
					ft.out = &harness.TurnOutcome{FinalText: "ack"}
					close(ft.done)
				}()
			case "crew-cancel":
				crewStarted <- struct{}{}
				go func() {
					<-turnCtx.Done()
					ft.out = &harness.TurnOutcome{Cancelled: true}
					close(ft.done)
				}()
			default:
				go func() {
					ft.out = &harness.TurnOutcome{FinalText: "line 1\nImplemented endpoint and tests"}
					close(ft.done)
				}()
			}
			return ft
		},
	})

	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	defer coord.Shutdown(context.Background())
	coord.SetCrewWakeDebounce(20 * time.Millisecond)

	// 1. Crew completion auto-wakes idle bot.
	if _, err := coord.StartTurn(ctx, "crew-ok", turn.StartTurnInput{Message: "build"}); err != nil {
		t.Fatal(err)
	}
	if err := coord.WaitThreadIdle(ctx, "crew-ok"); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-botPrompts:
		for _, want := range []string{"[crew update]", "TH-21", "Ship feature", "[completed]", "(branch: feat/ship)", "Implemented endpoint and tests"} {
			if !strings.Contains(msg, want) {
				t.Fatalf("wake prompt missing %q:\n%s", want, msg)
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for auto-wake on idle bot")
	}
	_ = coord.WaitThreadIdle(ctx, "bot-w")

	// 2. Somebody stops the last working crew: the bot hears that its crew is done (TON-357).
	if _, err := coord.StartTurn(ctx, "crew-cancel", turn.StartTurnInput{Message: "wait"}); err != nil {
		t.Fatal(err)
	}
	<-crewStarted
	if err := coord.CancelTurn(ctx, "crew-cancel"); err != nil {
		t.Fatal(err)
	}
	if err := coord.WaitThreadIdle(ctx, "crew-cancel"); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-botPrompts:
		if !strings.Contains(msg, `TH-22 "Cancelled job" [cancelled]`) || !strings.Contains(msg, "No crew of yours is working any more.") {
			t.Fatalf("after the last crew was stopped the bot got %q", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the bot did not hear that its last crew was stopped")
	}
	_ = coord.WaitThreadIdle(ctx, "bot-w")

	// 3. When the bot is busy, crew completion steers it instead of interrupting.
	hold := make(chan struct{})
	mu.Lock()
	botHold = hold
	mu.Unlock()
	if _, err := coord.StartTurn(ctx, "bot-w", turn.StartTurnInput{Message: "working"}); err != nil {
		t.Fatal(err)
	}
	<-botPrompts // consume initial "working" turn

	if _, err := coord.StartTurn(ctx, "crew-ok", turn.StartTurnInput{Message: "second pass"}); err != nil {
		t.Fatal(err)
	}
	_ = coord.WaitThreadIdle(ctx, "crew-ok")

	deadline := time.Now().Add(2 * time.Second)
	steered := false
	for time.Now().Before(deadline) {
		mu.Lock()
		ft := activeBotFT
		mu.Unlock()
		if ft != nil {
			ft.mu.Lock()
			for _, txt := range ft.steers {
				if strings.Contains(txt, "[crew update]") && strings.Contains(txt, "TH-21") {
					steered = true
				}
			}
			ft.mu.Unlock()
		}
		if steered {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(hold)
	_ = coord.WaitThreadIdle(ctx, "bot-w")
	if !steered {
		t.Fatal("expected busy bot to receive crew update via steer")
	}
}

// Crew turns get a short "Related threads" section from the provider; standalone threads don't.
func TestCoordinatorCrewTurnGetsRelatedThreads(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	store.threads["bot-r"] = protocol.Thread{ID: "bot-r", WorkspaceID: "default", TargetID: "local-target", Cwd: "/tmp", Title: "Lead",
		Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, IsCaptain: true}
	store.threads["crew-r"] = protocol.Thread{ID: "crew-r", Code: "TH-21", WorkspaceID: "default", TargetID: "local-target", Title: "Piece",
		TitleSource: "user", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CaptainID: "bot-r"}
	store.threads["solo-r"] = protocol.Thread{ID: "solo-r", WorkspaceID: "default", TargetID: "local-target", Title: "Solo",
		TitleSource: "user", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle}
	reqs := make(map[string]harness.TurnRequest)
	var mu sync.Mutex
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		mu.Lock()
		reqs[req.ThreadID] = req
		mu.Unlock()
		return &harness.TurnOutcome{FinalText: "ok"}, nil
	}})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	defer coord.Shutdown(context.Background())
	var asked []string
	coord.SetRelatedThreadsProvider(func(_ context.Context, th protocol.Thread, _ int) ([]protocol.RelatedThread, error) {
		mu.Lock()
		asked = append(asked, th.ID)
		mu.Unlock()
		return []protocol.RelatedThread{
			{ThreadID: "peer", Code: "TH-22", Title: "Sibling piece", Status: protocol.ThreadStatusRunning, Relations: []string{"fellow crew"}, Branch: "feat/sibling"},
		}, nil
	})
	for _, id := range []string{"crew-r", "solo-r"} {
		if _, err := coord.StartTurn(ctx, id, turn.StartTurnInput{Message: "go"}); err != nil {
			t.Fatal(err)
		}
		if err := coord.WaitThreadIdle(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	crew := reqs["crew-r"].SystemInstructions
	if !strings.Contains(crew, "## Related threads\n- `TH-22` [running] Sibling piece (fellow crew) on `feat/sibling`") {
		t.Fatalf("crew instructions missing related threads:\n%s", crew)
	}
	if strings.Contains(reqs["solo-r"].SystemInstructions, "## Related threads") {
		t.Fatal("standalone threads get no related section")
	}
	if len(asked) != 1 || asked[0] != "crew-r" {
		t.Fatalf("provider asked for %v, want only crew-r", asked)
	}
}

func TestCoordinatorBotTurnInjectsActiveFlowsAndSurvivesError(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	store.threads["bot-fl"] = protocol.Thread{
		ID: "bot-fl", WorkspaceID: "ws-1", TargetID: "local-target", Cwd: "/tmp", Title: "Lead",
		Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, IsCaptain: true,
	}
	store.threads["int-fl"] = protocol.Thread{
		ID: "int-fl", WorkspaceID: "ws-1", TargetID: "local-target", Cwd: "/tmp", Title: "Lark DM",
		Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, IntegrationBotID: "bot-fl",
	}

	var (
		mu    sync.Mutex
		reqs  = make(map[string]harness.TurnRequest)
		calls []string
		fail  bool
	)
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		mu.Lock()
		reqs[req.ThreadID] = req
		mu.Unlock()
		return &harness.TurnOutcome{FinalText: "ok"}, nil
	}})

	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	defer coord.Shutdown(context.Background())
	coord.SetActiveFlowsProvider(func(_ context.Context, wsID, captainID string) ([]protocol.Flow, int, error) {
		mu.Lock()
		calls = append(calls, wsID+":"+captainID)
		shouldFail := fail
		mu.Unlock()
		if shouldFail {
			return nil, 0, errors.New("db unavailable")
		}
		flows := []protocol.Flow{
			{
				Code:    "FL-17",
				Title:   "Ship active flows",
				Summary: "Waiting on review",
				Request: protocol.FlowRequest{ThreadID: "bot-fl"},
				Progress: protocol.FlowProgress{
					Total:      3,
					Done:       1,
					InProgress: 1,
					NeedsYou:   1,
				},
				Proposals: []protocol.FlowProposal{{ID: "p-1", State: protocol.FlowProposalPending}},
			},
			{
				Code:        "FL-18",
				Title:       "Outcome plan flow",
				OutcomeCode: "OC-1",
				Request:     protocol.FlowRequest{ThreadID: "int-fl"},
				Progress:    protocol.FlowProgress{Total: 2, Done: 1},
			},
			{
				Code:     "FL-19",
				Title:    "Lark DM task",
				Summary:  "Checking metrics",
				Request:  protocol.FlowRequest{ThreadID: "int-fl"},
				Progress: protocol.FlowProgress{Total: 2, InProgress: 1},
			},
		}
		return flows, len(flows), nil
	})

	for _, id := range []string{"bot-fl", "int-fl"} {
		if _, err := coord.StartTurn(ctx, id, turn.StartTurnInput{Message: "status?"}); err != nil {
			t.Fatalf("StartTurn %s: %v", id, err)
		}
		if err := coord.WaitThreadIdle(ctx, id); err != nil {
			t.Fatalf("WaitThreadIdle %s: %v", id, err)
		}
	}

	mu.Lock()
	botSys := reqs["bot-fl"].SystemInstructions
	intSys := reqs["int-fl"].SystemInstructions
	gotCalls := append([]string(nil), calls...)
	fail = true
	mu.Unlock()

	wantBotLine := "- `FL-17` [1/3, 1 in_progress, 1 needs_you, 1 proposal] Ship active flows — Waiting on review"
	if !strings.Contains(botSys, "## Active flows") || !strings.Contains(botSys, wantBotLine) || !strings.Contains(botSys, "`FL-18`") || !strings.Contains(botSys, "`FL-19`") {
		t.Errorf("bot preamble missing expected Active flows:\n%s", botSys)
	}
	// External integration threads see only flows created in that conversation and never outcome plan flows.
	wantIntLine := "- `FL-19` [0/2, 1 in_progress] Lark DM task — Checking metrics"
	if !strings.Contains(intSys, "## Active flows") || !strings.Contains(intSys, wantIntLine) {
		t.Errorf("integration preamble missing its own conversation flow %q:\n%s", wantIntLine, intSys)
	}
	for _, leaked := range []string{"`FL-17`", "Ship active flows", "`FL-18`", "Outcome plan flow"} {
		if strings.Contains(intSys, leaked) {
			t.Errorf("integration preamble leaked %q from main chat or outcome plan:\n%s", leaked, intSys)
		}
	}
	if len(gotCalls) != 2 || gotCalls[0] != "ws-1:bot-fl" || gotCalls[1] != "ws-1:bot-fl" {
		t.Fatalf("provider calls = %v, want [ws-1:bot-fl ws-1:bot-fl]", gotCalls)
	}

	// Provider errors never fail the turn and omit the Active flows section.
	if _, err := coord.StartTurn(ctx, "bot-fl", turn.StartTurnInput{Message: "retry"}); err != nil {
		t.Fatalf("StartTurn after provider error: %v", err)
	}
	if err := coord.WaitThreadIdle(ctx, "bot-fl"); err != nil {
		t.Fatalf("WaitThreadIdle after provider error: %v", err)
	}
	mu.Lock()
	errSys := reqs["bot-fl"].SystemInstructions
	mu.Unlock()
	if strings.Contains(errSys, "## Active flows") {
		t.Errorf("Active flows section should be omitted when provider errors:\n%s", errSys)
	}
}
