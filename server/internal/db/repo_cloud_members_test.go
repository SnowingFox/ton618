package db_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/google/uuid"
)

// memberFixture is a captain with crew of one person, and the sandbox of the first crew thread.
type memberFixture struct {
	t       *testing.T
	store   *db.DB
	person  string
	captain string
	owner   protocol.Thread
	sandbox string
}

func newMemberFixture(t *testing.T) *memberFixture {
	t.Helper()
	f := &memberFixture{t: t, store: openTestDB(t), person: "usr_" + uuid.NewString()[:8]}
	if _, err := f.store.Pool().Exec(t.Context(), `INSERT INTO users (id, workspace_id, email, name) VALUES ($1, $2, $1 || '@example.com', 'Ada')`, f.person, db.DefaultWorkspaceID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Pool().Exec(t.Context(), `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'member')`, db.DefaultWorkspaceID, f.person); err != nil {
		t.Fatal(err)
	}
	f.captain = f.thread(func(th *protocol.Thread) { th.IsCaptain = true }).ID
	f.owner = f.crew(nil)
	f.sandbox = f.box(f.owner.ID)
	return f
}

func (f *memberFixture) thread(change func(*protocol.Thread)) protocol.Thread {
	f.t.Helper()
	in := protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, Title: "t", Harness: protocol.HarnessClaudeCode, CreatedByUserID: f.person}
	if change != nil {
		change(&in)
	}
	th, err := f.store.CreateThread(f.t.Context(), in)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM threads WHERE id = $1`, th.ID) })
	return th
}

func (f *memberFixture) crew(change func(*protocol.Thread)) protocol.Thread {
	f.t.Helper()
	return f.thread(func(th *protocol.Thread) {
		th.CaptainID = f.captain
		if change != nil {
			change(th)
		}
	})
}

func (f *memberFixture) box(thread string) string {
	f.t.Helper()
	id := "sbx_mem_" + uuid.NewString()[:8]
	if _, err := f.store.CreateCloudSandbox(f.t.Context(), db.CloudSandboxRow{ID: id, RequestID: "req_" + id, WorkspaceID: db.DefaultWorkspaceID, OwnerUserID: f.person,
		Kind: string(protocol.CloudSandboxKindThread), ThreadID: thread, State: protocol.CloudSandboxCreating}, db.CloudEventRow{}); err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE id = $1`, id)
	})
	ref, settings := "p-"+id, 1
	if _, err := f.store.TransitionCloudSandbox(f.t.Context(), id, -1, protocol.CloudSandboxRunning, db.CloudSandboxPatch{ProviderRef: &ref, SettingsVersion: &settings}, nil); err != nil {
		f.t.Fatal(err)
	}
	return id
}

// now is who works in the sandbox at this moment.
func (f *memberFixture) now() (ids []string) {
	f.t.Helper()
	all, err := f.store.CloudSandboxMembers(f.t.Context(), f.sandbox)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, m := range all {
		if m.LeftAt == nil {
			ids = append(ids, m.ThreadID)
		}
	}
	return ids
}

func (f *memberFixture) join(limit int) protocol.Thread {
	f.t.Helper()
	th := f.crew(nil)
	if err := f.store.JoinCloudSandbox(f.t.Context(), f.sandbox, th.ID, limit); err != nil {
		f.t.Fatal(err)
	}
	return th
}

func (f *memberFixture) sql(q string, args ...any) {
	f.t.Helper()
	if _, err := f.store.Pool().Exec(f.t.Context(), q, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *memberFixture) fits(thread string) bool {
	f.t.Helper()
	ok, err := f.store.CloudDiskFits(f.t.Context(), f.sandbox, thread)
	if err != nil {
		f.t.Fatal(err)
	}
	return ok
}

func TestOnlyCrewOfTheSamePersonAndCaptainShareASandbox(t *testing.T) {
	f := newMemberFixture(t)
	stranger := "usr_" + uuid.NewString()[:8]
	if _, err := f.store.Pool().Exec(t.Context(), `INSERT INTO users (id, workspace_id, email, name) VALUES ($1, $2, $1 || '@example.com', 'Bob')`, stranger, db.DefaultWorkspaceID); err != nil {
		t.Fatal(err)
	}
	otherCaptain := f.thread(func(th *protocol.Thread) { th.IsCaptain = true }).ID
	withOwn := f.crew(nil)
	f.box(withOwn.ID)
	for name, th := range map[string]protocol.Thread{
		"another person":         f.crew(func(th *protocol.Thread) { th.CreatedByUserID = stranger }),
		"another captain":        f.crew(func(th *protocol.Thread) { th.CaptainID = otherCaptain }),
		"no captain":             f.thread(nil),
		"a side thread":          f.crew(func(th *protocol.Thread) { th.ParentThreadID = f.owner.ID }),
		"it has its own sandbox": withOwn,
		"private":                f.crew(func(th *protocol.Thread) { th.Visibility = "private" }),
	} {
		if err := f.store.JoinCloudSandbox(t.Context(), f.sandbox, th.ID, 5); !errors.Is(err, db.ErrCloudNotShared) {
			t.Errorf("%s: %v", name, err)
		}
	}
	crew := f.crew(nil)
	for range 2 { // asking again changes nothing
		if err := f.store.JoinCloudSandbox(t.Context(), f.sandbox, crew.ID, 2); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := f.store.GetLiveThreadSandbox(t.Context(), crew.ID); err != nil || got.ID != f.sandbox {
		t.Fatalf("the crew works in %q, %v", got.ID, err)
	}
	if err := f.store.JoinCloudSandbox(t.Context(), f.sandbox, f.crew(nil).ID, 2); !errors.Is(err, db.ErrCloudNotShared) {
		t.Fatalf("a third of two: %v", err)
	}
}

func TestTheLastPlaceInASandboxGoesToOne(t *testing.T) {
	f := newMemberFixture(t)
	errs := make(chan error, 4)
	for range cap(errs) {
		id := f.crew(nil).ID
		go func() { errs <- f.store.JoinCloudSandbox(context.Background(), f.sandbox, id, 2) }()
	}
	joined := 0
	for range cap(errs) {
		if err := <-errs; err == nil {
			joined++
		} else if !errors.Is(err, db.ErrCloudNotShared) {
			t.Error(err)
		}
	}
	if joined != 1 || len(f.now()) != 2 {
		t.Fatalf("%d joined, %v work in it", joined, f.now())
	}
}

func TestASandboxStaysWithWhoeverIsLeft(t *testing.T) {
	f := newMemberFixture(t)
	first, second := f.join(3).ID, f.join(3).ID
	leave := func(id string, want bool) {
		t.Helper()
		if left, err := f.store.LeaveCloudSandbox(t.Context(), f.sandbox, id, "", true); err != nil || left != want {
			t.Fatalf("leave = %v, %v, want %v", left, err, want)
		}
	}
	leave(f.owner.ID, true)
	if got := f.now(); !slices.Equal(got, []string{first, second}) {
		t.Fatalf("after the owner left: %v", got)
	}
	if _, err := f.store.GetLiveThreadSandbox(t.Context(), f.owner.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("the owner still has it: %v", err)
	}
	leave(second, true)
	leave(first, false) // the last one: now the sandbox itself may rest
	if r, err := f.store.GetCloudSandbox(t.Context(), f.sandbox); err != nil || r.ThreadID != first || r.State != protocol.CloudSandboxRunning {
		t.Fatalf("sandbox of %q is %s, %v", r.ThreadID, r.State, err)
	}
}

// Asked before every turn. Whoever left still counts: what it made is on the disk.
func TestADiskFitsOnlyWhileAllItsThreadsAreOpenToTheSamePeople(t *testing.T) {
	for name, change := range map[string]string{
		"shared with one more person": `UPDATE threads SET editor_user_ids = '{somebody}' WHERE id = $1`,
		"made private":                `UPDATE threads SET visibility = 'private' WHERE id = $1`,
		"another captain":             `UPDATE threads SET captain_id = NULL WHERE id = $1`,
		"deleted":                     `DELETE FROM threads WHERE id = $1`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newMemberFixture(t)
			gone, stays := f.join(3).ID, f.join(3).ID
			if _, err := f.store.LeaveCloudSandbox(t.Context(), f.sandbox, gone, "", true); err != nil {
				t.Fatal(err)
			}
			if !f.fits(stays) || !f.fits(f.owner.ID) || f.fits(gone) {
				t.Fatal("before the change")
			}
			f.sql(change, gone)
			if f.fits(stays) || f.fits(f.owner.ID) {
				t.Fatal("the disk still fits the others")
			}
			if err := f.store.JoinCloudSandbox(t.Context(), f.sandbox, f.crew(nil).ID, 5); !errors.Is(err, db.ErrCloudNotShared) {
				t.Fatalf("a new thread: %v", err)
			}
		})
	}
	f := newMemberFixture(t) // never shared: a change of its only thread is no reason to move
	f.sql(`UPDATE threads SET visibility = 'private' WHERE id = $1`, f.owner.ID)
	if !f.fits(f.owner.ID) {
		t.Fatal("a sandbox of one thread")
	}
}

// Deleting a thread never deletes the work of the others. The disk goes when nothing of anybody else is only there.
func TestDeletingAThreadKeepsTheDiskForTheOthers(t *testing.T) {
	f := newMemberFixture(t)
	unsaved, other := f.join(3), f.join(3)
	if _, err := f.store.UseCloudSandbox(t.Context(), f.sandbox); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.LeaveCloudSandbox(t.Context(), f.sandbox, unsaved.ID, "", false); err != nil {
		t.Fatal(err)
	}
	remove := func(thread string, confirmed []db.CloudDiskUse, want protocol.CloudSandboxState) error {
		t.Helper()
		out, err := f.store.DeleteThreadTree(t.Context(), thread, confirmed)
		r, gerr := f.store.GetCloudSandbox(t.Context(), f.sandbox)
		if gerr != nil || r.State != want || (len(out.Sandboxes) == 1) != (want == protocol.CloudSandboxKilling) {
			t.Fatalf("sandbox is %s with %d to end, %v, want %s", r.State, len(out.Sandboxes), gerr, want)
		}
		return err
	}
	for _, id := range []string{f.owner.ID, other.ID} { // other is the last one at work, but the work of unsaved is only there
		if err := remove(id, nil, protocol.CloudSandboxRunning); err != nil {
			t.Fatal(err)
		}
	}
	members, err := f.store.CloudSandboxMembers(t.Context(), f.sandbox)
	if err != nil || len(members) != 3 {
		t.Fatalf("members %+v, %v", members, err)
	}
	for _, m := range members {
		if gone := m.ThreadID != unsaved.ID; (m.DeletedAt != nil) != gone || (m.RecoverBy == f.person) != gone {
			t.Errorf("member %+v", m)
		}
	}
	// The last thread goes too. Nobody agreed to lose what the deleted ones left there, so the disk stays.
	if err := remove(unsaved.ID, nil, protocol.CloudSandboxRunning); err != nil {
		t.Fatal(err)
	}
}

// Nothing of anybody else is only there: the last thread takes the disk with it, when the person says so.
func TestTheLastThreadTakesASavedDiskWithIt(t *testing.T) {
	f := newMemberFixture(t)
	last := f.join(2)
	if _, err := f.store.UseCloudSandbox(t.Context(), f.sandbox); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.LeaveCloudSandbox(t.Context(), f.sandbox, f.owner.ID, "", true); err != nil {
		t.Fatal(err)
	}
	var need *db.CloudDisksInUse
	if _, err := f.store.DeleteThreadTree(t.Context(), last.ID, nil); !errors.As(err, &need) || len(need.Disks) != 1 || need.Disks[0].ID != f.sandbox {
		t.Fatalf("without a word from the person: %v", err)
	}
	if m, err := f.store.CloudSandboxMembers(t.Context(), f.sandbox); err != nil || m[1].DeletedAt != nil {
		t.Fatalf("a refused deletion changed the members: %+v, %v", m, err)
	}
	out, err := f.store.DeleteThreadTree(t.Context(), last.ID, need.Disks)
	if err != nil || len(out.Sandboxes) != 1 || out.Sandboxes[0].State != protocol.CloudSandboxKilling {
		t.Fatalf("%d sandboxes end, %v", len(out.Sandboxes), err)
	}
}

// A right that the person had lost before the deletion does not come back with it.
func TestNoRecoveryForSomebodyWhoHadLostAccess(t *testing.T) {
	f := newMemberFixture(t)
	f.join(2)
	f.sql(`DELETE FROM workspace_members WHERE user_id = $1`, f.person)
	if _, err := f.store.DeleteThreadTree(t.Context(), f.owner.ID, nil); err != nil {
		t.Fatal(err)
	}
	members, err := f.store.CloudSandboxMembers(t.Context(), f.sandbox)
	if err != nil || len(members) != 2 || members[0].DeletedAt == nil || members[0].RecoverBy != "" {
		t.Fatalf("members %+v, %v", members, err)
	}
}

// 0 = nobody knows the settings the sandbox was created with. A higher version counts like the first one.
func TestOnlyASandboxWithKnownSettingsIsShared(t *testing.T) {
	f := newMemberFixture(t)
	for version, want := range map[int]error{0: db.ErrCloudNotShared, 1: nil, 2: nil} {
		f.sql(`UPDATE cloud_sandboxes SET settings_version = $2 WHERE id = $1`, f.sandbox, version)
		if err := f.store.JoinCloudSandbox(t.Context(), f.sandbox, f.crew(nil).ID, 5); !errors.Is(err, want) {
			t.Errorf("version %d: %v, want %v", version, err, want)
		}
	}
	f.sql(`UPDATE cloud_sandboxes SET settings_version = 0 WHERE id = $1`, f.sandbox)
	if f.fits(f.owner.ID) {
		t.Error("a shared disk without known settings still fits before a turn")
	}
}
