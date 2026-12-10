package docker

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/node"
)

// TestDockerProviderIntegration drives a real Docker daemon through the embedded node:
// Create → running → Stop → Start → Destroy(keepVolume) → Create (gen 2) on the same volume
// sees a file written by gen 1 → Destroy → DeleteVolume. Gated by TON618_DOCKER_TESTS=1 and
// needs ton618/machine:latest (`make machine-image`).
func TestDockerProviderIntegration(t *testing.T) {
	if os.Getenv("TON618_DOCKER_TESTS") != "1" {
		t.Skip("set TON618_DOCKER_TESTS=1 to run docker integration tests")
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker CLI not found")
	}
	image := os.Getenv("TON618_MACHINE_IMAGE")
	if image == "" {
		image = DefaultImage
	}
	if err := exec.Command("docker", "image", "inspect", image).Run(); err != nil {
		t.Skipf("image %s not built (make machine-image): %v", image, err)
	}

	hub := node.NewNodeHub("default", nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(DefaultPoolNodeID, "default", "", t.TempDir()))
	p := New(hub, config.MachinesConfig{Image: image, MaxLocalMemoryMB: 512}, WithScope("w1-test"))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := p.Available(ctx); err != nil {
		t.Skipf("docker unavailable: %v", err)
	}

	machineID := "w1it" + strings.ReplaceAll(time.Now().UTC().Format("150405.000"), ".", "")
	volume := VolumeName(machineID)
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), time.Minute)
		defer ccancel()
		for g := int64(1); g <= 2; g++ {
			_ = exec.CommandContext(cctx, "docker", "rm", "-f", ContainerName(machineID, g)).Run()
		}
		_ = exec.CommandContext(cctx, "docker", "volume", "rm", "-f", volume).Run()
	})

	small, _ := machines.SizeByID("small")
	cpu, mem := p.EffectiveResources(ctx, "", small)
	if mem != 512 || cpu <= 0 {
		t.Fatalf("EffectiveResources = %v CPU, %d MB", cpu, mem)
	}
	req := machines.CreateRequest{
		MachineID:      machineID,
		WorkspaceID:    "default",
		Generation:     1,
		Size:           small,
		EffectiveCPU:   0.5,
		EffectiveMemMB: 512,
		Image:          image,
		// No server listens here: the daemon keeps retrying, which is fine for lifecycle tests.
		Env:    map[string]string{"TON618_SERVER_WS": "ws://127.0.0.1:9/ws/nodes", "TON618_NODE_TOKEN": "ton_nt_it"},
		Labels: map[string]string{"ton618.test": "w1"},
	}

	st, err := p.Create(ctx, req)
	if err != nil {
		t.Fatalf("Create gen1: %v", err)
	}
	if st.State != machines.InstanceRunning || st.VolumeRef != volume || st.ProviderRef != FormatRef(DefaultPoolNodeID, ContainerName(machineID, 1)) {
		t.Fatalf("Create gen1 status = %+v", st)
	}
	inst := machines.Instance{MachineID: machineID, Generation: 1, ProviderRef: st.ProviderRef, VolumeRef: st.VolumeRef}

	// Labels, limits and the token-free command line.
	out, err := exec.CommandContext(ctx, "docker", "inspect", "--format",
		`{{index .Config.Labels "ton618.test"}} {{index .Config.Labels "ton618.machine"}} {{index .Config.Labels "ton618.generation"}} {{.HostConfig.Memory}} {{.HostConfig.NanoCpus}}`,
		ContainerName(machineID, 1)).Output()
	if err != nil || strings.TrimSpace(string(out)) != "w1 "+machineID+" 1 536870912 500000000" {
		t.Fatalf("container config = %q (%v)", out, err)
	}

	// Idempotent Create returns the same running instance.
	if again, err := p.Create(ctx, req); err != nil || again.ProviderRef != st.ProviderRef || again.State != machines.InstanceRunning {
		t.Fatalf("idempotent Create = %+v, %v", again, err)
	}

	// Write a file to the volume as the machine user.
	if out, err := exec.CommandContext(ctx, "docker", "exec", ContainerName(machineID, 1), "sh", "-c",
		"echo from-gen1 > /workspace/marker.txt && id -un && test -d /workspace/.ton618/claude").CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "user" {
		t.Fatalf("write marker: %q (%v)", out, err)
	}

	if list, err := p.List(ctx); err != nil || !containsRef(list, st.ProviderRef) {
		t.Fatalf("List = %+v, %v", list, err)
	}

	if err := p.Stop(ctx, inst); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if got, err := p.Inspect(ctx, inst); err != nil || got.State != machines.InstanceStopped {
		t.Fatalf("Inspect after Stop = %+v, %v", got, err)
	}
	if got, err := p.Start(ctx, inst); err != nil || got.State != machines.InstanceRunning {
		t.Fatalf("Start = %+v, %v", got, err)
	}

	// Hibernate: remove the container, keep the volume.
	if err := p.Destroy(ctx, inst, true); err != nil {
		t.Fatalf("Destroy(keepVolume): %v", err)
	}
	if got, err := p.Inspect(ctx, inst); err != nil || got.State != machines.InstanceMissing {
		t.Fatalf("Inspect after Destroy = %+v, %v", got, err)
	}

	// Wake: generation 2 on the kept volume sees the marker.
	req2 := req
	req2.Generation = 2
	req2.VolumeRef = volume
	st2, err := p.Create(ctx, req2)
	if err != nil || st2.State != machines.InstanceRunning || st2.VolumeRef != volume {
		t.Fatalf("Create gen2 = %+v, %v", st2, err)
	}
	if out, err := exec.CommandContext(ctx, "docker", "exec", ContainerName(machineID, 2), "cat", "/workspace/marker.txt").CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "from-gen1" {
		t.Fatalf("gen2 marker = %q (%v)", out, err)
	}

	// Reclaim: destroy the instance and delete the volume.
	inst2 := machines.Instance{MachineID: machineID, Generation: 2, ProviderRef: st2.ProviderRef, VolumeRef: volume}
	if err := p.Destroy(ctx, inst2, true); err != nil {
		t.Fatalf("Destroy gen2: %v", err)
	}
	if err := p.DeleteVolume(ctx, volume, ""); err != nil {
		t.Fatalf("DeleteVolume: %v", err)
	}
	if err := exec.CommandContext(ctx, "docker", "volume", "inspect", volume).Run(); err == nil {
		t.Fatalf("volume %s still exists after DeleteVolume", volume)
	}
	if err := p.DeleteVolume(ctx, volume, ""); err != nil {
		t.Fatalf("DeleteVolume twice: %v", err)
	}
}

func containsRef(list []machines.InstanceStatus, ref string) bool {
	for _, st := range list {
		if st.ProviderRef == ref {
			return true
		}
	}
	return false
}

// TestDockerSnapshotIntegration commits a running machine (native snapshot) and creates a new
// machine from it on a fresh volume: the workspace is seeded from the snapshot, minus
// /workspace/.ton618, and the source container's runtime env (node token) is not in the image.
func TestDockerSnapshotIntegration(t *testing.T) {
	if os.Getenv("TON618_DOCKER_TESTS") != "1" {
		t.Skip("set TON618_DOCKER_TESTS=1 to run docker integration tests")
	}
	if err := exec.Command("docker", "image", "inspect", DefaultImage).Run(); err != nil {
		t.Skipf("image %s not built (make machine-image): %v", DefaultImage, err)
	}
	hub := node.NewNodeHub("default", nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(DefaultPoolNodeID, "default", "", t.TempDir()))
	p := New(hub, config.MachinesConfig{MaxLocalMemoryMB: 512}, WithScope("w1-test"))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	src := "w1snap" + strings.ReplaceAll(time.Now().UTC().Format("150405.000"), ".", "")
	dst := src + "b"
	tag := SnapshotRepository + ":" + src
	t.Cleanup(func() {
		for _, id := range []string{src, dst} {
			_ = exec.Command("docker", "rm", "-f", ContainerName(id, 1)).Run()
			_ = exec.Command("docker", "volume", "rm", "-f", VolumeName(id)).Run()
		}
		_ = exec.Command("docker", "rmi", tag).Run()
	})

	req := machines.CreateRequest{
		MachineID: src, Generation: 1, EffectiveCPU: 0.5, EffectiveMemMB: 512,
		Env:    map[string]string{"TON618_SERVER_WS": "ws://127.0.0.1:9/ws/nodes", "TON618_NODE_TOKEN": "ton_nt_secret"},
		Labels: map[string]string{"ton618.test": "w1"},
	}
	st, err := p.Create(ctx, req)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if out, err := exec.Command("docker", "exec", ContainerName(src, 1), "sh", "-c",
		"mkdir -p /workspace/repo && echo snap > /workspace/repo/f && echo private > /workspace/.ton618/claude/s.jsonl").CombinedOutput(); err != nil {
		t.Fatalf("prepare workspace: %s %v", out, err)
	}
	ref, err := p.Snapshot(ctx, machines.Instance{MachineID: src, Generation: 1, ProviderRef: st.ProviderRef}, src)
	if err != nil || ref.Ref != tag || ref.SizeBytes <= 0 {
		t.Fatalf("Snapshot = %+v, %v", ref, err)
	}
	if env, _ := exec.Command("docker", "image", "inspect", "--format", "{{json .Config.Env}}", tag).Output(); strings.Contains(string(env), "ton_nt_secret") {
		t.Fatalf("node token leaked into snapshot image env: %s", env)
	}

	req2 := req
	req2.MachineID = dst
	req2.NativeSnapshot = tag
	if _, err := p.Create(ctx, req2); err != nil {
		t.Fatalf("Create from snapshot: %v", err)
	}
	out, err := exec.Command("docker", "exec", ContainerName(dst, 1), "sh", "-c",
		"cat /workspace/repo/f; stat -c %U /workspace/repo; ls /workspace/.ton618/claude").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "snap\nuser" {
		t.Fatalf("restored workspace = %q (%v)", out, err)
	}
	if err := p.Destroy(ctx, machines.Instance{MachineID: dst, Generation: 1}, false); err != nil {
		t.Fatalf("Destroy: %v", err)
	}
	if err := p.DeleteSnapshot(ctx, tag); err != nil {
		t.Fatalf("DeleteSnapshot: %v", err)
	}
	if err := exec.Command("docker", "image", "inspect", tag).Run(); err == nil {
		t.Fatalf("snapshot %s still present", tag)
	}
}
