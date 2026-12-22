package turn

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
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
}

func (s variableStore) GetEnvironmentByProject(_ context.Context, projectID string) (machines.Environment, error) {
	return machines.Environment{Spec: machines.EnvironmentSpec{EnvVars: s.vars[projectID]}}, nil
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
	c := NewCoordinator(variableStore{store, map[string]map[string]string{"p1": vars}}, testNodes{rt: testNodeRuntime{tgt: m}}, reg, nil, nil)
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
		env := map[string]string{}
		if n, _ := c.addProjectVariables(context.Background(), store.threads["thr"], env); n != 0 || len(env) != 0 {
			t.Fatalf("env = %v", env)
		}
	})
	t.Run("no project", func(t *testing.T) {
		store, _, _, c := variableLaptop(t, vars)
		thr := store.threads["thr"]
		thr.ProjectID = ""
		env := map[string]string{}
		if n, _ := c.addProjectVariables(context.Background(), thr, env); n != 0 || len(env) != 0 {
			t.Fatalf("env = %v", env)
		}
	})
	t.Run("a captain has its project's", func(t *testing.T) {
		store, _, _, c := variableLaptop(t, vars)
		thr := store.threads["thr"]
		thr.IsCaptain = true
		env := map[string]string{}
		if n, _ := c.addProjectVariables(context.Background(), thr, env); n != 1 || env["API_URL"] != "x" {
			t.Fatalf("env = %v", env)
		}
	})
	t.Run("without variables nothing changes", func(t *testing.T) {
		_, _, run, c := variableLaptop(t, nil)
		if req := runLaptopTurn(t, c, run); req.EnvOffDisk || strings.Contains(req.SystemInstructions, "not set on this computer") {
			t.Fatalf("EnvOffDisk = %v", req.EnvOffDisk)
		}
	})
}
