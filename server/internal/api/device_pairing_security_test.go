package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githubapp/githubstub"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// jwtDeviceFixture is a multi-tenant (jwt) server with three people: victim (who runs
// `ton618-daemon pair` without a key), mallory (any other signed-in user, own workspace) and
// a teammate of mallory's. Sessions are real ton_ss_ bearers.
type jwtDeviceFixture struct {
	store                  *db.DB
	srv                    *Server
	router                 http.Handler
	authSvc                *auth.Service
	victim, mallory, mate  protocol.User
	wsVictim, wsMallory    protocol.Workspace
	victimTok, malloryTok  string
	mateTok                string
	cleanupNodes, cleanups []string
}

func newJWTDeviceFixture(t *testing.T) *jwtDeviceFixture {
	t.Helper()
	store := openAPITestDB(t)
	ctx := context.Background()
	f := &jwtDeviceFixture{store: store}
	provision := func(name string) (protocol.User, protocol.Workspace) {
		t.Helper()
		email := name + "-" + randomHex(4) + "@example.com"
		u, ws, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
			Email: email, Name: name, EmailVerified: true, Provider: "email", ProviderUserID: email,
		})
		if err != nil {
			t.Fatalf("provision %s: %v", name, err)
		}
		return u, ws
	}
	f.victim, f.wsVictim = provision("victim")
	f.mallory, f.wsMallory = provision("mallory")
	var mateWS protocol.Workspace
	f.mate, mateWS = provision("mate")
	if err := store.AddWorkspaceMember(ctx, f.wsMallory.ID, f.mate.ID, "member"); err != nil {
		t.Fatalf("add mate: %v", err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM device_pairings WHERE approved_by = ANY($1) OR hostname LIKE 'rv121-%'`, []string{f.victim.ID, f.mallory.ID, f.mate.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM execution_targets WHERE workspace_id = ANY($1)`, []string{f.wsVictim.ID, f.wsMallory.ID, mateWS.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM node_tokens WHERE workspace_id = ANY($1)`, []string{f.wsVictim.ID, f.wsMallory.ID, mateWS.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM nodes WHERE workspace_id = ANY($1)`, []string{f.wsVictim.ID, f.wsMallory.ID, mateWS.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM threads WHERE workspace_id = ANY($1)`, []string{f.wsVictim.ID, f.wsMallory.ID, mateWS.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = ANY($1)`, []string{f.wsVictim.ID, f.wsMallory.ID, mateWS.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, []string{f.victim.ID, f.mallory.ID, f.mate.ID})
	})

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	cfg.PublicURL = "https://ton.example"
	kvMem := kv.NewMemory()
	f.authSvc = auth.NewService(store, kvMem, cfg, auth.Options{})
	f.authSvc.SetSessionStore(store)
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.SetNoDefaultNode(true)
	f.srv = NewServer(Dependencies{Config: cfg, DB: store, Auth: f.authSvc, KV: kvMem, RealtimeHub: realtime.NewHub(store), NodeHub: hub})
	f.router = f.srv.Router()
	session := func(ws, uid string) string {
		t.Helper()
		tok, _, _, err := f.authSvc.CreateSessionWithKind(ctx, ws, uid, "test", "desktop")
		if err != nil {
			t.Fatalf("session: %v", err)
		}
		return tok
	}
	f.victimTok = session(f.wsVictim.ID, f.victim.ID)
	f.malloryTok = session(f.wsMallory.ID, f.mallory.ID)
	f.mateTok = session(f.wsMallory.ID, f.mate.ID)
	return f
}

// do sends a request as tok ("" = anonymous) from peer (a loopback peer models cloudflared).
func (f *jwtDeviceFixture) do(t *testing.T, tok, peer, method, path string, body any, headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	if peer == "" {
		peer = "203.0.113.9:5555"
	}
	req.RemoteAddr = peer
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// TestKeylessPairingCannotBeHijacked is the TON-121 regression on a jwt server:
//   - a keyless pairing is not listed or pushed to anyone, and its id alone approves nothing
//     (by id: 400 pairing_code_required, from any workspace);
//   - approving needs the code the device shows; whoever types it gets the device in their
//     own workspace, and the daemon's poll says who that was;
//   - a code is single use, expires after 5 minutes, and wrong codes are rate limited per user.
func TestKeylessPairingCannotBeHijacked(t *testing.T) {
	f := newJWTDeviceFixture(t)
	ctx := context.Background()

	start := func(host string) startResp {
		t.Helper()
		rec := f.do(t, "", "", "POST", "/api/devices/pair/start", map[string]string{"hostname": "rv121-" + host, "os": "darwin", "arch": "arm64"})
		if rec.Code != http.StatusCreated {
			t.Fatalf("pair/start: %d %s", rec.Code, rec.Body)
		}
		return decodeBody[startResp](t, rec)
	}
	p := start("victim-mac")
	if exp, err := time.Parse(time.RFC3339, p.ExpiresAt); err != nil || time.Until(exp) > 5*time.Minute+5*time.Second {
		t.Fatalf("keyless pairing must expire within 5 minutes: %s (%v)", p.ExpiresAt, err)
	}
	// The approve link no longer carries the code: a leaked link approves nothing.
	if strings.Contains(p.ApproveURL, p.Code) || strings.Contains(p.ApproveURL, strings.ReplaceAll(p.Code, "-", "")) {
		t.Fatalf("approve URL leaks the code: %s", p.ApproveURL)
	}

	// Nobody sees it in a list.
	for _, tok := range []string{f.victimTok, f.malloryTok, f.mateTok} {
		var list []db.DevicePairing
		_ = json.Unmarshal(f.do(t, tok, "", "GET", "/api/devices/pairings", nil).Body.Bytes(), &list)
		for _, it := range list {
			if it.ID == p.PairingID {
				t.Fatalf("keyless pairing listed to a user: %+v", it)
			}
		}
	}

	// By id (from a leaked link, event or log): refused for everyone, nothing changes.
	for _, tok := range []string{f.malloryTok, f.victimTok} {
		rec := f.do(t, tok, "", "POST", "/api/devices/pairings/"+p.PairingID+"/approve", map[string]string{"name": "x"})
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "pairing_code_required") {
			t.Fatalf("approve by id: %d %s, want 400 pairing_code_required", rec.Code, rec.Body)
		}
		if rec := f.do(t, tok, "", "POST", "/api/devices/pairings/"+p.PairingID+"/reject", nil); rec.Code != http.StatusBadRequest {
			t.Fatalf("reject by id: %d %s", rec.Code, rec.Body)
		}
	}
	if row, _ := f.store.GetDevicePairing(ctx, p.PairingID); row.Status != db.PairingPending {
		t.Fatalf("pairing changed by an id-only request: %+v", row)
	}

	// The person at the computer types the code: the device is theirs, in their workspace.
	rec := f.do(t, f.victimTok, "", "POST", "/api/devices/pairings/"+strings.ToLower(p.Code)+"/approve", map[string]string{"name": "Victim Mac"})
	if rec.Code != http.StatusOK {
		t.Fatalf("approve by code: %d %s", rec.Code, rec.Body)
	}
	approved := decodeBody[approvedPairing](t, rec)
	dev, err := f.store.GetPairedDevice(ctx, approved.Device.NodeID)
	if err != nil || dev.WorkspaceID != f.wsVictim.ID || dev.OwnerUserID != f.victim.ID || dev.Access != "personal" {
		t.Fatalf("device = %+v (%v), want victim's personal device in victim's workspace", dev, err)
	}
	if row, _ := f.store.GetDevicePairing(ctx, p.PairingID); row.WorkspaceID != f.wsVictim.ID {
		t.Fatalf("pairing workspace = %q, want the approver's %q", row.WorkspaceID, f.wsVictim.ID)
	}
	// Single use: the same code again is a conflict, for anyone.
	if rec := f.do(t, f.malloryTok, "", "POST", "/api/devices/pairings/"+p.Code+"/approve", nil); rec.Code == http.StatusOK {
		t.Fatalf("a used code approved again: %d %s", rec.Code, rec.Body)
	}
	// The daemon learns who approved it.
	poll := decodeBody[map[string]any](t, f.do(t, "", "", "POST", "/api/devices/pair/poll", map[string]string{"pairingId": p.PairingID, "pollSecret": p.PollSecret}))
	if poll["status"] != "approved" || poll["token"] == "" || poll["approvedBy"] != f.victim.Email {
		t.Fatalf("poll = %+v", poll)
	}

	// Expired codes approve nothing.
	old := start("old")
	if _, err := f.store.Pool().Exec(ctx, `UPDATE device_pairings SET expires_at = NOW() - INTERVAL '1 second' WHERE id = $1`, old.PairingID); err != nil {
		t.Fatal(err)
	}
	if rec := f.do(t, f.malloryTok, "", "POST", "/api/devices/pairings/"+old.Code+"/approve", nil); rec.Code == http.StatusOK {
		t.Fatalf("expired code approved: %d", rec.Code)
	}

	// Guessing: wrong codes are limited per user, then even the right one waits.
	target := start("guessed")
	const guesser = "198.51.100.66:1" // its own address: earlier misses above count for the default one
	for i := 0; i < approveFailsPerMin; i++ {
		if rec := f.do(t, f.mateTok, guesser, "POST", "/api/devices/pairings/ZZZZ-2222/approve", nil); rec.Code != http.StatusNotFound {
			t.Fatalf("wrong code %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	if rec := f.do(t, f.mateTok, "198.51.100.67:1", "POST", "/api/devices/pairings/"+target.Code+"/approve", nil); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("after %d wrong codes: %d %s, want 429", approveFailsPerMin, rec.Code, rec.Body)
	}
	if row, _ := f.store.GetDevicePairing(ctx, target.PairingID); row.Status != db.PairingPending {
		t.Fatalf("rate-limited guesser approved a pairing: %+v", row)
	}
	// A second account from the same address is paused too (guesses count per client IP).
	if rec := f.do(t, f.malloryTok, guesser, "POST", "/api/devices/pairings/ZZZZ-3333/approve", nil); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("another account from the guessing address: %d %s, want 429", rec.Code, rec.Body)
	}
	// The owner of the code, from their own address, is unaffected.
	if rec := f.do(t, f.victimTok, "198.51.100.200:1", "POST", "/api/devices/pairings/"+target.Code+"/approve", nil); rec.Code != http.StatusOK {
		t.Fatalf("owner approve from another address: %d %s", rec.Code, rec.Body)
	}
}

// TestPairStartRateLimitIsPerRealClient (TON-121, TON-269): behind cloudflared every peer is
// loopback, so when TON618_TRUST_CF_CONNECTING_IP is explicitly enabled the limit keys on
// CF-Connecting-IP there (and only there); without that opt-in (nginx/Caddy/Docker proxies),
// CF-Connecting-IP is ignored so attackers cannot spoof it. A setup-key start has its own bucket,
// so anonymous keyless spam never blocks someone adding a device with a key.
func TestPairStartRateLimitIsPerRealClient(t *testing.T) {
	f := newJWTDeviceFixture(t)
	f.srv.cfg.TrustCFConnectingIP = true
	const tunnel = "127.0.0.1:40000"
	for i := 0; i < pairStartPerMinute; i++ {
		if rec := f.do(t, "", tunnel, "POST", "/api/devices/pair/start", map[string]string{"hostname": "rv121-spam"}, "CF-Connecting-IP", "198.51.100.7"); rec.Code != http.StatusCreated {
			t.Fatalf("start %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	if rec := f.do(t, "", tunnel, "POST", "/api/devices/pair/start", map[string]string{"hostname": "rv121-spam"}, "CF-Connecting-IP", "198.51.100.7"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("spammer not limited: %d", rec.Code)
	}
	// Another real client through the same tunnel is unaffected.
	if rec := f.do(t, "", tunnel, "POST", "/api/devices/pair/start", map[string]string{"hostname": "rv121-other"}, "CF-Connecting-IP", "198.51.100.8"); rec.Code != http.StatusCreated {
		t.Fatalf("other client behind the tunnel: %d %s", rec.Code, rec.Body)
	}
	// A setup key from the spammer's own address still works.
	key := decodeBody[setupKeyResp](t, f.do(t, f.victimTok, "", "POST", "/api/devices/setup-keys", map[string]string{"access": "personal"}))
	if rec := f.do(t, "", tunnel, "POST", "/api/devices/pair/start", map[string]string{"hostname": "rv121-keyed", "setupKey": key.Key}, "CF-Connecting-IP", "198.51.100.7"); rec.Code != http.StatusCreated {
		t.Fatalf("keyed start blocked by keyless spam: %d %s", rec.Code, rec.Body)
	}
	// A direct (non-loopback) peer can't pick its bucket with the header even when trusted.
	if got := f.srv.clientIP(httptest.NewRequest("GET", "/", nil)); got == "" {
		t.Fatal("clientIP empty")
	}
	direct := httptest.NewRequest("GET", "/", nil)
	direct.RemoteAddr = "203.0.113.50:1"
	direct.Header.Set("CF-Connecting-IP", "198.51.100.99")
	if got := resolveClientIP(direct, true); got != "203.0.113.50" {
		t.Fatalf("clientIP for a direct peer = %q, must ignore CF-Connecting-IP", got)
	}
	viaTunnel := httptest.NewRequest("GET", "/", nil)
	viaTunnel.RemoteAddr = tunnel
	viaTunnel.Header.Set("CF-Connecting-IP", "198.51.100.99")
	if got := resolveClientIP(viaTunnel, true); got != "cf:198.51.100.99" {
		t.Fatalf("clientIP behind the trusted tunnel = %q", got)
	}
	// Without explicit opt-in (default), even loopback peers ignore CF-Connecting-IP (TON-269).
	if got := resolveClientIP(viaTunnel, false); got != "127.0.0.1" {
		t.Fatalf("clientIP behind untrusted loopback proxy = %q, must ignore CF-Connecting-IP", got)
	}
}

// TestCredentialFramesOnlyForMachinesAndTheirOwnThreads is the TON-123 regression:
//   - a paired device (or pool host) gets no credential and no git identity from the server,
//     whatever thread it names (it can no longer borrow a teammate's GitHub user token);
//   - a cloud machine gets one only for a thread the server knows runs on that machine, and as
//     that thread's person; naming a teammate's thread elsewhere is refused.
func TestCredentialFramesOnlyForMachinesAndTheirOwnThreads(t *testing.T) {
	f := newJWTDeviceFixture(t)
	ctx := context.Background()
	gh, platform, _ := stubGitHub(t, f.store, telemetry.NoopSink{}, true)
	f.srv.github, f.srv.grants = platform, nil
	connectGitHubAs(t, gh, platform, f.wsMallory.ID, f.mallory.ID, "mallory-gh", 401)
	connectGitHubAs(t, gh, platform, f.wsMallory.ID, f.mate.ID, "mate-gh", 402)
	gh.SetRepo(githubstub.Repo{FullName: "acme/widgets", Private: true, Access: map[string]githubstub.Perm{"mallory-gh": githubstub.Write, "mate-gh": githubstub.Write}})
	gh.SetInstallations(githubstub.Installation{ID: 7, Account: "acme", AccountType: "Organization"})
	proj, err := f.store.CreateProject(ctx, protocol.Project{WorkspaceID: f.wsMallory.ID, Name: "widgets", RepoURL: "https://github.com/acme/widgets.git"})
	if err != nil {
		t.Fatal(err)
	}

	// The victim's thread is what an attacker would name.
	victimThread, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: f.wsMallory.ID, ProjectID: proj.ID, TargetID: db.DefaultLocalTargetID, Title: "Mate's thread", TitleSource: "user",
		Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, Visibility: "workspace", CreatedByUserID: f.mate.ID,
	})
	if err != nil {
		t.Fatalf("thread: %v", err)
	}
	frame := func(payload any, typ string) node.Frame {
		raw, _ := json.Marshal(payload)
		return node.Frame{ID: "f", Type: typ, Payload: raw}
	}
	cred := node.CredentialRequestPayload{Protocol: "https", Host: "github.com", Path: "acme/widgets", Purpose: "gh-api", ThreadID: victimThread.ID, Action: "write"}

	for _, kind := range []string{"device", "pool", "daemon"} {
		id := node.NodeIdentity{NodeID: kind + "-mallory", WorkspaceID: f.wsMallory.ID, Kind: kind}
		if _, err := f.srv.HandleNodeFrame(id, frame(cred, node.FrameCredential)); err == nil || !strings.Contains(err.Error(), "only cloud machines") {
			t.Fatalf("%s credential: err=%v, want refusal", kind, err)
		}
		if n := len(gh.ScopedRequests()); n != 0 {
			t.Fatalf("%s request asked GitHub for %d tokens", kind, n)
		}
		reply, err := f.srv.HandleNodeFrame(id, frame(node.GitIdentityRequestPayload{ThreadID: victimThread.ID}, node.FrameGitIdentity))
		if ident, ok := reply.(node.GitIdentityPayload); err != nil || !ok || ident.Login != "" || ident.Reason == "" {
			t.Fatalf("%s git identity = %+v, %v; want an empty answer with a reason", kind, reply, err)
		}
	}

	// A cloud machine of the workspace with its own thread.
	machineTarget := "tgt-m-" + randomHex(4)
	m, err := f.store.CreateMachine(ctx, machines.Machine{
		ID: "m-" + randomHex(4), WorkspaceID: f.wsMallory.ID, OwnerUserID: f.mallory.ID, Name: "box", State: machines.StateReady, TargetID: machineTarget,
	}, &protocol.ExecutionTarget{ID: machineTarget, WorkspaceID: f.wsMallory.ID, Name: "box", Kind: protocol.TargetKindDocker})
	if err != nil {
		t.Fatalf("machine: %v", err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM machines WHERE id = $1`, m.ID)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM execution_targets WHERE id = $1`, machineTarget)
	})
	ownThread, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: f.wsMallory.ID, ProjectID: proj.ID, TargetID: machineTarget, Title: "On the machine", TitleSource: "user",
		Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, Visibility: "workspace", CreatedByUserID: f.mallory.ID,
	})
	if err != nil {
		t.Fatalf("own thread: %v", err)
	}
	mid := node.NodeIdentity{NodeID: "machine-" + m.ID, WorkspaceID: f.wsMallory.ID, Kind: "machine", MachineID: m.ID, Generation: 1}
	if reply, err := f.srv.HandleNodeFrame(mid, frame(cred, node.FrameCredential)); err == nil {
		t.Fatalf("a machine borrowed a thread it does not run: %+v", reply)
	}
	own := cred
	own.ThreadID = ownThread.ID
	reply, err := f.srv.HandleNodeFrame(mid, frame(own, node.FrameCredential))
	if err != nil {
		t.Fatalf("machine credential for own thread: %v", err)
	}
	if got := gh.Owner(reply.(node.CredentialResultPayload).Password); got != "mallory-gh" {
		t.Fatalf("own thread got a token of %q", got)
	}
}

// TestDeviceNodeTokensExpireWhenIdle (TON-123): device and pool tokens get an idle expiry that
// every use renews; machine tokens keep whatever they were minted with.
func TestDeviceNodeTokensExpireWhenIdle(t *testing.T) {
	f := newJWTDeviceFixture(t)
	ctx := context.Background()
	nodeID, _ := newDeviceNodeID("device")
	tok, err := f.authSvc.IssueNodeToken(ctx, f.wsVictim.ID, nodeID, "device", "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	row, err := f.store.GetNodeTokenBySecretHash(ctx, auth.HashSecret(tok))
	if err != nil || row.ExpiresAt == nil {
		t.Fatalf("device token row = %+v (%v), want an expiry", row, err)
	}
	if d := time.Until(*row.ExpiresAt); d < db.NodeTokenIdleTTL-time.Minute || d > db.NodeTokenIdleTTL+time.Minute {
		t.Fatalf("device token expires in %s, want ~%s", d, db.NodeTokenIdleTTL)
	}
	// A use slides it forward.
	past := time.Now().Add(time.Hour) // close to expiry, still valid
	if _, err := f.store.Pool().Exec(ctx, `UPDATE node_tokens SET expires_at = $2 WHERE id = $1`, row.ID, past); err != nil {
		t.Fatal(err)
	}
	if err := f.store.TouchNodeToken(ctx, row.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	row, _ = f.store.GetNodeTokenBySecretHash(ctx, auth.HashSecret(tok))
	if row.ExpiresAt == nil || time.Until(*row.ExpiresAt) < db.NodeTokenIdleTTL-time.Minute {
		t.Fatalf("touch did not renew the device token: %+v", row.ExpiresAt)
	}
	// A device that stays connected keeps its token alive through its frames.
	if _, err := f.store.Pool().Exec(ctx, `UPDATE node_tokens SET expires_at = $2 WHERE id = $1`, row.ID, past); err != nil {
		t.Fatal(err)
	}
	if err := f.store.RenewNodeTokens(ctx, nodeID, time.Now()); err != nil {
		t.Fatal(err)
	}
	row, _ = f.store.GetNodeTokenBySecretHash(ctx, auth.HashSecret(tok))
	if row.ExpiresAt == nil || time.Until(*row.ExpiresAt) < db.NodeTokenIdleTTL-time.Minute {
		t.Fatalf("RenewNodeTokens did not renew the connected device's token: %+v", row.ExpiresAt)
	}
	// An already expired token is not brought back.
	expired := time.Now().Add(-time.Minute)
	if _, err := f.store.Pool().Exec(ctx, `UPDATE node_tokens SET expires_at = $2 WHERE id = $1`, row.ID, expired); err != nil {
		t.Fatal(err)
	}
	_ = f.store.RenewNodeTokens(ctx, nodeID, time.Now())
	if row, _ = f.store.GetNodeTokenBySecretHash(ctx, auth.HashSecret(tok)); row.ExpiresAt == nil || row.ExpiresAt.After(time.Now()) {
		t.Fatalf("an expired token was renewed: %+v", row.ExpiresAt)
	}
	// Machine tokens without a ttl stay without one.
	mtok, err := f.authSvc.IssueNodeToken(ctx, f.wsVictim.ID, "machine-x-"+randomHex(3), "machine", "x", 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	mrow, _ := f.store.GetNodeTokenBySecretHash(ctx, auth.HashSecret(mtok))
	if err := f.store.TouchNodeToken(ctx, mrow.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	if mrow, _ = f.store.GetNodeTokenBySecretHash(ctx, auth.HashSecret(mtok)); mrow.ExpiresAt != nil {
		t.Fatalf("machine token got an idle expiry: %v", mrow.ExpiresAt)
	}
}
