package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestRemovedAdminRevokesInviteLinksAndPendingInvitations (TON-267):
// Removing a workspace admin must atomically revoke:
//   1. Active workspace_invite_links created by the removed admin (preventing re-entry as admin via a new account).
//   2. Pending workspace_invitations sent by the removed admin (preventing re-entry via a burner email invite).
//   3. Pending workspace_invitations addressed to the removed user's email (including secondary user_identities emails).
// Without disturbing other admins' links/invitations or the removed user's links in unrelated workspaces.
func TestRemovedAdminRevokesInviteLinksAndPendingInvitations(t *testing.T) {
	f := newInviteLinkFixture(t)

	// Create a second unrelated team workspace owned by Ada so we verify strict workspace scoping.
	otherTeam, err := f.store.CreateWorkspaceWithOwner(f.ctx, protocol.Workspace{
		Name: "Ada Other Team " + randomHex(3), Slug: db.MakeWorkspaceSlug("ada-other-" + randomHex(3)), Kind: "team",
		DefaultThreadVisibility: "workspace", AllowPrivateThreads: true,
	}, f.users["ada"].ID)
	if err != nil {
		t.Fatalf("other team: %v", err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(f.ctx, `DELETE FROM workspaces WHERE id = $1`, otherTeam.ID)
	})

	// Add a secondary identity email for Ada to verify revocation also covers user_identities.email.
	adaSecondaryEmail := "ada-secondary-" + randomHex(4) + "@example.com"
	if _, err := f.store.Pool().Exec(f.ctx, `
		INSERT INTO user_identities (id, user_id, provider, provider_user_id, email)
		VALUES ($1, $2, 'github', $3, $4)
	`, "id-sec-"+randomHex(4), f.users["ada"].ID, "gh-sec-"+randomHex(4), adaSecondaryEmail); err != nil {
		t.Fatalf("insert secondary identity: %v", err)
	}

	// 1. Ada (admin in f.team) creates a 30-day admin invite link in f.team.
	code, adaAdminLink, body := f.create("ada", map[string]any{"role": "admin", "expiresInDays": 30})
	if code != http.StatusCreated {
		t.Fatalf("ada create admin link: %d %s", code, body)
	}
	adaLinkTok := tokenOf(t, adaAdminLink)

	// Ada also creates an invite link in her OTHER workspace (must stay active after removal from f.team).
	otherLinkRec := f.do("ada", http.MethodPost, "/api/workspaces/"+otherTeam.ID+"/invite-links", map[string]any{"role": "member"})
	if otherLinkRec.Code != http.StatusCreated {
		t.Fatalf("ada create other-ws link: %d %s", otherLinkRec.Code, otherLinkRec.Body)
	}
	var adaOtherLink inviteLinkDTO
	_ = json.Unmarshal(otherLinkRec.Body.Bytes(), &adaOtherLink)

	// 2. Ada sends a pending admin email invitation to Nia's email (acting as Ada's burner alt account).
	adaInvRec := f.do("ada", http.MethodPost, "/api/workspaces/"+f.team.ID+"/invitations", map[string]any{
		"email": f.users["nia"].Email,
		"role":  "admin",
	})
	if adaInvRec.Code != http.StatusCreated {
		t.Fatalf("ada create burner invitation: %d %s", adaInvRec.Code, adaInvRec.Body)
	}
	var adaBurnerInv invitationDTO
	_ = json.Unmarshal(adaInvRec.Body.Bytes(), &adaBurnerInv)

	// 3. Olive (owner) has her own active invite link, a pending email invite to Ola (unrelated),
	// AND pending email invites addressed to Ada's primary and secondary emails.
	code, oliveLink, body := f.create("olive", map[string]any{"role": "member"})
	if code != http.StatusCreated {
		t.Fatalf("olive create link: %d %s", code, body)
	}
	oliveLinkTok := tokenOf(t, oliveLink)

	createInv := func(email, role string) invitationDTO {
		t.Helper()
		rec := f.do("olive", http.MethodPost, "/api/workspaces/"+f.team.ID+"/invitations", map[string]any{
			"email": email,
			"role":  role,
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("olive invite %s: %d %s", email, rec.Code, rec.Body)
		}
		var inv invitationDTO
		_ = json.Unmarshal(rec.Body.Bytes(), &inv)
		return inv
	}
	invToAdaPrimary := createInv(f.users["ada"].Email, "admin")
	invToAdaSecondary := createInv(adaSecondaryEmail, "member")
	invToOla := createInv(f.users["ola"].Email, "member")

	// 4. Olive removes Ada from f.team.
	if rec := f.do("olive", http.MethodDelete, "/api/workspaces/"+f.team.ID+"/members/"+f.users["ada"].ID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("remove ada: %d %s", rec.Code, rec.Body)
	}

	// 5a. Ada's admin invite link MUST be revoked — even a brand-new account (Nia) cannot look it up or accept it.
	if rec := f.lookup("nia", adaLinkTok); rec.Code != http.StatusNotFound {
		t.Fatalf("SECURITY VIOLATION: removed admin's invite link still visible on lookup: %d %s", rec.Code, rec.Body)
	}
	if rec := f.accept("nia", adaLinkTok); rec.Code != http.StatusNotFound || f.role("nia") != "" {
		t.Fatalf("SECURITY VIOLATION: removed admin's invite link allowed re-entry: %d %s role=%q", rec.Code, rec.Body, f.role("nia"))
	}

	// 5b. Ada's outgoing admin email invitation to Nia (burner alt) MUST be revoked.
	if rec := f.do("nia", http.MethodPost, "/api/invitations/"+adaBurnerInv.ID+"/accept", map[string]any{}); rec.Code != http.StatusNotFound || f.role("nia") != "" {
		t.Fatalf("SECURITY VIOLATION: removed admin's pending email invite allowed re-entry: %d %s role=%q", rec.Code, rec.Body, f.role("nia"))
	}

	// 5c. Pending email invitations addressed to Ada's primary & secondary emails MUST be revoked.
	for name, invID := range map[string]string{"primary": invToAdaPrimary.ID, "secondary": invToAdaSecondary.ID} {
		row, err := f.store.GetWorkspaceInvitation(f.ctx, invID)
		if err != nil {
			t.Fatalf("get %s invite: %v", name, err)
		}
		if row.RevokedAt == nil {
			t.Fatalf("SECURITY VIOLATION: pending email invite to Ada's %s email was not revoked on member removal", name)
		}
	}
	// Even with a fresh session for Ada, accepting the primary-email invitation must fail.
	freshAdaTok, _, _, err := f.authSvc.CreateSessionWithKind(f.ctx, f.personal["ada"].ID, f.users["ada"].ID, "test", "desktop")
	if err != nil {
		t.Fatal(err)
	}
	f.sess["ada"] = freshAdaTok
	if rec := f.do("ada", http.MethodPost, "/api/invitations/"+invToAdaPrimary.ID+"/accept", map[string]any{}); rec.Code != http.StatusNotFound || f.role("ada") != "" {
		t.Fatalf("SECURITY VIOLATION: removed admin accepted pre-removal email invite to self: %d %s role=%q", rec.Code, rec.Body, f.role("ada"))
	}

	// 5d. Olive's own invite link and Olive's invite to Ola remain unaffected.
	if rec := f.accept("nia", oliveLinkTok); rec.Code != http.StatusOK || f.role("nia") != "member" {
		t.Fatalf("olive's invite link broke: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do("ola", http.MethodPost, "/api/invitations/"+invToOla.ID+"/accept", map[string]any{}); rec.Code != http.StatusOK || f.role("ola") != "member" {
		t.Fatalf("olive's email invite to ola broke: %d %s", rec.Code, rec.Body)
	}

	// 5e. Ada's invite link in her unrelated workspace remains active.
	if rec := f.lookup("ola", tokenOf(t, adaOtherLink)); rec.Code != http.StatusOK {
		t.Fatalf("ada's invite link in unrelated workspace was erroneously revoked: %d %s", rec.Code, rec.Body)
	}
}

// TestAcceptWorkspaceInvitationEnforcesMemberRemovals (TON-267):
// Defense-in-depth in AcceptWorkspaceInvitation: even if a pending email invitation created at or
// before workspace_member_removals.removed_at still exists (e.g., race or newly-matched email),
// AcceptWorkspaceInvitation MUST reject it, leave the invitation unaccepted, keep the removal
// record intact, and NOT re-add the removed user. A fresh invitation created AFTER removal still
// works and clears the removal mark.
func TestAcceptWorkspaceInvitationEnforcesMemberRemovals(t *testing.T) {
	f := newInviteLinkFixture(t)

	// Olive removes Max (recording workspace_member_removals with removed_at = NOW()).
	if rec := f.do("olive", http.MethodDelete, "/api/workspaces/"+f.team.ID+"/members/"+f.users["max"].ID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("remove max: %d %s", rec.Code, rec.Body)
	}
	freshMaxTok, _, _, err := f.authSvc.CreateSessionWithKind(f.ctx, f.personal["max"].ID, f.users["max"].ID, "test", "desktop")
	if err != nil {
		t.Fatal(err)
	}
	f.sess["max"] = freshMaxTok

	// Insert an unrevoked pending email invitation for Max whose created_at predates the removal
	// (simulating a pre-removal pending invite that survived due to email change or pre-existing DB state).
	staleInv, err := f.store.CreateWorkspaceInvitation(f.ctx, db.WorkspaceInvitationRow{
		WorkspaceID:     f.team.ID,
		Email:           f.users["max"].Email,
		Role:            "admin",
		InvitedByUserID: f.users["olive"].ID,
		TokenHash:       auth.HashSecret("stale-inv-" + randomHex(8)),
		ExpiresAt:       time.Now().UTC().Add(24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("create stale invite: %v", err)
	}
	if _, err := f.store.Pool().Exec(f.ctx, `
		UPDATE workspace_invitations SET created_at = NOW() - INTERVAL '10 minutes' WHERE id = $1
	`, staleInv.ID); err != nil {
		t.Fatalf("backdate stale invite: %v", err)
	}

	// Attempting to accept the pre-removal invitation MUST fail with 403 and NOT add Max back.
	rec := f.do("max", http.MethodPost, "/api/invitations/"+staleInv.ID+"/accept", map[string]any{})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("SECURITY VIOLATION: pre-removal email invitation accepted by removed member: %d %s role=%q", rec.Code, rec.Body, f.role("max"))
	}
	if f.role("max") != "" {
		t.Fatalf("SECURITY VIOLATION: removed member rejoined workspace with role %q", f.role("max"))
	}
	// Verify invitation was NOT marked accepted and removal mark was NOT cleared.
	afterStale, err := f.store.GetWorkspaceInvitation(f.ctx, staleInv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterStale.AcceptedAt != nil {
		t.Fatal("stale invitation was marked accepted despite rejection")
	}
	var marks int
	if err := f.store.Pool().QueryRow(f.ctx, `SELECT COUNT(*) FROM workspace_member_removals WHERE workspace_id = $1 AND user_id = $2`, f.team.ID, f.users["max"].ID).Scan(&marks); err != nil || marks != 1 {
		t.Fatalf("removal mark should remain intact: count=%d err=%v", marks, err)
	}

	// A genuine NEW invitation created by Olive AFTER the removal MUST succeed and clear the mark.
	freshRec := f.do("olive", http.MethodPost, "/api/workspaces/"+f.team.ID+"/invitations", map[string]any{
		"email": f.users["max"].Email,
		"role":  "member",
	})
	if freshRec.Code != http.StatusCreated {
		t.Fatalf("fresh invite: %d %s", freshRec.Code, freshRec.Body)
	}
	var freshInv invitationDTO
	_ = json.Unmarshal(freshRec.Body.Bytes(), &freshInv)
	if rec := f.do("max", http.MethodPost, "/api/invitations/"+freshInv.ID+"/accept", map[string]any{}); rec.Code != http.StatusOK || f.role("max") != "member" {
		t.Fatalf("fresh post-removal invitation failed: %d %s role=%q", rec.Code, rec.Body, f.role("max"))
	}
	if err := f.store.Pool().QueryRow(f.ctx, `SELECT COUNT(*) FROM workspace_member_removals WHERE workspace_id = $1 AND user_id = $2`, f.team.ID, f.users["max"].ID).Scan(&marks); err != nil || marks != 0 {
		t.Fatalf("removal mark should be cleared on fresh re-invite accept: count=%d err=%v", marks, err)
	}
}
