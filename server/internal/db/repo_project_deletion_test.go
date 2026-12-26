package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// deletionFixture is a workspace project that Mia made on her own computer. Bob is another member.
type deletionFixture struct {
	t                 *testing.T
	store             *db.DB
	ws, mia, bob      string
	mine, his, shared string // targets
	project           protocol.Project
}

func newDeletionFixture(t *testing.T) *deletionFixture {
	t.Helper()
	store, ctx, tag := openTestDB(t), context.Background(), uuid.NewString()[:8]
	f := &deletionFixture{t: t, store: store, mia: "u-mia-" + tag, bob: "u-bob-" + tag}
	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "Deletion", Slug: "deletion-" + tag})
	if err != nil {
		t.Fatal(err)
	}
	f.ws = ws.ID
	t.Cleanup(func() {
		for _, q := range []string{`DELETE FROM threads WHERE workspace_id = $1`, `DELETE FROM projects WHERE workspace_id = $1`, `DELETE FROM workspaces WHERE id = $1`} {
			_, _ = store.Pool().Exec(context.Background(), q, f.ws)
		}
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM users WHERE id = ANY($1)`, []string{f.mia, f.bob})
	})
	ensureTestUser(t, store, f.mia)
	ensureTestUser(t, store, f.bob)
	target := func(name, owner, access string) string {
		id := name + "-" + tag
		f.sql(`INSERT INTO nodes (id, workspace_id, name, kind, owner_user_id, access) VALUES ($1, $2, $1, 'device', $3, $4)`, "node-"+id, f.ws, owner, access)
		f.sql(`INSERT INTO execution_targets (id, workspace_id, node_id, name, kind) VALUES ($1, $2, $3, $1, 'local')`, "tgt-"+id, f.ws, "node-"+id)
		return "tgt-" + id
	}
	f.mine, f.his, f.shared = target("mia", f.mia, "personal"), target("bob", f.bob, "personal"), target("shared", f.bob, "shared")
	if f.project, err = store.CreateProject(ctx, protocol.Project{WorkspaceID: f.ws, Name: "web", TargetID: f.mine, Cwd: "/w/web", CreatedByUserID: f.mia}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *deletionFixture) sql(q string, args ...any) {
	f.t.Helper()
	if _, err := f.store.Pool().Exec(context.Background(), q, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *deletionFixture) thread(person, target string) protocol.Thread {
	f.t.Helper()
	th, err := f.store.CreateThread(context.Background(), protocol.Thread{WorkspaceID: f.ws, ProjectID: f.project.ID, TargetID: target, CreatedByUserID: person,
		Title: "t", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle})
	if err != nil {
		f.t.Fatal(err)
	}
	return th
}

func (f *deletionFixture) issue(kind protocol.IssueActorKind, id string) {
	f.t.Helper()
	ctx := db.WithIssueActor(context.Background(), db.IssueActor{Kind: kind, ID: id})
	if _, err := f.store.CreateIssue(ctx, protocol.Issue{WorkspaceID: f.ws, ProjectID: f.project.ID, Title: "i"}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *deletionFixture) location(target string) {
	f.t.Helper()
	if err := f.store.PutProjectCheckoutPath(context.Background(), f.project.ID, target, "/w/web", false); err != nil {
		f.t.Fatal(err)
	}
}

func (f *deletionFixture) environment(authors ...string) (id string) {
	f.t.Helper()
	id = uuid.NewString()
	f.sql(`INSERT INTO environments (id, workspace_id, project_id, name, current_version) VALUES ($1, $2, $3, 'e', $4)`, id, f.ws, f.project.ID, len(authors))
	for i, author := range authors {
		f.sql(`INSERT INTO environment_versions (environment_id, version, spec, author) VALUES ($1, $2, '{}', $3)`, id, i+1, author)
	}
	return id
}

func (f *deletionFixture) mcp(scope, owner string) {
	f.t.Helper()
	f.sql(`INSERT INTO mcp_servers (id, workspace_id, project_id, name, scope, owner_user_id) VALUES ($1, $2, $3, 'm', $4, $5)`, uuid.NewString(), f.ws, f.project.ID, scope, owner)
}

func (f *deletionFixture) upload(ends string) {
	f.t.Helper()
	f.sql(`INSERT INTO cloud_sync_uploads (id, workspace_id, project_id, user_id, kind, part_size, expires_at) VALUES ($1, $2, $3, $4, 'folder', 1, now() + $5::interval)`,
		uuid.NewString(), f.ws, f.project.ID, f.bob, ends)
}

// save is a copy of the disk that a thread of the project worked on.
func (f *deletionFixture) save(thread string) {
	f.t.Helper()
	id, box := uuid.NewString(), "sbx-"+uuid.NewString()
	f.sql(`INSERT INTO cloud_sandboxes (id, request_id, workspace_id, owner_user_id, kind, thread_id, state) VALUES ($1, 'req_' || $1, $2, $3, 'thread', $4, 'killed')`, box, f.ws, f.mia, thread)
	f.t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE id = $1`, box)
	})
	f.sql(`INSERT INTO cloud_saves (id, workspace_id, sandbox_id, use_count, op_seq, number, bytes) VALUES ($1, $2, $3, 1, 1, 1, 1)`, id, f.ws, box)
	f.sql(`INSERT INTO cloud_save_threads (save_id, thread_id, project_id) VALUES ($1, $2, $3)`, id, thread, f.project.ID)
}

func (f *deletionFixture) automation(maker, runsAs string) {
	f.t.Helper()
	f.sql(`INSERT INTO automations (id, workspace_id, name, target_kind, project_id, created_by_user_id, run_as_user_id) VALUES ($1, $2, 'a', 'project', $3, $4, $5)`,
		uuid.NewString(), f.ws, f.project.ID, maker, runsAs)
}

// Whoever made a project deletes it while nobody else has anything in it (TON-526).
func TestWhoMadeAProjectDeletesItWhileNobodyElseUsesIt(t *testing.T) {
	for name, tc := range map[string]struct {
		has  func(f *deletionFixture)
		want error
	}{
		"nothing in it": {has: func(*deletionFixture) {}},
		"only their own things": {has: func(f *deletionFixture) {
			th := f.thread(f.mia, f.shared)
			f.issue(protocol.IssueActorUser, f.mia)
			f.issue(protocol.IssueActorThread, th.ID)
			f.issue(protocol.IssueActorBot, th.ID)
			f.location(f.shared) // her thread runs there
			f.automation(f.mia, f.mia)
		}},
		"made on a shared computer": {has: func(f *deletionFixture) {
			f.sql(`UPDATE projects SET target_id = $2 WHERE id = $1`, f.project.ID, f.shared)
		}},
		"a location on a computer that is gone": {has: func(f *deletionFixture) { f.location("tgt-gone") }},
		"somebody else's thread":                {has: func(f *deletionFixture) { f.thread(f.bob, f.shared) }, want: db.ErrProjectInUse},
		"a thread whose person is gone": {has: func(f *deletionFixture) {
			f.sql(`UPDATE threads SET created_by_user_id = NULL WHERE id = $1`, f.thread(f.bob, f.shared).ID)
		}, want: db.ErrProjectInUse},
		"somebody else's issue": {has: func(f *deletionFixture) { f.issue(protocol.IssueActorUser, f.bob) }, want: db.ErrProjectInUse},
		"an issue of somebody else's agent": {has: func(f *deletionFixture) {
			th := f.thread(f.bob, f.shared)
			f.issue(protocol.IssueActorThread, th.ID)
			f.sql(`UPDATE threads SET project_id = NULL WHERE id = $1`, th.ID)
		}, want: db.ErrProjectInUse},
		"an issue nobody is known to have made":  {has: func(f *deletionFixture) { f.issue(protocol.IssueActorSystem, "") }, want: db.ErrProjectInUse},
		"a location on somebody else's computer": {has: func(f *deletionFixture) { f.location(f.his) }, want: db.ErrProjectInUse},
		"a location that an admin added":         {has: func(f *deletionFixture) { f.location(f.shared) }, want: db.ErrProjectInUse},
		"moved to somebody else's computer": {has: func(f *deletionFixture) {
			f.sql(`UPDATE projects SET target_id = $2 WHERE id = $1`, f.project.ID, f.his)
		}, want: db.ErrProjectInUse},
		"a folder on somebody else's computer": {has: func(f *deletionFixture) {
			f.sql(`INSERT INTO project_folders (id, project_id, position, name) VALUES ($1 || '-f', $1, 1, 'docs')`, f.project.ID)
			f.sql(`INSERT INTO project_folder_paths (folder_id, target_id, path) VALUES ($1 || '-f', $2, '/w/docs')`, f.project.ID, f.his)
		}, want: db.ErrProjectInUse},
		"a copy of somebody else's folder": {has: func(f *deletionFixture) {
			f.sql(`INSERT INTO cloud_folder_copies (id, workspace_id, project_id, folder_key, owner_user_id, blob_key, expires_at) VALUES ($1, $2, $3, 'k', $4, 'b', now() + interval '1 day')`,
				uuid.NewString(), f.ws, f.project.ID, f.bob)
		}, want: db.ErrProjectInUse},
		"a copy of cloud work whose thread left the project": {has: func(f *deletionFixture) {
			th := f.thread(f.bob, f.shared)
			f.save(th.ID)
			f.sql(`UPDATE threads SET project_id = NULL WHERE id = $1`, th.ID)
		}, want: db.ErrProjectInUse},
		"a copy of their own cloud work":               {has: func(f *deletionFixture) { f.save(f.thread(f.mia, f.shared).ID) }},
		"the default environment, and her own version": {has: func(f *deletionFixture) { f.environment("system", f.mia) }},
		"an environment that an admin set up":          {has: func(f *deletionFixture) { f.environment("system", f.bob, f.mia) }, want: db.ErrProjectInUse},
		"an environment from the repository's file":    {has: func(f *deletionFixture) { f.environment("system", "repo@abc") }, want: db.ErrProjectInUse},
		"instructions":                            {has: func(f *deletionFixture) { f.sql(`UPDATE projects SET instructions = 'x' WHERE id = $1`, f.project.ID) }, want: db.ErrProjectInUse},
		"a setup script":                          {has: func(f *deletionFixture) { f.sql(`UPDATE projects SET setup_script = 'x' WHERE id = $1`, f.project.ID) }, want: db.ErrProjectInUse},
		"her own MCP server":                      {has: func(f *deletionFixture) { f.mcp("personal", f.mia) }},
		"somebody else's own MCP server":          {has: func(f *deletionFixture) { f.mcp("personal", f.bob) }, want: db.ErrProjectInUse},
		"an MCP server of the project":            {has: func(f *deletionFixture) { f.mcp("project", "") }, want: db.ErrProjectInUse},
		"somebody else's upload":                  {has: func(f *deletionFixture) { f.upload("1 day") }, want: db.ErrProjectInUse},
		"an upload that is over":                  {has: func(f *deletionFixture) { f.upload("-1 day") }},
		"somebody else's automation":              {has: func(f *deletionFixture) { f.automation(f.bob, f.bob) }, want: db.ErrProjectInUse},
		"an automation that runs as someone else": {has: func(f *deletionFixture) { f.automation(f.mia, f.bob) }, want: db.ErrProjectInUse},
		"made by somebody else": {has: func(f *deletionFixture) {
			f.sql(`UPDATE projects SET created_by_user_id = $2 WHERE id = $1`, f.project.ID, f.bob)
		}, want: db.ErrNotFound},
		"nobody knows who made it": {has: func(f *deletionFixture) {
			f.sql(`UPDATE projects SET created_by_user_id = '' WHERE id = $1`, f.project.ID)
		}, want: db.ErrNotFound},
		"personal, of somebody else": {has: func(f *deletionFixture) {
			f.sql(`UPDATE projects SET only_user_id = $2 WHERE id = $1`, f.project.ID, f.bob)
		}, want: db.ErrNotFound},
		"personal, their own": {has: func(f *deletionFixture) {
			f.sql(`UPDATE projects SET only_user_id = $2, created_by_user_id = '' WHERE id = $1`, f.project.ID, f.mia)
			f.issue(protocol.IssueActorSystem, "")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f, ctx := newDeletionFixture(t), context.Background()
			tc.has(f)
			if _, err := f.store.LookAtProjectDeletion(ctx, f.project.ID, &f.mia); !errors.Is(err, tc.want) {
				t.Errorf("may she delete it: %v, want %v", err, tc.want)
			}
			if err := f.store.DeleteProjectAs(ctx, f.project.ID, ""); !errors.Is(err, db.ErrNotFound) {
				t.Fatalf("nobody deletes it: %v", err)
			}
			if err := f.store.DeleteProjectAs(ctx, f.project.ID, f.mia); !errors.Is(err, tc.want) {
				t.Fatalf("she deletes it: %v, want %v", err, tc.want)
			}
			if _, err := f.store.GetProject(ctx, f.project.ID); errors.Is(err, db.ErrNotFound) != (tc.want == nil) {
				t.Fatalf("the project afterwards: %v", err)
			}
		})
	}
}

// An admin saves the environment at the same moment. A version needs only the environment's row, not the project's.
func TestNoSavedEnvironmentIsLostBesideADeletion(t *testing.T) {
	f, ctx := newDeletionFixture(t), context.Background()
	id := f.environment("system")
	tx, err := f.store.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `UPDATE environments SET current_version = 2 WHERE id = $1`, id); err != nil { // as AddEnvironmentVersion
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- f.store.DeleteProjectAs(ctx, f.project.ID, f.mia) }()
	select {
	case err := <-done:
		t.Fatalf("the deletion didn't wait: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if _, err := tx.Exec(ctx, `INSERT INTO environment_versions (environment_id, version, spec, author) VALUES ($1, 2, '{}', $2)`, id, f.bob); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, db.ErrProjectInUse) {
		t.Fatalf("the deletion = %v, want ErrProjectInUse", err)
	}
}

// Something of Bob's comes at the same moment: it is there before the look and stops the deletion, or it comes too late.
func TestNothingOfOthersIsLostBesideADeletion(t *testing.T) {
	put := map[string]string{
		"thread":     `INSERT INTO threads (id, workspace_id, project_id, target_id, created_by_user_id) VALUES ($1, $2, $3, $4, $5)`,
		"issue":      `INSERT INTO issues (id, workspace_id, project_id, title, code, number) SELECT $1, $2, $3, 'i', $1, 1 WHERE $4 <> $5`,
		"location":   `INSERT INTO project_checkouts (project_id, target_id, path) SELECT $3, $4, '/w' WHERE $1 <> $2 AND $5 <> ''`,
		"automation": `INSERT INTO automations (id, workspace_id, name, project_id, created_by_user_id) SELECT $1, $2, 'a', $3, $5 WHERE $4 <> ''`,
	}
	for what, q := range put {
		t.Run(what+" first", func(t *testing.T) {
			f, ctx := newDeletionFixture(t), context.Background()
			tx, err := f.store.Pool().Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			if _, err := tx.Exec(ctx, q, uuid.NewString(), f.ws, f.project.ID, f.his, f.bob); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- f.store.DeleteProjectAs(ctx, f.project.ID, f.mia) }()
			select {
			case err := <-done:
				t.Fatalf("the deletion didn't wait: %v", err)
			case <-time.After(300 * time.Millisecond):
			}
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if err := <-done; !errors.Is(err, db.ErrProjectInUse) {
				t.Fatalf("the deletion = %v, want ErrProjectInUse", err)
			}
		})
		t.Run(what+" too late", func(t *testing.T) {
			f, ctx := newDeletionFixture(t), context.Background()
			if err := f.store.DeleteProjectAs(ctx, f.project.ID, f.mia); err != nil {
				t.Fatal(err)
			}
			if _, err := f.store.Pool().Exec(ctx, q, uuid.NewString(), f.ws, f.project.ID, f.his, f.bob); err == nil {
				t.Fatal("it was put into a project that is gone")
			}
		})
	}
}
