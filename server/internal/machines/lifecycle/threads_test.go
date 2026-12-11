package lifecycle

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/machines"
)

// threadFakeStore adds the per-thread sandbox queries (ThreadStore) to fakeStore: threads with
// a target and machine id, as threads.target_id / threads.machine_id.
type threadFakeStore struct {
	*fakeStore
	tmu     sync.Mutex
	threads map[string]*fakeThread
}

type fakeThread struct {
	machines.ThreadInfo
	WorkspaceID, OwnerUserID, TargetID, MachineID string
}

func (s *threadFakeStore) GetMachineByThread(_ context.Context, threadID string) (machines.Machine, error) {
	s.fakeStore.mu.Lock()
	defer s.fakeStore.mu.Unlock()
	for _, id := range s.order {
		if m := s.machines[id]; m.ThreadID == threadID && threadID != "" && m.State != machines.StateDeleted {
			return m, nil
		}
	}
	return machines.Machine{}, notFound(threadID)
}

func (s *threadFakeStore) ListThreadsOnForeignMachines(_ context.Context) ([]machines.SharedMachineThread, error) {
	s.tmu.Lock()
	defer s.tmu.Unlock()
	s.fakeStore.mu.Lock()
	defer s.fakeStore.mu.Unlock()
	var out []machines.SharedMachineThread
	for _, th := range s.threads {
		if th.Archived {
			continue
		}
		for _, id := range s.order {
			m := s.machines[id]
			if m.State == machines.StateDeleted || m.ThreadID == "" || m.ThreadID == th.ID {
				continue
			}
			if m.ID == th.MachineID || (m.TargetID != "" && m.TargetID == th.TargetID) {
				out = append(out, machines.SharedMachineThread{
					ThreadID: th.ID, WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, OwnerUserID: th.OwnerUserID,
					MachineID: m.ID, Size: m.Size, Provider: string(m.Provider),
				})
			}
		}
	}
	return out, nil
}

func (s *threadFakeStore) MoveThreadToSandbox(_ context.Context, threadID, targetID, machineID string) error {
	s.tmu.Lock()
	defer s.tmu.Unlock()
	th, ok := s.threads[threadID]
	if !ok {
		return notFound(threadID)
	}
	th.TargetID, th.MachineID = targetID, machineID
	return nil
}

func (s *threadFakeStore) ThreadInfos(_ context.Context, ids []string) (map[string]machines.ThreadInfo, error) {
	s.tmu.Lock()
	defer s.tmu.Unlock()
	out := map[string]machines.ThreadInfo{}
	for _, id := range ids {
		if th, ok := s.threads[id]; ok {
			out[id] = th.ThreadInfo
		}
	}
	return out, nil
}

func newThreadHarness(t *testing.T) (*harness, *threadFakeStore) {
	t.Helper()
	h := newHarness(t, machines.ProviderDocker, dockerCaps, nil)
	ts := &threadFakeStore{fakeStore: h.store, threads: map[string]*fakeThread{}}
	h.c.store = ts
	return h, ts
}

func (s *threadFakeStore) addThread(id, title, targetID, machineID string) *fakeThread {
	s.tmu.Lock()
	defer s.tmu.Unlock()
	th := &fakeThread{ThreadInfo: machines.ThreadInfo{ID: id, Title: title, ProjectID: "p1", LastActivityAt: time.Now().UTC()},
		WorkspaceID: "default", OwnerUserID: "u1", TargetID: targetID, MachineID: machineID}
	s.threads[id] = th
	return th
}

func TestEnsureThreadSandboxesGivesEachSharedThreadItsOwn(t *testing.T) {
	h, ts := newThreadHarness(t)
	ctx := context.Background()

	shared, err := h.c.Create(ctx, CreateInput{Name: "shared", Size: "medium", ProjectID: "p1", ThreadID: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	ts.addThread("owner", "Owner thread", shared.TargetID, shared.ID)
	ts.addThread("guest-a", "Guest by target", shared.TargetID, "")
	ts.addThread("guest-b", "", "", shared.ID)
	archived := ts.addThread("archived", "Archived guest", shared.TargetID, shared.ID)
	archived.Archived = true

	moved, err := h.c.EnsureThreadSandboxes(ctx)
	if err != nil {
		t.Fatalf("EnsureThreadSandboxes: %v", err)
	}
	if moved != 2 {
		t.Fatalf("moved %d threads, want 2 (guest-a, guest-b)", moved)
	}
	seen := map[string]bool{shared.ID: true}
	for _, id := range []string{"guest-a", "guest-b"} {
		m, err := ts.GetMachineByThread(ctx, id)
		if err != nil {
			t.Fatalf("%s has no sandbox: %v", id, err)
		}
		if seen[m.ID] {
			t.Fatalf("%s shares sandbox %s", id, m.ID)
		}
		seen[m.ID] = true
		th := ts.threads[id]
		if th.TargetID != m.TargetID || th.MachineID != m.ID {
			t.Fatalf("%s not moved onto its sandbox: target %q machine %q", id, th.TargetID, th.MachineID)
		}
		if m.State != machines.StateSleeping || m.Size != "medium" || m.ProjectID != "p1" || m.Provider != machines.ProviderDocker {
			t.Fatalf("%s sandbox %+v: want sleeping medium docker in p1", id, m)
		}
	}
	if m, _ := ts.GetMachineByThread(ctx, "guest-a"); m.Name != "Guest by target" {
		t.Fatalf("sandbox name %q, want the thread title", m.Name)
	}
	if m, _ := ts.GetMachineByThread(ctx, "guest-b"); m.Name != DefaultSandboxName {
		t.Fatalf("untitled sandbox name %q", m.Name)
	}
	if ts.threads["owner"].TargetID != shared.TargetID || ts.threads["archived"].TargetID != shared.TargetID {
		t.Fatal("the owner and archived threads must stay where they are")
	}
	if creates, starts, _, _, _, _ := h.prov.snapshot(); len(creates) != 0 || starts != 0 {
		t.Fatalf("startup pass must not boot sandboxes: %d creates, %d starts", len(creates), starts)
	}
	if again, err := h.c.EnsureThreadSandboxes(ctx); err != nil || again != 0 {
		t.Fatalf("second pass moved %d (%v), want 0", again, err)
	}
}

func TestEnsureThreadSandboxReusesAndDeleteThreadSandbox(t *testing.T) {
	h, ts := newThreadHarness(t)
	ctx := context.Background()
	ts.addThread("t1", "One", "", "")
	ts.addThread("t2", "Two", "", "")

	first, created, err := h.c.EnsureThreadSandbox(ctx, CreateInput{ThreadID: "t1", Name: "One"})
	if err != nil || !created || first.ThreadID != "t1" {
		t.Fatalf("first EnsureThreadSandbox: %+v created=%v err=%v", first.Machine, created, err)
	}
	again, created, err := h.c.EnsureThreadSandbox(ctx, CreateInput{ThreadID: "t1", Name: "One"})
	if err != nil || created || again.ID != first.ID {
		t.Fatalf("EnsureThreadSandbox must reuse the thread's sandbox: %s vs %s created=%v err=%v", again.ID, first.ID, created, err)
	}
	if _, _, err := h.c.EnsureThreadSandbox(ctx, CreateInput{Name: "x"}); err == nil {
		t.Fatal("a sandbox without a thread must be refused")
	}
	// While the old sandbox is being deleted, no second one is made for the thread.
	m := h.machine(first.ID)
	m.State = machines.StateDeleting
	h.store.put(m)
	if _, _, err := h.c.EnsureThreadSandbox(ctx, CreateInput{ThreadID: "t1"}); !errors.Is(err, ErrMachineBusy) {
		t.Fatalf("EnsureThreadSandbox during delete: %v, want ErrMachineBusy", err)
	}
	m.State = machines.StateSleeping
	h.store.put(m)
	other, _, err := h.c.EnsureThreadSandbox(ctx, CreateInput{ThreadID: "t2"})
	if err != nil {
		t.Fatal(err)
	}

	if id := h.c.DeleteThreadSandbox(ctx, "t1"); id != first.ID {
		t.Fatalf("DeleteThreadSandbox returned %q, want %q", id, first.ID)
	}
	h.waitFor("t1's sandbox deleted", func() bool { return h.machine(first.ID).State == machines.StateDeleted })
	if h.machine(other.ID).State == machines.StateDeleted {
		t.Fatal("deleting t1's sandbox touched t2's")
	}
	if id := h.c.DeleteThreadSandbox(ctx, "no-such-thread"); id != "" {
		t.Fatalf("a thread without a sandbox deletes nothing, got %q", id)
	}
}

func TestThreadSandboxDetailCarriesThreadAndCheckpoint(t *testing.T) {
	h, ts := newThreadHarness(t)
	ctx := context.Background()
	th := ts.addThread("t1", "Checkpointed", "", "")
	d, _, err := h.c.EnsureThreadSandbox(ctx, CreateInput{ThreadID: "t1"})
	if err != nil {
		t.Fatal(err)
	}
	// No checkpoint yet: thread fields only.
	got, err := h.c.Detail(ctx, d.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if got.ThreadTitle != "Checkpointed" || got.ThreadLastActivityAt == nil || got.Checkpoint != nil || got.CheckpointExpiresAt != nil {
		t.Fatalf("detail before checkpoint: %+v", got)
	}
	cp, err := h.cps.Capture(ctx, h.machine(d.ID), "idle")
	if err != nil {
		t.Fatal(err)
	}
	list, err := h.c.List(ctx, "", "")
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %v %d", err, len(list))
	}
	row := list[0]
	if row.Checkpoint == nil || row.Checkpoint.ID != cp.ID {
		t.Fatalf("list row checkpoint %+v, want %s", row.Checkpoint, cp.ID)
	}
	want := th.LastActivityAt.Add(h.c.policy.CheckpointTTL)
	if row.CheckpointExpiresAt == nil || !row.CheckpointExpiresAt.Equal(want) {
		t.Fatalf("checkpoint expires %v, want last activity + TTL %v", row.CheckpointExpiresAt, want)
	}
	// Retention's recorded expiry wins.
	recorded := time.Now().Add(time.Hour).UTC()
	th.CheckpointExpiresAt = &recorded
	got, _ = h.c.Detail(ctx, d.ID, true)
	if got.CheckpointExpiresAt == nil || !got.CheckpointExpiresAt.Equal(recorded) {
		t.Fatalf("recorded expiry %v, want %v", got.CheckpointExpiresAt, recorded)
	}
}

func TestThreadSandboxNameAndSize(t *testing.T) {
	for in, want := range map[string]string{
		"":                       DefaultSandboxName,
		"New Thread":             DefaultSandboxName,
		"  Fix   the  login  ":   "Fix the login",
		strings.Repeat("a", 100): strings.Repeat("a", sandboxNameMax-1) + "…",
	} {
		if got := ThreadSandboxName(in); got != want {
			t.Errorf("ThreadSandboxName(%q) = %q, want %q", in, got, want)
		}
	}

	cf := newHarness(t, machines.ProviderCloudflare, cloudflareCaps, nil)
	if got := cf.c.SandboxSize("", "large", ""); got != "" {
		t.Errorf("project size the provider cannot fit must fall back to the default, got %q", got)
	}
	if got := cf.c.SandboxSize("", "medium", ""); got != "medium" {
		t.Errorf("project size medium on cloudflare: %q", got)
	}
	if got := cf.c.SandboxSize("small", "medium", ""); got != "small" {
		t.Errorf("an explicit size wins: %q", got)
	}
	if got := cf.c.SandboxSize("", "", ""); got != "" {
		t.Errorf("no project size: %q", got)
	}
	d, err := cf.c.Create(context.Background(), CreateInput{ThreadID: "t", Name: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if d.Size != "medium" || d.ThreadID != "t" {
		t.Fatalf("default sandbox on cloudflare: size %q thread %q, want medium bound to t", d.Size, d.ThreadID)
	}
}
