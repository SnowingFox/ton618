package lifecycle

import (
	"context"
	"encoding/json"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// tsKeys extracts an interface's field names from packages/core/protocol/machines.ts,
// following `extends` (same approach as telemetry's adminTSKeys).
func tsKeys(t *testing.T, iface string) []string {
	t.Helper()
	raw, err := os.ReadFile("../../../../packages/core/protocol/machines.ts")
	if err != nil {
		t.Fatalf("read machines.ts: %v", err)
	}
	src := string(raw)
	start := strings.Index(src, "export interface "+iface+" ")
	if start < 0 {
		t.Fatalf("interface %s not found", iface)
	}
	open := strings.Index(src[start:], "{") + start
	var keys []string
	if head := src[start:open]; strings.Contains(head, " extends ") {
		parent := strings.TrimSpace(head[strings.Index(head, " extends ")+len(" extends "):])
		keys = append(keys, tsKeys(t, parent)...)
	}
	depth := 1
	for _, line := range strings.Split(src[open+1:], "\n") {
		trimmed := strings.TrimSpace(line)
		if depth == 1 && trimmed != "" && !strings.HasPrefix(trimmed, "/") && !strings.HasPrefix(trimmed, "*") {
			if i := strings.IndexAny(trimmed, "?:"); i > 0 {
				keys = append(keys, trimmed[:i])
			}
		}
		depth += strings.Count(line, "{") - strings.Count(line, "}")
		if depth <= 0 {
			break
		}
	}
	return keys
}

func goKeys(t *testing.T, v any) []string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func assertSameKeys(t *testing.T, name string, goK, tsK []string) {
	t.Helper()
	sort.Strings(goK)
	sort.Strings(tsK)
	if strings.Join(goK, ",") != strings.Join(tsK, ",") {
		t.Fatalf("%s JSON keys differ from machines.ts\n go: %v\n ts: %v", name, goK, tsK)
	}
}

func TestMachineDetailJSONMatchesProtocolTS(t *testing.T) {
	now := time.Now().UTC()
	sec := int64(30)
	inst := machines.Instance{ID: "i", MachineID: "m", Generation: 1, Provider: "docker", ProviderRef: "r", VolumeRef: "v", State: "running", StartedAt: &now, StoppedAt: &now, Error: "e", CreatedAt: now}
	full := MachineDetail{
		Machine: machines.Machine{
			ID: "m", WorkspaceID: "w", OwnerUserID: "u", ProjectID: "p", ThreadID: "th", EnvironmentID: "e", TargetID: "t", NodeID: "n", Name: "n",
			Provider: "docker", PoolNodeID: "pool", Size: "small", Image: "img", State: "ready", StateReason: "r", StateVersion: 1,
			Generation: 1, DesiredState: "ready", KeepAwakeUntil: &now, LastActiveAt: now, AwakeSince: &now, SleptAt: &now,
			HibernatedAt: &now, ReclaimedAt: &now, LastCheckpointID: "c", PrebuildID: "pb", Error: "e",
			Metadata: map[string]string{"a": "b"}, CreatedAt: now, UpdatedAt: now,
		},
		DisplayStatus: DisplayIdle, ActiveLeases: []machines.Lease{}, Instance: &inst, Instances: []machines.Instance{inst},
		Checkpoints: []machines.Checkpoint{{ID: "c"}}, SleepsInSeconds: &sec, HibernatesAt: &now, ReclaimsAt: &now,
		ThreadIDs: []string{"th"}, LatestMetrics: &telemetry.MetricSample{MachineID: "m"},
		ThreadTitle: "t", ThreadLastActivityAt: &now, Checkpoint: &machines.Checkpoint{ID: "c"}, CheckpointExpiresAt: &now,
	}
	assertSameKeys(t, "MachineDetail", goKeys(t, full), tsKeys(t, "MachineDetail"))

	maxUntil := now
	lease := machines.Lease{ID: "l", MachineID: "m", Kind: "manual", Holder: "h", Generation: 1, ExpiresAt: now, MaxUntil: &maxUntil, ReleasedAt: &now, CreatedAt: now}
	assertSameKeys(t, "MachineLease", goKeys(t, lease), tsKeys(t, "MachineLease"))
	assertSameKeys(t, "MachineInstance", goKeys(t, inst), tsKeys(t, "MachineInstance"))
	cp := machines.Checkpoint{ID: "c", MachineID: "m", ThreadID: "th", Kind: "portable", Generation: 1, Reason: "r", Format: 2,
		ManifestKey: "k", ObjectKey: "o", NativeRef: "n", ContentHash: "h", BaseCommit: "b", EnvVersion: 1, SizeBytes: 1, FileCount: 1,
		Summary: &machines.CheckpointSummary{}, Status: "committed", Error: "e", ExpiresAt: &now, SupersededAt: &now, ExpiredAt: &now, CreatedAt: now}
	assertSameKeys(t, "MachineCheckpoint", goKeys(t, cp), tsKeys(t, "MachineCheckpoint"))
}

func TestMachineDetailEmptySlicesAndNullSleep(t *testing.T) {
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	ctx := context.Background()
	d, err := h.c.Create(ctx, CreateInput{Name: "x"})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(d)
	s := string(raw)
	for _, want := range []string{`"activeLeases":[]`, `"threadIds":[]`, `"sleepsInSeconds":null`, `"displayStatus":"sleeping"`} {
		if !strings.Contains(s, want) {
			t.Fatalf("detail JSON missing %s: %s", want, s)
		}
	}
	if strings.Contains(s, `"instances"`) || strings.Contains(s, `"checkpoints"`) {
		t.Fatalf("list-shaped detail must omit instances/checkpoints: %s", s)
	}
	full, err := h.c.Detail(ctx, d.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(full)
	if !strings.Contains(string(raw), `"instances":[]`) || !strings.Contains(string(raw), `"checkpoints":[]`) {
		t.Fatalf("full detail must carry empty arrays: %s", raw)
	}
}

func TestMachinesConfigJSONMatchesProtocolTS(t *testing.T) {
	h := newHarness(t, machines.ProviderCloudflare, cloudflareCaps, nil)
	h.bill.setAdmit(func(size string) billing.Admission {
		if size == "hyper" {
			return billing.Admission{Code: "plan_size_locked", Message: "needs Max"}
		}
		return billing.Admission{Allowed: true}
	})
	cfg := h.c.Config(context.Background(), "")
	assertSameKeys(t, "MachinesConfig", goKeys(t, cfg), tsKeys(t, "MachinesConfig"))
	assertSameKeys(t, "MachinePolicy", goKeys(t, cfg.Policy), tsKeys(t, "MachinePolicy"))
	prov := cfg.Providers[0]
	prov.Error = "x"
	assertSameKeys(t, "MachineProviderInfo", goKeys(t, prov), tsKeys(t, "MachineProviderInfo"))
	assertSameKeys(t, "MachineProviderInfo.capabilities", goKeys(t, prov.Capabilities),
		[]string{"persistentDisk", "stopStart", "nativeSnapshot", "snapshotTtl", "memorySnapshot", "portForward", "maxVcpu", "maxMemoryGb", "maxDiskGb", "sizes", "managedLifecycle", "local"})
	size := SizeView{Size: machines.Sizes[0], Locked: true, LockedReason: "x"}
	assertSameKeys(t, "MachineSize", goKeys(t, size), tsKeys(t, "MachineSize"))

	if !cfg.Providers[0].IsDefault || !cfg.Providers[0].Available || cfg.DefaultProvider != machines.ProviderCloudflare {
		t.Fatalf("providers: %+v", cfg.Providers)
	}
	locked := map[string]bool{}
	for _, s := range cfg.Sizes {
		locked[s.ID] = s.Locked
	}
	// hyper: plan-locked; ultra/bigguy: no provider offers them; small/medium: open.
	if locked["small"] || locked["medium"] || !locked["ultra"] || !locked["hyper"] || !locked["bigguy"] {
		t.Fatalf("size locks: %v", locked)
	}
	if cfg.Policy.IdleSleepAfterSeconds != 120 || cfg.Policy.RunLeaseMaxSeconds != 6*3600 || cfg.Policy.CheckpointTTLSeconds != 7*86400 {
		t.Fatalf("policy: %+v", cfg.Policy)
	}
}
