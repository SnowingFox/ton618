package db_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestRemoveWorkspaceMemberRevokesSSHHostsAndClearsKeys is the DB-layer regression for TON-259:
// removing a workspace member must revoke their SSH hosts (both personal and shared), wipe
// ssh_key_enc in the same transaction, exclude them from ListTargets, refuse OpenSSHHostKey,
// refuse SetSSHHostKey, and refuse TouchSSHHost so the revoked node can never flip back online.
func TestRemoveWorkspaceMemberRevokesSSHHostsAndClearsKeys(t *testing.T) {
	store := openTestDB(t)
	store.SetSecretSealer(testBox(t, "ton259-db-test"))
	ctx := context.Background()

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{
		Name: "TON-259 WS",
		Slug: "ton259-" + uuid.NewString()[:8],
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})

	owner, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Email: "owner-" + uuid.NewString()[:6] + "@t.test", Name: "Owner", Role: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	alice, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Email: "alice-" + uuid.NewString()[:6] + "@t.test", Name: "Alice", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	bob, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Email: "bob-" + uuid.NewString()[:6] + "@t.test", Name: "Bob", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []struct{ uid, role string }{{owner.ID, "owner"}, {alice.ID, "member"}, {bob.ID, "member"}} {
		if err := store.AddWorkspaceMember(ctx, ws.ID, m.uid, m.role); err != nil {
			t.Fatal(err)
		}
	}

	sharedTgt, sharedDev, err := store.CreateSSHHost(ctx, db.SSHHostInput{
		WorkspaceID: ws.ID,
		OwnerUserID: alice.ID,
		Access:      "shared",
		Name:        "Alice Shared SSH",
		Host:        "10.0.0.10",
		Port:        22,
		User:        "alice",
		PrivateKey:  []byte("-----BEGIN OPENSSH PRIVATE KEY-----\nshared-secret\n-----END OPENSSH PRIVATE KEY-----\n"),
		HostKey:     "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITest",
		HostKeyFP:   "ED25519 SHA256:test",
	})
	if err != nil {
		t.Fatal(err)
	}
	personalTgt, personalDev, err := store.CreateSSHHost(ctx, db.SSHHostInput{
		WorkspaceID: ws.ID,
		OwnerUserID: alice.ID,
		Access:      "personal",
		Name:        "Alice Personal SSH",
		Host:        "10.0.0.11",
		Port:        22,
		User:        "alice",
		PrivateKey:  []byte("-----BEGIN OPENSSH PRIVATE KEY-----\npersonal-secret\n-----END OPENSSH PRIVATE KEY-----\n"),
		HostKey:     "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITest2",
		HostKeyFP:   "ED25519 SHA256:test2",
	})
	if err != nil {
		t.Fatal(err)
	}
	bobTgt, _, err := store.CreateSSHHost(ctx, db.SSHHostInput{
		WorkspaceID: ws.ID,
		OwnerUserID: bob.ID,
		Access:      "shared",
		Name:        "Bob Shared SSH",
		Host:        "10.0.0.12",
		Port:        22,
		User:        "bob",
		PrivateKey:  []byte("-----BEGIN OPENSSH PRIVATE KEY-----\nbob-secret\n-----END OPENSSH PRIVATE KEY-----\n"),
		HostKey:     "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITest3",
		HostKeyFP:   "ED25519 SHA256:test3",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Sanity before removal: keys decrypt, TouchSSHHost succeeds, ListTargets returns all 3.
	if key, err := store.OpenSSHHostKey(ctx, sharedTgt.ID); err != nil || len(key) == 0 {
		t.Fatalf("OpenSSHHostKey before removal: err=%v len=%d", err, len(key))
	}
	if err := store.TouchSSHHost(ctx, sharedDev.NodeID, true); err != nil {
		t.Fatalf("TouchSSHHost before removal: %v", err)
	}

	// Remove Alice from workspace.
	if err := store.RemoveWorkspaceMember(ctx, ws.ID, alice.ID, owner.ID); err != nil {
		t.Fatalf("RemoveWorkspaceMember: %v", err)
	}

	for _, tc := range []struct {
		name   string
		tgtID  string
		nodeID string
	}{
		{"shared", sharedTgt.ID, sharedDev.NodeID},
		{"personal", personalTgt.ID, personalDev.NodeID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// 1. Node row has RevokedAt populated and status=offline.
			n, err := store.GetNode(ctx, tc.nodeID)
			if err != nil {
				t.Fatalf("GetNode: %v", err)
			}
			if n.RevokedAt == "" || n.Status != protocol.NodeStatusOffline {
				t.Fatalf("revoked node = %+v, want RevokedAt set and status=offline", n)
			}

			// 2. ssh_key_enc is wiped to NULL in the DB.
			var enc []byte
			if err := store.Pool().QueryRow(ctx, `SELECT ssh_key_enc FROM execution_targets WHERE id = $1`, tc.tgtID).Scan(&enc); err != nil {
				t.Fatalf("query ssh_key_enc: %v", err)
			}
			if enc != nil {
				t.Fatalf("ssh_key_enc must be NULL after member removal, got %d bytes", len(enc))
			}

			// 3. OpenSSHHostKey refuses revoked target.
			if _, err := store.OpenSSHHostKey(ctx, tc.tgtID); !errors.Is(err, db.ErrNotFound) {
				t.Fatalf("OpenSSHHostKey on revoked host = %v, want ErrNotFound", err)
			}

			// 4. Even if ssh_key_enc were still present, OpenSSHHostKey MUST still refuse because n.revoked_at IS NOT NULL.
			if _, err := store.Pool().Exec(ctx, `UPDATE execution_targets SET ssh_key_enc = $2 WHERE id = $1`, tc.tgtID, []byte("stale-ciphertext")); err != nil {
				t.Fatal(err)
			}
			if _, err := store.OpenSSHHostKey(ctx, tc.tgtID); !errors.Is(err, db.ErrNotFound) {
				t.Fatalf("OpenSSHHostKey with stale ciphertext on revoked host = %v, want ErrNotFound", err)
			}
			_, _ = store.Pool().Exec(ctx, `UPDATE execution_targets SET ssh_key_enc = NULL WHERE id = $1`, tc.tgtID)

			// 5. SetSSHHostKey refuses revoked target.
			if _, err := store.SetSSHHostKey(ctx, tc.tgtID, []byte("new-key"), "fp", "hk", "hkfp"); !errors.Is(err, db.ErrNotFound) {
				t.Fatalf("SetSSHHostKey on revoked host = %v, want ErrNotFound", err)
			}

			// 6. TouchSSHHost refuses and never flips status back to online.
			if err := store.TouchSSHHost(ctx, tc.nodeID, true); !errors.Is(err, db.ErrNotFound) {
				t.Fatalf("TouchSSHHost on revoked host = %v, want ErrNotFound", err)
			}
			nAfter, err := store.GetNode(ctx, tc.nodeID)
			if err != nil {
				t.Fatalf("GetNode after TouchSSHHost: %v", err)
			}
			if nAfter.Status != protocol.NodeStatusOffline {
				t.Fatalf("TouchSSHHost flipped revoked node status to %q, want offline", nAfter.Status)
			}
		})
	}

	// 7. ListTargets excludes Alice's revoked SSH hosts while keeping Bob's active SSH host.
	listed, err := store.ListTargets(ctx, ws.ID)
	if err != nil {
		t.Fatalf("ListTargets: %v", err)
	}
	seen := map[string]bool{}
	for _, tgt := range listed {
		seen[tgt.ID] = true
	}
	if seen[sharedTgt.ID] || seen[personalTgt.ID] {
		t.Fatalf("ListTargets still includes revoked SSH host(s): %+v", listed)
	}
	if !seen[bobTgt.ID] {
		t.Fatalf("ListTargets dropped remaining member's active SSH host %s", bobTgt.ID)
	}
	if key, err := store.OpenSSHHostKey(ctx, bobTgt.ID); err != nil || len(key) == 0 {
		t.Fatalf("remaining member's SSH key broken: err=%v len=%d", err, len(key))
	}
}
