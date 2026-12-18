package db_test

import (
	"context"
	"os"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// TestRetirePoolNodesMigration (TON-207): 060 turns an existing pool host into a shared device
// with its own target; running it again changes nothing.
func TestRetirePoolNodesMigration(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(ctx, testdb.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "pool-retire", Slug: db.MakeWorkspaceSlug("pool-retire")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID) })
	nodeID := "pool-" + ws.ID[:8]
	if _, err := store.Pool().Exec(ctx, `INSERT INTO nodes (id, workspace_id, name, hostname, os, arch, embedded, status, version, capabilities, kind, access, owner_user_id, last_seen_at, created_at, updated_at)
		VALUES ($1, $2, 'Old pool', '', 'linux', '', FALSE, 'offline', '', '[]'::jsonb, 'pool', 'shared', '', NOW(), NOW(), NOW())`, nodeID, ws.ID); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("migrations/060_retire_pool_nodes.sql")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := store.Pool().Exec(ctx, string(raw)); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
	}
	n, err := store.GetNode(ctx, nodeID)
	if err != nil || n.Kind != "device" || n.Access != "shared" {
		t.Fatalf("node after 060: %+v %v", n, err)
	}
	if _, err := store.GetTarget(ctx, db.DeviceTargetID(nodeID)); err != nil {
		t.Fatalf("the old pool host must get its device target: %v", err)
	}
}
