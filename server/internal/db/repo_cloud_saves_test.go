package db_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// saveRig is a thread with a sandbox whose operation somebody holds.
type saveRig struct {
	t      *testing.T
	store  *db.DB
	thread protocol.Thread
	box    db.CloudSandboxRow
}

const roomForAll = 1 << 40

func newSaveRig(t *testing.T, store *db.DB) *saveRig {
	t.Helper()
	ctx := context.Background()
	th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, Title: "saves", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
	g := &saveRig{t: t, store: store, thread: th}
	g.newBox()
	return g
}

func (g *saveRig) newBox() {
	g.t.Helper()
	ctx, id := context.Background(), "sbx_"+uuid.NewString()
	if _, err := g.store.CreateCloudSandbox(ctx, db.CloudSandboxRow{ID: id, RequestID: "req_" + id, WorkspaceID: db.DefaultWorkspaceID, Kind: string(protocol.CloudSandboxKindThread), ThreadID: g.thread.ID, State: protocol.CloudSandboxCreating}, db.CloudEventRow{}); err != nil {
		g.t.Fatal(err)
	}
	g.t.Cleanup(func() {
		_, _ = g.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE id = $1`, id)
	})
	ref, hold := "p-"+id, time.Hour
	if _, err := g.store.TransitionCloudSandbox(ctx, id, -1, protocol.CloudSandboxRunning, db.CloudSandboxPatch{ProviderRef: &ref}, nil); err != nil {
		g.t.Fatal(err)
	}
	if _, err := g.store.UseCloudSandbox(ctx, id); err != nil {
		g.t.Fatal(err)
	}
	box, err := g.store.TransitionCloudSandbox(ctx, id, -1, "", db.CloudSandboxPatch{ClaimFor: &hold}, nil)
	if err != nil {
		g.t.Fatal(err)
	}
	g.box = box
}

func (g *saveRig) sql(q string, args ...any) {
	g.t.Helper()
	if _, err := g.store.Pool().Exec(context.Background(), q, args...); err != nil {
		g.t.Fatal(err)
	}
}

func (g *saveRig) begin() db.CloudSave {
	g.t.Helper()
	s, err := g.store.BeginCloudSaveCopy(context.Background(), "sav_"+uuid.NewString(), g.box, 100, roomForAll, time.Hour)
	if err != nil {
		g.t.Fatal(err)
	}
	return s
}

func (g *saveRig) keep(s db.CloudSave, complete bool) ([]string, error) {
	s.Bytes, s.SHA256, s.Complete = 40, "ab", complete
	s.Report = db.CloudSaveReport{NotSaved: []string{"app/.env"}}
	if err := g.store.StageCloudSave(context.Background(), s); err != nil {
		return nil, err
	}
	return g.pause(s)
}

// pause is the confirmed pause of the sandbox after s. Then somebody claims the sandbox again, for the next step of a test.
func (g *saveRig) pause(s db.CloudSave) ([]string, error) {
	g.t.Helper()
	r, replaced, err := g.store.PauseWithCloudSave(context.Background(), s, db.CloudSandboxPatch{}, nil)
	if err != nil {
		return nil, err
	}
	if r.State != protocol.CloudSandboxPaused || r.OpOpen {
		g.t.Errorf("after the save: %s, claimed %v", r.State, r.OpOpen)
	}
	hold := time.Hour
	if g.box, err = g.store.TransitionCloudSandbox(context.Background(), g.box.ID, -1, "", db.CloudSandboxPatch{ClaimFor: &hold}, nil); err != nil {
		g.t.Fatal(err)
	}
	return replaced, nil
}

func (g *saveRig) kept() (ids []string) {
	g.t.Helper()
	all, err := g.store.CloudSaves(context.Background(), g.box.ID)
	if err != nil {
		g.t.Fatal(err)
	}
	for _, s := range all {
		ids = append(ids, s.ID)
	}
	return ids
}

// The newest checked save counts. A complete one stays until another complete one is there.
func TestWhichCloudSavesStay(t *testing.T) {
	g := newSaveRig(t, openTestDB(t))
	step := func(what string, complete bool, replaced, kept []string) string {
		t.Helper()
		s := g.begin()
		got, err := g.keep(s, complete)
		slices.Sort(got)
		slices.Sort(replaced)
		if err != nil || !slices.Equal(got, replaced) || !slices.Equal(g.kept(), append([]string{s.ID}, kept...)) {
			t.Fatalf("%s: replaced %q, kept %q, %v; want %q and it with %q", what, got, g.kept(), err, replaced, kept)
		}
		return s.ID
	}
	a := step("the first, not complete", false, nil, nil)
	b := step("another one, not complete", false, []string{a}, nil)
	c := step("a complete one", true, []string{b}, nil)
	d := step("one that isn't, after it", false, nil, []string{c})
	e := step("and one more", false, []string{d}, []string{c})
	step("a complete one again", true, []string{c, e}, nil)
	all, err := g.store.CloudSaves(context.Background(), g.box.ID)
	if err != nil || len(all) != 1 || all[0].Number != 6 || all[0].Bytes != 40 || !all[0].Kept || !all[0].Complete || all[0].CheckedAt == nil || !slices.Equal(all[0].Report.NotSaved, []string{"app/.env"}) {
		t.Errorf("%+v, %v", all, err)
	}
}

// A result that comes late, or for another state of the sandbox, changes nothing.
func TestALateCloudSaveCountsForNothing(t *testing.T) {
	store := openTestDB(t)
	for name, change := range map[string]func(g *saveRig){
		"a newer one has ended": func(g *saveRig) {
			if _, err := g.keep(g.begin(), true); err != nil {
				g.t.Fatal(err)
			}
		},
		"a newer one has begun": func(g *saveRig) { g.begin() },
		"a newer one has failed": func(g *saveRig) {
			if _, err := g.store.DropCloudSaveCopy(context.Background(), g.begin().ID); err != nil {
				g.t.Fatal(err)
			}
		},
		"its time is over": func(g *saveRig) {
			g.sql(`UPDATE cloud_saves SET storing_until = NOW() - INTERVAL '1 second' WHERE sandbox_id = $1`, g.box.ID)
		},
		"another sandbox took its place": func(g *saveRig) { g.sql(`UPDATE cloud_sandboxes SET spare = TRUE WHERE id = $1`, g.box.ID) },
		"it was used": func(g *saveRig) {
			g.sql(`UPDATE cloud_sandboxes SET use_count = use_count + 1 WHERE id = $1`, g.box.ID)
		},
		"another server has it": func(g *saveRig) { g.sql(`UPDATE cloud_sandboxes SET op_seq = op_seq + 1 WHERE id = $1`, g.box.ID) },
		"the claim has run out": func(g *saveRig) {
			g.sql(`UPDATE cloud_sandboxes SET op_until = NOW() - INTERVAL '1 second' WHERE id = $1`, g.box.ID)
		},
		"the claim was given back":     func(g *saveRig) { g.sql(`UPDATE cloud_sandboxes SET op_until = NULL WHERE id = $1`, g.box.ID) },
		"it belongs to another thread": func(g *saveRig) { g.sql(`UPDATE cloud_sandboxes SET thread_id = 'another' WHERE id = $1`, g.box.ID) },
		"its thread was deleted":       func(g *saveRig) { g.sql(`DELETE FROM threads WHERE id = $1`, g.thread.ID) },
		"nobody made it any more":      func(g *saveRig) { g.sql(`DELETE FROM cloud_saves WHERE sandbox_id = $1`, g.box.ID) },
	} {
		t.Run(name, func(t *testing.T) {
			g := newSaveRig(t, store)
			s := g.begin()
			change(g)
			before := g.kept()
			want := db.ErrCloudSaveLate
			if name == "its thread was deleted" {
				want = db.ErrCloudSaveNobodys
			}
			if replaced, err := g.keep(s, true); !errors.Is(err, want) || replaced != nil {
				t.Errorf("replaced %q, %v", replaced, err)
			}
			if got := g.kept(); !slices.Equal(got, before) {
				t.Errorf("kept %q, want %q", got, before)
			}
			if strings.HasPrefix(name, "a newer one") || name == "nobody made it any more" || name == "its time is over" {
				return // the sandbox itself is as it was
			}
			if _, err := store.BeginCloudSaveCopy(context.Background(), "sav_"+uuid.NewString(), g.box, 100, roomForAll, time.Hour); !errors.Is(err, db.ErrCloudSaveLate) && !errors.Is(err, db.ErrCloudSaveNobodys) {
				t.Errorf("a new attempt: %v", err)
			}
		})
	}
}

// What is under way takes its room before its first byte, and gives it back.
func TestCloudSavesShareTheirRoom(t *testing.T) {
	ctx := context.Background()
	g := newSaveRig(t, openTestDB(t))
	other := newSaveRig(t, g.store) // another attempt for the same thread would make the first one late
	var taken int64
	if err := g.store.Pool().QueryRow(ctx, `SELECT COALESCE(SUM(bytes), 0)::bigint FROM cloud_saves WHERE state = 'kept' OR storing_until > clock_timestamp()`).Scan(&taken); err != nil {
		t.Fatal(err)
	}
	try := func(all int64) error {
		s, err := g.store.BeginCloudSaveCopy(ctx, "sav_"+uuid.NewString(), other.box, 100, taken+all, time.Hour)
		if err == nil {
			_, _ = g.store.DropCloudSaveCopy(ctx, s.ID)
		}
		return err
	}
	first := g.begin()
	if err := try(199); !errors.Is(err, db.ErrCloudSavesFull) {
		t.Errorf("beside one that is under way: %v", err)
	}
	if err := try(200); err != nil {
		t.Errorf("exactly enough: %v", err)
	}
	if _, err := g.keep(first, true); err != nil {
		t.Fatal(err)
	}
	if err := try(140); err != nil {
		t.Errorf("a kept one takes only what it has: %v", err)
	}
	if err := try(139); !errors.Is(err, db.ErrCloudSavesFull) {
		t.Errorf("one byte too few: %v", err)
	}
	dead := other.begin()
	g.sql(`UPDATE cloud_saves SET storing_until = NOW() - INTERVAL '1 second' WHERE id = $1`, dead.ID)
	if err := try(140); err != nil {
		t.Errorf("an attempt that nobody makes any more takes room: %v", err)
	}
	ids, err := g.store.CloudSaveIDs(ctx)
	if err != nil || ids[dead.ID] || !ids[first.ID] {
		t.Errorf("known: the dead one %v, the kept one %v, %v", ids[dead.ID], ids[first.ID], err)
	}
}

// 30 days after its sandbox ended, and never before.
func TestCloudSavesEndAfterTheirSandbox(t *testing.T) {
	store := openTestDB(t)
	for name, tc := range map[string]struct {
		ended string // how long ago; "" = it is still there
		stays bool
	}{
		"its sandbox sleeps for months": {"", true},
		"it ended 29 days ago":          {"29 days", true},
		"it ended 31 days ago":          {"31 days", false},
	} {
		t.Run(name, func(t *testing.T) {
			g := newSaveRig(t, store)
			s := g.begin()
			if _, err := g.keep(s, true); err != nil {
				t.Fatal(err)
			}
			g.sql(`UPDATE cloud_saves SET checked_at = NOW() - INTERVAL '60 days' WHERE id = $1`, s.ID)
			if tc.ended == "" {
				g.sql(`UPDATE cloud_sandboxes SET state = 'paused', paused_at = NOW() - INTERVAL '90 days' WHERE id = $1`, g.box.ID)
			} else {
				ctx, r := context.Background(), g.box
				if _, err := store.PermitCloudSandboxEnd(ctx, r.ID, -1, db.CloudPermitPerson, r.Disk(), db.CloudSandboxPatch{}, nil); err != nil {
					t.Fatal(err)
				}
				if _, err := store.TransitionCloudSandbox(ctx, r.ID, -1, protocol.CloudSandboxKilled, db.CloudSandboxPatch{}, nil); err != nil {
					t.Fatal(err)
				}
				g.sql(`UPDATE cloud_sandboxes SET ended_at = NOW() - $2::interval WHERE id = $1`, r.ID, tc.ended)
			}
			if ids, err := store.CloudSaveIDs(context.Background()); err != nil || ids[s.ID] != tc.stays || (len(g.kept()) == 1) != tc.stays {
				t.Errorf("it stays: %v, %v, want %v", ids[s.ID], err, tc.stays)
			}
		})
	}
}

// join lets another thread work on the disk, or notes that it did once.
func (g *saveRig) join(left bool) protocol.Thread {
	g.t.Helper()
	th, err := g.store.CreateThread(context.Background(), protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, Title: "another", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		g.t.Fatal(err)
	}
	g.t.Cleanup(func() { _ = g.store.DeleteThread(context.Background(), th.ID) })
	g.sql(`INSERT INTO cloud_sandbox_members (sandbox_id, thread_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, g.box.ID, g.thread.ID)
	g.sql(`INSERT INTO cloud_sandbox_members (sandbox_id, thread_id, left_at) VALUES ($1, $2, CASE WHEN $3::boolean THEN NOW() END)`, g.box.ID, th.ID, left)
	return th
}

// One save for the whole disk names everybody who ever worked there, also who left. When somebody new comes during the save,
// it doesn't count. When one of them is deleted, it goes, and there is no other one (TON-430).
func TestACloudSaveOfASharedDisk(t *testing.T) {
	ctx := context.Background()
	store := openTestDB(t)
	for name, left := range map[string]bool{"works there": false, "left": true} {
		t.Run(name, func(t *testing.T) {
			g := newSaveRig(t, store)
			other := g.join(left)
			s := g.begin()
			want := []string{g.thread.ID, other.ID}
			slices.Sort(want)
			if !slices.Equal(s.Threads, want) {
				t.Fatalf("threads %q, want %q", s.Threads, want)
			}
			if _, err := g.keep(s, true); err != nil {
				t.Fatal(err)
			}
			late := g.begin()
			g.join(false)
			if _, err := g.keep(late, true); !errors.Is(err, db.ErrCloudSaveLate) || !slices.Equal(g.kept(), []string{s.ID}) {
				t.Errorf("another one joined meanwhile: %v, kept %q", err, g.kept())
			}
			g.sql(`UPDATE cloud_sandbox_members SET left_at = NOW(), deleted_at = NOW() WHERE thread_id = $1`, other.ID)
			g.sql(`DELETE FROM threads WHERE id = $1`, other.ID) // once its work is proven saved, its deletion is permitted
			if ids, err := store.CloudSaveIDs(ctx); err != nil || ids[s.ID] || len(g.kept()) != 0 {
				t.Errorf("one of them was deleted: known %v, kept %q, %v", ids[s.ID], g.kept(), err)
			}
			if _, err := store.BeginCloudSaveCopy(ctx, "sav_"+uuid.NewString(), g.box, 100, roomForAll, time.Hour); !errors.Is(err, db.ErrCloudSaveNobodys) {
				t.Errorf("a new one: %v", err)
			}
		})
	}
}

// The save of a disk goes with the project of any thread in it.
func TestACloudSaveGoesWithAProject(t *testing.T) {
	ctx := context.Background()
	g := newSaveRig(t, openTestDB(t))
	other := g.join(false)
	proj, err := g.store.CreateProject(ctx, protocol.Project{WorkspaceID: db.DefaultWorkspaceID, Name: "saves " + uuid.NewString()})
	if err != nil {
		t.Fatal(err)
	}
	g.sql(`UPDATE threads SET project_id = $2 WHERE id = $1`, other.ID, proj.ID)
	if _, err := g.keep(g.begin(), true); err != nil {
		t.Fatal(err)
	}
	g.sql(`DELETE FROM projects WHERE id = $1`, proj.ID)
	if len(g.kept()) != 0 {
		t.Errorf("kept %q", g.kept())
	}
}

// A number that was given is never given again, or a late result could pass for a newer one.
func TestCloudSaveNumbersOnlyGrow(t *testing.T) {
	g := newSaveRig(t, openTestDB(t))
	for want := int64(1); want <= 3; want++ {
		s := g.begin()
		if s.Number != want {
			t.Errorf("number %d, want %d", s.Number, want)
		}
		if _, err := g.store.DropCloudSaveCopy(context.Background(), s.ID); err != nil {
			t.Fatal(err)
		}
	}
}

// Somebody else holds the row, and the claim runs out while the result waits for it. The time counts that it is then (TH-2784).
func TestACloudSaveWhoseClaimRunsOutWhileItWaits(t *testing.T) {
	g := newSaveRig(t, openTestDB(t))
	s := g.begin()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	g.sql(`UPDATE cloud_sandboxes SET op_until = clock_timestamp() + INTERVAL '1500 milliseconds' WHERE id = $1`, g.box.ID)
	tx, err := g.store.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	var pid int
	if err := tx.QueryRow(ctx, `SELECT pg_backend_pid() FROM cloud_sandboxes WHERE id = $1 FOR UPDATE`, g.box.ID).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := g.keep(s, true); done <- err }()
	waited := false
	for open := true; open; time.Sleep(20 * time.Millisecond) {
		var waits bool
		if err := g.store.Pool().QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid))), op_until > clock_timestamp() FROM cloud_sandboxes WHERE id = $2`, pid, g.box.ID).Scan(&waits, &open); err != nil {
			t.Fatal(err)
		}
		waited = waited || waits && open
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !waited || !errors.Is(err, db.ErrCloudSaveLate) || len(g.kept()) != 0 {
		t.Errorf("it waited: %v, %v, kept %q", waited, err, g.kept())
	}
}

// Until the pause after it is confirmed, a checked save is no save of the thread, and the former one stays (TH-2784).
func TestAStagedCloudSaveIsNotCurrent(t *testing.T) {
	ctx := context.Background()
	store := openTestDB(t)
	stage := func(g *saveRig) (former string, s db.CloudSave) {
		t.Helper()
		first := g.begin()
		if _, err := g.keep(first, true); err != nil {
			t.Fatal(err)
		}
		s = g.begin()
		s.Bytes, s.SHA256, s.Complete = 40, "ab", true
		if err := store.StageCloudSave(ctx, s); err != nil {
			t.Fatal(err)
		}
		return first.ID, s
	}
	g := newSaveRig(t, store)
	former, s := stage(g)
	ids, err := store.CloudSaveIDs(ctx)
	if err != nil || !slices.Equal(g.kept(), []string{former}) || !ids[s.ID] || !ids[former] {
		t.Errorf("staged: current %q, known %v and %v, %v", g.kept(), ids[s.ID], ids[former], err)
	}
	if dropped, err := store.DropCloudSaveCopy(ctx, s.ID); err != nil || dropped {
		t.Errorf("a staged one was dropped: %v, %v", dropped, err)
	}
	if replaced, err := g.pause(s); err != nil || !slices.Equal(replaced, []string{former}) || !slices.Equal(g.kept(), []string{s.ID}) {
		t.Errorf("after the pause: replaced %q, current %q, %v", replaced, g.kept(), err)
	}
	for name, change := range map[string]string{
		"it was used":               `UPDATE cloud_sandboxes SET use_count = use_count + 1 WHERE id = $1`,
		"another server settles it": `UPDATE cloud_sandboxes SET op_seq = op_seq + 1 WHERE id = $1`,
		"the claim has run out":     `UPDATE cloud_sandboxes SET op_until = NOW() - INTERVAL '1 second' WHERE id = $1`,
	} {
		g := newSaveRig(t, store)
		former, s := stage(g)
		g.sql(change, g.box.ID)
		if _, _, err := store.PauseWithCloudSave(ctx, s, db.CloudSandboxPatch{}, nil); !errors.Is(err, db.ErrCloudSaveLate) || !slices.Equal(g.kept(), []string{former}) {
			t.Errorf("%s: %v, current %q", name, err, g.kept())
		}
		if r, err := store.GetCloudSandbox(ctx, g.box.ID); err != nil || r.State != protocol.CloudSandboxPaused && r.State != protocol.CloudSandboxRunning || r.StateVersion < g.box.StateVersion {
			t.Errorf("%s: sandbox %s, %v", name, r.State, err)
		}
	}
	g = newSaveRig(t, store)
	storing := g.begin()
	if _, _, err := store.PauseWithCloudSave(ctx, storing, db.CloudSandboxPatch{}, nil); !errors.Is(err, db.ErrCloudSaveLate) || len(g.kept()) != 0 {
		t.Errorf("one that nobody has checked: %v, current %q", err, g.kept())
	}
	if r, err := store.GetCloudSandbox(ctx, g.box.ID); err != nil || r.State != protocol.CloudSandboxRunning {
		t.Errorf("the pause was written without its save: %s, %v", r.State, err)
	}
}

func TestDroppingACloudSave(t *testing.T) {
	ctx := context.Background()
	g := newSaveRig(t, openTestDB(t))
	s := g.begin()
	if dropped, err := g.store.DropCloudSaveCopy(ctx, s.ID); err != nil || !dropped {
		t.Errorf("an attempt: %v, %v", dropped, err)
	}
	s = g.begin()
	if _, err := g.keep(s, true); err != nil {
		t.Fatal(err)
	}
	if dropped, err := g.store.DropCloudSaveCopy(ctx, s.ID); err != nil || dropped || len(g.kept()) != 1 {
		t.Errorf("a kept one: %v, %v", dropped, err)
	}
	larger := g.begin()
	larger.Bytes = 101
	if err := g.store.StageCloudSave(ctx, larger); !errors.Is(err, db.ErrCloudSaveLate) {
		t.Errorf("more than it reserved: %v", err)
	}
}
