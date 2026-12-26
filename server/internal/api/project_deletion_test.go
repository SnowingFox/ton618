package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A member deletes the workspace project they made while nobody else uses it. Admins delete any (TON-526).
func TestAMemberDeletesTheUnusedProjectTheyMade(t *testing.T) {
	f, ctx := newConfigRolesFixture(t), context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.store.Pool().Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO nodes (id, workspace_id, name, kind, access) VALUES ('n-' || $1, $1, 'n', 'device', 'shared')`, f.team.ID)
	exec(`INSERT INTO execution_targets (id, workspace_id, node_id, name, kind) VALUES ('t-' || $1, $1, 'n-' || $1, 't', 'local')`, f.team.ID)
	project := func(maker string) string {
		t.Helper()
		p, err := f.store.CreateProject(ctx, protocol.Project{WorkspaceID: f.team.ID, Name: "web", TargetID: "t-" + f.team.ID, Cwd: "/w/web", CreatedByUserID: maker})
		if err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	thread := func(id, person string) {
		t.Helper()
		if _, err := f.store.CreateThread(ctx, protocol.Thread{WorkspaceID: f.team.ID, ProjectID: id, TargetID: "t-" + f.team.ID, CreatedByUserID: person,
			Visibility: "private", Title: "secret plan", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle}); err != nil {
			t.Fatal(err)
		}
	}
	ask := func(token, id string) protocol.ProjectDeletion {
		t.Helper()
		rec := f.do(token, http.MethodGet, "/api/projects/"+id+"/deletion", nil)
		var out protocol.ProjectDeletion
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "secret") {
			t.Fatalf("deletion of %s: %d %s", id, rec.Code, rec.Body)
		}
		return out
	}
	remove := func(token, id string, want int, code string) {
		t.Helper()
		rec := f.do(token, http.MethodDelete, "/api/projects/"+id, nil)
		if rec.Code != want || !strings.Contains(rec.Body.String(), code) {
			t.Fatalf("DELETE: %d %s, want %d %s", rec.Code, rec.Body, want, code)
		}
		if _, err := f.store.GetProject(ctx, id); (err == nil) == (want == http.StatusNoContent) {
			t.Fatalf("the project after %d: %v", want, err)
		}
	}

	// Their own, with their own things in it.
	mine := project(f.member.ID)
	thread(mine, f.member.ID)
	actor := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorUser, ID: f.member.ID})
	if _, err := f.store.CreateIssue(actor, protocol.Issue{WorkspaceID: f.team.ID, ProjectID: mine, Title: "i"}); err != nil {
		t.Fatal(err)
	}
	if got := ask(f.memberSess, mine); got != (protocol.ProjectDeletion{Allowed: true, Issues: 1}) {
		t.Fatalf("their own: %+v", got)
	}
	remove(f.memberKey, mine, http.StatusForbidden, "") // a key without full access
	// Somebody else's private thread stops it. It isn't named or counted.
	thread(mine, f.admin.ID)
	if got := ask(f.memberSess, mine); got != (protocol.ProjectDeletion{Reason: projectInUseMessage}) {
		t.Fatalf("in use: %+v", got)
	}
	remove(f.memberSess, mine, http.StatusConflict, errCodeProjectInUse)
	exec(`DELETE FROM threads WHERE project_id = $1 AND created_by_user_id = $2`, mine, f.admin.ID)
	remove(f.memberSess, mine, http.StatusNoContent, "")

	// Somebody else's, also when it is empty.
	theirs := project(f.owner.ID)
	if got := ask(f.memberSess, theirs); got != (protocol.ProjectDeletion{Reason: adminOnlyMessage}) {
		t.Fatalf("somebody else's: %+v", got)
	}
	remove(f.memberSess, theirs, http.StatusForbidden, "admin_only")
	thread(theirs, f.member.ID)
	if got := ask(f.adminSess, theirs); got != (protocol.ProjectDeletion{Allowed: true}) {
		t.Fatalf("an admin: %+v", got)
	}
	remove(f.adminSess, theirs, http.StatusNoContent, "")

	// What an admin has set up in it stops the member too. Opening the environment page alone changes nothing.
	set := project(f.member.ID)
	if rec := f.do(f.memberSess, http.MethodGet, "/api/projects/"+set+"/environment", nil); rec.Code != http.StatusOK {
		t.Fatalf("environment: %d %s", rec.Code, rec.Body)
	}
	if got := ask(f.memberSess, set); !got.Allowed {
		t.Fatalf("with the default environment: %+v", got)
	}
	spec := map[string]any{"format_version": 1, "repositories": []map[string]any{{"url": "https://github.com/acme/app"}}}
	if rec := f.do(f.adminSess, http.MethodPut, "/api/projects/"+set+"/environment", map[string]any{"spec": spec}); rec.Code != http.StatusOK {
		t.Fatalf("an admin saves the environment: %d %s", rec.Code, rec.Body)
	}
	if got := ask(f.memberSess, set); got.Allowed {
		t.Fatal("an admin's environment doesn't stop the member")
	}
	remove(f.memberSess, set, http.StatusConflict, errCodeProjectInUse)
	remove(f.adminSess, set, http.StatusNoContent, "")

	// A personal project of somebody else doesn't exist, also for an admin.
	hidden := project(f.member.ID)
	exec(`UPDATE projects SET only_user_id = $2 WHERE id = $1`, hidden, f.member.ID)
	if rec := f.do(f.adminSess, http.MethodGet, "/api/projects/"+hidden+"/deletion", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("an admin asks about a personal project: %d %s", rec.Code, rec.Body)
	}
	remove(f.adminSess, hidden, http.StatusNotFound, "")
	remove(f.memberSess, hidden, http.StatusNoContent, "")
}
