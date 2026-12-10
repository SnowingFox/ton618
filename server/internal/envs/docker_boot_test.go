package envs_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/envs"
	"github.com/SnowingFox/ton618/server/internal/machineexec"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

const bootImage = "node:22-bookworm" // cached locally; never pulled

func dockerOrSkip(t *testing.T) {
	t.Helper()
	if os.Getenv("TON618_DOCKER_TESTS") != "1" {
		t.Skip("set TON618_DOCKER_TESTS=1 to run docker boot tests")
	}
	if err := exec.Command("docker", "image", "inspect", bootImage).Run(); err != nil {
		t.Skipf("%s not available locally (not pulling)", bootImage)
	}
}

func dsh(t *testing.T, container, script string) string {
	t.Helper()
	out, err := exec.Command("docker", "exec", "-i", container, "bash", "-ec", script).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return string(out)
}

func TestDockerBootHooks(t *testing.T) {
	dockerOrSkip(t)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	name := "ton618-w3-boot-" + hex.EncodeToString(b)
	if out, err := exec.Command("docker", "run", "-d", "--name", name, "--label", "ton618.test=w3", "--memory", "512m",
		"--entrypoint", "sleep", bootImage, "infinity").CombinedOutput(); err != nil {
		t.Fatalf("docker run: %v %s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", name).Run() })
	dsh(t, name, `git config --global user.email w3@test && git config --global user.name w3 && git config --global init.defaultBranch main
git init -q --bare /srv/app.git && git clone -q /srv/app.git /tmp/seed 2>/dev/null && cd /tmp/seed
printf 'v1\n' > version && git add . && git commit -qm one && git push -q origin HEAD:main 2>/dev/null
mkdir -p /workspace`)

	h := newHarness(t)
	h.svc = envs.NewService(h.store, envs.Options{
		Exec: machineexec.Func(func(context.Context, machines.Machine) (target.ExecutionTarget, error) {
			return target.NewDockerTarget(&protocol.DockerTargetConfig{ContainerName: name}, "/workspace", nil, "")
		}),
		Repos: h.repos, Images: fakeImages{id: "x"}, Telemetry: h.sink, ReadinessPoll: 200 * time.Millisecond,
	})
	// Validation rejects local paths as repository URLs; the in-memory store accepts them so
	// the container's bare repository stands in for GitHub.
	env := h.project(t, "p1", machines.EnvironmentSpec{
		Repositories: []machines.EnvironmentRepo{{
			URL: "/srv/app.git", Path: "app",
			Scripts: machines.SetupScripts{Initialize: `echo "init $(cat version)" >> /workspace/hooks.log; echo "$GREETING" > /workspace/greeting`, Refresh: `echo "refresh $(cat version)" >> /workspace/hooks.log`},
		}},
		Startup: []machines.StartupTask{
			{Name: "prepare", Command: "echo prepared > /workspace/prepared"},
			{Name: "web", Command: `node -e "require('http').createServer((q,s)=>s.end('ok')).listen(4123)"`, Port: 4123, Timeout: 30},
			{Name: "broken", Command: "echo 'cannot start' >&2; exit 7"},
			{Name: "sleepy", Command: "sleep 600", Port: 4999, Timeout: 2},
		},
		EnvVars: map[string]string{"GREETING": "hello from env"},
	})
	m := machines.Machine{ID: "m-boot", WorkspaceID: "default", EnvironmentID: env.ID}

	report, err := h.svc.Boot(ctx, m, machines.BootPlan{}, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Repos[0].Phase != "clone+initialize" || report.Repos[0].Status != "ok" {
		t.Fatalf("repo: %+v", report.Repos)
	}
	st := map[string]envs.StartupBootResult{}
	for _, s := range report.Startup {
		st[s.Name] = s
	}
	if st["prepare"].Status != "ready" || st["web"].Status != "listening" || st["broken"].Status != "failed" || st["sleepy"].Status != "not_ready" {
		t.Fatalf("startup: %+v", report.Startup)
	}
	if !strings.Contains(st["broken"].Detail, "exit 7") || !strings.Contains(st["broken"].Detail, "cannot start") {
		t.Fatalf("broken detail: %q", st["broken"].Detail)
	}
	if len(report.Warnings) != 2 {
		t.Fatalf("warnings: %v", report.Warnings)
	}
	out := dsh(t, name, `cat /workspace/hooks.log; cat /workspace/greeting; cat /workspace/prepared; curl -s http://127.0.0.1:4123 || node -e "require('http').get('http://127.0.0.1:4123',r=>r.on('data',d=>process.stdout.write(d)))"; echo; test -e /workspace/app/.git/ton618-initialized && echo marked; ls /workspace/.ton618/logs; kill -0 "$(cat /workspace/.ton618/logs/sleepy.pid)" && echo sleepy-running; cd /workspace/app && git status --porcelain`)
	for _, want := range []string{"init v1", "hello from env", "prepared", "ok", "marked", "web.log", "boot.log", "sleepy-running"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, " M ") || strings.Contains(out, "??") {
		t.Fatalf("boot left the checkout dirty:\n%s", out)
	}

	// Second boot with nothing new upstream: no initialize, no refresh, web relaunched.
	if _, err := h.svc.Boot(ctx, m, machines.BootPlan{}, false, nil); err != nil {
		t.Fatal(err)
	}
	if got := dsh(t, name, `cat /workspace/hooks.log`); strings.Count(got, "\n") != 1 {
		t.Fatalf("nothing moved, yet hooks ran:\n%s", got)
	}
	// A new upstream commit: fetch + ff-only + refresh.
	dsh(t, name, `cd /tmp/seed && printf 'v2\n' > version && git commit -qam two && git push -q origin HEAD:main 2>/dev/null`)
	report, err = h.svc.Boot(ctx, m, machines.BootPlan{}, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Repos[0].Phase != "refresh" || !report.Repos[0].HeadMoved || report.Repos[0].Status != "ok" {
		t.Fatalf("refresh: %+v", report.Repos[0])
	}
	if got := dsh(t, name, `cat /workspace/hooks.log; cat /workspace/app/version`); !strings.Contains(got, "refresh v2") || !strings.HasSuffix(strings.TrimSpace(got), "v2") {
		t.Fatalf("after refresh:\n%s", got)
	}

	// Scrub removes session state and token files and proves it.
	dsh(t, name, `mkdir -p /workspace/.ton618/claude /var/lib/ton618 && echo s > /workspace/.ton618/claude/x.jsonl && echo t > /var/lib/ton618/node.env && echo 'https://x:y@github.com' > ~/.git-credentials`)
	res, err := machineexec.Run(ctx, mustDockerTarget(t, name), target.ExecRequest{Command: "bash", Args: []string{"-c", envs.ScrubScript}}, time.Minute, nil)
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("scrub: %+v %v", res, err)
	}
	if got := dsh(t, name, `ls -A /workspace/.ton618 /var/lib/ton618; test -e ~/.git-credentials && echo creds-left || true`); strings.Contains(got, "claude") || strings.Contains(got, "node.env") || strings.Contains(got, "creds-left") {
		t.Fatalf("scrub left secrets:\n%s", got)
	}
	// A token written into the workspace by a setup script fails the scrub verification.
	dsh(t, name, `echo 'TOKEN=ton_nt_abcdef' > /workspace/app/leak.txt`)
	res, _ = machineexec.Run(ctx, mustDockerTarget(t, name), target.ExecRequest{Command: "bash", Args: []string{"-c", envs.ScrubScript}}, time.Minute, nil)
	if res.ExitCode == 0 || !strings.Contains(res.Stderr, "ton618 tokens under /workspace") {
		t.Fatalf("scrub must fail on leaked tokens: %+v", res)
	}
}

func mustDockerTarget(t *testing.T, name string) target.ExecutionTarget {
	t.Helper()
	tgt, err := target.NewDockerTarget(&protocol.DockerTargetConfig{ContainerName: name}, "/workspace", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	return tgt
}
