package api

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (f *sharingFixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.store.Pool().Exec(f.ctx, sql, args...); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
}

// canSignIn signs somebody in anew, as after a sign-out, and makes an organization with it.
func (f *sharingFixture) canSignIn(user string) {
	f.t.Helper()
	u, err := f.store.GetUser(f.ctx, user)
	if err != nil {
		f.t.Fatal("the person is gone:", err)
	}
	tok, _, _, err := f.authn.CreateSessionWithKind(f.ctx, f.srv.resolveActiveWorkspaceForUser(f.ctx, u), user, "test", "web")
	if err != nil {
		f.t.Fatal("sign in:", err)
	}
	me := got[AuthMe](f.t, f.do(tok, "", "GET", "/api/auth/me", nil), http.StatusOK)
	if len(me.Workspaces) != 1 || me.Workspaces[0].Role != "owner" || me.Workspaces[0].Kind != "personal" {
		f.t.Fatalf("they need exactly one organization of their own: %+v", me.Workspaces)
	}
	if rec := f.do(tok, "", "POST", "/api/workspaces", map[string]any{"name": "New"}); rec.Code >= 300 {
		f.t.Fatalf("a new organization: %d %s", rec.Code, rec.Body)
	}
}

// Whoever deleted the organization they began with keeps their account when they are out of the last other one.
func TestNobodyIsLockedOutAfterDeletingTheirOwnOrganization(t *testing.T) {
	for name, by := range map[string]func(*sharingFixture) string{
		"removed": func(f *sharingFixture) string { return f.adminTok }, "leaves": func(f *sharingFixture) string { return f.viewerTok },
	} {
		t.Run(name, func(t *testing.T) {
			f := newSharingFixture(t)
			own, err := f.store.GetWorkspace(f.ctx, f.viewer.WorkspaceID)
			if err != nil {
				t.Fatal(err)
			}
			if rec := f.do(f.viewerTok, "", "DELETE", "/api/workspaces/"+own.ID, map[string]any{"name": own.Name}); rec.Code != http.StatusNoContent {
				t.Fatalf("delete their own: %d %s", rec.Code, rec.Body)
			}
			if rec := f.do(by(f), f.teamWS.ID, "DELETE", "/api/workspaces/"+f.teamWS.ID+"/members/"+f.viewer.ID, nil); rec.Code != http.StatusNoContent {
				t.Fatalf("out of the team: %d %s", rec.Code, rec.Body)
			}
			f.canSignIn(f.viewer.ID)
		})
	}
}

// A member who has nothing else gets an organization of their own, also when only their membership or preferences name the deleted one.
func TestDeletingAnOrganizationLeavesNoMemberWithout(t *testing.T) {
	for name, prefers := range map[string]bool{"signed out": false, "signed out, with preferences there": true} {
		t.Run(name, func(t *testing.T) {
			f := newSharingFixture(t)
			id := f.teamWS.ID
			f.exec(`DELETE FROM workspace_members WHERE user_id = $1 AND workspace_id <> $2`, f.viewer.ID, id)
			f.exec(`DELETE FROM sessions WHERE user_id = $1`, f.viewer.ID)
			if prefers {
				f.exec(`INSERT INTO user_preferences (user_id, workspace_id) VALUES ($1, $2) ON CONFLICT (user_id) DO UPDATE SET workspace_id = $2`, f.viewer.ID, id)
			}
			if rec := f.do(f.creatorTok, "", "DELETE", "/api/workspaces/"+id, map[string]any{"name": f.teamWS.Name}); rec.Code != http.StatusNoContent {
				t.Fatalf("delete: %d %s", rec.Code, rec.Body)
			}
			f.canSignIn(f.viewer.ID)
		})
	}
}

// Out of both organizations at the same moment: one of the two has to see that nothing is left.
func TestRemovedFromTwoOrganizationsAtOnce(t *testing.T) {
	f := newSharingFixture(t)
	for range 8 {
		second, err := f.store.CreateWorkspaceWithOwner(f.ctx, protocol.Workspace{Name: "Second", Slug: "second-" + randomHex(4), Kind: "team"}, f.admin.ID)
		if err != nil {
			t.Fatal(err)
		}
		f.exec(`DELETE FROM workspace_members WHERE user_id = $1`, f.viewer.ID)
		for _, ws := range []string{f.teamWS.ID, second.ID} {
			f.exec(`INSERT INTO workspace_members (workspace_id, user_id, role, joined_at) VALUES ($1, $2, 'member', NOW())`, ws, f.viewer.ID)
		}
		var both sync.WaitGroup
		both.Go(func() {
			if err := f.store.RemoveWorkspaceMember(f.ctx, f.teamWS.ID, f.viewer.ID, f.admin.ID); err != nil {
				t.Error("remove:", err)
			}
		})
		both.Go(func() {
			if _, err := f.store.DeleteWorkspace(f.ctx, second.ID, f.admin.ID); err != nil {
				t.Error("delete:", err)
			}
		})
		both.Wait()
		if ws, err := f.store.ListUserWorkspaces(f.ctx, f.viewer.ID); err != nil || len(ws) != 1 {
			t.Fatalf("%d organizations left, %v", len(ws), err)
		}
	}
}

// A sandbox without a thread that asks while the organization goes gets no row, or nobody would ever end it.
func TestNoSandboxForADeletedOrganization(t *testing.T) {
	f := newSharingFixture(t)
	id := f.teamWS.ID
	if rec := f.do(f.creatorTok, "", "DELETE", "/api/workspaces/"+id, map[string]any{"name": f.teamWS.Name}); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	_, err := f.store.AdmitCreateCloudSandbox(context.Background(), db.CloudSandboxRow{ID: "sb-late-" + id, WorkspaceID: id, RequestID: "rq-" + id, Kind: "snapshot"},
		db.CloudLimits{}, nil, db.CloudEventRow{}, db.CloudEventRow{})
	if err == nil {
		t.Fatal("it was admitted")
	}
	var n int
	if err := f.store.Pool().QueryRow(f.ctx, `SELECT COUNT(*) FROM cloud_sandboxes WHERE workspace_id = $1`, id).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d rows, %v", n, err)
	}
}

// Onboarding takes any address for a picture, but not one of this server: taking it away would delete somebody else's file.
func TestNobodyDeletesThePictureOfSomebodyElse(t *testing.T) {
	f := newSharingFixture(t)
	f.keepsPictures()
	theirs := got[protocol.User](t, f.upload(f.editorTok, "/api/auth/me/picture", pngOf(t, 8)), 200).AvatarURL
	logo := got[protocol.Workspace](t, f.upload(f.adminTok, "/api/workspaces/"+f.teamWS.ID+"/logo", pngOf(t, 9)), 200).LogoURL
	for _, address := range []string{theirs, " " + logo, "https://example.com" + theirs} {
		if rec := f.do(f.viewerTok, "", "POST", "/api/auth/onboarding/complete", map[string]any{"avatarUrl": address}); rec.Code != 200 {
			t.Fatalf("onboarding: %d %s", rec.Code, rec.Body)
		}
		got[protocol.User](t, f.do(f.viewerTok, "", "DELETE", "/api/auth/me/picture", nil), 200)
	}
	if open(f, theirs) != 200 || open(f, logo) != 200 {
		t.Fatal("a picture of somebody else is gone")
	}
}

// A snapshot can be planned while its organization is being deleted. Its provider still has to be told.
func TestDeleteOrganizationReleasesSnapshots(t *testing.T) {
	f := newSharingFixture(t)
	id := f.teamWS.ID
	project, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: id, TargetID: "tgt-" + id, Name: "P", Slug: "p", Cwd: "/tmp/p"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.exec(`DELETE FROM cloud_snapshot_deletes WHERE workspace_id = $1`, id) })

	planned, err := f.store.Pool().Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer planned.Rollback(f.ctx)
	if _, err := planned.Exec(f.ctx, `SELECT 1 FROM projects WHERE id = $1 FOR SHARE`, project.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := planned.Exec(f.ctx, `INSERT INTO cloud_snapshots (id, workspace_id, project_id, repo, branch, service_id, snapshot_ref, pending_deletes)
		VALUES ($1, $2, $3, 'example.com/a/b', 'main', 'svc', $1 || ':now', jsonb_build_array(jsonb_build_object('serviceId', 'svc', 'ref', $1 || ':before')))`,
		"snp-"+id, id, project.ID); err != nil {
		t.Fatal(err)
	}
	deleted := make(chan error, 1)
	go func() {
		_, err := f.store.DeleteWorkspace(f.ctx, id, f.creator.ID)
		deleted <- err
	}()
	for waits := false; !waits; time.Sleep(10 * time.Millisecond) {
		select {
		case err := <-deleted:
			t.Fatalf("it did not wait for the planned snapshot: %v", err)
		default:
		}
		if err := f.store.Pool().QueryRow(f.ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waits); err != nil {
			t.Fatal(err)
		}
	}
	if err := planned.Commit(f.ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-deleted; err != nil {
		t.Fatal(err)
	}
	var owed int
	if err := f.store.Pool().QueryRow(f.ctx, `SELECT COUNT(*) FROM cloud_snapshot_deletes WHERE workspace_id = $1 AND service_id = 'svc'`, id).Scan(&owed); err != nil || owed != 2 {
		t.Fatalf("%d snapshots to delete at their provider, want 2 (%v)", owed, err)
	}
}
