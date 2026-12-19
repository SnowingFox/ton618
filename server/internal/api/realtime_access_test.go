package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
)

// TON-124 regression tests: realtime sockets follow the access they were opened with.

// wsFixture is a real jwt server on a TCP listener with a team workspace: owner Olive, member
// Max and member Erin (signed up the real way), a team thread and a team target.
type wsFixture struct {
	t       *testing.T
	store   *db.DB
	authSvc *auth.Service
	hub     *realtime.Hub
	srv     *Server
	ts      *httptest.Server
	team    protocol.Workspace

	owner, member, erin             protocol.User
	ownerSess, memberSess, erinSess string
	thread                          protocol.Thread
	target                          protocol.ExecutionTarget
}

func newWSFixture(t *testing.T) *wsFixture {
	t.Helper()
	store := openAPITestDB(t)
	ctx := context.Background()
	f := &wsFixture{t: t, store: store}

	var personal []string
	provision := func(name string) protocol.User {
		email := name + "-" + randomHex(4) + "@example.com"
		u, ws, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
			Email: email, Name: name, EmailVerified: true, Provider: "email", ProviderUserID: email,
		})
		if err != nil {
			t.Fatalf("provision %s: %v", name, err)
		}
		personal = append(personal, ws.ID)
		return u
	}
	f.owner, f.member, f.erin = provision("olive"), provision("max"), provision("erin")
	team, err := store.CreateWorkspaceWithOwner(ctx, protocol.Workspace{
		Name: "WS Team", Slug: db.MakeWorkspaceSlug("ws-team-" + randomHex(3)), Kind: "team",
		DefaultThreadVisibility: "workspace", AllowPrivateThreads: true,
	}, f.owner.ID)
	if err != nil {
		t.Fatalf("team: %v", err)
	}
	f.team = team
	for _, u := range []protocol.User{f.member, f.erin} {
		if err := store.AddWorkspaceMember(ctx, team.ID, u.ID, "member"); err != nil {
			t.Fatal(err)
		}
	}
	nodeID := "node-ws-" + randomHex(4)
	if _, err := store.UpsertNode(ctx, protocol.NodeInfo{ID: nodeID, WorkspaceID: team.ID, Name: "Team box", Kind: "daemon", Access: "shared", Status: protocol.NodeStatusOnline}); err != nil {
		t.Fatal(err)
	}
	f.target, err = store.CreateTarget(ctx, protocol.ExecutionTarget{ID: "t-ws-" + randomHex(4), WorkspaceID: team.ID, NodeID: nodeID, Name: "Team target", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline})
	if err != nil {
		t.Fatal(err)
	}
	f.thread, err = store.CreateThread(ctx, protocol.Thread{WorkspaceID: team.ID, TargetID: f.target.ID, Title: "Team thread", Visibility: "workspace", CreatedByUserID: f.owner.ID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM execution_targets WHERE workspace_id = $1`, team.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM nodes WHERE workspace_id = $1`, team.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = ANY($1)`, append(personal, team.ID))
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, []string{f.owner.ID, f.member.ID, f.erin.ID})
	})

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	kvMem := kv.NewMemory()
	f.authSvc = auth.NewService(store, kvMem, cfg, auth.Options{})
	f.authSvc.SetSessionStore(store)
	f.hub = realtime.NewHub(store)
	ledger := billing.NewLedger(store, billing.Options{})
	f.srv = NewServer(Dependencies{
		Config: cfg, DB: store, Auth: f.authSvc, KV: kvMem, RealtimeHub: f.hub,
		NodeHub: node.NewNodeHub(team.ID, nil), Billing: ledger, Ledger: ledger,
	})
	f.ts = httptest.NewServer(f.srv.Router())
	t.Cleanup(func() {
		f.hub.Close()
		f.ts.Close()
	})
	sess := func(u protocol.User) string {
		tok, _, _, err := f.authSvc.CreateSessionWithKind(ctx, team.ID, u.ID, "test", "desktop")
		if err != nil {
			t.Fatalf("session: %v", err)
		}
		return tok
	}
	f.ownerSess, f.memberSess, f.erinSess = sess(f.owner), sess(f.member), sess(f.erin)
	return f
}

func (f *wsFixture) do(token, method, path string, body any) *http.Response {
	f.t.Helper()
	var rd *strings.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = strings.NewReader(string(raw))
	} else {
		rd = strings.NewReader("")
	}
	req, _ := http.NewRequest(method, f.ts.URL+path, rd)
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatalf("%s %s: %v", method, path, err)
	}
	f.t.Cleanup(func() { _ = res.Body.Close() })
	return res
}

func (f *wsFixture) mustStatus(res *http.Response, want int, what string) {
	f.t.Helper()
	if res.StatusCode != want {
		var body map[string]any
		_ = json.NewDecoder(res.Body).Decode(&body)
		f.t.Fatalf("%s: status %d (want %d) %v", what, res.StatusCode, want, body)
	}
}

// dial opens path with token as the browser does (?token=).
func (f *wsFixture) dial(path, token string) *websocket.Conn {
	f.t.Helper()
	u := "ws" + strings.TrimPrefix(f.ts.URL, "http") + path
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	u += sep + "token=" + token
	conn, res, err := (&websocket.Dialer{HandshakeTimeout: 5 * time.Second}).Dial(u, nil)
	if err != nil {
		status := 0
		if res != nil {
			status = res.StatusCode
		}
		f.t.Fatalf("dial %s: %v (status %d)", path, err, status)
	}
	f.t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// events opens /ws/events and waits until the hub has registered it.
func (f *wsFixture) events(token string) *websocket.Conn {
	f.t.Helper()
	conn := f.dial("/ws/events", token)
	f.barrier(conn, "ready")
	return conn
}

// threadSocket opens /ws/threads/{thread} and reads the hello frame.
func (f *wsFixture) threadSocket(token string) *websocket.Conn {
	f.t.Helper()
	conn := f.dial("/ws/threads/"+f.thread.ID, token)
	if msg := readFrame(f.t, conn); msg["type"] != "hello" {
		f.t.Fatalf("expected hello, got %v", msg)
	}
	return conn
}

// barrier sends a ping and expects its pong next: nothing else was queued before it.
func (f *wsFixture) barrier(conn *websocket.Conn, tag string) {
	f.t.Helper()
	if err := conn.WriteJSON(map[string]string{"type": "ping", "ts": tag}); err != nil {
		f.t.Fatalf("ping %s: %v", tag, err)
	}
	if msg := readFrame(f.t, conn); msg["type"] != "pong" || msg["ts"] != tag {
		f.t.Fatalf("barrier %s: unexpected frame before the pong: %v", tag, msg)
	}
}

func readFrame(t *testing.T, conn *websocket.Conn) map[string]any {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read frame: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("frame %q: %v", data, err)
	}
	return out
}

// expectClosed reads until the server closes conn and returns the close code (frames that were
// already queued before the close are skipped; none may carry marker).
func expectClosed(t *testing.T, conn *websocket.Conn, marker string) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		_ = conn.SetReadDeadline(deadline)
		_, data, err := conn.ReadMessage()
		if err != nil {
			var ce *websocket.CloseError
			if errors.As(err, &ce) {
				return ce.Code
			}
			if time.Now().After(deadline) {
				t.Fatalf("socket still open after 5s: %v", err)
			}
			return -1 // connection dropped without a close frame
		}
		if marker != "" && strings.Contains(string(data), marker) {
			t.Fatalf("closed socket still received %q: %s", marker, data)
		}
	}
}

// renameTarget patches the team target's name (a target.status event to the workspace).
func (f *wsFixture) renameTarget(name string) {
	f.t.Helper()
	f.mustStatus(f.do(f.ownerSess, http.MethodPatch, "/api/targets/"+f.target.ID, map[string]any{"name": name}), http.StatusOK, "rename target")
}

// TestRemovedMemberSocketsAreClosed: erin watches the workspace and a thread; once she is
// removed, both sockets close and nothing sent after the removal reaches her.
func TestRemovedMemberSocketsAreClosed(t *testing.T) {
	f := newWSFixture(t)
	erinEvents := f.events(f.erinSess)
	erinThread := f.threadSocket(f.erinSess)
	maxEvents := f.events(f.memberSess)

	f.renameTarget("BEFORE-REMOVAL")
	if ev := readFrame(t, erinEvents); ev["type"] != "target.status" {
		t.Fatalf("precondition: erin receives workspace events, got %v", ev)
	}
	_ = readFrame(t, maxEvents)

	f.mustStatus(f.do(f.ownerSess, http.MethodDelete, "/api/workspaces/"+f.team.ID+"/members/"+f.erin.ID, nil), http.StatusNoContent, "remove erin")
	f.renameTarget("AFTER-ERIN-REMOVED")
	f.hub.BroadcastThreadEvent(protocol.ThreadEventRecord{ThreadID: f.thread.ID, Seq: 99, Event: protocol.StreamEvent{Type: "assistant.delta", Text: "AFTER-ERIN-REMOVED"}})

	if code := expectClosed(t, erinEvents, "AFTER-ERIN-REMOVED"); code != realtime.CloseAccessRevoked {
		t.Fatalf("erin's /ws/events close code %d, want %d", code, realtime.CloseAccessRevoked)
	}
	if code := expectClosed(t, erinThread, "AFTER-ERIN-REMOVED"); code != realtime.CloseAccessRevoked {
		t.Fatalf("erin's thread socket close code %d, want %d", code, realtime.CloseAccessRevoked)
	}
	// Others are untouched.
	if ev := readFrame(t, maxEvents); ev["type"] != "target.status" {
		t.Fatalf("max still receives workspace events, got %v", ev)
	}
}

// TestSocketsRecheckAccessPeriodically: a socket whose member row disappears without going
// through the API (another server instance, a direct DB change) closes on the next re-check,
// and a thread that became private stops streaming to a socket that may no longer see it.
func TestSocketsRecheckAccessPeriodically(t *testing.T) {
	f := newWSFixture(t)
	f.hub.SetRecheckInterval(100 * time.Millisecond)

	erinEvents := f.events(f.erinSess)
	maxThread := f.threadSocket(f.memberSess)

	if _, err := f.store.Pool().Exec(context.Background(), `DELETE FROM workspace_members WHERE workspace_id = $1 AND user_id = $2`, f.team.ID, f.erin.ID); err != nil {
		t.Fatal(err)
	}
	if code := expectClosed(t, erinEvents, ""); code != realtime.CloseAccessRevoked {
		t.Fatalf("erin's socket close code %d, want %d", code, realtime.CloseAccessRevoked)
	}

	if _, err := f.store.Pool().Exec(context.Background(), `UPDATE threads SET visibility = 'private' WHERE id = $1`, f.thread.ID); err != nil {
		t.Fatal(err)
	}
	msg := readFrame(t, maxThread)
	if msg["type"] != "error" || msg["code"] != "forbidden" {
		t.Fatalf("max's thread socket: want a forbidden error once the thread is private, got %v", msg)
	}
	f.hub.BroadcastThreadEvent(protocol.ThreadEventRecord{ThreadID: f.thread.ID, Seq: 7, Event: protocol.StreamEvent{Type: "assistant.delta", Text: "PRIVATE-NOW"}})
	f.barrier(maxThread, "after-private")
}

// TestSubscribeRechecksCredential: a thread socket whose member was removed cannot subscribe
// to another thread (the in-band subscribe re-checks the credential before anything else).
func TestSubscribeRechecksCredential(t *testing.T) {
	f := newWSFixture(t)
	other, err := f.store.CreateThread(context.Background(), protocol.Thread{WorkspaceID: f.team.ID, TargetID: f.target.ID, Title: "Other", Visibility: "workspace", CreatedByUserID: f.owner.ID})
	if err != nil {
		t.Fatal(err)
	}
	erinThread := f.threadSocket(f.erinSess)
	// Bypass the API (and its DisconnectUser) so only the subscribe check can catch it.
	if _, err := f.store.Pool().Exec(context.Background(), `DELETE FROM workspace_members WHERE workspace_id = $1 AND user_id = $2`, f.team.ID, f.erin.ID); err != nil {
		t.Fatal(err)
	}
	if err := erinThread.WriteJSON(map[string]any{"type": "subscribe", "threadId": other.ID}); err != nil {
		t.Fatal(err)
	}
	if code := expectClosed(t, erinThread, `"hello"`); code != realtime.CloseAccessRevoked {
		t.Fatalf("close code %d, want %d", code, realtime.CloseAccessRevoked)
	}
}

// TestRevokedAPIKeyAndSignedOutSessionCloseSockets: revoking an API key closes the sockets
// opened with it; signing out closes the sockets of that session only.
func TestRevokedAPIKeyAndSignedOutSessionCloseSockets(t *testing.T) {
	f := newWSFixture(t)

	res := f.do(f.memberSess, http.MethodPost, "/api/api-keys", map[string]any{"name": "watch", "scopes": []string{"read"}})
	f.mustStatus(res, http.StatusCreated, "mint key")
	var key auth.CreatedAPIKey
	if err := json.NewDecoder(res.Body).Decode(&key); err != nil {
		t.Fatal(err)
	}
	keyEvents := f.events(key.Secret)
	sessEvents := f.events(f.memberSess)

	f.mustStatus(f.do(f.memberSess, http.MethodDelete, "/api/api-keys/"+key.Key.ID, nil), http.StatusNoContent, "revoke key")
	if code := expectClosed(t, keyEvents, ""); code != realtime.CloseAccessRevoked {
		t.Fatalf("key socket close code %d, want %d", code, realtime.CloseAccessRevoked)
	}
	f.barrier(sessEvents, "session-still-open")

	// A second session of the same member stays connected when the first signs out.
	other, _, _, err := f.authSvc.CreateSessionWithKind(context.Background(), f.team.ID, f.member.ID, "test", "desktop")
	if err != nil {
		t.Fatal(err)
	}
	otherEvents := f.events(other)
	// Browser sign-out: POST /api/auth/logout with the session cookie.
	req, _ := http.NewRequest(http.MethodPost, f.ts.URL+"/api/auth/logout", nil)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: f.memberSess})
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	f.mustStatus(res, http.StatusOK, "logout")
	if code := expectClosed(t, sessEvents, ""); code != realtime.CloseAccessRevoked {
		t.Fatalf("signed-out session socket close code %d, want %d", code, realtime.CloseAccessRevoked)
	}
	f.barrier(otherEvents, "other-session-open")

	// Desktop / `galaxia logout`: bearer sign-out (TON-118) closes that session's sockets too.
	f.mustStatus(f.do(other, http.MethodPost, "/api/auth/logout", nil), http.StatusOK, "bearer logout")
	if code := expectClosed(t, otherEvents, ""); code != realtime.CloseAccessRevoked {
		t.Fatalf("bearer signed-out session socket close code %d, want %d", code, realtime.CloseAccessRevoked)
	}
}

// TestEndedSessionsCloseSockets: Settings > Sessions. Ending one session closes its sockets;
// "sign out other sessions" closes the others' and keeps the caller's.
func TestEndedSessionsCloseSockets(t *testing.T) {
	f := newWSFixture(t)
	ctx := context.Background()
	laptop, _, _, err := f.authSvc.CreateSessionWithKind(ctx, f.team.ID, f.member.ID, "laptop", "desktop")
	if err != nil {
		t.Fatal(err)
	}
	phone, _, _, err := f.authSvc.CreateSessionWithKind(ctx, f.team.ID, f.member.ID, "phone", "desktop")
	if err != nil {
		t.Fatal(err)
	}
	mainEvents := f.events(f.memberSess)
	laptopEvents := f.events(laptop)
	laptopThread := f.threadSocket(laptop)
	phoneEvents := f.events(phone)
	erinEvents := f.events(f.erinSess)

	laptopRow, err := f.store.GetSessionByTokenHash(ctx, auth.HashSecret(laptop))
	if err != nil {
		t.Fatal(err)
	}
	f.mustStatus(f.do(f.memberSess, http.MethodDelete, "/api/auth/sessions/"+laptopRow.ID, nil), http.StatusNoContent, "end laptop session")
	for _, c := range []*websocket.Conn{laptopEvents, laptopThread} {
		if code := expectClosed(t, c, ""); code != realtime.CloseAccessRevoked {
			t.Fatalf("ended session socket close code %d, want %d", code, realtime.CloseAccessRevoked)
		}
	}
	f.barrier(phoneEvents, "phone-open")

	f.mustStatus(f.do(f.memberSess, http.MethodPost, "/api/auth/sessions/revoke-others", nil), http.StatusOK, "sign out others")
	if code := expectClosed(t, phoneEvents, ""); code != realtime.CloseAccessRevoked {
		t.Fatalf("other session socket close code %d, want %d", code, realtime.CloseAccessRevoked)
	}
	f.barrier(mainEvents, "caller-session-open")
	f.barrier(erinEvents, "other-user-open")
}

// TestPersonalDeviceEventsReachOnlyTheOwner: target.status for Olive's personal device (rename,
// probe) and its install jobs reach Olive only; a shared device's reach everyone.
func TestPersonalDeviceEventsReachOnlyTheOwner(t *testing.T) {
	f := newWSFixture(t)
	ctx := context.Background()
	nodeID, _ := newDeviceNodeID("device")
	dev, err := f.store.CreatePairedDevice(ctx, db.PairedDeviceRow{
		NodeID: nodeID, WorkspaceID: f.team.ID, Name: "Olive Mac", Hostname: "olive-mac",
		OS: "darwin", Arch: "arm64", Kind: "device", Access: "personal", OwnerUserID: f.owner.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	tgt, err := f.store.EnsureDeviceTarget(ctx, dev)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM execution_targets WHERE id = $1`, tgt.ID)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM nodes WHERE id = $1`, nodeID)
	})

	oliveEvents := f.events(f.ownerSess)
	maxEvents := f.events(f.memberSess)

	// The owner renames her personal device's target (PATCH /api/targets/{id} broadcasts an
	// untagged target.status, as do probe and harness install).
	f.mustStatus(f.do(f.ownerSess, http.MethodPatch, "/api/targets/"+tgt.ID, map[string]any{"name": "OLIVE-PERSONAL-RENAMED"}), http.StatusOK, "rename personal target")
	if ev := readFrame(t, oliveEvents); ev["type"] != "target.status" || !strings.Contains(mustJSON(ev), "OLIVE-PERSONAL-RENAMED") {
		t.Fatalf("the owner receives her device's event, got %v", ev)
	}
	f.barrier(maxEvents, "after-rename")

	// Background paths that name only the target (jobs manager, probes, quota updates).
	cp := tgt
	cp.Name = "OLIVE-PROBE"
	f.hub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{Type: "target.status", TargetID: tgt.ID, Status: "online", Target: &cp})
	f.hub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{Type: "job.progress", TargetID: tgt.ID, Job: &protocol.BackgroundJob{ID: "j1", TargetID: tgt.ID, Subtitle: "Olive Mac", Status: "running"}})
	f.hub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{Type: "quota.updated", TargetID: tgt.ID, Quota: &protocol.QuotaStatus{TargetID: tgt.ID, Provider: "claude"}})
	for _, want := range []string{"target.status", "job.progress", "quota.updated"} {
		if ev := readFrame(t, oliveEvents); ev["type"] != want {
			t.Fatalf("owner: want %s, got %v", want, ev)
		}
	}
	f.barrier(maxEvents, "after-background")

	// An event someone tagged for Max about Olive's device is dropped, not delivered.
	f.hub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{WorkspaceID: f.team.ID, OnlyUserID: f.member.ID, Type: "target.status", TargetID: tgt.ID})
	f.barrier(maxEvents, "after-mistagged")
	f.barrier(oliveEvents, "owner-after-mistagged")

	// Shared: the whole workspace sees it again.
	if _, err := f.store.UpdatePairedDevice(ctx, nodeID, "", "shared"); err != nil {
		t.Fatal(err)
	}
	f.hub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{Type: "target.status", TargetID: tgt.ID, Status: "online"})
	if ev := readFrame(t, maxEvents); ev["type"] != "target.status" {
		t.Fatalf("a shared device's events reach members, got %v", ev)
	}
	_ = readFrame(t, oliveEvents)

	// Workspace targets are unaffected.
	f.renameTarget("TEAM-TARGET")
	for _, c := range []*websocket.Conn{oliveEvents, maxEvents} {
		if ev := readFrame(t, c); ev["type"] != "target.status" {
			t.Fatalf("team target events reach everyone, got %v", ev)
		}
	}
}

// TestPairingEventsHidePersonalNodeID: members still see a pairing decided (their pending list
// drops it), but not the node id of a personal device.
func TestPairingEventsHidePersonalNodeID(t *testing.T) {
	f := newWSFixture(t)
	ctx := context.Background()
	nodeID, _ := newDeviceNodeID("device")
	if _, err := f.store.CreatePairedDevice(ctx, db.PairedDeviceRow{
		NodeID: nodeID, WorkspaceID: f.team.ID, Name: "Olive Mac", Kind: "device", Access: "personal", OwnerUserID: f.owner.ID,
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM nodes WHERE id = $1`, nodeID) })
	maxEvents := f.events(f.memberSess)
	f.hub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
		WorkspaceID: f.team.ID, Type: "device.pairing", Status: db.PairingApproved,
		Pairing: &db.DevicePairing{ID: "p1", WorkspaceID: f.team.ID, Status: db.PairingApproved, NodeID: nodeID,
			Hostname: "olive-secret-host", RequestedName: "Olive Mac", OS: "darwin", Code: "ABCD-1234"},
	})
	ev := readFrame(t, maxEvents)
	if ev["type"] != "device.pairing" {
		t.Fatalf("members still get pairing decisions, got %v", ev)
	}
	pairing, _ := ev["pairing"].(map[string]any)
	if pairing["id"] != "p1" || pairing["status"] != db.PairingApproved {
		t.Fatalf("the pairing keeps its id and status (the pending list drops it), got %v", pairing)
	}
	for _, leak := range []string{nodeID, "olive-secret-host", "Olive Mac", "ABCD-1234"} {
		if strings.Contains(mustJSON(ev), leak) {
			t.Fatalf("pairing event leaked %q of a personal device: %v", leak, ev)
		}
	}

	// A pending pairing (no device yet) is shown in full: members approve it from the list.
	f.hub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
		WorkspaceID: f.team.ID, Type: "device.pairing", Status: db.PairingPending,
		Pairing: &db.DevicePairing{ID: "p2", WorkspaceID: f.team.ID, Status: db.PairingPending, Hostname: "new-host", Code: "WXYZ-0000"},
	})
	if ev := readFrame(t, maxEvents); !strings.Contains(mustJSON(ev), "new-host") {
		t.Fatalf("pending pairing event: %v", ev)
	}
}

// TestRoleChangeReconnectsSockets: a member whose role changes is reconnected so the socket
// carries the new role (and view-only rules) from then on.
func TestRoleChangeReconnectsSockets(t *testing.T) {
	f := newWSFixture(t)
	maxEvents := f.events(f.memberSess)
	erinEvents := f.events(f.erinSess)
	f.mustStatus(f.do(f.ownerSess, http.MethodPatch, "/api/workspaces/"+f.team.ID+"/members/"+f.member.ID, map[string]any{"role": "admin"}), http.StatusOK, "promote max")
	if code := expectClosed(t, maxEvents, ""); code != realtime.CloseAccessRevoked {
		t.Fatalf("close code %d, want %d", code, realtime.CloseAccessRevoked)
	}
	f.barrier(erinEvents, "erin-unaffected")
	// Reconnecting works and receives events.
	again := f.events(f.memberSess)
	f.renameTarget("AFTER-PROMOTION")
	if ev := readFrame(t, again); ev["type"] != "target.status" {
		t.Fatalf("reconnected socket receives events, got %v", ev)
	}
}

func mustJSON(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}
