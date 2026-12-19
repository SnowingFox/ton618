package db_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestUserGitHostTokensSealedAtRest(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()

	// Create two distinct users to verify per-user isolation and AAD binding.
	ws := db.DefaultWorkspaceID
	u1, err := store.CreateGitHubUser(ctx, ws, "member", 990001+time.Now().UnixNano()%100000, "alice-"+uuid.NewString()[:6], "Alice", "", "")
	if err != nil {
		t.Fatalf("create user 1: %v", err)
	}
	u2, err := store.CreateGitHubUser(ctx, ws, "member", 990002+time.Now().UnixNano()%100000, "bob-"+uuid.NewString()[:6], "Bob", "", "")
	if err != nil {
		t.Fatalf("create user 2: %v", err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM users WHERE id IN ($1, $2)`, u1.UserID, u2.UserID)
	})

	// 1. Fail closed when no sealer is configured: never persist plaintext tokens.
	store.SetSecretSealer(nil)
	if _, err := store.SaveUserGitHostToken(ctx, db.GitHostTokenRow{
		UserID:      u1.UserID,
		Host:        "gitlab.com",
		HostKind:    "gitlab",
		TokenKind:   "pat",
		AccessToken: "test-plaintext-must-never-be-stored",
	}); !errors.Is(err, db.ErrSecretsUnavailable) {
		t.Fatalf("SaveUserGitHostToken without sealer = %v, want ErrSecretsUnavailable", err)
	}

	// 2. With a sealer, secrets are stored encrypted and never appear as plaintext in Postgres.
	store.SetSecretSealer(testBox(t, "ton230-test-secret-key"))
	accessSecret := "glpat" + "-TESTSECRET-9876543210abcd"
	const refreshSecret = "test-refresh-token-abcdef123456"
	exp := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)

	saved, err := store.SaveUserGitHostToken(ctx, db.GitHostTokenRow{
		UserID:       u1.UserID,
		Host:         "GitLab.COM", // normalized to lowercase
		HostKind:     "gitlab",
		TokenKind:    "oauth",
		AccountLogin: "alice",
		AccountEmail: "alice@example.com",
		Scopes:       []string{"api", "read_repository", "write_repository"},
		AccessToken:  accessSecret,
		RefreshToken: refreshSecret,
		ExpiresAt:    &exp,
	})
	if err != nil {
		t.Fatalf("SaveUserGitHostToken: %v", err)
	}
	if saved.Host != "gitlab.com" {
		t.Fatalf("saved.Host = %q, want gitlab.com", saved.Host)
	}
	if saved.AccessToken != "" || saved.RefreshToken != "" {
		t.Fatalf("SaveUserGitHostToken returned plaintext secrets on metadata struct")
	}
	if saved.TokenHint != "glpat-…abcd" {
		t.Fatalf("saved.TokenHint = %q, want glpat-…abcd", saved.TokenHint)
	}

	// Verify raw Postgres bytes do not contain plaintext secrets.
	var rawAccess, rawRefresh []byte
	if err := store.Pool().QueryRow(ctx,
		`SELECT access_token_enc, refresh_token_enc FROM user_git_host_tokens WHERE id = $1`, saved.ID,
	).Scan(&rawAccess, &rawRefresh); err != nil {
		t.Fatalf("query raw ciphertext: %v", err)
	}
	if len(rawAccess) == 0 || bytes.Contains(rawAccess, []byte("TESTSECRET")) {
		t.Fatalf("access token not properly sealed: %d bytes", len(rawAccess))
	}
	if len(rawRefresh) == 0 || bytes.Contains(rawRefresh, []byte("test-refresh-token")) {
		t.Fatalf("refresh token not properly sealed: %d bytes", len(rawRefresh))
	}

	// 3. List returns metadata only; Get opens sealed secrets.
	list, err := store.ListUserGitHostTokens(ctx, u1.UserID)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListUserGitHostTokens = %d, %v", len(list), err)
	}
	if list[0].AccessToken != "" || list[0].RefreshToken != "" {
		t.Fatalf("ListUserGitHostTokens must not open secrets")
	}
	opened, err := store.GetUserGitHostToken(ctx, u1.UserID, "gitlab.com")
	if err != nil {
		t.Fatalf("GetUserGitHostToken: %v", err)
	}
	if opened.AccessToken != accessSecret || opened.RefreshToken != refreshSecret {
		t.Fatalf("opened tokens mismatch: got access=%q refresh=%q", opened.AccessToken, opened.RefreshToken)
	}

	// 4. Per-user isolation: u2 cannot read or delete u1's token.
	if _, err := store.GetUserGitHostToken(ctx, u2.UserID, "gitlab.com"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("u2 GetUserGitHostToken = %v, want ErrNotFound", err)
	}
	if err := store.DeleteUserGitHostToken(ctx, u2.UserID, saved.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("u2 DeleteUserGitHostToken = %v, want ErrNotFound", err)
	}

	// 5. AAD binding: copying u1's ciphertext onto u2's row must fail to open.
	if _, err := store.Pool().Exec(ctx, `
		INSERT INTO user_git_host_tokens (id, user_id, host, host_kind, token_kind, access_token_enc)
		VALUES ($1, $2, 'gitlab.com', 'gitlab', 'pat', $3)
	`, "ght_tamper_"+uuid.NewString()[:8], u2.UserID, rawAccess); err != nil {
		t.Fatalf("insert tampered row: %v", err)
	}
	if _, err := store.GetUserGitHostToken(ctx, u2.UserID, "gitlab.com"); !errors.Is(err, db.ErrSecretsUnavailable) {
		t.Fatalf("tampered AAD open = %v, want ErrSecretsUnavailable", err)
	}

	// 6. Verification metadata update preserves sealed token.
	now := time.Now().UTC().Truncate(time.Second)
	verified, err := store.UpdateUserGitHostTokenVerification(ctx, u1.UserID, saved.ID, "gitlab", "alice-verified", "alice@gitlab.example", []string{"api"}, nil, now)
	if err != nil {
		t.Fatalf("UpdateUserGitHostTokenVerification: %v", err)
	}
	if verified.AccountLogin != "alice-verified" || verified.LastVerifiedAt == nil {
		t.Fatalf("unexpected verified metadata: %+v", verified)
	}
	reopened, err := store.GetUserGitHostToken(ctx, u1.UserID, "gitlab.com")
	if err != nil || reopened.AccessToken != accessSecret {
		t.Fatalf("reopened after verification update: err=%v token_ok=%v", err, reopened.AccessToken == accessSecret)
	}

	// 7. Owner can delete their own token.
	if err := store.DeleteUserGitHostToken(ctx, u1.UserID, saved.ID); err != nil {
		t.Fatalf("DeleteUserGitHostToken: %v", err)
	}
	if _, err := store.GetUserGitHostToken(ctx, u1.UserID, "gitlab.com"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("after delete GetUserGitHostToken = %v, want ErrNotFound", err)
	}
}

func TestProjectCreatedByUserID(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()

	proj, err := store.CreateProject(ctx, protocol.Project{
		WorkspaceID:     db.DefaultWorkspaceID,
		Name:            "GitLab Subproject " + uuid.NewString()[:6],
		RepoURL:         "https://gitlab.com/group/sub/repo.git",
		CreatedByUserID: db.DefaultUserID,
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	t.Cleanup(func() {
		_ = store.DeleteProject(context.Background(), proj.ID)
	})
	if proj.CreatedByUserID != db.DefaultUserID {
		t.Fatalf("CreatedByUserID = %q, want %q", proj.CreatedByUserID, db.DefaultUserID)
	}
	got, err := store.GetProject(ctx, proj.ID)
	if err != nil || got.CreatedByUserID != db.DefaultUserID {
		t.Fatalf("GetProject CreatedByUserID = %q, err=%v", got.CreatedByUserID, err)
	}
	info, err := store.GetProjectRepoInfo(ctx, proj.ID)
	if err != nil || info.CreatedByUserID != db.DefaultUserID {
		t.Fatalf("GetProjectRepoInfo CreatedByUserID = %q, err=%v", info.CreatedByUserID, err)
	}
}
