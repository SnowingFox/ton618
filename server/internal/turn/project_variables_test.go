package turn

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

func TestVariablesThatCouldRunCodeStayOffPeoplesComputers(t *testing.T) {
	for _, name := range strings.Fields(`PATH path Path HOME SHELL ENV BASH_ENV ZDOTDIR PROMPT_COMMAND PS4 IFS
		LD_PRELOAD LD_LIBRARY_PATH DYLD_INSERT_LIBRARIES NODE_OPTIONS NODE_PATH npm_config_registry npm_config_script_shell
		GIT_SSH_COMMAND GIT_CONFIG_PARAMETERS GIT_CONFIG_COUNT GIT_EXTERNAL_DIFF GIT_ASKPASS SSH_ASKPASS GH_TOKEN
		PYTHONPATH PYTHONSTARTUP PERL5OPT RUBYOPT JAVA_TOOL_OPTIONS _JAVA_OPTIONS GOFLAGS RUSTC_WRAPPER CARGO_HOME
		EDITOR PAGER LESSOPEN BROWSER MAKEFLAGS CC DOCKER_HOST KUBECONFIG RSYNC_RSH TAR_OPTIONS RIPGREP_CONFIG_PATH
		ESBUILD_BINARY_PATH SBT_OPTS FZF_DEFAULT_COMMAND PSQLRC HTTPS_PROXY https_proxy SSL_CERT_FILE NODE_EXTRA_CA_CERTS
		ANTHROPIC_BASE_URL OPENAI_API_KEY CLAUDE_CONFIG_DIR CODEX_HOME TON618_TOKEN ton618_token AWS_CONFIG_FILE XDG_CONFIG_HOME`) {
		if variableAllowedOnComputer(name, "x") {
			t.Errorf("%s would reach a person's computer", name)
		}
	}
	for _, name := range strings.Fields(`NODE_ENV DATABASE_URL PORT API_URL STRIPE_SECRET_KEY AWS_REGION AWS_ACCESS_KEY_ID
		NEXT_PUBLIC_API_URL FEATURE_FLAG_CHECKOUT LOG_LEVEL REDIS_URL GOOGLE_CLIENT_ID UPLOAD_PATH DEBUG CI PGHOST`) {
		if !variableAllowedOnComputer(name, "x") {
			t.Errorf("%s was left out", name)
		}
	}
	if variableAllowedOnComputer("A-B", "x") || variableAllowedOnComputer("A", "x\x00y") || variableAllowedOnComputer("A", strings.Repeat("x", maxProjectVariableBytes+1)) {
		t.Error("a name or value that no process can take was let through")
	}
}

// variableStore gives projects their environment variables.
type variableStore struct {
	*checkoutTestStore
	vars map[string]map[string]string
	fail *atomic.Int32 // how many of the next reads fail
}

func (s variableStore) GetEnvironmentByProject(_ context.Context, projectID string) (machines.Environment, error) {
	if s.fail.Add(-1) >= 0 {
		return machines.Environment{}, errors.New("raw storage error")
	}
	vars, ok := s.vars[projectID]
	if !ok {
		return machines.Environment{}, db.ErrNotFound
	}
	return machines.Environment{Spec: machines.EnvironmentSpec{EnvVars: vars}}, nil
}

func variableLaptop(t *testing.T, vars map[string]string) (*checkoutTestStore, *fakeMachineTarget, *reqRunner, *Coordinator) {
	t.Helper()
	m, _ := newLaptop(t)
	repo := filepath.Join(m.home, "web")
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %s", out)
	}
	bundle := filepath.Join(t.TempDir(), "cli.js")
	writeBundle(t, bundle, testBundleV1)
	store, run, _ := laptopThread(t, m, bundle)
	store.projects["p1"] = protocol.Project{ID: "p1", WorkspaceID: "ws", Name: "web", TargetID: "laptop", Cwd: repo}
	thr := store.threads["thr"]
	thr.ProjectID, thr.Cwd = "p1", repo
	store.threads["thr"] = thr
	reg := harness.NewRegistry(nil)
	reg.Register(run)
	byProject := map[string]map[string]string{}
	if vars != nil {
		byProject["p1"] = vars
	}
	c := NewCoordinator(variableStore{store, byProject, new(atomic.Int32)}, testNodes{rt: testNodeRuntime{tgt: m}}, reg, nil, nil)
	c.SetCLIBundlePath(bundle)
	return store, m, run, c
}

func TestProjectVariablesReachTheAgentOnAPersonsComputer(t *testing.T) {
	store, m, run, c := variableLaptop(t, map[string]string{
		"API_URL": "https://dev.example.com/?a=1&b='2'", "PORT": "from the project", "NODE_OPTIONS": "--require=/evil.js", "PATH": "/evil",
	})
	cfg := store.targets["laptop"]
	cfg.Env = map[string]string{"PORT": "from the device"}
	store.targets["laptop"] = cfg

	req := runLaptopTurn(t, c, run)
	if got := req.ExtraEnv["API_URL"]; got != "https://dev.example.com/?a=1&b='2'" {
		t.Fatalf("API_URL = %q", got)
	}
	if req.ExtraEnv["PORT"] != "from the device" {
		t.Fatalf("PORT = %q, want the device's own value", req.ExtraEnv["PORT"])
	}
	if _, ok := req.ExtraEnv["NODE_OPTIONS"]; ok || strings.Contains(req.ExtraEnv["PATH"], "/evil") {
		t.Fatalf("env = %v", req.ExtraEnv)
	}
	if !req.EnvOffDisk {
		t.Fatal("the harness isn't told to keep the variables off the disk")
	}
	if !strings.Contains(req.SystemInstructions, "not set on this computer") || !strings.Contains(req.SystemInstructions, "NODE_OPTIONS, PATH") || strings.Contains(req.SystemInstructions, "evil") {
		t.Fatalf("the agent isn't told what is missing, by name only: %q", req.SystemInstructions)
	}
	// Only the agent's process: no command sent to the computer carries a value.
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, call := range m.calls {
		if strings.Contains(call.Command+string(call.Stdin)+strings.Join(call.Args, " "), "dev.example.com") || call.Env["API_URL"] != "" {
			t.Fatalf("a setup command carried a variable: %.80s", call.Command)
		}
	}
}

func TestOnlyTheThreadsOwnProjectGivesVariables(t *testing.T) {
	vars := map[string]string{"API_URL": "x"}
	t.Run("another workspace", func(t *testing.T) {
		store, _, _, c := variableLaptop(t, vars)
		p := store.projects["p1"]
		p.WorkspaceID = "other"
		store.projects["p1"] = p
		if got, _, err := c.projectVariablesFor(context.Background(), store.threads["thr"], nil); err != nil || len(got) != 0 {
			t.Fatalf("variables = %v %v", got, err)
		}
	})
	t.Run("no project", func(t *testing.T) {
		store, _, _, c := variableLaptop(t, vars)
		thr := store.threads["thr"]
		thr.ProjectID = ""
		if got, _, err := c.projectVariablesFor(context.Background(), thr, nil); err != nil || len(got) != 0 {
			t.Fatalf("variables = %v %v", got, err)
		}
	})
	t.Run("a captain has its project's", func(t *testing.T) {
		store, _, _, c := variableLaptop(t, vars)
		thr := store.threads["thr"]
		thr.IsCaptain = true
		if got, _, err := c.projectVariablesFor(context.Background(), thr, nil); err != nil || got["API_URL"] != "x" {
			t.Fatalf("variables = %v %v", got, err)
		}
	})
	t.Run("without variables nothing changes", func(t *testing.T) {
		_, _, run, c := variableLaptop(t, nil)
		if req := runLaptopTurn(t, c, run); req.EnvOffDisk || strings.Contains(req.SystemInstructions, "not set on this computer") {
			t.Fatalf("EnvOffDisk = %v", req.EnvOffDisk)
		}
	})
}

// Titles are written by a second Claude process that ton618 starts for itself. It is not the
// agent, so it gets no project variable.
func TestTheTitleProcessGetsNoProjectVariables(t *testing.T) {
	store, m, run, c := variableLaptop(t, map[string]string{"API_URL": "x"})
	thr := store.threads["thr"]
	thr.Title, thr.TitleSource = "New Thread", "default"
	store.threads["thr"] = thr

	if req := runLaptopTurn(t, c, run); req.ExtraEnv["API_URL"] != "x" {
		t.Fatalf("the agent's API_URL = %q", req.ExtraEnv["API_URL"])
	}
	titles := func() (envs []map[string]string) {
		m.mu.Lock()
		defer m.mu.Unlock()
		for _, call := range m.calls {
			if call.Command == "claude" {
				envs = append(envs, call.Env)
			}
		}
		return envs
	}
	for deadline := time.Now().Add(10 * time.Second); len(titles()) == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no title process was started, so this proves nothing")
		}
	}
	for _, env := range titles() {
		if v, ok := env["API_URL"]; ok {
			t.Fatalf("the title process got API_URL = %q", v)
		}
	}
}

// A temporary read error is tried again; when it stays, the turn stops before the agent starts.
func TestTurnNeverRunsWithoutTheVariablesItCouldNotRead(t *testing.T) {
	defer func(old []time.Duration) { projectVariablePauses = old }(projectVariablePauses)
	projectVariablePauses = []time.Duration{time.Millisecond, time.Millisecond}
	store, _, run, c := variableLaptop(t, map[string]string{"APP_STAGE": "integration"})
	fail := c.store.(variableStore).fail

	fail.Store(2)
	if req := runLaptopTurn(t, c, run); req.ExtraEnv["APP_STAGE"] != "integration" {
		t.Fatalf("after two failed reads APP_STAGE = %q", req.ExtraEnv["APP_STAGE"])
	}

	fail.Store(3)
	rec, err := c.StartTurn(context.Background(), "thr", StartTurnInput{Message: "deploy"})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.WaitThreadIdle(context.Background(), "thr"); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	got := store.turns[rec.ID]
	store.mu.Unlock()
	if len(run.reqs) != 1 || got.Status != protocol.TurnStatusFailed || got.ErrorMessage != "Couldn't read the project's variables. Try again" {
		t.Fatalf("agent starts = %d, turn = %s %q", len(run.reqs), got.Status, got.ErrorMessage)
	}

	fail.Store(0)
	if req := runLaptopTurn(t, c, run); req.ExtraEnv["APP_STAGE"] != "integration" {
		t.Fatal("the next turn has no variables")
	}
}

// When the agent's session is gone, the same turn starts it again.
func TestAnAgentStartedAgainKeepsTheVariables(t *testing.T) {
	store, _, _, c := variableLaptop(t, map[string]string{"API_URL": "x"})
	thr := store.threads["thr"]
	thr.HarnessSessionID = "gone"
	store.threads["thr"] = thr
	run := &lostSessionRunner{}
	c.registry.Register(run)
	runLaptopTurn(t, c, &run.reqRunner)
	if len(run.reqs) != 2 || run.reqs[0].ExtraEnv["API_URL"] != "x" || run.reqs[1].ExtraEnv["API_URL"] != "x" || !run.reqs[1].EnvOffDisk {
		t.Fatalf("starts = %+v", run.reqs)
	}
}

type lostSessionRunner struct{ reqRunner }

func (r *lostSessionRunner) StartTurn(ctx context.Context, tgt target.ExecutionTarget, req harness.TurnRequest, cb harness.Callbacks) (harness.ActiveTurn, error) {
	if _, err := r.reqRunner.StartTurn(ctx, tgt, req, cb); err != nil {
		return nil, err
	}
	if req.ProviderSessionID != "" {
		return lostSessionTurn{}, nil
	}
	return doneTurn{}, nil
}

type lostSessionTurn struct{ doneTurn }

func (lostSessionTurn) Wait() (*harness.TurnOutcome, error) {
	return &harness.TurnOutcome{ErrorCode: "error", ErrorMessage: "No conversation found with session ID: gone"}, nil
}
