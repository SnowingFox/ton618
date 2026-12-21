package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestSSOUnverifiedEmailCannotUseWorkspaceInvitations is the H-4 regression: a fresh unverified
// SSO account (allowlist unset, TrustEmail=false, email_verified=false) MUST NOT see, count,
// accept, or decline email-addressed workspace invitations (including admin invites), while a
// verified account for that address succeeds cleanly.
func TestSSOUnverifiedEmailCannotUseWorkspaceInvitations(t *testing.T) {
	f, _ := newLinkingFixture(t)
	ts, idp := newFakeSSOIdP(t, "sso-cid", "sso-sec")
	f.srv.ssoOAuth = makeTestSSOAuth(ts, config.SSOConfig{
		ClientID: "sso-cid", ClientSecret: "sso-sec", Issuer: ts.URL, PKCE: true, TrustEmail: false,
	})

	tag := uuid.NewString()[:8]
	ownerEmail := "inv-owner-" + tag + "@example.com"
	unvEmail := "inv-unverified-" + tag + "@example.com"
	verEmail := "inv-verified-" + tag + "@example.com"
	cleanupUsersByEmail(t, f, ownerEmail, unvEmail, verEmail)

	ctx := context.Background()
	owner, _, err := f.store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
		Email: ownerEmail, Name: "Owner", EmailVerified: true, Provider: "email", ProviderUserID: ownerEmail,
	})
	if err != nil {
		t.Fatalf("provision owner: %v", err)
	}
	teamWS, err := f.store.CreateWorkspaceWithOwner(ctx, protocol.Workspace{
		Name: "Target Team " + tag, Slug: db.MakeWorkspaceSlug("target-" + tag), Kind: "team",
		DefaultThreadVisibility: "workspace", AllowPrivateThreads: true,
	}, owner.ID)
	if err != nil {
		t.Fatalf("create team workspace: %v", err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, teamWS.ID)
	})

	unvInv, err := f.store.CreateWorkspaceInvitation(ctx, db.WorkspaceInvitationRow{
		WorkspaceID: teamWS.ID, Email: unvEmail, Role: "admin", InvitedByUserID: owner.ID,
		TokenHash: auth.HashSecret("inv-unv-" + tag),
	})
	if err != nil {
		t.Fatalf("create unverified target invitation: %v", err)
	}
	verInv, err := f.store.CreateWorkspaceInvitation(ctx, db.WorkspaceInvitationRow{
		WorkspaceID: teamWS.ID, Email: verEmail, Role: "admin", InvitedByUserID: owner.ID,
		TokenHash: auth.HashSecret("inv-ver-" + tag),
	})
	if err != nil {
		t.Fatalf("create verified target invitation: %v", err)
	}

	// 1. Fresh unverified SSO user signs in with unvEmail (allowlist unset, TrustEmail=false).
	unvFlag := false
	unvCookie, loc, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{
		Sub: "unv-sub-" + tag, Email: unvEmail, EmailVerified: &unvFlag, Name: "Unverified",
	}, "/", "")
	if unvCookie == "" || loc != "/" {
		t.Fatalf("fresh unverified SSO login: cookie=%q loc=%q", unvCookie, loc)
	}
	meRec := f.remote("GET", "/api/auth/me", unvCookie)
	var meBody struct {
		UserID                  string `json:"userId"`
		CSRFToken               string `json:"csrfToken"`
		PendingInvitationsCount int    `json:"pendingInvitationsCount"`
	}
	_ = json.Unmarshal(meRec.Body.Bytes(), &meBody)
	if meBody.PendingInvitationsCount != 0 {
		t.Fatalf("unverified user saw pendingInvitationsCount=%d, want 0", meBody.PendingInvitationsCount)
	}

	// Pending invitations list must be empty (do not leak invitation IDs).
	pendRec := f.remote("GET", "/api/invitations/pending", unvCookie)
	if pendRec.Code != http.StatusOK || strings.TrimSpace(pendRec.Body.String()) != "[]" {
		t.Fatalf("unverified pending invitations: %d %s", pendRec.Code, pendRec.Body)
	}

	// Direct accept AND decline must return 403 email_not_verified!
	postWithCookie := func(path, cookie, csrf string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(auth.CSRFHeader, csrf)
		req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: cookie})
		rec := httptest.NewRecorder()
		f.srv.Router().ServeHTTP(rec, req)
		return rec
	}
	if accRec := postWithCookie("/api/invitations/"+unvInv.ID+"/accept", unvCookie, meBody.CSRFToken); accRec.Code != http.StatusForbidden {
		t.Fatalf("unverified accept: %d %s, want 403", accRec.Code, accRec.Body)
	}
	if decRec := postWithCookie("/api/invitations/"+unvInv.ID+"/decline", unvCookie, meBody.CSRFToken); decRec.Code != http.StatusForbidden {
		t.Fatalf("unverified decline: %d %s, want 403", decRec.Code, decRec.Body)
	}
	if _, err := f.store.GetWorkspaceMemberRole(ctx, teamWS.ID, meBody.UserID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("unverified user gained workspace membership: err=%v", err)
	}
	// DB defense-in-depth inside transaction also refuses acceptance.
	if _, err := f.store.AcceptWorkspaceInvitation(ctx, unvInv.ID, meBody.UserID, unvEmail); !errors.Is(err, db.ErrEmailNotVerified) {
		t.Fatalf("DB AcceptWorkspaceInvitation on unverified user: err=%v, want ErrEmailNotVerified", err)
	}

	// 2. Verified SSO user for verEmail CAN see and accept their admin invitation cleanly.
	verFlag := true
	verCookie, verLoc, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{
		Sub: "ver-sub-" + tag, Email: verEmail, EmailVerified: &verFlag, Name: "Verified",
	}, "/", "")
	if verCookie == "" || verLoc != "/" {
		t.Fatalf("verified SSO login: cookie=%q loc=%q", verCookie, verLoc)
	}
	vMeRec := f.remote("GET", "/api/auth/me", verCookie)
	var vMe struct {
		UserID                  string `json:"userId"`
		CSRFToken               string `json:"csrfToken"`
		PendingInvitationsCount int    `json:"pendingInvitationsCount"`
	}
	_ = json.Unmarshal(vMeRec.Body.Bytes(), &vMe)
	if vMe.PendingInvitationsCount != 1 {
		t.Fatalf("verified user pendingInvitationsCount=%d, want 1", vMe.PendingInvitationsCount)
	}
	if accRec := postWithCookie("/api/invitations/"+verInv.ID+"/accept", verCookie, vMe.CSRFToken); accRec.Code != http.StatusOK {
		t.Fatalf("verified user accept failed: %d %s", accRec.Code, accRec.Body)
	}
	if role, err := f.store.GetWorkspaceMemberRole(ctx, teamWS.ID, vMe.UserID); err != nil || role != "admin" {
		t.Fatalf("verified user role=%q err=%v, want admin", role, err)
	}
}

// TestSSOConcurrentIdentityProvisioningConvergesWithoutOrphans is the M-6 regression:
// losing a concurrent ProvisionUserWithPersonalWorkspace identity insert rolls back the orphaned
// user/workspace, and concurrent first logins for the same scoped identity converge on one user.
func TestSSOConcurrentIdentityProvisioningConvergesWithoutOrphans(t *testing.T) {
	f, _ := newLinkingFixture(t)
	tag := uuid.NewString()[:8]
	ctx := context.Background()
	ns := "sso-v2-race-" + tag

	emailA := "race-a-" + tag + "@example.com"
	emailB := "race-b-" + tag + "@example.com"
	cleanupUsersByEmail(t, f, emailA, emailB)

	// 1. Direct DB conflict: second ProvisionUserWithPersonalWorkspace with same scoped identity
	// and different email MUST fail with ErrIdentityConflict and commit ZERO orphaned user/workspace!
	u1, _, err := f.store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
		Email: emailA, Name: "First", EmailVerified: true,
		Provider: "sso", ProviderNamespace: ns, ProviderUserID: ns + ":dup-sub",
	})
	if err != nil {
		t.Fatalf("provision first: %v", err)
	}
	if _, _, err := f.store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
		Email: emailB, Name: "Second", EmailVerified: true,
		Provider: "sso", ProviderNamespace: ns, ProviderUserID: ns + ":dup-sub",
	}); !errors.Is(err, db.ErrIdentityConflict) {
		t.Fatalf("second provision with conflicting identity: err=%v, want ErrIdentityConflict", err)
	}
	if _, err := f.store.GetUserByEmailGlobal(ctx, emailB); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("rolled-back conflicting provision left an orphaned user: err=%v", err)
	}

	// 2. upsertIdentityAndSyncProfile detects ownership mismatch AND leaves existing owner's metadata unchanged (L-9).
	origIdent, err := f.store.GetUserIdentityScoped(ctx, "sso", ns, ns+":dup-sub")
	if err != nil {
		t.Fatalf("read original identity: %v", err)
	}
	otherEmail := "race-other-" + tag + "@example.com"
	cleanupUsersByEmail(t, f, otherEmail)
	otherUser, _, err := f.store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
		Email: otherEmail, Name: "Other", EmailVerified: true,
		Provider: "email", ProviderUserID: otherEmail,
	})
	if err != nil {
		t.Fatalf("provision other: %v", err)
	}
	if _, err := f.srv.upsertIdentityAndSyncProfile(ctx, otherUser, "sso", ns, ns+":dup-sub", "dup-sub", "sub", otherEmail, otherEmail, "Tampered Name", "https://cdn.example.com/tampered.png", false, ""); !errors.Is(err, db.ErrIdentityConflict) {
		t.Fatalf("upsertIdentityAndSyncProfile ownership mismatch: err=%v, want ErrIdentityConflict", err)
	}
	afterIdent, err := f.store.GetUserIdentityScoped(ctx, "sso", ns, ns+":dup-sub")
	if err != nil {
		t.Fatalf("readback identity: %v", err)
	}
	if afterIdent.UserID != u1.ID || afterIdent.Email != origIdent.Email || !afterIdent.UpdatedAt.Equal(origIdent.UpdatedAt) || afterIdent.Profile["name"] == "Tampered Name" {
		t.Fatalf("rejected link modified existing owner metadata! before=%+v after=%+v", origIdent, afterIdent)
	}

	// 3. Concurrent first logins (different emails, same scoped identity) converge on ONE user with zero orphans (M-6).
	concEmail1 := "conc-1-" + tag + "@example.com"
	concEmail2 := "conc-2-" + tag + "@example.com"
	cleanupUsersByEmail(t, f, concEmail1, concEmail2)
	scopedSub := ns + ":3:sub:conc-sub-" + tag

	start := make(chan struct{})
	var wg sync.WaitGroup
	ids := make([]string, 2)
	errs := make([]error, 2)
	for i, em := range []string{concEmail1, concEmail2} {
		wg.Add(1)
		go func(idx int, email string) {
			defer wg.Done()
			<-start
			u, _, e := f.srv.findOrProvisionUserByScopedIdentity(ctx, "sso", ns, scopedSub, "conc-sub-"+tag, "sub", email, "Conc", "", true, nil, "")
			ids[idx], errs[idx] = u.ID, e
		}(i, em)
	}
	close(start)
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("concurrent first logins failed: %v / %v", errs[0], errs[1])
	}
	if ids[0] == "" || ids[0] != ids[1] {
		t.Fatalf("concurrent first logins diverged into two users: %q vs %q", ids[0], ids[1])
	}
	var count int
	_ = f.store.Pool().QueryRow(ctx, `SELECT count(*) FROM users WHERE lower(email) IN (lower($1), lower($2))`, concEmail1, concEmail2).Scan(&count)
	if count != 1 {
		t.Fatalf("concurrent first logins created %d users, want 1", count)
	}

	// 4. Synchronized IDENTICAL-email concurrent first logins colliding on idx_users_email_lower (L-8).
	sameEmail := "conc-same-" + tag + "@example.com"
	cleanupUsersByEmail(t, f, sameEmail)
	sameScoped := ns + ":3:sub:same-sub-" + tag
	startSame := make(chan struct{})
	var wgSame sync.WaitGroup
	sameIDs := make([]string, 4)
	sameErrs := make([]error, 4)
	for i := 0; i < 4; i++ {
		wgSame.Add(1)
		go func(idx int) {
			defer wgSame.Done()
			<-startSame
			u, _, e := f.srv.findOrProvisionUserByScopedIdentity(ctx, "sso", ns, sameScoped, "same-sub-"+tag, "sub", sameEmail, "Same", "", true, nil, "")
			sameIDs[idx], sameErrs[idx] = u.ID, e
		}(i)
	}
	close(startSame)
	wgSame.Wait()
	for i := 0; i < 4; i++ {
		if sameErrs[i] != nil {
			t.Fatalf("identical-email concurrent caller %d failed: %v", i, sameErrs[i])
		}
		if sameIDs[i] == "" || sameIDs[i] != sameIDs[0] {
			t.Fatalf("identical-email concurrent caller %d diverged: %q vs %q", i, sameIDs[i], sameIDs[0])
		}
	}
	var sameCount int
	_ = f.store.Pool().QueryRow(ctx, `SELECT count(*) FROM users WHERE lower(email) = lower($1)`, sameEmail).Scan(&sameCount)
	if sameCount != 1 {
		t.Fatalf("identical-email concurrent logins created %d users, want 1", sameCount)
	}
	_ = u1
}

// TestSSOReturningUserEmailVerificationPromotion is the M-8 regression:
//   - an unverified SSO account stores users.email="" (pending email on user_identities only) so
//     it NEVER globally squats a mailbox or locks out the real verified mailbox owner (who obtains
//     a separate independent account via Email OTP / Google / SSO without seeing the earlier workspace);
//   - when the same bound SSO identity returns with verified proof of the address, it atomically
//     claims users.email + email_verified_at and can see/accept workspace invitations;
//   - returning with a corrected verified address leaves the old typo unreserved and claims the new one;
//   - a legacy row with a non-empty unverified stored users.email is NEVER promoted by a different email
//     and never linked by an unrelated subject (errEmailInUse).
func TestSSOReturningUserEmailVerificationPromotion(t *testing.T) {
	f, g := newLinkingFixture(t)
	ts, idp := newFakeSSOIdP(t, "sso-cid", "sso-sec")
	f.srv.ssoOAuth = makeTestSSOAuth(ts, config.SSOConfig{
		ClientID: "sso-cid", ClientSecret: "sso-sec", Issuer: ts.URL, PKCE: true, TrustEmail: false,
	})

	tag := uuid.NewString()[:8]
	ownerEmail := "m8-owner-" + tag + "@example.com"
	squatFreeEmail := "m8-real-" + tag + "@example.com"
	promoteEmail := "m8-promote-" + tag + "@example.com"
	typoEmail := "m8-typo-" + tag + "@example.com"
	fixedEmail := "m8-fixed-" + tag + "@example.com"
	legacyEmail := "m8-legacy-" + tag + "@example.com"
	cleanupUsersByEmail(t, f, ownerEmail, squatFreeEmail, promoteEmail, typoEmail, fixedEmail, legacyEmail)

	ctx := context.Background()
	owner, _, err := f.store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
		Email: ownerEmail, Name: "Owner", EmailVerified: true, Provider: "email", ProviderUserID: ownerEmail,
	})
	if err != nil {
		t.Fatal(err)
	}
	teamWS, err := f.store.CreateWorkspaceWithOwner(ctx, protocol.Workspace{
		Name: "M8 Team " + tag, Slug: db.MakeWorkspaceSlug("m8-" + tag), Kind: "team",
		DefaultThreadVisibility: "workspace", AllowPrivateThreads: true,
	}, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, teamWS.ID)
	})
	invPromote, err := f.store.CreateWorkspaceInvitation(ctx, db.WorkspaceInvitationRow{
		WorkspaceID: teamWS.ID, Email: promoteEmail, Role: "admin", InvitedByUserID: owner.ID,
		TokenHash: auth.HashSecret("m8-inv-p-" + tag),
	})
	if err != nil {
		t.Fatal(err)
	}
	invReal, err := f.store.CreateWorkspaceInvitation(ctx, db.WorkspaceInvitationRow{
		WorkspaceID: teamWS.ID, Email: squatFreeEmail, Role: "member", InvitedByUserID: owner.ID,
		TokenHash: auth.HashSecret("m8-inv-r-" + tag),
	})
	if err != nil {
		t.Fatal(err)
	}

	unv, ver := false, true
	// 1. Unverified SSO account claiming squatFreeEmail MUST NOT reserve it globally!
	cSquat, locSquat, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{
		Sub: "m8-unv-first-" + tag, Email: squatFreeEmail, EmailVerified: &unv, Name: "Unverified First",
	}, "/", "")
	if cSquat == "" || locSquat != "/" {
		t.Fatalf("first unverified SSO login: cookie=%q loc=%q", cSquat, locSquat)
	}
	unvMe := f.ssoMe(t, cSquat)
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, unvMe.ActiveWorkspaceID)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM users WHERE id = $1`, unvMe.UserID)
	})
	if unvMe.Email != "" {
		t.Fatalf("unverified SSO account must not reserve users.email, got %q", unvMe.Email)
	}

	// Real verified mailbox owner signs in via Google (and could also via Email OTP / verified SSO):
	// MUST SUCCEED as an independent account with their OWN workspace, NOT 409 email_in_use!
	gCookie, gLoc := f.googleSignIn(t, g, auth.GoogleUser{
		Sub: "g-real-" + tag, Email: squatFreeEmail, EmailVerified: true, Name: "Real Mailbox Owner",
	}, "")
	if gCookie == "" || gLoc != "/" {
		t.Fatalf("real verified mailbox owner was blocked by unverified SSO account: cookie=%q loc=%q", gCookie, gLoc)
	}
	realMe := f.ssoMe(t, gCookie)
	if realMe.UserID == unvMe.UserID || realMe.ActiveWorkspaceID == unvMe.ActiveWorkspaceID || realMe.Email != squatFreeEmail {
		t.Fatalf("real owner must get independent account/workspace: real=%+v unv=%+v", realMe, unvMe)
	}
	// Real owner CAN accept their workspace invitation!
	accRealReq := httptest.NewRequest(http.MethodPost, "/api/invitations/"+invReal.ID+"/accept", strings.NewReader(`{}`))
	accRealReq.Header.Set("Content-Type", "application/json")
	accRealReq.Header.Set(auth.CSRFHeader, realMe.CSRFToken)
	accRealReq.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: gCookie})
	accRealRec := httptest.NewRecorder()
	f.srv.Router().ServeHTTP(accRealRec, accRealReq)
	if accRealRec.Code != http.StatusOK {
		t.Fatalf("real owner invitation accept failed: %d %s", accRealRec.Code, accRealRec.Body)
	}

	// 2. Same bound SSO identity returning with verified proof promotes users.email + email_verified_at and accepts admin invite!
	c1, loc1, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{
		Sub: "m8-sub-" + tag, Email: promoteEmail, EmailVerified: &unv, Name: "Returning User",
	}, "/", "")
	if c1 == "" || loc1 != "/" {
		t.Fatalf("first unverified login: cookie=%q loc=%q", c1, loc1)
	}
	me1 := f.ssoMe(t, c1)
	c2, loc2, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{
		Sub: "m8-sub-" + tag, Email: strings.ToUpper(promoteEmail), EmailVerified: &ver, Name: "Returning User",
	}, "/", "")
	if c2 == "" || loc2 != "/" {
		t.Fatalf("returning verified login: cookie=%q loc=%q", c2, loc2)
	}
	me2Rec := f.remote("GET", "/api/auth/me", c2)
	var me2 struct {
		UserID                  string `json:"userId"`
		Email                   string `json:"email"`
		CSRFToken               string `json:"csrfToken"`
		PendingInvitationsCount int    `json:"pendingInvitationsCount"`
	}
	_ = json.Unmarshal(me2Rec.Body.Bytes(), &me2)
	if me2.UserID != me1.UserID || me2.Email != promoteEmail || me2.PendingInvitationsCount != 1 {
		t.Fatalf("promoted user me2: %+v (want userId=%s email=%s pending=1)", me2, me1.UserID, promoteEmail)
	}
	accReq := httptest.NewRequest(http.MethodPost, "/api/invitations/"+invPromote.ID+"/accept", strings.NewReader(`{}`))
	accReq.Header.Set("Content-Type", "application/json")
	accReq.Header.Set(auth.CSRFHeader, me2.CSRFToken)
	accReq.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: c2})
	accRec := httptest.NewRecorder()
	f.srv.Router().ServeHTTP(accRec, accReq)
	if accRec.Code != http.StatusOK {
		t.Fatalf("promoted user invitation accept failed: %d %s", accRec.Code, accRec.Body)
	}

	// 3. Corrected profile: unverified typoEmail -> returns with verified fixedEmail -> claims fixedEmail AND typoEmail stays free!
	cTypo, _, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{
		Sub: "m8-typo-sub-" + tag, Email: typoEmail, EmailVerified: &unv, Name: "Typo User",
	}, "/", "")
	typoID := f.ssoMe(t, cTypo).UserID
	cFixed, fixedLoc, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{
		Sub: "m8-typo-sub-" + tag, Email: fixedEmail, EmailVerified: &ver, Name: "Typo User",
	}, "/", "")
	if cFixed == "" || fixedLoc != "/" {
		t.Fatalf("corrected verified login failed: cookie=%q loc=%q", cFixed, fixedLoc)
	}
	fixedUser, err := f.store.GetUser(ctx, typoID)
	if err != nil || fixedUser.Email != fixedEmail || fixedUser.EmailVerifiedAt == "" {
		t.Fatalf("corrected user state: %+v err=%v", fixedUser, err)
	}
	// Real owner of typoEmail is NOT blocked!
	cTypoOwner, typoOwnerLoc := f.googleSignIn(t, g, auth.GoogleUser{
		Sub: "g-typo-owner-" + tag, Email: typoEmail, EmailVerified: true, Name: "Typo Mailbox Owner",
	}, "")
	if cTypoOwner == "" || typoOwnerLoc != "/" {
		t.Fatalf("real owner of old typoEmail was blocked: cookie=%q loc=%q", cTypoOwner, typoOwnerLoc)
	}

	// 4. Legacy non-empty unverified stored users.email: returning with a DIFFERENT verified email NEVER promotes legacyEmail,
	// and an unrelated verified subject NEVER links to that legacy unverified account (errEmailInUse).
	mustExecAPI(t, f.store, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $1, $1)`, "ws-leg-"+tag)
	mustExecAPI(t, f.store, `INSERT INTO users (id, workspace_id, email, name, role) VALUES ($1, $2, $3, 'Legacy', 'owner')`, "usr-leg-"+tag, "ws-leg-"+tag, legacyEmail)
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, "ws-leg-"+tag)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM users WHERE id = $1`, "usr-leg-"+tag)
	})
	ns := f.srv.ssoOAuth.IdentityNamespace()
	legScoped := f.srv.ssoOAuth.ScopedProviderUserID(auth.SSOUser{Sub: "m8-leg-sub-" + tag, SubClaim: "sub"})
	if _, err := f.store.UpsertUserIdentity(ctx, db.UserIdentityRow{
		UserID: "usr-leg-" + tag, Provider: "sso", ProviderNamespace: ns, ProviderUserID: legScoped, Email: legacyEmail,
	}); err != nil {
		t.Fatal(err)
	}
	_, _, _, _ = f.ssoSignIn(t, idp, fakeSSOUser{
		Sub: "m8-leg-sub-" + tag, Email: "other-verified-" + tag + "@example.com", EmailVerified: &ver, Name: "Legacy",
	}, "/", "")
	legUser, err := f.store.GetUser(ctx, "usr-leg-"+tag)
	if err != nil || legUser.Email != legacyEmail || legUser.EmailVerifiedAt != "" {
		t.Fatalf("legacy unverified stored email must not be promoted by a different email: %+v err=%v", legUser, err)
	}
	_, strLoc, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{
		Sub: "m8-leg-stranger-" + tag, Email: legacyEmail, EmailVerified: &ver, Name: "Stranger",
	}, "/", "")
	if strLoc != "/signin?error=email_in_use" {
		t.Fatalf("unrelated verified subject onto legacy unverified account: loc=%q, want email_in_use", strLoc)
	}
}

// TestSSOL8InterleavedCommitBetweenLookupAndEmailRead is the L-8 residual regression:
// if Transaction 1 commits an unverified user + bound identity AFTER Transaction 2 misses the
// initial exact-identity lookup but BEFORE Transaction 2's email lookup, re-reading the exact
// scoped identity before returning errEmailInUse resolves the winner cleanly (while a different
// subject still gets errEmailInUse).
func TestSSOL8InterleavedCommitBetweenLookupAndEmailRead(t *testing.T) {
	f, _ := newLinkingFixture(t)
	ctx := context.Background()
	tag := uuid.NewString()[:8]
	ns := "sso-v3-l8-" + tag
	email := "l8-interleaved-" + tag + "@example.com"
	cleanupUsersByEmail(t, f, email)

	// Pre-commit an unverified account with stored email + bound identity (modeling Tx 1 finishing
	// right after Tx 2 missed Step 1 and right before Tx 2 ran Step 2).
	scopedSub := ns + ":3:sub:same-user-" + tag
	u1, ws1, err := f.store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
		Email: email, Name: "Winner", EmailVerified: false,
		Provider: "sso", ProviderNamespace: ns, ProviderUserID: scopedSub,
	})
	if err != nil {
		t.Fatalf("seed winner: %v", err)
	}

	// Step 2 (linkExistingVerifiedEmail) on this unverified row returns errEmailInUse:
	if _, _, _, err := f.srv.linkExistingVerifiedEmail(ctx, "sso", ns, scopedSub, "same-user-"+tag, "sub", email, "Winner", "", false, nil, ""); !errors.Is(err, errEmailInUse) {
		t.Fatalf("linkExistingVerifiedEmail on unverified row: err=%v, want errEmailInUse", err)
	}
	// Step 2's L-8 recovery re-reads exact scoped identity -> succeeds for the SAME subject!
	if got, gotWS, found, err := f.srv.resolveBoundIdentity(ctx, "sso", ns, scopedSub, "same-user-"+tag, "sub", email, "Winner", "", false, ""); err != nil || !found || got.ID != u1.ID || gotWS != ws1.ID {
		t.Fatalf("L-8 re-read for same scoped identity failed: u=%+v ws=%q found=%v err=%v", got, gotWS, found, err)
	}
	// Full findOrProvisionUserByScopedIdentity for a DIFFERENT subject claiming that unverified email STILL returns errEmailInUse!
	otherScoped := ns + ":3:sub:other-user-" + tag
	if _, _, err := f.srv.findOrProvisionUserByScopedIdentity(ctx, "sso", ns, otherScoped, "other-user-"+tag, "sub", email, "Other", "", false, nil, ""); !errors.Is(err, errEmailInUse) {
		t.Fatalf("different subject onto unverified email: err=%v, want errEmailInUse", err)
	}
}

// TestSSOVerificationWriteErrorPropagatesAndRecovers is the L-12 regression:
// if ClaimVerifiedUserEmail hits a storage error, resolveBoundIdentity MUST propagate the error
// (never silently returning an unverified user); once the fault clears, the next login succeeds.
func TestSSOVerificationWriteErrorPropagatesAndRecovers(t *testing.T) {
	f, _ := newLinkingFixture(t)
	ctx := context.Background()
	tag := uuid.NewString()[:8]
	ns := "sso-v3-l12-" + tag
	email := "l12-fault-" + tag + "@example.com"
	cleanupUsersByEmail(t, f, email)

	scopedSub := ns + ":3:sub:l12-sub-" + tag
	u, wsID, err := f.srv.findOrProvisionUserByScopedIdentity(ctx, "sso", ns, scopedSub, "l12-sub-"+tag, "sub", email, "L12 User", "", false, nil, "")
	if err != nil {
		t.Fatalf("initial unverified provision: %v", err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsID)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM users WHERE id = $1`, u.ID)
	})

	// Inject a Postgres trigger that fails ONLY the email_verified_at UPDATE for this specific user!
	fnName := "ton312_fail_verify_" + tag
	trgName := "trg_fail_verify_" + tag
	mustExecAPI(t, f.store, `
		CREATE OR REPLACE FUNCTION `+fnName+`() RETURNS trigger AS $$
		BEGIN
			IF NEW.id = '`+u.ID+`' AND NEW.email_verified_at IS NOT NULL THEN
				RAISE EXCEPTION 'simulated verification write failure';
			END IF;
			RETURN NEW;
		END;
		$$ LANGUAGE plpgsql;
	`)
	mustExecAPI(t, f.store, `CREATE TRIGGER `+trgName+` BEFORE UPDATE ON users FOR EACH ROW EXECUTE FUNCTION `+fnName+`()`)
	dropFault := func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DROP TRIGGER IF EXISTS `+trgName+` ON users`)
		_, _ = f.store.Pool().Exec(context.Background(), `DROP FUNCTION IF EXISTS `+fnName+`()`)
	}
	t.Cleanup(dropFault)

	// Returning verified login MUST propagate the storage error (never silently succeed with null email_verified_at!).
	if _, _, err := f.srv.findOrProvisionUserByScopedIdentity(ctx, "sso", ns, scopedSub, "l12-sub-"+tag, "sub", email, "L12 User", "", true, nil, ""); err == nil {
		t.Fatal("ClaimVerifiedUserEmail storage failure was silently swallowed!")
	}

	// Clear the injected fault -> next returning verified login succeeds and persists email_verified_at!
	dropFault()
	recovered, _, err := f.srv.findOrProvisionUserByScopedIdentity(ctx, "sso", ns, scopedSub, "l12-sub-"+tag, "sub", email, "L12 User", "", true, nil, "")
	if err != nil {
		t.Fatalf("recovery login after fault cleared failed: %v", err)
	}
	if recovered.ID != u.ID || recovered.Email != email || recovered.EmailVerifiedAt == "" {
		t.Fatalf("recovered user not promoted: %+v", recovered)
	}
}

// TestSSOPendingEmailRemovalDoesNotRevokeOtherUsersInvitation is the M-11 regression:
//   - voluntary self-removal OR administrative removal of an SSO member holding a pending/unverified
//     SSO email claim (including after a failed conflicting claim!) MUST NOT revoke a different
//     verified mailbox owner's pending workspace invitation;
//   - removing a member with a genuinely verified SSO email STILL revokes invitations to their
//     verified address (TON-267).
func TestSSOPendingEmailRemovalDoesNotRevokeOtherUsersInvitation(t *testing.T) {
	f, g := newLinkingFixture(t)
	ts, idp := newFakeSSOIdP(t, "sso-cid", "sso-sec")
	f.srv.ssoOAuth = makeTestSSOAuth(ts, config.SSOConfig{
		ClientID: "sso-cid", ClientSecret: "sso-sec", Issuer: ts.URL, PKCE: true, TrustEmail: false,
	})

	ctx := context.Background()
	tag := uuid.NewString()[:8]
	ownerEmail := "m11-owner-" + tag + "@example.com"
	victimEmail := "m11-victim-" + tag + "@example.com"
	verRemovedEmail := "m11-ver-rem-" + tag + "@example.com"
	cleanupUsersByEmail(t, f, ownerEmail, victimEmail, verRemovedEmail)

	owner, _, err := f.store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
		Email: ownerEmail, Name: "Owner", EmailVerified: true, Provider: "email", ProviderUserID: ownerEmail,
	})
	if err != nil {
		t.Fatal(err)
	}
	teamWS, err := f.store.CreateWorkspaceWithOwner(ctx, protocol.Workspace{
		Name: "M11 Team " + tag, Slug: db.MakeWorkspaceSlug("m11-" + tag), Kind: "team",
		DefaultThreadVisibility: "workspace", AllowPrivateThreads: true,
	}, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, teamWS.ID)
	})

	// 1. Two distinct unverified SSO members claiming victimEmail join teamWS (e.g. via invite link).
	unv, ver := false, true
	cA, locA, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{Sub: "m11-a-" + tag, Email: victimEmail, EmailVerified: &unv, Name: "Pending A"}, "/", "")
	cB, locB, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{Sub: "m11-b-" + tag, Email: victimEmail, EmailVerified: &unv, Name: "Pending B"}, "/", "")
	if cA == "" || locA != "/" || cB == "" || locB != "/" {
		t.Fatalf("unverified SSO sign-ins failed: A=(%q,%q) B=(%q,%q)", cA, locA, cB, locB)
	}
	meA, meB := f.ssoMe(t, cA), f.ssoMe(t, cB)
	t.Cleanup(func() {
		for _, m := range []ssoMeView{meA, meB} {
			_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, m.ActiveWorkspaceID)
			_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM users WHERE id = $1`, m.UserID)
		}
	})
	if err := f.store.AddWorkspaceMember(ctx, teamWS.ID, meA.UserID, "member"); err != nil {
		t.Fatal(err)
	}
	if err := f.store.AddWorkspaceMember(ctx, teamWS.ID, meB.UserID, "member"); err != nil {
		t.Fatal(err)
	}

	// Verify neither pending SSO identity populated user_identities.email.
	ns := f.srv.ssoOAuth.IdentityNamespace()
	for _, sub := range []string{"m11-a-" + tag, "m11-b-" + tag} {
		idRow, err := f.store.GetUserIdentityScoped(ctx, "sso", ns, f.srv.ssoOAuth.ScopedProviderUserID(auth.SSOUser{Sub: sub, SubClaim: "sub"}))
		if err != nil || idRow.Email != "" || idRow.Profile["pendingEmail"] != victimEmail {
			t.Fatalf("pending identity %s should keep email='' and profile.pendingEmail=%q: %+v err=%v", sub, victimEmail, idRow, err)
		}
	}

	// 2. Real verified mailbox owner signs in via Google and has a pending invitation to teamWS.
	vCookie, vLoc := f.googleSignIn(t, g, auth.GoogleUser{Sub: "g-m11-v-" + tag, Email: victimEmail, EmailVerified: true, Name: "Victim"}, "")
	if vCookie == "" || vLoc != "/" {
		t.Fatalf("victim sign-in failed: cookie=%q loc=%q", vCookie, vLoc)
	}
	victimMe := f.ssoMe(t, vCookie)
	victimInv, err := f.store.CreateWorkspaceInvitation(ctx, db.WorkspaceInvitationRow{
		WorkspaceID: teamWS.ID, Email: victimEmail, Role: "member", InvitedByUserID: owner.ID,
		TokenHash: auth.HashSecret("m11-victim-inv-" + tag),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 3. Pending B attempts a conflicting verified claim for victimEmail -> fails with email_in_use
	// AND MUST NOT write victimEmail onto user_identities.email!
	_, failLoc, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{Sub: "m11-b-" + tag, Email: victimEmail, EmailVerified: &ver, Name: "Pending B"}, "/", "")
	if failLoc != "/signin?error=email_in_use" {
		t.Fatalf("conflicting claim by B: loc=%q, want email_in_use", failLoc)
	}
	bRow, err := f.store.GetUserIdentityScoped(ctx, "sso", ns, f.srv.ssoOAuth.ScopedProviderUserID(auth.SSOUser{Sub: "m11-b-" + tag, SubClaim: "sub"}))
	if err != nil || bRow.Email != "" {
		t.Fatalf("failed claim wrote victimEmail to user_identities.email: %+v err=%v", bRow, err)
	}

	// 4. Voluntary self-removal of Pending A AND administrative removal of Pending B MUST leave victimInv usable!
	if err := f.store.RemoveWorkspaceMember(ctx, teamWS.ID, meA.UserID, meA.UserID); err != nil {
		t.Fatalf("self-remove A: %v", err)
	}
	if err := f.store.RemoveWorkspaceMember(ctx, teamWS.ID, meB.UserID, owner.ID); err != nil {
		t.Fatalf("admin-remove B: %v", err)
	}
	gotInv, err := f.store.GetWorkspaceInvitation(ctx, victimInv.ID)
	if err != nil || gotInv.RevokedAt != nil {
		t.Fatalf("victim invitation was revoked by unverified SSO member removal: %+v err=%v", gotInv, err)
	}
	if _, err := f.store.AcceptWorkspaceInvitation(ctx, victimInv.ID, victimMe.UserID, victimEmail); err != nil {
		t.Fatalf("victim could not accept invitation after unverified SSO member left: %v", err)
	}

	// 5. Removing a member with a genuinely verified SSO email STILL revokes pending invitations to their email (TON-267).
	cVer, locVer, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{Sub: "m11-ver-" + tag, Email: verRemovedEmail, EmailVerified: &ver, Name: "Verified Member"}, "/", "")
	if cVer == "" || locVer != "/" {
		t.Fatalf("verified SSO sign-in failed: cookie=%q loc=%q", cVer, locVer)
	}
	verMe := f.ssoMe(t, cVer)
	if err := f.store.AddWorkspaceMember(ctx, teamWS.ID, verMe.UserID, "member"); err != nil {
		t.Fatal(err)
	}
	verInv, err := f.store.CreateWorkspaceInvitation(ctx, db.WorkspaceInvitationRow{
		WorkspaceID: teamWS.ID, Email: verRemovedEmail, Role: "member", InvitedByUserID: owner.ID,
		TokenHash: auth.HashSecret("m11-ver-inv-" + tag),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.RemoveWorkspaceMember(ctx, teamWS.ID, verMe.UserID, owner.ID); err != nil {
		t.Fatalf("remove verified SSO member: %v", err)
	}
	gotVerInv, err := f.store.GetWorkspaceInvitation(ctx, verInv.ID)
	if err != nil || gotVerInv.RevokedAt == nil {
		t.Fatalf("verified SSO member's own pending invitation was NOT revoked on removal: %+v err=%v", gotVerInv, err)
	}
}

// TestSSONilKVStoreFailsClosedWithoutPanic is the L-4 regression: both completely absent stores
// and typed-nil KV dependencies never panic and fail closed cleanly.
func TestSSONilKVStoreFailsClosedWithoutPanic(t *testing.T) {
	ts, _ := newFakeSSOIdP(t, "sso-cid", "sso-sec")
	sso := makeTestSSOAuth(ts, config.SSOConfig{
		ClientID: "sso-cid", ClientSecret: "sso-sec", Issuer: ts.URL, PKCE: true,
	})

	// 1. Bare Server struct with kv == nil and flowState == nil must return 503 + Retry-After on BOTH login and callback, never panic!
	bare := &Server{ssoOAuth: sso, authSvc: &auth.Service{}, db: &db.DB{}}
	if bare.kvCounters() != nil || bare.kvValues() != nil {
		t.Fatal("bare server with nil kv & flowState must return untyped nil interfaces")
	}
	loginRec := httptest.NewRecorder()
	bare.handleSSOLogin(loginRec, httptest.NewRequest(http.MethodGet, "/api/auth/sso/login?format=json", nil))
	if loginRec.Code != http.StatusServiceUnavailable || loginRec.Header().Get("Retry-After") == "" {
		t.Fatalf("bare login: %d retry=%q body=%s", loginRec.Code, loginRec.Header().Get("Retry-After"), loginRec.Body)
	}
	cbRec := httptest.NewRecorder()
	bare.handleSSOCallback(cbRec, httptest.NewRequest(http.MethodGet, "/api/auth/sso/callback?code=c&state=s", nil))
	if cbRec.Code != http.StatusServiceUnavailable || cbRec.Header().Get("Retry-After") == "" {
		t.Fatalf("bare callback: %d retry=%q body=%s", cbRec.Code, cbRec.Header().Get("Retry-After"), cbRec.Body)
	}

	// 2. Typed-nil (*kv.Memory)(nil) passed to NewServer is sanitized to nil and falls back to flowState cleanly.
	var typedNil *kv.Memory
	cfg := config.Config{AuthMode: "jwt"}
	srv := NewServer(Dependencies{Config: cfg, KV: typedNil})
	srv.ssoOAuth = sso
	rec := httptest.NewRecorder()
	srv.handleSSOLogin(rec, httptest.NewRequest(http.MethodGet, "/api/auth/sso/login?format=json", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("typed-nil deps.KV login failed: %d %s", rec.Code, rec.Body)
	}
}

// TestSSOMissingOrControlEmailUnderAllowlistDenialContract is the L-6 regression: when
// TON618_SSO_ALLOWLIST is enabled, missing email or CR/LF-wrapped email redirects with
// sso_not_allowed, emits auth.sso_denied without logging raw invalid input, and writes nothing.
func TestSSOMissingOrControlEmailUnderAllowlistDenialContract(t *testing.T) {
	f, _ := newLinkingFixture(t)
	ts, idp := newFakeSSOIdP(t, "sso-cid", "sso-sec")
	tag := uuid.NewString()[:8]
	allowedEmail := "allowed-" + tag + "@example.com"
	cleanupUsersByEmail(t, f, allowedEmail)
	f.srv.ssoOAuth = makeTestSSOAuth(ts, config.SSOConfig{
		ClientID: "sso-cid", ClientSecret: "sso-sec", Issuer: ts.URL, PKCE: true,
		Allowlist: []string{allowedEmail},
	})
	verified := true

	for _, tc := range []struct {
		name  string
		email string
	}{
		{"missing_email", ""},
		{"crlf_wrapped_email", "\r" + allowedEmail + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			auditSink := &captureAuditSink{}
			f.srv.telemetry = auditSink
			var before int
			_ = f.store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM users`).Scan(&before)

			cookie, loc, _, _ := f.ssoSignIn(t, idp, fakeSSOUser{
				Sub: "l6-" + tc.name + "-" + tag, Email: tc.email, EmailVerified: &verified, Name: "Bad",
			}, "/", "")
			var after int
			_ = f.store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM users`).Scan(&after)
			if cookie != "" || loc != "/signin?error=sso_not_allowed" || after != before {
				t.Fatalf("%s: cookie=%q loc=%q users %d->%d", tc.name, cookie, loc, before, after)
			}
			if !auditSink.hasAction("auth.sso_denied") {
				t.Fatalf("%s: expected auth.sso_denied audit action", tc.name)
			}
		})
	}
}
