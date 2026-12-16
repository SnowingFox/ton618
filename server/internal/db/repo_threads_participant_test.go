package db_test

import (
	"context"
	"sort"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestListThreadsParticipantAndArchivedOnly (TON-161): participant keeps only threads the user
// created or may edit, never widening visibility; ArchivedOnly lists archived threads only.
func TestListThreadsParticipantAndArchivedOnly(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatalf("SeedLocalDefaults: %v", err)
	}
	pool := store.Pool()
	ws := "part-" + uuid.NewString()[:8]
	if _, err := store.CreateWorkspace(ctx, protocol.Workspace{ID: ws, Slug: ws, Name: ws}); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = pool.Exec(c, `DELETE FROM threads WHERE workspace_id = $1`, ws)
		_, _ = pool.Exec(c, `DELETE FROM users WHERE workspace_id = $1`, ws)
		_, _ = pool.Exec(c, `DELETE FROM workspaces WHERE id = $1`, ws)
	})
	alice, bob := "u-a-"+ws, "u-b-"+ws
	for _, u := range []string{alice, bob} {
		if _, err := pool.Exec(ctx, `INSERT INTO users (id, workspace_id, email, name) VALUES ($1, $2, $3, $1)`, u, ws, u+"@example.test"); err != nil {
			t.Fatalf("insert user: %v", err)
		}
	}
	thread := func(id string, owner *string, visibility string, editors []string, archived bool) {
		t.Helper()
		if editors == nil {
			editors = []string{}
		}
		if _, err := pool.Exec(ctx, `INSERT INTO threads (id, workspace_id, target_id, created_by_user_id, visibility, editor_user_ids, archived)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, id, ws, db.DefaultLocalTargetID, owner, visibility, editors, archived); err != nil {
			t.Fatalf("insert thread %s: %v", id, err)
		}
	}
	thread("a-team-"+ws, &alice, "workspace", nil, false)
	thread("a-priv-"+ws, &alice, "private", nil, false)
	thread("b-team-"+ws, &bob, "workspace", nil, false)
	thread("b-shared-"+ws, &bob, "workspace", []string{alice}, false)
	thread("b-priv-ed-"+ws, &bob, "private", []string{alice}, false)
	thread("b-priv-"+ws, &bob, "private", nil, false)
	thread("legacy-"+ws, nil, "workspace", nil, false)
	thread("a-arch-"+ws, &alice, "workspace", nil, true)
	thread("b-arch-"+ws, &bob, "workspace", nil, true)

	ids := func(f db.ThreadFilter) []string {
		t.Helper()
		f.WorkspaceID = ws
		got, err := store.ListThreads(ctx, f)
		if err != nil {
			t.Fatalf("ListThreads: %v", err)
		}
		out := make([]string, 0, len(got))
		for _, th := range got {
			out = append(out, th.ID[:len(th.ID)-len(ws)-1])
		}
		sort.Strings(out)
		return out
	}
	eq := func(name string, got []string, want ...string) {
		t.Helper()
		sort.Strings(want)
		if len(got) != len(want) {
			t.Fatalf("%s = %v, want %v", name, got, want)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("%s = %v, want %v", name, got, want)
			}
		}
	}

	eq("alice all", ids(db.ThreadFilter{ViewerUserID: alice}),
		"a-team", "a-priv", "b-team", "b-shared", "b-priv-ed", "legacy")
	eq("alice mine", ids(db.ThreadFilter{ViewerUserID: alice, ParticipantUserID: alice}),
		"a-team", "a-priv", "b-shared", "b-priv-ed")
	eq("alice mine + unowned", ids(db.ThreadFilter{ViewerUserID: alice, ParticipantUserID: alice, ParticipantIncludeUnowned: true}),
		"a-team", "a-priv", "b-shared", "b-priv-ed", "legacy")
	// The sidebar (creator only): threads shared to Alice as an editor stay on the Threads page.
	eq("alice created", ids(db.ThreadFilter{ViewerUserID: alice, ParticipantUserID: alice, ParticipantCreatorOnly: true}),
		"a-team", "a-priv")
	eq("alice created + unowned", ids(db.ThreadFilter{ViewerUserID: alice, ParticipantUserID: alice, ParticipantCreatorOnly: true, ParticipantIncludeUnowned: true}),
		"a-team", "a-priv", "legacy")
	// Asking for Bob's threads never shows Bob's private ones to Alice.
	eq("alice asks bob", ids(db.ThreadFilter{ViewerUserID: alice, ParticipantUserID: bob}),
		"b-team", "b-shared", "b-priv-ed")
	eq("archived only", ids(db.ThreadFilter{ViewerUserID: alice, ArchivedOnly: true}), "a-arch", "b-arch")
	eq("archived only mine", ids(db.ThreadFilter{ViewerUserID: alice, ArchivedOnly: true, ParticipantUserID: alice}), "a-arch")
	eq("include archived", ids(db.ThreadFilter{ViewerUserID: bob, ParticipantUserID: bob, IncludeArchived: true}),
		"b-team", "b-shared", "b-priv-ed", "b-priv", "b-arch")
}
