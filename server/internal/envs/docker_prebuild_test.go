package envs_test

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/envs"
	"github.com/SnowingFox/ton618/server/internal/machineexec"
	"github.com/SnowingFox/ton618/server/internal/machines"
	dockerprovider "github.com/SnowingFox/ton618/server/internal/machines/providers/docker"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// TestDockerPrebuildBuildAndBoot builds a real prebuild with the docker provider and the
// ton618 machine image (`make machine-image`; never pulled): build machine → clone +
// initialize → scrub → docker commit → destroy. A machine created from the snapshot then
// boots without cloning or initializing again. docker exec stands in for the daemon node.
func TestDockerPrebuildBuildAndBoot(t *testing.T) {
	dockerOrSkip(t)
	image := dockerprovider.DefaultImage
	if err := exec.Command("docker", "image", "inspect", image).Run(); err != nil {
		t.Skipf("%s not built locally (make machine-image)", image)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()

	hub := node.NewNodeHub("default", nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(dockerprovider.DefaultPoolNodeID, "default", "", t.TempDir()))
	prov := dockerprovider.New(hub, config.MachinesConfig{Image: image, MaxLocalMemoryMB: 512}, dockerprovider.WithScope("w3-test"))
	if err := prov.Available(ctx); err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	reg := machines.NewRegistry()
	reg.Register(prov)

	// The "remote": a bare repository created inside each container on first use.
	var mu sync.Mutex
	seeded := map[string]bool{}
	var containers []string
	execFor := machineexec.Func(func(_ context.Context, m machines.Machine) (target.ExecutionTarget, error) {
		name := dockerprovider.ContainerName(m.ID, m.Generation)
		mu.Lock()
		defer mu.Unlock()
		if !seeded[name] {
			out, err := exec.Command("docker", "exec", "-u", "0", name, "bash", "-ec", `
mkdir -p /srv && cd /srv && rm -rf app.git seed && git init -q --bare -b main app.git
git clone -q /srv/app.git seed 2>/dev/null && cd seed && git config user.email w3@test && git config user.name w3
printf 'v1\n' > version && git add . && git commit -qm one && git push -q origin HEAD:main 2>/dev/null
chown -R 1000:1000 /srv`).CombinedOutput()
			if err != nil {
				return nil, &seedErr{string(out)}
			}
			seeded[name] = true
			containers = append(containers, name)
		}
		return target.NewDockerTarget(&protocol.DockerTargetConfig{ContainerName: name}, "/workspace", nil, "")
	})
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		for _, c := range containers {
			_ = exec.Command("docker", "rm", "-f", c).Run()
			if id, _, ok := dockerprovider.ParseContainerName(c); ok {
				_ = exec.Command("docker", "volume", "rm", "-f", dockerprovider.VolumeName(id)).Run()
			}
		}
	})

	runner := &envs.ProviderBuildRunner{
		Providers: reg, Exec: execFor, WorkspaceID: "default", BaseImage: image,
		ServerWS: "ws://127.0.0.1:9/ws/nodes", NodeWait: 2 * time.Minute,
		Labels: map[string]string{"ton618.test": "w3"},
	}
	spec := envs.Normalize(machines.EnvironmentSpec{
		Repositories: []machines.EnvironmentRepo{{
			URL: "/srv/app.git", Path: "app",
			Scripts: machines.SetupScripts{
				Initialize: `mkdir -p node_modules/dep && echo installed > node_modules/dep/index.js && mkdir -p /workspace/.ton618/claude && echo secret > /workspace/.ton618/claude/session.jsonl`,
				Refresh:    `echo refreshed > /workspace/refreshed`,
			},
		}},
	})
	small, _ := machines.SizeByID("small")
	var logs []string
	var logMu sync.Mutex
	ref, err := runner.RunBuild(ctx, spec, small, machines.ProviderDocker, func(l string) {
		logMu.Lock()
		logs = append(logs, l)
		logMu.Unlock()
	})
	if err != nil {
		t.Fatalf("RunBuild: %v\n%s", err, strings.Join(logs, "\n"))
	}
	t.Cleanup(func() { _ = exec.Command("docker", "rmi", "-f", ref).Run() })
	if !strings.HasPrefix(ref, dockerprovider.SnapshotRepository+":") {
		t.Fatalf("ref %q", ref)
	}
	joined := strings.Join(logs, "\n")
	for _, want := range []string{"creating build machine", "clone+initialize ok", "scrubbed", "taking snapshot", "build machine destroyed"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("log missing %q:\n%s", want, joined)
		}
	}
	// The build machine and its volume are gone.
	if out, _ := exec.Command("docker", "ps", "-a", "--filter", "label=ton618.prebuild=true", "--filter", "label=ton618.scope=w3-test", "-q").Output(); strings.TrimSpace(string(out)) != "" {
		t.Fatalf("build machine left behind: %s", out)
	}
	// The snapshot carries the initialized checkout and none of the scrubbed state.
	out, err := exec.Command("docker", "run", "--rm", "--label", "ton618.test=w3", "--memory", "256m", "--entrypoint", "bash", ref, "-c",
		`seed=/opt/ton618/workspace-seed; cat $seed/app/version; cat $seed/app/node_modules/dep/index.js; test -e $seed/app/.git/ton618-initialized && echo marked; test -e $seed/.ton618 && echo has-ton618 || echo no-ton618`).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "v1") || !strings.Contains(string(out), "installed") || !strings.Contains(string(out), "marked") || !strings.Contains(string(out), "no-ton618") {
		t.Fatalf("snapshot contents: %v\n%s", err, out)
	}

	// Boot a machine from the snapshot: no clone, no initialize; refresh only once upstream moves.
	h := newHarness(t)
	svc := envs.NewService(h.store, envs.Options{Exec: execFor, Repos: h.repos, Images: fakeImages{id: "x"}, Telemetry: h.sink})
	env := h.project(t, "p1", spec)
	mID := "w3pb" + strings.ReplaceAll(time.Now().UTC().Format("150405.000"), ".", "")
	st, err := prov.Create(ctx, machines.CreateRequest{
		MachineID: mID, WorkspaceID: "default", Generation: 1, Size: small, NativeSnapshot: ref,
		Env: map[string]string{"TON618_SERVER_WS": "ws://127.0.0.1:9/ws/nodes"}, Labels: map[string]string{"ton618.test": "w3"},
	})
	t.Cleanup(func() {
		_ = prov.Destroy(context.Background(), machines.Instance{MachineID: mID, Generation: 1, ProviderRef: st.ProviderRef, VolumeRef: st.VolumeRef}, false)
	})
	if err != nil {
		t.Fatalf("create from snapshot: %v", err)
	}
	m := machines.Machine{ID: mID, Generation: 1, EnvironmentID: env.ID}
	var report envs.BootReport
	deadline := time.Now().Add(time.Minute)
	for {
		// The entrypoint seeds /workspace from the snapshot on first start.
		report, err = svc.Boot(ctx, m, machines.BootPlan{PrebuildID: "pb"}, true, nil)
		if err == nil && len(report.Repos) == 1 && report.Repos[0].Phase != "clone+initialize" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("boot from snapshot: %+v %v", report, err)
		}
		time.Sleep(time.Second)
	}
	// The seed's bare remote is per container, so the fetch fails quietly and HEAD stays put.
	if report.Repos[0].Phase != "none" || report.Repos[0].Status != "ok" {
		t.Fatalf("snapshot boot must skip setup: %+v", report.Repos[0])
	}
}

type seedErr struct{ out string }

func (e *seedErr) Error() string { return "seed remote: " + e.out }

func TestMachineServerWS(t *testing.T) {
	// The machine listener (port+10), loopback → host.docker.internal; never the main port.
	if got := envs.MachineServerWS(config.Config{Addr: "127.0.0.1:8618", MachineAddr: "127.0.0.1:8628"}); got != "ws://host.docker.internal:8628/ws/nodes" {
		t.Fatalf("machine listener: %q", got)
	}
	if got := envs.MachineServerWS(config.Config{Addr: "127.0.0.1:8618", PublicURL: "https://ton.example.com", MachineAddr: "127.0.0.1:8628"}); got != "wss://ton.example.com/ws/nodes" {
		t.Fatalf("public: %q", got)
	}
	cfg := config.Config{Addr: "127.0.0.1:8618", MachineAddr: "127.0.0.1:8628"}
	cfg.Machines.ServerWSURL = "ws://custom/ws/nodes"
	if got := envs.MachineServerWS(cfg); got != "ws://custom/ws/nodes" {
		t.Fatalf("configured: %q", got)
	}
}
