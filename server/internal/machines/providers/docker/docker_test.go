package docker

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// recordingTarget is a target.ExecutionTarget whose ExecOnce records docker invocations and
// answers from a scripted handler.
type recordingTarget struct {
	target.ExecutionTarget
	mu      sync.Mutex
	calls   []target.ExecRequest
	respond func(args []string) *target.ExecResult
}

func (r *recordingTarget) ExecOnce(_ context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	r.mu.Lock()
	r.calls = append(r.calls, req)
	r.mu.Unlock()
	if req.Command != "docker" {
		return nil, fmt.Errorf("unexpected command %q", req.Command)
	}
	if res := r.respond(req.Args); res != nil {
		return res, nil
	}
	return &target.ExecResult{}, nil
}

func (r *recordingTarget) argsOf(sub string) [][]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out [][]string
	for _, c := range r.calls {
		if len(c.Args) > 0 && c.Args[0] == sub {
			out = append(out, c.Args)
		}
	}
	return out
}

func (r *recordingTarget) callFor(sub string) (target.ExecRequest, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.calls {
		if len(c.Args) > 0 && c.Args[0] == sub {
			return c, true
		}
	}
	return target.ExecRequest{}, false
}

type fakeNode struct {
	node.NodeRuntime
	id  string
	tgt *recordingTarget
	cfg protocol.ExecutionTarget
}

func (n *fakeNode) Info() protocol.NodeInfo { return protocol.NodeInfo{ID: n.id, Embedded: true} }
func (n *fakeNode) Target(cfg protocol.ExecutionTarget) (target.ExecutionTarget, error) {
	n.cfg = cfg
	return n.tgt, nil
}

type fakeLookup map[string]node.NodeRuntime

func (f fakeLookup) GetNode(id string) (node.NodeRuntime, bool) { rt, ok := f[id]; return rt, ok }
func (f fakeLookup) DefaultNode() (node.NodeRuntime, bool)      { return nil, false }

func notFound(what string) *target.ExecResult {
	return &target.ExecResult{ExitCode: 1, Stderr: "Error: No such " + what + ": x"}
}

// scriptedDocker simulates a docker daemon where named containers move through states.
type scriptedDocker struct {
	mu         sync.Mutex
	containers map[string]string // name → state
	images     map[string]bool
}

func newScripted() *scriptedDocker {
	return &scriptedDocker{containers: map[string]string{}, images: map[string]bool{DefaultImage: true}}
}

func (s *scriptedDocker) respond(args []string) *target.ExecResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	last := args[len(args)-1]
	switch args[0] {
	case "info":
		return &target.ExecResult{Stdout: "2 3039600640\n"}
	case "image":
		if args[1] == "inspect" {
			if s.images[last] {
				return &target.ExecResult{Stdout: "sha256:abc\n"}
			}
			return notFound("image")
		}
	case "volume":
		return &target.ExecResult{Stdout: last + "\n"}
	case "run":
		name := argAfter(args, "--name")
		if _, ok := s.containers[name]; ok {
			return &target.ExecResult{ExitCode: 125, Stderr: "Conflict. The container name is already in use"}
		}
		s.containers[name] = "running"
		return &target.ExecResult{Stdout: "deadbeef\n"}
	case "inspect":
		st, ok := s.containers[last]
		if !ok {
			return notFound("container")
		}
		return &target.ExecResult{Stdout: st + "|0|false|ton618-m-m1|\n"}
	case "start":
		if _, ok := s.containers[last]; !ok {
			return notFound("container")
		}
		s.containers[last] = "running"
	case "stop":
		if _, ok := s.containers[last]; !ok {
			return notFound("container")
		}
		s.containers[last] = "exited"
	case "rm":
		if _, ok := s.containers[last]; !ok {
			return notFound("container")
		}
		delete(s.containers, last)
	}
	return &target.ExecResult{}
}

func argAfter(args []string, flag string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			return args[i+1]
		}
	}
	return ""
}

func newTestProvider(t *testing.T, respond func([]string) *target.ExecResult, opts ...Option) (*Provider, *recordingTarget, *fakeNode) {
	t.Helper()
	rec := &recordingTarget{respond: respond}
	fn := &fakeNode{id: DefaultPoolNodeID, tgt: rec}
	cfg := config.MachinesConfig{MaxLocalMemoryMB: 1536}
	return New(fakeLookup{DefaultPoolNodeID: fn}, cfg, opts...), rec, fn
}

func TestCreateBuildsDockerRun(t *testing.T) {
	sim := newScripted()
	p, rec, fn := newTestProvider(t, sim.respond, WithScope("w1"))

	req := machines.CreateRequest{
		MachineID:      "m1",
		WorkspaceID:    "ws1",
		Generation:     3,
		Size:           machines.Sizes[1], // medium: 2 vCPU / 8 GB
		EffectiveCPU:   1.5,
		EffectiveMemMB: 1024,
		Env:            map[string]string{"TON618_NODE_TOKEN": "ton_nt_secret", "TON618_SERVER_WS": "ws://host.docker.internal:8651/ws/nodes"},
		Labels:         map[string]string{"ton618.test": "w1", LabelMachine: "spoofed"},
	}
	st, err := p.Create(context.Background(), req)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if st.State != machines.InstanceRunning || st.ProviderRef != "local-node/ton618-m-m1-g3" || st.VolumeRef != "ton618-m-m1" {
		t.Fatalf("unexpected status %+v", st)
	}
	if fn.cfg.Kind != protocol.TargetKindLocal || fn.cfg.NodeID != DefaultPoolNodeID {
		t.Fatalf("docker must run through the pool node's local target, got %+v", fn.cfg)
	}

	vol := rec.argsOf("volume")
	if len(vol) != 1 || vol[0][len(vol[0])-1] != "ton618-m-m1" || !strings.Contains(strings.Join(vol[0], " "), "--label ton618.managed=true") {
		t.Fatalf("volume create args = %v", vol)
	}

	runs := rec.argsOf("run")
	if len(runs) != 1 {
		t.Fatalf("expected one docker run, got %d", len(runs))
	}
	run := strings.Join(runs[0], " ")
	for _, want := range []string{
		"run -d --name ton618-m-m1-g3",
		"--label ton618.managed=true",
		"--label ton618.machine=m1",
		"--label ton618.generation=3",
		"--label ton618.workspace=ws1",
		"--label ton618.scope=w1",
		"--label ton618.test=w1",
		"--cpus 1.5",
		"--memory 1024m",
		"--add-host host.docker.internal:host-gateway",
		"-v ton618-m-m1:/workspace",
		"-e TON618_NODE_TOKEN",
		"-e TON618_NODE_ID",
		"-e TON618_MACHINE_GENERATION",
	} {
		if !strings.Contains(run, want) {
			t.Errorf("docker run missing %q\n%s", want, run)
		}
	}
	if strings.Contains(run, "spoofed") {
		t.Errorf("request labels must not override identity labels: %s", run)
	}
	if strings.Contains(run, "ton_nt_secret") {
		t.Errorf("secrets must not appear on the docker command line: %s", run)
	}
	if !strings.HasSuffix(run, " "+DefaultImage) {
		t.Errorf("image must be the last arg: %s", run)
	}
	call, _ := rec.callFor("run")
	if call.Env["TON618_NODE_TOKEN"] != "ton_nt_secret" || call.Env["TON618_NODE_ID"] != "machine-m1" ||
		call.Env["TON618_MACHINE_ID"] != "m1" || call.Env["TON618_MACHINE_GENERATION"] != "3" || call.Env["TON618_WORKSPACE_ID"] != "ws1" {
		t.Errorf("docker run env = %v", call.Env)
	}

	// Idempotent: a second Create of the same generation inspects and returns.
	if _, err := p.Create(context.Background(), req); err != nil {
		t.Fatalf("second Create: %v", err)
	}
	if n := len(rec.argsOf("run")); n != 1 {
		t.Fatalf("second Create ran docker run again (%d runs)", n)
	}
}

func TestCreateUsesSnapshotVolumeRefAndClamps(t *testing.T) {
	sim := newScripted()
	sim.images["ton618/prebuild:env-1"] = true
	p, rec, _ := newTestProvider(t, sim.respond)

	_, err := p.Create(context.Background(), machines.CreateRequest{
		MachineID:      "m1",
		Generation:     1,
		Size:           machines.Sizes[2], // large: 4 vCPU / 16 GB
		Image:          "ton618/machine:latest",
		NativeSnapshot: "ton618/prebuild:env-1",
		VolumeRef:      "kept-volume",
		PoolNodeID:     DefaultPoolNodeID,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	run := strings.Join(rec.argsOf("run")[0], " ")
	if !strings.HasSuffix(run, " ton618/prebuild:env-1") {
		t.Errorf("NativeSnapshot must win over Image: %s", run)
	}
	if !strings.Contains(run, "-v kept-volume:/workspace") {
		t.Errorf("VolumeRef must be reused: %s", run)
	}
	// Host reports 2 CPUs / ~2.8 GiB: cpu clamps to host ceiling (2), memory to explicit MaxLocalMemoryMB (1536).
	if !strings.Contains(run, "--cpus 2 ") || !strings.Contains(run, "--memory 1536m") {
		t.Errorf("expected clamped resources: %s", run)
	}
}

func TestCreateMissingImageFailsWithHint(t *testing.T) {
	sim := newScripted()
	delete(sim.images, DefaultImage)
	p, _, _ := newTestProvider(t, func(args []string) *target.ExecResult {
		if args[0] == "pull" {
			return &target.ExecResult{ExitCode: 1, Stderr: "Error response from daemon: EOF"}
		}
		return sim.respond(args)
	})
	_, err := p.Create(context.Background(), machines.CreateRequest{MachineID: "m1", Generation: 1, EffectiveCPU: 1, EffectiveMemMB: 512})
	if err == nil || !strings.Contains(err.Error(), "make machine-image") {
		t.Fatalf("expected build hint, got %v", err)
	}
}

func TestLifecycleCommands(t *testing.T) {
	sim := newScripted()
	sim.containers["ton618-m-m1-g2"] = "running"
	p, rec, _ := newTestProvider(t, sim.respond)
	inst := machines.Instance{MachineID: "m1", Generation: 2, ProviderRef: "local-node/ton618-m-m1-g2", VolumeRef: "ton618-m-m1"}
	ctx := context.Background()

	if err := p.Stop(ctx, inst); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if got := strings.Join(rec.argsOf("stop")[0], " "); got != "stop -t 10 ton618-m-m1-g2" {
		t.Errorf("stop args = %q", got)
	}
	st, err := p.Inspect(ctx, inst)
	if err != nil || st.State != machines.InstanceStopped {
		t.Fatalf("Inspect after stop = %+v, %v", st, err)
	}
	if st, err = p.Start(ctx, inst); err != nil || st.State != machines.InstanceRunning {
		t.Fatalf("Start = %+v, %v", st, err)
	}

	// Destroy keeping the volume removes only the container.
	if err := p.Destroy(ctx, inst, true); err != nil {
		t.Fatalf("Destroy(keep): %v", err)
	}
	if got := strings.Join(rec.argsOf("rm")[0], " "); got != "rm -f ton618-m-m1-g2" {
		t.Errorf("rm args = %q", got)
	}
	if n := len(rec.argsOf("volume")); n != 0 {
		t.Errorf("Destroy(keepVolume) touched volumes: %v", rec.argsOf("volume"))
	}
	if st, err = p.Inspect(ctx, inst); err != nil || st.State != machines.InstanceMissing {
		t.Fatalf("Inspect after destroy = %+v, %v", st, err)
	}
	// Stop/Destroy of a missing container are no-ops; Start reports missing.
	if err := p.Stop(ctx, inst); err != nil {
		t.Errorf("Stop(missing): %v", err)
	}
	if err := p.Destroy(ctx, inst, false); err != nil {
		t.Errorf("Destroy(missing): %v", err)
	}
	if got := strings.Join(rec.argsOf("volume")[0], " "); got != "volume rm -f ton618-m-m1" {
		t.Errorf("volume rm args = %q", got)
	}
	if _, err := p.Start(ctx, inst); !errors.Is(err, ErrContainerMissing) {
		t.Errorf("Start(missing) err = %v", err)
	}
	if err := p.DeleteVolume(ctx, "ton618-m-m1", ""); err != nil {
		t.Errorf("DeleteVolume: %v", err)
	}
}

func TestVolumeExists(t *testing.T) {
	p, rec, _ := newTestProvider(t, func(args []string) *target.ExecResult {
		if len(args) >= 2 && args[0] == "volume" && args[1] == "inspect" {
			switch args[len(args)-1] {
			case "ton618-m-m1":
				return &target.ExecResult{Stdout: "ton618-m-m1\n"}
			case "ton618-m-gone":
				return notFound("volume")
			default:
				return &target.ExecResult{ExitCode: 1, Stderr: "Cannot connect to the Docker daemon"}
			}
		}
		return nil
	})
	ctx := context.Background()
	if ok, err := p.VolumeExists(ctx, "ton618-m-m1", ""); err != nil || !ok {
		t.Fatalf("existing volume = %v, %v", ok, err)
	}
	if got := strings.Join(rec.argsOf("volume")[0], " "); got != "volume inspect --format {{.Name}} ton618-m-m1" {
		t.Errorf("volume inspect args = %q", got)
	}
	if ok, err := p.VolumeExists(ctx, "ton618-m-gone", ""); err != nil || ok {
		t.Fatalf("missing volume = %v, %v", ok, err)
	}
	if _, err := p.VolumeExists(ctx, "ton618-m-x", ""); err == nil {
		t.Fatal("a docker failure must be an error, not a missing volume")
	}
	if ok, err := p.VolumeExists(ctx, " ", ""); err != nil || ok {
		t.Fatalf("empty ref = %v, %v", ok, err)
	}
}

func TestInstanceWithoutRefDerivesContainer(t *testing.T) {
	sim := newScripted()
	sim.containers["ton618-m-m9-g4"] = "exited"
	p, rec, _ := newTestProvider(t, sim.respond)
	st, err := p.Inspect(context.Background(), machines.Instance{MachineID: "m9", Generation: 4})
	if err != nil || st.State != machines.InstanceStopped || st.ProviderRef != "local-node/ton618-m-m9-g4" {
		t.Fatalf("Inspect = %+v, %v", st, err)
	}
	if got := rec.argsOf("inspect")[0]; got[len(got)-1] != "ton618-m-m9-g4" {
		t.Errorf("inspect target = %v", got)
	}
}

func TestListParsesManagedContainers(t *testing.T) {
	p, rec, _ := newTestProvider(t, func(args []string) *target.ExecResult {
		if args[0] == "ps" {
			return &target.ExecResult{Stdout: "ton618-m-a-g1|running|a|ton618-m-a|Up 2 minutes\n" +
				"ton618-m-b-g7|exited|b|ton618-m-b|Exited (0) 1 hour ago\n"}
		}
		return nil
	}, WithScope("w1"))
	list, err := p.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 2 || list[0].ProviderRef != "local-node/ton618-m-a-g1" || list[0].State != machines.InstanceRunning ||
		list[1].State != machines.InstanceStopped || list[1].VolumeRef != "ton618-m-b" {
		t.Fatalf("List = %+v", list)
	}
	ps := strings.Join(rec.argsOf("ps")[0], " ")
	if !strings.Contains(ps, "--filter label=ton618.managed=true") || !strings.Contains(ps, "--filter label=ton618.scope=w1") {
		t.Errorf("ps filters = %s", ps)
	}
	if id, gen, ok := ParseContainerName("ton618-m-b-g7"); !ok || id != "b" || gen != 7 {
		t.Errorf("ParseContainerName = %q %d %v", id, gen, ok)
	}
	if _, _, ok := ParseContainerName("other"); ok {
		t.Error("ParseContainerName accepted a foreign name")
	}
}

func TestUnscopedListIgnoresScopedContainers(t *testing.T) {
	p, _, _ := newTestProvider(t, func(args []string) *target.ExecResult {
		if args[0] == "ps" {
			return &target.ExecResult{Stdout: "ton618-m-a-g1|running|a|ton618-m-a|Up 2m|\n" +
				"ton618-m-b-g2|running|b|ton618-m-b|Up 1m|srv-deadbeef1234\n"}
		}
		return nil
	})
	list, err := p.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 || list[0].ProviderRef != "local-node/ton618-m-a-g1" {
		t.Fatalf("unscoped List must skip scoped containers, got %+v", list)
	}
}

func TestSnapshotCommitsAndResetsRuntimeEnv(t *testing.T) {
	p, rec, _ := newTestProvider(t, func(args []string) *target.ExecResult {
		switch {
		case args[0] == "inspect":
			return &target.ExecResult{Stdout: "ton618/machine:latest\n" + `["PATH=/usr/bin","TON618_NODE_TOKEN=ton_nt_x","HOME=/home/user"]` + "\n"}
		case args[0] == "image" && args[2] == "--format" && args[3] == "{{json .Config.Env}}":
			return &target.ExecResult{Stdout: `["PATH=/usr/bin","HOME=/home/user"]`}
		case args[0] == "image" && args[3] == "{{.Size}}":
			return &target.ExecResult{Stdout: "123456\n"}
		}
		return nil
	})
	ref, err := p.Snapshot(context.Background(), machines.Instance{MachineID: "m1", Generation: 1}, "env 1/v2")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if ref.Ref != "ton618/prebuild:env-1-v2" || ref.SizeBytes != 123456 {
		t.Fatalf("ref = %+v", ref)
	}
	execs := rec.argsOf("exec")
	if len(execs) != 2 || !strings.Contains(strings.Join(execs[0], " "), WorkspaceSeedDir) || execs[1][len(execs[1])-1] != WorkspaceSeedDir {
		t.Errorf("expected stage + cleanup exec, got %v", execs)
	}
	commit := strings.Join(rec.argsOf("commit")[0], " ")
	if commit != `commit --change ENV TON618_NODE_TOKEN="" ton618-m-m1-g1 ton618/prebuild:env-1-v2` {
		t.Errorf("commit args = %q", commit)
	}

	if err := p.DeleteSnapshot(context.Background(), ref.Ref); err != nil {
		t.Fatalf("DeleteSnapshot: %v", err)
	}
	if got := strings.Join(rec.argsOf("rmi")[0], " "); got != "rmi ton618/prebuild:env-1-v2" {
		t.Errorf("rmi args = %q", got)
	}
}

func TestAvailableAndCapabilities(t *testing.T) {
	p, _, _ := newTestProvider(t, func(args []string) *target.ExecResult {
		return &target.ExecResult{ExitCode: 1, Stderr: "Cannot connect to the Docker daemon"}
	})
	if err := p.Available(context.Background()); err == nil || !strings.Contains(err.Error(), "Cannot connect") {
		t.Fatalf("Available = %v", err)
	}
	offline := New(fakeLookup{}, config.MachinesConfig{DockerPoolNodes: "pool-a, pool-b"})
	if offline.DefaultPoolNode() != "pool-a" {
		t.Errorf("default pool = %s", offline.DefaultPoolNode())
	}
	if err := offline.Available(context.Background()); !errors.Is(err, node.ErrNodeUnavailable) {
		t.Errorf("Available(offline pool) = %v", err)
	}
	c := p.Capabilities()
	if !c.PersistentDisk || !c.StopStart || !c.NativeSnapshot || !c.Local || c.SnapshotTTL != "" || c.MaxVCPU != 0 || c.MaxMemoryGB != 0 {
		t.Errorf("capabilities = %+v", c)
	}
	if p.ID() != machines.ProviderDocker {
		t.Errorf("ID = %s", p.ID())
	}
}

func TestClampResources(t *testing.T) {
	small, _ := machines.SizeByID("small")
	medium, _ := machines.SizeByID("medium")
	large, _ := machines.SizeByID("large")
	ultra, _ := machines.SizeByID("ultra")
	noCap := config.MachinesConfig{}

	cases := []struct {
		name          string
		size          machines.Size
		cfg           config.MachinesConfig
		hostCPU, host int
		wantCPU       float64
		wantMem       int
	}{
		{"big host honors large verbatim", large, noCap, 16, 65536, 4, 16384},
		{"big host honors ultra verbatim", ultra, noCap, 16, 65536, 8, 32768},
		{"colima 2c/3g caps only at host ceiling for small", small, noCap, 2, 2899, 1, 2899},
		{"colima 2c/3g caps only at host ceiling for large", large, noCap, 2, 2899, 2, 2899},
		{"single cpu host caps at 1", medium, noCap, 1, 2899, 1, 2899},
		{"explicit cpu and memory caps apply", ultra, config.MachinesConfig{MaxLocalCPU: 1.5, MaxLocalMemoryMB: 1536}, 8, 65536, 1.5, 1536},
		{"explicit cpu cap never exceeds host", ultra, config.MachinesConfig{MaxLocalCPU: 32, MaxLocalMemoryMB: 1536}, 4, 65536, 4, 1536},
		{"explicit memory cap never exceeds host", small, config.MachinesConfig{MaxLocalMemoryMB: 8192}, 2, 2048, 1, 2048},
		{"unknown host uses requested size verbatim", medium, noCap, 0, 0, 2, 8192},
		{"unknown host respects explicit memory cap", medium, config.MachinesConfig{MaxLocalMemoryMB: 1536}, 0, 0, 2, 1536},
	}
	for _, tc := range cases {
		cpu, mem := ClampResources(tc.size, tc.cfg, tc.hostCPU, tc.host)
		if cpu != tc.wantCPU || mem != tc.wantMem {
			t.Errorf("%s: ClampResources = (%v, %d), want (%v, %d)", tc.name, cpu, mem, tc.wantCPU, tc.wantMem)
		}
	}
}

func TestRefHelpers(t *testing.T) {
	if pool, c := ParseRef("pool-1/ton618-m-x-g1"); pool != "pool-1" || c != "ton618-m-x-g1" {
		t.Errorf("ParseRef = %q %q", pool, c)
	}
	if pool, c := ParseRef("ton618-m-x-g1"); pool != "" || c != "ton618-m-x-g1" {
		t.Errorf("ParseRef bare = %q %q", pool, c)
	}
	if got := sanitizeTag("..bad tag:1"); got != "bad-tag-1" {
		t.Errorf("sanitizeTag = %q", got)
	}
	for status, want := range map[string]machines.InstanceState{
		"running": machines.InstanceRunning, "created": machines.InstanceCreating, "exited": machines.InstanceStopped,
		"paused": machines.InstanceStopped, "dead": machines.InstanceFailed, "removing": machines.InstanceDestroyed,
	} {
		if got := mapState(status); got != want {
			t.Errorf("mapState(%s) = %s, want %s", status, got, want)
		}
	}
}
