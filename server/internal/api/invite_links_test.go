package api

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
)

// inviteLinkFixture: a jwt server (as on prod) with a team workspace owned by Olive, an admin
// Ada and a plain member Max, plus two outsiders (Nia, Ola) who each have only their personal
// workspace. Everyone signs in with a desktop session (bearer) unless a test needs a cookie.
type inviteLinkFixture struct {
	t        *testing.T
	store    *db.DB
	authSvc  *auth.Service
	router   http.Handler
	sink     *recordingSink
	team     protocol.Workspace
	users    map[string]protocol.User
	personal map[string]protocol.Workspace
	sess     map[string]string
	ctx      context.Context
}

func newInviteLinkFixture(t *testing.T) *inviteLinkFixture {
	t.Helper()
	store := openAPITestDB(t)
	ctx := context.Background()
	f := &inviteLinkFixture{t: t, store: store, ctx: ctx, users: map[string]protocol.User{},
		personal: map[string]protocol.Workspace{}, sess: map[string]string{}}
	for _, name := range []string{"olive", "ada", "max", "nia", "ola"} {
		email := "invlink-" + name + "-" + randomHex(4) + "@example.com"
		u, ws, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
			Email: email, Name: strings.ToUpper(name[:1]) + name[1:], EmailVerified: true, Provider: "email", ProviderUserID: email,
		})
		if err != nil {
			t.Fatalf("provision %s: %v", name, err)
		}
		f.users[name], f.personal[name] = u, ws
	}
	team, err := store.CreateWorkspaceWithOwner(ctx, protocol.Workspace{
		Name: "Link Team " + randomHex(3), Slug: db.MakeWorkspaceSlug("link-team-" + randomHex(3)), Kind: "team",
		DefaultThreadVisibility: "workspace", AllowPrivateThreads: true,
	}, f.users["olive"].ID)
	if err != nil {
		t.Fatalf("team: %v", err)
	}
	f.team = team
	if err := store.AddWorkspaceMember(ctx, team.ID, f.users["ada"].ID, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := store.AddWorkspaceMember(ctx, team.ID, f.users["max"].ID, "member"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c := context.Background()
		ids, wss := []string{}, []string{team.ID}
		for name, u := range f.users {
			ids = append(ids, u.ID)
			wss = append(wss, f.personal[name].ID)
		}
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = ANY($1)`, wss)
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, ids)
	})
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 7)
	}
	box, err := grants.NewSecretBox(key)
	if err != nil {
		t.Fatal(err)
	}
	store.SetSecretSealer(box)
	t.Cleanup(func() { store.SetSecretSealer(nil) })

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	cfg.PublicURL = "https://galaxia.example.com"
	kvMem := kv.NewMemory()
	f.authSvc = auth.NewService(store, kvMem, cfg, auth.Options{})
	f.authSvc.SetSessionStore(store)
	f.sink = &recordingSink{}
	srv := NewServer(Dependencies{Config: cfg, DB: store, Auth: f.authSvc, KV: kvMem, RealtimeHub: realtime.NewHub(store), Telemetry: f.sink})
	f.router = srv.Router()
	for name, u := range f.users {
		ws := f.personal[name].ID
		if name == "olive" || name == "ada" || name == "max" {
			ws = team.ID
		}
		tok, _, _, err := f.authSvc.CreateSessionWithKind(ctx, ws, u.ID, "test", "desktop")
		if err != nil {
			t.Fatalf("session %s: %v", name, err)
		}
		f.sess[name] = tok
	}
	return f
}

func (f *inviteLinkFixture) do(who, method, path string, body any) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.doBearer(f.sess[who], method, path, body)
}

func (f *inviteLinkFixture) doBearer(token, method, path string, body any) *httptest.ResponseRecorder {
	f.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.RemoteAddr = "203.0.113.9:40000"
	req.Host = "galaxia.example.com"
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

func (f *inviteLinkFixture) create(who string, body map[string]any) (int, inviteLinkDTO, string) {
	f.t.Helper()
	rec := f.do(who, http.MethodPost, "/api/workspaces/"+f.team.ID+"/invite-links", body)
	var out inviteLinkDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out, rec.Body.String()
}

func tokenOf(t *testing.T, link inviteLinkDTO) string {
	t.Helper()
	_, tok, ok := strings.Cut(link.URL, "/invite#")
	if !ok || !validInviteLinkToken(tok) {
		t.Fatalf("link url %q has no token in its fragment", link.URL)
	}
	return tok
}

func (f *inviteLinkFixture) accept(who, token string) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.do(who, http.MethodPost, "/api/invite-links/accept", map[string]string{"token": token})
}

func (f *inviteLinkFixture) lookup(who, token string) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.do(who, http.MethodPost, "/api/invite-links/lookup", map[string]string{"token": token})
}

func (f *inviteLinkFixture) role(who string) string {
	f.t.Helper()
	r, err := f.store.GetWorkspaceMemberRole(f.ctx, f.team.ID, f.users[who].ID)
	if err != nil {
		return ""
	}
	return r
}

func errCode(rec *httptest.ResponseRecorder) string {
	var body struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return body.Code
}

// TestInviteLinkLifecycle: an admin creates a link (member, 7 days by default), lists it with a
// copyable URL, an outsider sees the workspace, inviter and role, accepts and joins with the
// link's role; revoking it stops the next person at once.
func TestInviteLinkLifecycle(t *testing.T) {
	f := newInviteLinkFixture(t)

	code, link, body := f.create("ada", map[string]any{})
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, body)
	}
	if link.Role != "member" || link.UseCount != 0 || link.MaxUses != nil {
		t.Fatalf("defaults: %+v", link)
	}
	exp, _ := time.Parse(time.RFC3339, link.ExpiresAt)
	if d := time.Until(exp); d < 7*24*time.Hour-time.Minute || d > 7*24*time.Hour+time.Minute {
		t.Fatalf("default expiry %v, want 7 days", d)
	}
	if !strings.HasPrefix(link.URL, "https://galaxia.example.com/invite#inv_") {
		t.Fatalf("url %q", link.URL)
	}
	tok := tokenOf(t, link)

	// The token is stored only hashed (and sealed): never as plain text, never as the id.
	var plainHits int
	if err := f.store.Pool().QueryRow(f.ctx, `
		SELECT COUNT(*) FROM workspace_invite_links
		WHERE id = $1 AND (token_hash = $2 OR position($2 in encode(COALESCE(token_enc, ''::bytea), 'escape')) > 0)`,
		link.ID, tok).Scan(&plainHits); err != nil {
		t.Fatal(err)
	}
	if plainHits != 0 {
		t.Fatal("the plain token is stored in workspace_invite_links")
	}
	var hash string
	_ = f.store.Pool().QueryRow(f.ctx, `SELECT token_hash FROM workspace_invite_links WHERE id = $1`, link.ID).Scan(&hash)
	if hash != auth.HashSecret(tok) || strings.Contains(link.ID, tok) {
		t.Fatalf("token_hash is not sha256(token)")
	}

	// Admins list it with the same URL (unsealed); a member can't list or create.
	rec := f.do("olive", http.MethodGet, "/api/workspaces/"+f.team.ID+"/invite-links", nil)
	var list []inviteLinkDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if rec.Code != http.StatusOK || len(list) != 1 || list[0].URL != link.URL || list[0].CreatedByName != "Ada" {
		t.Fatalf("admin list: %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Cache-Control") != cacheNoStore {
		t.Fatalf("list must not be cached: %q", rec.Header().Get("Cache-Control"))
	}
	if rec := f.do("max", http.MethodGet, "/api/workspaces/"+f.team.ID+"/invite-links", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("member list: %d", rec.Code)
	}
	if code, _, _ := f.create("max", map[string]any{}); code != http.StatusForbidden {
		t.Fatalf("member create: %d", code)
	}
	// An outsider can't see another workspace's links at all.
	if rec := f.do("nia", http.MethodGet, "/api/workspaces/"+f.team.ID+"/invite-links", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("outsider list: %d", rec.Code)
	}

	// Nia opens it: workspace, inviter, role. Nothing changes yet.
	rec = f.lookup("nia", tok)
	var info inviteLinkInfoDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &info)
	if rec.Code != http.StatusOK || info.WorkspaceName != f.team.Name || info.InvitedByName != "Ada" || info.Role != "member" ||
		info.AlreadyMember || info.MemberCount != 3 {
		t.Fatalf("lookup: %d %s", rec.Code, rec.Body)
	}
	if f.role("nia") != "" {
		t.Fatal("lookup joined the workspace")
	}

	// Nia accepts and joins as a member; the use is counted once.
	rec = f.accept("nia", tok)
	_ = json.Unmarshal(rec.Body.Bytes(), &info)
	if rec.Code != http.StatusOK || !info.Joined || f.role("nia") != "member" {
		t.Fatalf("accept: %d %s role=%q", rec.Code, rec.Body, f.role("nia"))
	}
	if rec := f.accept("nia", tok); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"alreadyMember":true`) {
		t.Fatalf("second accept: %d %s", rec.Code, rec.Body)
	}
	var uses int
	_ = f.store.Pool().QueryRow(f.ctx, `SELECT use_count FROM workspace_invite_links WHERE id = $1`, link.ID).Scan(&uses)
	if uses != 1 {
		t.Fatalf("use_count %d after one join and a repeat, want 1", uses)
	}
	// Nia's session now points at the team.
	if code, me := (&keyMembershipFixture{t: t, router: f.router}).whoami(f.sess["nia"]); code != http.StatusOK || me.ActiveWorkspaceID != f.team.ID {
		t.Fatalf("session after join: %d ws=%q", code, me.ActiveWorkspaceID)
	}

	// Revoke: the next person is refused at once, and it leaves the list.
	if rec := f.do("max", http.MethodDelete, "/api/workspaces/"+f.team.ID+"/invite-links/"+link.ID, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("member revoke: %d", rec.Code)
	}
	if rec := f.do("olive", http.MethodDelete, "/api/workspaces/"+f.team.ID+"/invite-links/"+link.ID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke: %d %s", rec.Code, rec.Body)
	}
	if rec := f.lookup("ola", tok); rec.Code != http.StatusNotFound || errCode(rec) != "invite_link_invalid" {
		t.Fatalf("lookup after revoke: %d %s", rec.Code, rec.Body)
	}
	if rec := f.accept("ola", tok); rec.Code != http.StatusNotFound || f.role("ola") != "" {
		t.Fatalf("accept after revoke: %d %s", rec.Code, rec.Body)
	}
	rec = f.do("olive", http.MethodGet, "/api/workspaces/"+f.team.ID+"/invite-links", nil)
	if strings.Contains(rec.Body.String(), link.ID) {
		t.Fatalf("revoked link still listed: %s", rec.Body)
	}
	if rec := f.do("olive", http.MethodDelete, "/api/workspaces/"+f.team.ID+"/invite-links/"+link.ID, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("second revoke: %d", rec.Code)
	}

	// Audit entries name the link, never the token.
	f.sink.mu.Lock()
	defer f.sink.mu.Unlock()
	var actions []string
	for _, a := range f.sink.audits {
		raw, _ := json.Marshal(a)
		if strings.Contains(string(raw), tok) {
			t.Fatalf("audit entry carries the token: %s", raw)
		}
		if strings.HasPrefix(a.Action, "invite_link.") {
			actions = append(actions, a.Action)
		}
	}
	if strings.Join(actions, ",") != "invite_link.create,invite_link.accept,invite_link.revoke" {
		t.Fatalf("audit actions %v", actions)
	}
}

// TestInviteLinkAdminRoleAndValidation: an admin link makes admins; bad input is refused.
func TestInviteLinkAdminRoleAndValidation(t *testing.T) {
	f := newInviteLinkFixture(t)
	for _, bad := range []map[string]any{
		{"role": "owner"}, {"expiresInDays": 0}, {"expiresInDays": 31}, {"maxUses": -1}, {"maxUses": 1001},
	} {
		if code, _, body := f.create("olive", bad); code != http.StatusBadRequest {
			t.Fatalf("create %v: %d %s", bad, code, body)
		}
	}
	code, link, body := f.create("olive", map[string]any{"role": "admin", "expiresInDays": 1, "maxUses": 0})
	if code != http.StatusCreated || link.Role != "admin" || link.MaxUses != nil {
		t.Fatalf("admin link: %d %s", code, body)
	}
	if rec := f.accept("nia", tokenOf(t, link)); rec.Code != http.StatusOK || f.role("nia") != "admin" {
		t.Fatalf("accept admin link: %d %s role=%q", rec.Code, rec.Body, f.role("nia"))
	}
	// Garbage and well-formed unknown tokens are both just "invalid".
	for _, tok := range []string{"", "nope", "inv_" + strings.Repeat("A", 32)} {
		if rec := f.lookup("ola", tok); rec.Code != http.StatusNotFound || errCode(rec) != "invite_link_invalid" {
			t.Fatalf("lookup %q: %d %s", tok, rec.Code, rec.Body)
		}
	}
	// A member who already belongs gets alreadyMember, not a second membership or a role change.
	if rec := f.accept("max", tokenOf(t, link)); rec.Code != http.StatusOK || f.role("max") != "member" ||
		!strings.Contains(rec.Body.String(), `"alreadyMember":true`) {
		t.Fatalf("member opens admin link: %d %s role=%q", rec.Code, rec.Body, f.role("max"))
	}
}

// TestInviteLinkExpiryAndMaxUses: expiry and max uses are enforced on the server, including
// under concurrent accepts.
func TestInviteLinkExpiryAndMaxUses(t *testing.T) {
	f := newInviteLinkFixture(t)

	_, expired, _ := f.create("olive", map[string]any{})
	if _, err := f.store.Pool().Exec(f.ctx, `UPDATE workspace_invite_links SET expires_at = NOW() - INTERVAL '1 minute' WHERE id = $1`, expired.ID); err != nil {
		t.Fatal(err)
	}
	if rec := f.lookup("nia", tokenOf(t, expired)); rec.Code != http.StatusGone || errCode(rec) != "invite_link_expired" {
		t.Fatalf("lookup expired: %d %s", rec.Code, rec.Body)
	}
	if rec := f.accept("nia", tokenOf(t, expired)); rec.Code != http.StatusGone || f.role("nia") != "" {
		t.Fatalf("accept expired: %d %s", rec.Code, rec.Body)
	}
	rec := f.do("olive", http.MethodGet, "/api/workspaces/"+f.team.ID+"/invite-links", nil)
	if strings.Contains(rec.Body.String(), expired.ID) {
		t.Fatal("expired link still listed")
	}

	// One use: two people race for it, exactly one gets in.
	_, single, _ := f.create("olive", map[string]any{"maxUses": 1})
	tok := tokenOf(t, single)
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i, who := range []string{"nia", "ola"} {
		wg.Add(1)
		go func(i int, who string) {
			defer wg.Done()
			codes[i] = f.accept(who, tok).Code
		}(i, who)
	}
	wg.Wait()
	joined := 0
	for _, who := range []string{"nia", "ola"} {
		if f.role(who) != "" {
			joined++
		}
	}
	okCount, goneCount := 0, 0
	for _, c := range codes {
		switch c {
		case http.StatusOK:
			okCount++
		case http.StatusGone:
			goneCount++
		}
	}
	if joined != 1 || okCount != 1 || goneCount != 1 {
		t.Fatalf("one-use link: codes %v, %d joined", codes, joined)
	}
	loser := "nia"
	if f.role("nia") != "" {
		loser = "ola"
	}
	if rec := f.lookup(loser, tok); rec.Code != http.StatusGone || errCode(rec) != "invite_link_used_up" {
		t.Fatalf("lookup used-up link: %d %s", rec.Code, rec.Body)
	}
	rec = f.do("olive", http.MethodGet, "/api/workspaces/"+f.team.ID+"/invite-links", nil)
	if strings.Contains(rec.Body.String(), single.ID) {
		t.Fatal("used-up link still listed")
	}
}

// TestInviteLinkRemovedMemberCannotRejoin (TON-118): someone an admin removed can't come back
// with a link made before the removal, even one that still has uses; a new link (or an email
// invitation) lets them back. Leaving on your own leaves no such mark.
func TestInviteLinkRemovedMemberCannotRejoin(t *testing.T) {
	f := newInviteLinkFixture(t)
	_, old, _ := f.create("olive", map[string]any{})
	oldTok := tokenOf(t, old)
	if rec := f.accept("nia", oldTok); rec.Code != http.StatusOK {
		t.Fatalf("join: %d %s", rec.Code, rec.Body)
	}
	// Ada (admin) removes Nia.
	if rec := f.do("ada", http.MethodDelete, "/api/workspaces/"+f.team.ID+"/members/"+f.users["nia"].ID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body)
	}
	// Nia signs in again (her old session pointed at the team and was ended).
	tok, _, _, err := f.authSvc.CreateSessionWithKind(f.ctx, f.personal["nia"].ID, f.users["nia"].ID, "test", "desktop")
	if err != nil {
		t.Fatal(err)
	}
	f.sess["nia"] = tok
	if rec := f.lookup("nia", oldTok); rec.Code != http.StatusForbidden || errCode(rec) != "invite_link_removed" {
		t.Fatalf("lookup old link after removal: %d %s", rec.Code, rec.Body)
	}
	if rec := f.accept("nia", oldTok); rec.Code != http.StatusForbidden || f.role("nia") != "" {
		t.Fatalf("rejoin with old link: %d %s role=%q", rec.Code, rec.Body, f.role("nia"))
	}
	// A link made after the removal lets Nia back in, and the mark is cleared.
	_, fresh, _ := f.create("olive", map[string]any{})
	if rec := f.accept("nia", tokenOf(t, fresh)); rec.Code != http.StatusOK || f.role("nia") != "member" {
		t.Fatalf("rejoin with new link: %d %s", rec.Code, rec.Body)
	}
	var marks int
	_ = f.store.Pool().QueryRow(f.ctx, `SELECT COUNT(*) FROM workspace_member_removals WHERE user_id = $1`, f.users["nia"].ID).Scan(&marks)
	if marks != 0 {
		t.Fatal("removal mark not cleared on rejoin")
	}
	// Leaving on your own: the old link still works to come back.
	if rec := f.do("nia", http.MethodDelete, "/api/workspaces/"+f.team.ID+"/members/"+f.users["nia"].ID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("leave: %d %s", rec.Code, rec.Body)
	}
	if rec := f.accept("nia", oldTok); rec.Code != http.StatusOK || f.role("nia") != "member" {
		t.Fatalf("rejoin after leaving: %d %s", rec.Code, rec.Body)
	}
	// The denied attempt was audited without the token.
	f.sink.mu.Lock()
	defer f.sink.mu.Unlock()
	denied := false
	for _, a := range f.sink.audits {
		raw, _ := json.Marshal(a)
		if strings.Contains(string(raw), oldTok) {
			t.Fatalf("audit carries the token: %s", raw)
		}
		if a.Action == "invite_link.accept" && a.Outcome == "denied" {
			denied = true
		}
	}
	if !denied {
		t.Fatal("denied rejoin not audited")
	}
}

// TestInviteLinkRemovedMemberEmailInviteClearsMark: an admin inviting the person by email again
// is a deliberate decision; accepting it clears the removal, so old links work for them again.
func TestInviteLinkRemovedMemberEmailInviteClearsMark(t *testing.T) {
	f := newInviteLinkFixture(t)
	_, old, _ := f.create("olive", map[string]any{})
	if rec := f.do("olive", http.MethodDelete, "/api/workspaces/"+f.team.ID+"/members/"+f.users["max"].ID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("remove: %d", rec.Code)
	}
	tok, _, _, _ := f.authSvc.CreateSessionWithKind(f.ctx, f.personal["max"].ID, f.users["max"].ID, "test", "desktop")
	f.sess["max"] = tok
	if rec := f.accept("max", tokenOf(t, old)); rec.Code != http.StatusForbidden {
		t.Fatalf("old link after removal: %d", rec.Code)
	}
	rec := f.do("olive", http.MethodPost, "/api/workspaces/"+f.team.ID+"/invitations", map[string]string{"email": f.users["max"].Email})
	if rec.Code != http.StatusCreated {
		t.Fatalf("email invite: %d %s", rec.Code, rec.Body)
	}
	var inv invitationDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &inv)
	if rec := f.do("max", http.MethodPost, "/api/invitations/"+inv.ID+"/accept", map[string]any{}); rec.Code != http.StatusOK || f.role("max") != "member" {
		t.Fatalf("accept email invite: %d %s", rec.Code, rec.Body)
	}
	var marks int
	_ = f.store.Pool().QueryRow(f.ctx, `SELECT COUNT(*) FROM workspace_member_removals WHERE user_id = $1`, f.users["max"].ID).Scan(&marks)
	if marks != 0 {
		t.Fatal("email invitation did not clear the removal")
	}
}

// TestInviteLinkAcceptRateLimited: accept is limited per person (and per address).
func TestInviteLinkAcceptRateLimited(t *testing.T) {
	f := newInviteLinkFixture(t)
	bogus := "inv_" + strings.Repeat("B", 32)
	for i := 0; i < inviteLinkAcceptPerUser; i++ {
		if rec := f.accept("ola", bogus); rec.Code != http.StatusNotFound {
			t.Fatalf("try %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	rec := f.accept("ola", bogus)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("after %d tries: %d %s", inviteLinkAcceptPerUser, rec.Code, rec.Body)
	}
	// Even a good link waits until the window passes.
	_, link, _ := f.create("olive", map[string]any{})
	if rec := f.accept("ola", tokenOf(t, link)); rec.Code != http.StatusTooManyRequests || f.role("ola") != "" {
		t.Fatalf("limited caller joined: %d", rec.Code)
	}
	// Someone else is not affected.
	if rec := f.accept("nia", tokenOf(t, link)); rec.Code != http.StatusOK {
		t.Fatalf("other caller: %d %s", rec.Code, rec.Body)
	}
}

// TestInviteLinkKeysAndTurnTokensRefused: links are minted, read and used only by a signed-in
// person; an API key (even full access) can't list, create or accept them.
func TestInviteLinkKeysAndTurnTokensRefused(t *testing.T) {
	f := newInviteLinkFixture(t)
	kf := &keyMembershipFixture{t: t, router: f.router, team: f.team}
	key := kf.mintKey(f.sess["olive"], "*")
	if rec := f.doBearer(key.Secret, http.MethodGet, "/api/workspaces/"+f.team.ID+"/invite-links", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("key list: %d %s", rec.Code, rec.Body)
	}
	if rec := f.doBearer(key.Secret, http.MethodPost, "/api/workspaces/"+f.team.ID+"/invite-links", map[string]any{}); rec.Code != http.StatusForbidden {
		t.Fatalf("key create: %d %s", rec.Code, rec.Body)
	}
	_, link, _ := f.create("olive", map[string]any{})
	if rec := f.doBearer(key.Secret, http.MethodPost, "/api/invite-links/accept", map[string]string{"token": tokenOf(t, link)}); rec.Code != http.StatusForbidden {
		t.Fatalf("key accept: %d %s", rec.Code, rec.Body)
	}
	if rec := f.doBearer(key.Secret, http.MethodDelete, "/api/workspaces/"+f.team.ID+"/invite-links/"+link.ID, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("key revoke: %d %s", rec.Code, rec.Body)
	}
	// Signed out: 401.
	if rec := f.doBearer("", http.MethodPost, "/api/invite-links/lookup", map[string]string{"token": tokenOf(t, link)}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("signed out lookup: %d", rec.Code)
	}
	// Without a secret key the server still works; the link just can't be copied again later.
	f.store.SetSecretSealer(nil)
	code, plain, _ := f.create("olive", map[string]any{})
	if code != http.StatusCreated || plain.URL == "" {
		t.Fatalf("create without sealer: %d", code)
	}
	rec := f.do("olive", http.MethodGet, "/api/workspaces/"+f.team.ID+"/invite-links", nil)
	var list []inviteLinkDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	for _, l := range list {
		if l.ID == plain.ID && l.URL != "" {
			t.Fatal("unsealed link lists a url without a sealer")
		}
	}
	if rec := f.accept("nia", tokenOf(t, plain)); rec.Code != http.StatusOK {
		t.Fatalf("accept link made without a sealer: %d", rec.Code)
	}
}

// TestInviteLinkTokenNeverLogged: no log line written while creating, opening, accepting and
// revoking a link contains its token.
func TestInviteLinkTokenNeverLogged(t *testing.T) {
	f := newInviteLinkFixture(t)
	var buf bytes.Buffer
	prev, prevFlags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	defer func() { log.SetOutput(prev); log.SetFlags(prevFlags) }()

	_, link, _ := f.create("olive", map[string]any{"maxUses": 1})
	tok := tokenOf(t, link)
	f.lookup("nia", tok)
	f.accept("nia", tok)
	f.accept("ola", tok) // used up
	f.do("olive", http.MethodDelete, "/api/workspaces/"+f.team.ID+"/invite-links/"+link.ID, nil)
	f.lookup("ola", tok) // revoked
	if strings.Contains(buf.String(), tok) || strings.Contains(buf.String(), auth.HashSecret(tok)) {
		t.Fatalf("a log line carries the invite token:\n%s", buf.String())
	}
}

// TestInviteLinkCapHoldsUnderConcurrentCreates: the cap on live links holds when admins create
// links at the same moment.
func TestInviteLinkCapHoldsUnderConcurrentCreates(t *testing.T) {
	f := newInviteLinkFixture(t)
	for i := 0; i < db.MaxActiveInviteLinks-2; i++ {
		if code, _, body := f.create("olive", map[string]any{}); code != http.StatusCreated {
			t.Fatalf("create %d: %d %s", i, code, body)
		}
	}
	var wg sync.WaitGroup
	codes := make([]int, 6)
	for i := range codes {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			who := "olive"
			if i%2 == 1 {
				who = "ada"
			}
			codes[i], _, _ = f.create(who, map[string]any{})
		}(i)
	}
	wg.Wait()
	var live int
	_ = f.store.Pool().QueryRow(f.ctx, `SELECT COUNT(*) FROM workspace_invite_links WHERE workspace_id = $1 AND revoked_at IS NULL`, f.team.ID).Scan(&live)
	if live != db.MaxActiveInviteLinks {
		t.Fatalf("%d live links after concurrent creates (codes %v), want the cap %d", live, codes, db.MaxActiveInviteLinks)
	}
}

// TestInviteLinkAdminOnboardingLeavesTeamAlone: someone who joins a team as an admin through a
// link and then finishes onboarding there doesn't rename the team or turn it personal.
func TestInviteLinkAdminOnboardingLeavesTeamAlone(t *testing.T) {
	f := newInviteLinkFixture(t)
	_, link, _ := f.create("olive", map[string]any{"role": "admin"})
	if rec := f.accept("nia", tokenOf(t, link)); rec.Code != http.StatusOK || f.role("nia") != "admin" {
		t.Fatalf("join as admin: %d %s", rec.Code, rec.Body)
	}
	rec := f.do("nia", http.MethodPost, "/api/auth/onboarding/complete", map[string]any{
		"workspaceKind": "personal", "workspaceName": "Nia's place", "displayName": "Nia N",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("onboarding: %d %s", rec.Code, rec.Body)
	}
	ws, err := f.store.GetWorkspace(f.ctx, f.team.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ws.Kind != "team" || ws.Name != f.team.Name {
		t.Fatalf("an admin's onboarding changed the team: kind=%q name=%q", ws.Kind, ws.Name)
	}
	if u, _ := f.store.GetUser(f.ctx, f.users["nia"].ID); u.Name != "Nia N" {
		t.Fatalf("their own profile still updates: %q", u.Name)
	}
}
