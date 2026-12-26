package db_test

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Migration 131 (TON-534) makes a folder project personal when nobody else works in it, and changes no other project.
func TestLocalFolderProjectsMigration(t *testing.T) {
	d := openTestDB(t)
	ctx := context.Background()
	sfx := uuid.NewString()[:8]
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := d.Pool().Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%v: %s", err, sql)
		}
	}
	ada, bob, left := "ada-"+sfx, "bob-"+sfx, "left-"+sfx
	team, alone, strict := "team-"+sfx, "alone-"+sfx, "strict-"+sfx
	for _, ws := range []string{team, alone, strict} {
		exec(`INSERT INTO workspaces (id, slug, name, allow_private_threads) VALUES ($1, $1, $1, $2)`, ws, ws != strict)
	}
	for _, person := range []string{ada, bob, left} {
		exec(`INSERT INTO users (id, workspace_id, email, name, role) VALUES ($1, $2, $1 || '@example.com', $1, 'member')`, person, team)
	}
	for ws, members := range map[string][]string{team: {ada, bob}, alone: {ada}, strict: {ada}} {
		for _, person := range members {
			exec(`INSERT INTO workspace_members (workspace_id, user_id, role, joined_at) VALUES ($1, $2, 'member', NOW()) ON CONFLICT DO NOTHING`, ws, person)
		}
	}
	exec(`INSERT INTO nodes (id, workspace_id, name, kind, owner_user_id) VALUES ($1, $2, 'mac', 'device', $3)`, "n-"+sfx, team, ada)
	exec(`INSERT INTO execution_targets (id, workspace_id, node_id, name, kind) VALUES ($1, $2, $3, 'mac', 'local')`, "mac-"+sfx, team, "n-"+sfx)

	type project struct {
		ws, maker, address string
		on                 string // the computer
		with               func(id string)
		want               string // only_user_id
	}
	thread := func(id, ws, by, visibility string, editors ...string) {
		t.Helper()
		if editors == nil {
			editors = []string{}
		}
		th, err := d.CreateThread(ctx, protocol.Thread{WorkspaceID: ws, ProjectID: id, Title: "t", Harness: protocol.HarnessClaudeCode, CreatedByUserID: by})
		if err != nil {
			t.Fatal(err)
		}
		exec(`UPDATE threads SET visibility = $2, editor_user_ids = $3 WHERE id = $1`, th.ID, visibility, editors)
	}
	number := 0
	issue := func(id, by string) {
		t.Helper()
		iss := "iss-" + id
		number++
		exec(`INSERT INTO issues (id, workspace_id, project_id, code, number, title) VALUES ($1, $2, $3, $1, $4, 'x')`, iss, team, id, number)
		if by != "" {
			exec(`INSERT INTO issue_events (id, issue_id, workspace_id, kind, actor_kind, actor_id) VALUES ($1, $1, $2, 'created', 'user', $3)`, iss, team, by)
		}
	}
	projects := map[string]project{
		"mine":              {ws: team, maker: ada, with: func(id string) { thread(id, team, ada, "workspace"); issue(id, ada) }, want: ada},
		"empty":             {ws: team, maker: ada, want: ada},
		"bobs thread":       {ws: team, maker: ada, with: func(id string) { thread(id, team, bob, "private") }},
		"bob is an editor":  {ws: team, maker: ada, with: func(id string) { thread(id, team, ada, "private", bob) }},
		"bobs issue":        {ws: team, maker: ada, with: func(id string) { issue(id, bob) }},
		"an imported issue": {ws: team, maker: ada, with: func(id string) { issue(id, "") }},
		"nobodys thread":    {ws: team, maker: ada, with: func(id string) { thread(id, team, "", "workspace") }},
		"maker left":        {ws: team, maker: left},
		"maker not known":   {ws: team},
		"adas computer":     {ws: team, on: "mac-" + sfx, want: ada},
		"only her threads":  {ws: team, with: func(id string) { thread(id, team, ada, "workspace") }, want: ada},
		"only member":       {ws: alone, want: ada},
		"no private ones":   {ws: strict, maker: ada},
		"with an address":   {ws: team, maker: ada, address: "https://github.com/acme/web.git"},
	}
	ids := map[string]string{}
	for name, p := range projects {
		made, err := d.CreateProject(ctx, protocol.Project{WorkspaceID: p.ws, Name: name, Cwd: "/x", RepoURL: p.address, CreatedByUserID: p.maker, TargetID: p.on})
		if err != nil {
			t.Fatal(err)
		}
		if ids[name] = made.ID; p.with != nil {
			p.with(made.ID)
		}
	}
	sql, err := os.ReadFile("migrations/131_local_folder_projects.sql")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second time changes nothing
		if err := pgx.BeginFunc(ctx, d.Pool(), func(tx pgx.Tx) error { _, err := tx.Exec(ctx, string(sql)); return err }); err != nil {
			t.Fatal(err)
		}
	}
	for name, p := range projects {
		got, err := d.GetProject(ctx, ids[name])
		if err != nil || got.OnlyUserID != p.want {
			t.Errorf("%s: only %q, want %q (%v)", name, got.OnlyUserID, p.want, err)
		}
		var open int
		if err := d.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM threads WHERE project_id = $1 AND visibility <> 'private'`, got.ID).Scan(&open); err != nil || p.want != "" && open != 0 {
			t.Errorf("%s: %d threads that others see (%v)", name, open, err)
		}
	}
	var editors int
	if err := d.Pool().QueryRow(ctx, `SELECT cardinality(editor_user_ids) FROM threads WHERE project_id = $1`, ids["bob is an editor"]).Scan(&editors); err != nil || editors != 1 {
		t.Errorf("a shared thread lost its editor: %d, %v", editors, err)
	}
}
