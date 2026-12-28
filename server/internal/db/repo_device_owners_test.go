package db_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestLookupWorkspaceUserDisplays(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()

	wsA, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "A", Slug: "ws-disp-a-" + uuid.NewString()[:8]})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsA.ID) })

	wsB, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "B", Slug: "ws-disp-b-" + uuid.NewString()[:8]})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsB.ID) })

	u1, err := store.CreateUser(ctx, protocol.User{WorkspaceID: wsA.ID, Email: "u1@example.com", Name: "Alex Kim", AvatarURL: "https://avatars.example.test/alex.png", Role: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	u2, err := store.CreateUser(ctx, protocol.User{WorkspaceID: wsA.ID, Email: "secret@example.com", Name: "", AvatarURL: "", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	uB, err := store.CreateUser(ctx, protocol.User{WorkspaceID: wsB.ID, Email: "uB@example.com", Name: "Other WS", AvatarURL: "https://avatars.example.test/other.png", Role: "owner"})
	if err != nil {
		t.Fatal(err)
	}

	got, err := store.LookupWorkspaceUserDisplays(ctx, wsA.ID, []string{u1.ID, u1.ID, u2.ID, uB.ID, ""})
	if err != nil {
		t.Fatalf("LookupWorkspaceUserDisplays: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d entries, want 2: %+v", len(got), got)
	}
	if got[u1.ID] != (db.UserDisplay{Name: "Alex Kim", AvatarURL: "https://avatars.example.test/alex.png"}) {
		t.Errorf("u1 = %+v", got[u1.ID])
	}
	if got[u2.ID] != (db.UserDisplay{Name: "", AvatarURL: ""}) {
		t.Errorf("u2 = %+v, want empty (never email)", got[u2.ID])
	}
	if _, leaked := got[uB.ID]; leaked {
		t.Errorf("cross-workspace user leaked: %+v", got[uB.ID])
	}
}
