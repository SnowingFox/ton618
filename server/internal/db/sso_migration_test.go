package db

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// TestSSOMigrationsCleanInstallAndUpgradeFrom075 verifies that 081_sso_user_identity.sql and
// 082_sso_user_identity_indexes.sql install cleanly on a fresh schema AND upgrade cleanly from a
// 075 schema when intervening 076..080 migrations are absent.
func TestSSOMigrationsCleanInstallAndUpgradeFrom075(t *testing.T) {
	t.Run("clean_install_with_076_to_080_absent", func(t *testing.T) {
		store, schema := openIsolatedMigrationDB(t)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		if err := store.Migrate(ctx); err != nil {
			t.Fatalf("clean Migrate: %v", err)
		}
		assertSSOMigrationsApplied(t, ctx, store, schema)
	})

	t.Run("upgrade_from_075_preserving_existing_identities", func(t *testing.T) {
		store, schema := openIsolatedMigrationDB(t)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		// Build a virtual FS containing only migrations up through 075.
		entries, err := fs.ReadDir(migrationsFS, "migrations")
		if err != nil {
			t.Fatalf("ReadDir migrations: %v", err)
		}
		pre076 := fstest.MapFS{}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
				continue
			}
			if e.Name() >= "076_" {
				continue
			}
			data, err := fs.ReadFile(migrationsFS, "migrations/"+e.Name())
			if err != nil {
				t.Fatalf("ReadFile %s: %v", e.Name(), err)
			}
			pre076["migrations/"+e.Name()] = &fstest.MapFile{Data: data}
		}

		if err := store.migrateFS(ctx, pre076, "migrations", DefaultMigrateOptions()); err != nil {
			t.Fatalf("migrate to 075: %v", err)
		}

		// Seed an existing pre-081 user + github identity row.
		if _, err := store.Pool().Exec(ctx, `INSERT INTO workspaces (id, slug, name) VALUES ('ws-pre81', 'ws-pre81', 'Pre81')`); err != nil {
			t.Fatalf("seed workspace: %v", err)
		}
		if _, err := store.Pool().Exec(ctx, `INSERT INTO users (id, workspace_id, email, name, role) VALUES ('usr-pre81', 'ws-pre81', 'alice@example.com', 'Alice', 'owner')`); err != nil {
			t.Fatalf("seed user: %v", err)
		}
		if _, err := store.Pool().Exec(ctx, `INSERT INTO user_identities (id, user_id, provider, provider_user_id, email) VALUES ('id-pre81', 'usr-pre81', 'github', 'gh-123', 'alice@example.com')`); err != nil {
			t.Fatalf("seed identity: %v", err)
		}

		// Upgrade to full embedded migrations (jumping 075 -> 081 -> 082 with 076..080 absent).
		if err := store.Migrate(ctx); err != nil {
			t.Fatalf("upgrade 075 -> 081/082: %v", err)
		}
		assertSSOMigrationsApplied(t, ctx, store, schema)

		// Existing github identity preserved with provider_namespace=''.
		existing, err := store.GetUserIdentity(ctx, "github", "gh-123")
		if err != nil || existing.UserID != "usr-pre81" || existing.ProviderNamespace != "" {
			t.Fatalf("preserved github identity: %+v err=%v", existing, err)
		}

		// CHECK constraint rejects un-namespaced SSO identity.
		if _, err := store.UpsertUserIdentity(ctx, UserIdentityRow{
			UserID: "usr-pre81", Provider: "sso", ProviderNamespace: "", ProviderUserID: "bare-sub", Email: "alice@example.com",
		}); err == nil {
			t.Fatal("expected CHECK constraint error for empty provider_namespace on provider='sso'")
		}

		// Namespaced SSO identities for two different providers coexist cleanly.
		if _, err := store.UpsertUserIdentity(ctx, UserIdentityRow{
			UserID: "usr-pre81", Provider: "sso", ProviderNamespace: "sso-v2-aaaa", ProviderUserID: "sso-v2-aaaa:emp-1", Email: "alice@example.com",
		}); err != nil {
			t.Fatalf("insert sso identity 1: %v", err)
		}
		if _, err := store.UpsertUserIdentity(ctx, UserIdentityRow{
			UserID: "usr-pre81", Provider: "sso", ProviderNamespace: "sso-v2-bbbb", ProviderUserID: "sso-v2-bbbb:emp-1", Email: "alice@example.com",
		}); err != nil {
			t.Fatalf("insert sso identity 2: %v", err)
		}
	})

	t.Run("validate_constraint_runs_outside_access_exclusive_and_allows_concurrent_rw", func(t *testing.T) {
		store, schema := openIsolatedMigrationDB(t)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		// Apply migrations up through 081 ONLY (NOT 082 yet).
		entries, err := fs.ReadDir(migrationsFS, "migrations")
		if err != nil {
			t.Fatal(err)
		}
		upTo081 := fstest.MapFS{}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") || e.Name() >= "082_" {
				continue
			}
			data, err := fs.ReadFile(migrationsFS, "migrations/"+e.Name())
			if err != nil {
				t.Fatal(err)
			}
			upTo081["migrations/"+e.Name()] = &fstest.MapFile{Data: data}
		}
		if err := store.migrateFS(ctx, upTo081, "migrations", DefaultMigrateOptions()); err != nil {
			t.Fatalf("migrate to 081: %v", err)
		}

		// Right after 081 commits, both constraints exist as NOT VALID (zero table scan under AccessExclusiveLock).
		for _, cname := range []string{"user_identities_provider_check", "user_identities_sso_namespace_check"} {
			var validated bool
			if err := store.Pool().QueryRow(ctx, `
				SELECT c.convalidated FROM pg_constraint c
				JOIN pg_namespace n ON n.oid = c.connamespace
				WHERE n.nspname = $1 AND c.conname = $2
			`, schema, cname).Scan(&validated); err != nil || validated {
				t.Fatalf("constraint %s right after 081: validated=%v err=%v, want false (NOT VALID)", cname, validated, err)
			}
		}

		// Seed a user on conn 2 and hold VALIDATE CONSTRAINT open in a tx on conn 1:
		// confirm AccessExclusiveLock is NOT held and conn 2 reads & writes without stalling!
		if _, err := store.Pool().Exec(ctx, `INSERT INTO workspaces (id, slug, name) VALUES ('ws-lock', 'ws-lock', 'Lock')`); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Pool().Exec(ctx, `INSERT INTO users (id, workspace_id, email, name, role) VALUES ('usr-lock', 'ws-lock', 'lock@example.com', 'Lock', 'owner')`); err != nil {
			t.Fatal(err)
		}
		tx1, err := store.Pool().Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx1.Rollback(ctx) }()
		if _, err := tx1.Exec(ctx, `ALTER TABLE user_identities VALIDATE CONSTRAINT user_identities_provider_check`); err != nil {
			t.Fatalf("tx1 validate: %v", err)
		}
		var hasAccessExclusive bool
		if err := tx1.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM pg_locks l
				JOIN pg_class c ON c.oid = l.relation
				JOIN pg_namespace n ON n.oid = c.relnamespace
				WHERE n.nspname = $1 AND c.relname = 'user_identities' AND l.mode = 'AccessExclusiveLock'
			)
		`, schema).Scan(&hasAccessExclusive); err != nil || hasAccessExclusive {
			t.Fatalf("VALIDATE CONSTRAINT must not acquire AccessExclusiveLock: has=%v err=%v", hasAccessExclusive, err)
		}
		// Second connection (simulating draining old binary) reads & writes concurrently while tx1 holds ShareUpdateExclusiveLock.
		rwCtx, rwCancel := context.WithTimeout(ctx, 2*time.Second)
		defer rwCancel()
		if _, err := store.Pool().Exec(rwCtx, `
			INSERT INTO user_identities (id, user_id, provider, provider_user_id, email)
			VALUES ('id-concurrent', 'usr-lock', 'github', 'gh-concurrent', 'lock@example.com')
			ON CONFLICT (provider, provider_user_id) DO UPDATE SET email = EXCLUDED.email
		`); err != nil {
			t.Fatalf("draining-binary write stalled during VALIDATE CONSTRAINT: %v", err)
		}
		if err := tx1.Commit(ctx); err != nil {
			t.Fatal(err)
		}

		// Finish full Migrate (applies 082 idempotently) and verify both constraints are validated.
		if err := store.Migrate(ctx); err != nil {
			t.Fatalf("Migrate 082: %v", err)
		}
		assertSSOMigrationsApplied(t, ctx, store, schema)
	})
}

// TestGetUserByEmailRejectsEmptyAndWhitespace is the L-13 regression: GetUserByEmail must return
// ErrNotFound for empty or whitespace-only email input even when multiple workspace members have
// blank primary emails (unverified SSO accounts), while still matching real addresses.
func TestGetUserByEmailRejectsEmptyAndWhitespace(t *testing.T) {
	store, _ := openIsolatedMigrationDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	u1, ws, err := store.ProvisionUserWithPersonalWorkspace(ctx, ProvisionUserInput{
		Email: "", Name: "Blank One", Provider: "sso", ProviderNamespace: "sso-v3-l13", ProviderUserID: "sso-v3-l13:3:sub:b1",
	})
	if err != nil {
		t.Fatalf("provision blank 1: %v", err)
	}
	u2, _, err := store.ProvisionUserWithPersonalWorkspace(ctx, ProvisionUserInput{
		Email: "", Name: "Blank Two", Provider: "sso", ProviderNamespace: "sso-v3-l13", ProviderUserID: "sso-v3-l13:3:sub:b2",
	})
	if err != nil {
		t.Fatalf("provision blank 2: %v", err)
	}
	u3, _, err := store.ProvisionUserWithPersonalWorkspace(ctx, ProvisionUserInput{
		Email: "alice@example.com", Name: "Alice", EmailVerified: true, Provider: "email", ProviderUserID: "alice@example.com",
	})
	if err != nil {
		t.Fatalf("provision alice: %v", err)
	}
	if err := store.AddWorkspaceMember(ctx, ws.ID, u2.ID, "member"); err != nil {
		t.Fatal(err)
	}
	if err := store.AddWorkspaceMember(ctx, ws.ID, u3.ID, "member"); err != nil {
		t.Fatal(err)
	}
	_ = u1

	for _, blank := range []string{"", "   ", "\t\n "} {
		if got, err := store.GetUserByEmail(ctx, ws.ID, blank); !errors.Is(err, ErrNotFound) {
			t.Fatalf("GetUserByEmail(%q) = (%+v, %v), want ErrNotFound", blank, got, err)
		}
	}
	got, err := store.GetUserByEmail(ctx, ws.ID, "  ALICE@Example.COM ")
	if err != nil || got.ID != u3.ID {
		t.Fatalf("GetUserByEmail(alice) = (%+v, %v), want %s", got, err, u3.ID)
	}
}

func assertSSOMigrationsApplied(t *testing.T, ctx context.Context, store *DB, schema string) {
	t.Helper()
	for _, version := range []string{"081_sso_user_identity.sql", "082_sso_user_identity_indexes.sql"} {
		var exists bool
		if err := store.Pool().QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = $1)`, version).Scan(&exists); err != nil || !exists {
			t.Fatalf("migration %s not recorded in schema_migrations: exists=%v err=%v", version, exists, err)
		}
	}
	for _, cname := range []string{"user_identities_provider_check", "user_identities_sso_namespace_check"} {
		var validated bool
		if err := store.Pool().QueryRow(ctx, `
			SELECT c.convalidated FROM pg_constraint c
			JOIN pg_namespace n ON n.oid = c.connamespace
			WHERE n.nspname = $1 AND c.conname = $2
		`, schema, cname).Scan(&validated); err != nil || !validated {
			t.Fatalf("constraint %s not validated after 082: validated=%v err=%v", cname, validated, err)
		}
	}
	var valid bool
	if err := store.Pool().QueryRow(ctx, `
		SELECT i.indisvalid
		FROM pg_index i
		JOIN pg_class c ON c.oid = i.indexrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND c.relname = 'idx_user_identities_provider_ns_uid'
	`, schema).Scan(&valid); err != nil || !valid {
		t.Fatalf("idx_user_identities_provider_ns_uid not valid in schema %s: valid=%v err=%v", schema, valid, err)
	}
}
