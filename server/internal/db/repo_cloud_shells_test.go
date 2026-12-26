package db_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestCloudShellOpenedBy(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	id := "sbx_shells_" + uuid.NewString()[:8]
	if _, err := store.CreateCloudSandbox(ctx, db.CloudSandboxRow{ID: id, RequestID: "req_" + id, WorkspaceID: db.DefaultWorkspaceID, Kind: "thread", Size: "large"},
		db.CloudEventRow{Type: protocol.CloudEventRequested}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE id = $1`, id)
	})
	add := func(typ, actor string, data map[string]any) {
		t.Helper()
		if err := store.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: id, Type: typ, ActorKind: protocol.CloudActorUser, ActorID: actor, RequestID: "r", Data: data}); err != nil {
			t.Fatal(err)
		}
	}
	want := func(when string, pid uint32, who string) {
		t.Helper()
		got, err := store.CloudShellOpenedBy(ctx, id, pid)
		if got != who || errors.Is(err, db.ErrNotFound) != (who == "") || (err != nil && who != "") {
			t.Errorf("%s: %q %v, want %q", when, got, err, who)
		}
	}
	want("no event", 42, "")
	add(protocol.CloudEventShellOpened, "ada", map[string]any{"pid": 42})
	add(protocol.CloudEventShellOpened, "bob", map[string]any{"pid": 420})
	add(protocol.CloudEventShellJoined, "carol", map[string]any{"pid": 42, "opened_by": "ada"})
	want("open", 42, "ada")
	want("another one", 420, "bob")
	add(protocol.CloudEventShellClosed, "ada", map[string]any{"pid": 42, "reason": "paused"})
	want("the sandbox slept", 42, "ada")
	add(protocol.CloudEventShellClosed, "ada", map[string]any{"pid": 42, "reason": "exited"})
	want("ended", 42, "")
	add(protocol.CloudEventShellOpened, "carol", map[string]any{"pid": 42})
	want("the pid came again", 42, "carol")
}
