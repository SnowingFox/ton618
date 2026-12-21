package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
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
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// fakeNodeAuth records node token issue/revoke calls (W4 implements the real one).
type fakeNodeAuth struct {
	auth.NoopAuthenticator
	mu      sync.Mutex
	issued  []string // node ids
	revoked []string
	n       int
}

func (f *fakeNodeAuth) IssueNodeToken(_ context.Context, _, nodeID, kind, _ string, _ int64, _ time.Duration) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	f.issued = append(f.issued, nodeID)
	return fmt.Sprintf("%s%s-%s-%d", auth.NodeTokenPrefix, kind, nodeID, f.n), nil
}

func (f *fakeNodeAuth) RevokeNodeTokens(_ context.Context, nodeID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revoked = append(f.revoked, nodeID)
	return nil
}

type recordingSink struct {
	telemetry.NoopSink
	mu      sync.Mutex
	metrics []telemetry.MetricSample
	events  []telemetry.Event
	audits  []telemetry.AuditEntry
}

func (s *recordingSink) Metric(m telemetry.MetricSample) {
	s.mu.Lock()
	s.metrics = append(s.metrics, m)
	s.mu.Unlock()
}
func (s *recordingSink) Event(e telemetry.Event) {
	s.mu.Lock()
	s.events = append(s.events, e)
	s.mu.Unlock()
}
func (s *recordingSink) Audit(a telemetry.AuditEntry) {
	s.mu.Lock()
	s.audits = append(s.audits, a)
	s.mu.Unlock()
}

func doJSON(t *testing.T, h http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.RemoteAddr = "192.0.2.10:5555"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeBody[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	return out
}

type startResp struct {
	PairingID  string `json:"pairingId"`
	Code       string `json:"code"`
	PollSecret string `json:"pollSecret"`
	ExpiresAt  string `json:"expiresAt"`
	ApproveURL string `json:"approveUrl"`
}

type pollResp struct {
	Status string `json:"status"`
	NodeID string `json:"nodeId"`
	Token  string `json:"token"`
}

func newDevicesTestServer(t *testing.T) (*Server, http.Handler, *fakeNodeAuth, *recordingSink, *db.DB) {
	t.Helper()
	store := openAPITestDB(t)
	fa := &fakeNodeAuth{NoopAuthenticator: auth.NoopAuthenticator{WorkspaceID: db.DefaultWorkspaceID, UserID: db.DefaultUserID}}
	sink := &recordingSink{}
	srv := NewServer(Dependencies{
		Config:    config.Config{PublicURL: "https://ton.example"},
		DB:        store,
		NodeHub:   node.NewNodeHub(db.DefaultWorkspaceID, nil),
		Auth:      fa,
		Telemetry: sink,
	})
	return srv, srv.Router(), fa, sink, store
}

func cleanupPairing(t *testing.T, store *db.DB, pairingID, nodeID string) {
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = store.Pool().Exec(ctx, `DELETE FROM device_pairings WHERE id = $1`, pairingID)
		if nodeID != "" {
			_, _ = store.Pool().Exec(ctx, `DELETE FROM nodes WHERE id = $1`, nodeID)
		}
	})
}

func TestDevicePairingApproveFlow(t *testing.T) {
	_, h, fa, sink, store := newDevicesTestServer(t)

	rec := doJSON(t, h, http.MethodPost, "/api/devices/pair/start", map[string]string{
		"hostname": "vps-1", "os": "linux", "arch": "amd64", "name": "Build box",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("pair/start: %d %s", rec.Code, rec.Body.String())
	}
	started := decodeBody[startResp](t, rec)
	cleanupPairing(t, store, started.PairingID, "")
	if len(started.Code) != 9 || started.Code[4] != '-' || strings.ContainsAny(started.Code, "IO01L") {
		t.Fatalf("code %q is not ABCD-2345 from the unambiguous alphabet", started.Code)
	}
	if started.ApproveURL != "https://ton.example/devices?pair="+started.Code || started.PollSecret == "" {
		t.Fatalf("start response = %+v", started)
	}
	if exp, err := time.Parse(time.RFC3339, started.ExpiresAt); err != nil || time.Until(exp) < 4*time.Minute || time.Until(exp) > 6*time.Minute {
		t.Fatalf("expiresAt = %s (%v)", started.ExpiresAt, err)
	}
	row, _ := store.GetDevicePairing(context.Background(), started.PairingID)
	if row.PollSecretHash == started.PollSecret || len(row.PollSecretHash) != 64 {
		t.Fatalf("poll secret must be stored hashed, got %q", row.PollSecretHash)
	}

	// Pending: polls say so; a wrong secret looks like an unknown pairing.
	poll := map[string]string{"pairingId": started.PairingID, "pollSecret": started.PollSecret}
	if p := decodeBody[pollResp](t, doJSON(t, h, http.MethodPost, "/api/devices/pair/poll", poll)); p.Status != "pending" || p.Token != "" {
		t.Fatalf("poll before approval = %+v", p)
	}
	if rec := doJSON(t, h, http.MethodPost, "/api/devices/pair/poll", map[string]string{"pairingId": started.PairingID, "pollSecret": "nope"}); rec.Code != http.StatusNotFound {
		t.Fatalf("wrong poll secret: %d", rec.Code)
	}

	// Listed as pending.
	rawPending := doJSON(t, h, http.MethodGet, "/api/devices/pairings", nil).Body.String()
	if strings.Contains(rawPending, "+08:00") || !strings.Contains(rawPending, `Z"`) {
		t.Fatalf("pairing timestamps must be UTC: %s", rawPending)
	}
	var pending []db.DevicePairing
	_ = json.Unmarshal([]byte(rawPending), &pending)
	found := false
	for _, p := range pending {
		found = found || p.ID == started.PairingID
	}
	if !found {
		t.Fatalf("pairing missing from pending list: %+v", pending)
	}

	// Approve by code (lowercase, no dash) → a device node.
	rec = doJSON(t, h, http.MethodPost, "/api/devices/pairings/"+strings.ToLower(strings.ReplaceAll(started.Code, "-", ""))+"/approve", map[string]string{"name": "Pool A"})
	if rec.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body.String())
	}
	approved := decodeBody[struct {
		Pairing db.DevicePairing `json:"pairing"`
		Device  pairedDevice     `json:"device"`
	}](t, rec)
	nodeID := approved.Pairing.NodeID
	cleanupPairing(t, store, started.PairingID, nodeID)
	if !strings.HasPrefix(nodeID, "device-") || len(nodeID) != len("device-")+32 { // 128-bit ids (TON-114)
		t.Fatalf("node id = %q", nodeID)
	}
	if approved.Device.Name != "Pool A" || approved.Device.Kind != "device" || approved.Device.Online {
		t.Fatalf("device = %+v", approved.Device)
	}
	// Pool hosts are retired (TON-207): a new one is refused with the reason.
	if rec := doJSON(t, h, http.MethodPost, "/api/devices/pair/start", map[string]string{"hostname": "vps-2", "kind": "pool"}); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "retired") {
		t.Fatalf("pool pairing must be refused: %d %s", rec.Code, rec.Body.String())
	}
	if len(fa.issued) != 1 || fa.issued[0] != nodeID {
		t.Fatalf("issued tokens for %v", fa.issued)
	}

	// A second approve conflicts.
	if rec := doJSON(t, h, http.MethodPost, "/api/devices/pairings/"+started.PairingID+"/approve", nil); rec.Code != http.StatusConflict {
		t.Fatalf("second approve: %d %s", rec.Code, rec.Body.String())
	}

	// First poll after approval hands out the token exactly once.
	first := decodeBody[pollResp](t, doJSON(t, h, http.MethodPost, "/api/devices/pair/poll", poll))
	if first.Status != "approved" || first.NodeID != nodeID || !strings.HasPrefix(first.Token, auth.NodeTokenPrefix+"device-"+nodeID) {
		t.Fatalf("first poll = %+v", first)
	}
	second := decodeBody[pollResp](t, doJSON(t, h, http.MethodPost, "/api/devices/pair/poll", poll))
	if second.Status != "claimed" || second.Token != "" || second.NodeID != nodeID {
		t.Fatalf("second poll = %+v", second)
	}

	// The device is listed; patch and revoke it.
	devices := decodeBody[[]pairedDevice](t, doJSON(t, h, http.MethodGet, "/api/devices", nil))
	listed := false
	for _, d := range devices {
		listed = listed || d.NodeID == nodeID
	}
	if !listed {
		t.Fatalf("device missing from list: %+v", devices)
	}
	if rec := doJSON(t, h, http.MethodPatch, "/api/devices/"+nodeID, map[string]any{"access": "shared", "sharingVersion": 1}); rec.Code != http.StatusOK {
		t.Fatalf("share the device: %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPatch, "/api/devices/"+nodeID, map[string]string{"name": "Pool B"})
	if rec.Code != http.StatusOK || decodeBody[pairedDevice](t, rec).Name != "Pool B" {
		t.Fatalf("patch: %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodDelete, "/api/devices/"+nodeID, nil)
	if rec.Code != http.StatusOK || decodeBody[pairedDevice](t, rec).RevokedAt == "" {
		t.Fatalf("revoke: %d %s", rec.Code, rec.Body.String())
	}
	if len(fa.revoked) != 1 || fa.revoked[0] != nodeID {
		t.Fatalf("revoked tokens for %v", fa.revoked)
	}
	for _, d := range decodeBody[[]pairedDevice](t, doJSON(t, h, http.MethodGet, "/api/devices", nil)) {
		if d.NodeID == nodeID {
			t.Fatalf("revoked device still listed: %+v", d)
		}
	}
	actions := map[string]bool{}
	for _, a := range sink.audits {
		actions[a.Action] = true
	}
	if !actions["node.pair"] || !actions["node.revoke"] {
		t.Fatalf("audit actions = %v", actions)
	}
}

func TestDevicePairingRejectAndExpiry(t *testing.T) {
	srv, h, _, _, store := newDevicesTestServer(t)

	// Reject.
	started := decodeBody[startResp](t, doJSON(t, h, http.MethodPost, "/api/devices/pair/start", map[string]string{"hostname": "laptop"}))
	cleanupPairing(t, store, started.PairingID, "")
	rec := doJSON(t, h, http.MethodPost, "/api/devices/pairings/"+started.PairingID+"/reject", nil)
	if rec.Code != http.StatusOK || decodeBody[db.DevicePairing](t, rec).Status != "rejected" {
		t.Fatalf("reject: %d %s", rec.Code, rec.Body.String())
	}
	poll := map[string]string{"pairingId": started.PairingID, "pollSecret": started.PollSecret}
	if p := decodeBody[pollResp](t, doJSON(t, h, http.MethodPost, "/api/devices/pair/poll", poll)); p.Status != "rejected" || p.Token != "" {
		t.Fatalf("poll after reject = %+v", p)
	}
	if rec := doJSON(t, h, http.MethodPost, "/api/devices/pairings/"+started.PairingID+"/approve", nil); rec.Code != http.StatusConflict {
		t.Fatalf("approve after reject: %d", rec.Code)
	}

	// Expiry: push expires_at into the past.
	started = decodeBody[startResp](t, doJSON(t, h, http.MethodPost, "/api/devices/pair/start", map[string]string{"hostname": "laptop", "kind": "device"}))
	cleanupPairing(t, store, started.PairingID, "")
	if _, err := store.Pool().Exec(context.Background(), `UPDATE device_pairings SET expires_at = NOW() - INTERVAL '1 minute' WHERE id = $1`, started.PairingID); err != nil {
		t.Fatal(err)
	}
	if rec := doJSON(t, h, http.MethodPost, "/api/devices/pairings/"+started.Code+"/approve", nil); rec.Code != http.StatusConflict {
		t.Fatalf("approve after expiry: %d %s", rec.Code, rec.Body.String())
	}
	poll = map[string]string{"pairingId": started.PairingID, "pollSecret": started.PollSecret}
	if p := decodeBody[pollResp](t, doJSON(t, h, http.MethodPost, "/api/devices/pair/poll", poll)); p.Status != "expired" {
		t.Fatalf("poll after expiry = %+v", p)
	}
	for _, p := range decodeBody[[]db.DevicePairing](t, doJSON(t, h, http.MethodGet, "/api/devices/pairings", nil)) {
		if p.ID == started.PairingID {
			t.Fatalf("expired pairing still pending: %+v", p)
		}
	}

	// Bad kind and the per-IP rate limit.
	if rec := doJSON(t, h, http.MethodPost, "/api/devices/pair/start", map[string]string{"kind": "machine"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad kind: %d", rec.Code)
	}
	srv.pairing = newPairingState()
	for i := 0; i < pairStartPerMinute; i++ {
		if !srv.pairing.allowStart("198.51.100.1") {
			t.Fatalf("start %d refused early", i)
		}
	}
	if srv.pairing.allowStart("198.51.100.1") {
		t.Fatal("rate limit not enforced")
	}
	if !srv.pairing.allowStart("198.51.100.2") {
		t.Fatal("rate limit must be per IP")
	}
}

func TestPairingTokenSurvivesRestartByReissue(t *testing.T) {
	srv, h, fa, _, store := newDevicesTestServer(t)
	started := decodeBody[startResp](t, doJSON(t, h, http.MethodPost, "/api/devices/pair/start", map[string]string{"hostname": "desk"}))
	cleanupPairing(t, store, started.PairingID, "")
	rec := doJSON(t, h, http.MethodPost, "/api/devices/pairings/"+started.PairingID+"/approve", map[string]string{"access": "shared"})
	if rec.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body.String())
	}
	nodeID := decodeBody[struct {
		Pairing db.DevicePairing `json:"pairing"`
	}](t, rec).Pairing.NodeID
	cleanupPairing(t, store, started.PairingID, nodeID)

	srv.pairing = newPairingState() // the in-memory token is gone (server restarted)
	p := decodeBody[pollResp](t, doJSON(t, h, http.MethodPost, "/api/devices/pair/poll", map[string]string{"pairingId": started.PairingID, "pollSecret": started.PollSecret}))
	if p.Status != "approved" || p.Token == "" || p.NodeID != nodeID {
		t.Fatalf("poll after restart = %+v", p)
	}
	if len(fa.issued) != 2 || len(fa.revoked) != 1 || fa.revoked[0] != nodeID {
		t.Fatalf("expected revoke + reissue, issued=%v revoked=%v", fa.issued, fa.revoked)
	}
}

func TestPairingCodeFormat(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		code, err := newPairingCode()
		if err != nil {
			t.Fatal(err)
		}
		if len(code) != 9 || code[4] != '-' {
			t.Fatalf("code %q", code)
		}
		for j, c := range code {
			switch {
			case j == 4:
			case j < 4 && !strings.ContainsRune(pairingCodeLetters, c):
				t.Fatalf("code %q has ambiguous letter %q", code, c)
			case j > 4 && !strings.ContainsRune(pairingCodeDigits, c):
				t.Fatalf("code %q has ambiguous digit %q", code, c)
			}
		}
		seen[code] = true
	}
	if len(seen) < 190 {
		t.Fatalf("codes are not random enough: %d unique of 200", len(seen))
	}
	if id, _ := newDeviceNodeID("device"); !strings.HasPrefix(id, "device-") || len(id) != len("device-")+32 {
		t.Fatalf("device node id %q", id)
	}
}

func TestDevicesRequireUser(t *testing.T) {
	store := openAPITestDB(t)
	srv := NewServer(Dependencies{DB: store, Auth: nodeOnlyAuth{}})
	h := srv.Router()
	if rec := doJSON(t, h, http.MethodGet, "/api/devices", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("node principal listing devices: %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodPost, "/api/devices/pairings/x/approve", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("node principal approving: %d", rec.Code)
	}
}

type nodeOnlyAuth struct{ auth.NoopAuthenticator }

func (nodeOnlyAuth) Resolve(*http.Request) (auth.Principal, error) {
	return auth.Principal{Kind: auth.PrincipalNode, NodeID: "machine-x"}, nil
}

func TestHandleNodeFrameDispatch(t *testing.T) {
	sink := &recordingSink{}
	broker := &fakeBroker{}
	srv := NewServer(Dependencies{Telemetry: sink, Grants: broker})
	id := node.NodeIdentity{NodeID: "machine-m1", WorkspaceID: "ws1", Kind: "machine", MachineID: "m1", Generation: 4}

	frame := func(typ string, payload any) node.Frame {
		raw, _ := json.Marshal(payload)
		return node.Frame{ID: "f1", Type: typ, Payload: raw}
	}

	// node.metrics → telemetry sink + LatestMetrics.
	ts := "2026-12-11T01:02:03Z"
	if _, err := srv.HandleNodeFrame(id, frame(node.FrameNodeMetrics, node.MetricsPayload{TS: ts, CPUPercent: 42.5, MemUsedBytes: 100, MemLimitBytes: 512 << 20, Processes: 7, OOMKills: 1})); err != nil {
		t.Fatalf("metrics: %v", err)
	}
	if len(sink.metrics) != 1 || sink.metrics[0].MachineID != "m1" || sink.metrics[0].NodeID != "machine-m1" || sink.metrics[0].CPUPercent != 42.5 || sink.metrics[0].Time.Format(time.RFC3339) != ts {
		t.Fatalf("metric sample = %+v", sink.metrics)
	}
	if m, ok := srv.LatestMetrics("m1"); !ok || m.Processes != 7 || m.OOMKills != 1 {
		t.Fatalf("LatestMetrics = %+v %v", m, ok)
	}
	if _, ok := srv.LatestMetrics("other"); ok {
		t.Fatal("LatestMetrics for unknown machine")
	}
	if _, ok := srv.LatestNodeMetrics("machine-m1"); !ok {
		t.Fatal("LatestNodeMetrics missing")
	}

	// node.event → telemetry event.
	if _, err := srv.HandleNodeFrame(id, frame(node.FrameNodeEvent, node.NodeEventPayload{Type: "boot.ready", Data: map[string]any{"version": "v1"}})); err != nil {
		t.Fatalf("event: %v", err)
	}
	if len(sink.events) != 1 || sink.events[0].Type != "daemon.boot.ready" || sink.events[0].MachineID != "m1" || sink.events[0].WorkspaceID != "ws1" ||
		sink.events[0].Data["version"] != "v1" || sink.events[0].Data["generation"] != int64(4) {
		t.Fatalf("event = %+v", sink.events)
	}
	if _, err := srv.HandleNodeFrame(id, frame(node.FrameNodeEvent, node.NodeEventPayload{})); err == nil {
		t.Fatal("event without type accepted")
	}

	// node.credential → grants broker with the repo resource and principals.
	reply, err := srv.HandleNodeFrame(id, frame(node.FrameCredential, node.CredentialRequestPayload{
		Protocol: "https", Host: "github.com", Path: "acme/widgets.git", Purpose: "git-credential", ThreadID: "t1", Action: "write",
	}))
	if err != nil {
		t.Fatalf("credential: %v", err)
	}
	res, ok := reply.(node.CredentialResultPayload)
	if !ok || res.Username != "x-access-token" || res.Password != "ghs_fake" || res.ExpiresAt == "" {
		t.Fatalf("credential reply = %#v", reply)
	}
	req := broker.last
	if req.Connector != "github" || req.Resource != "repo:acme/widgets" || req.Action != "write" || req.WorkspaceID != "ws1" || req.Purpose != "git-credential" {
		t.Fatalf("broker request = %+v", req)
	}
	// "t1" is not a thread the server knows runs on m1, so it is dropped (TON-123): the daemon
	// can't name another thread to act for it.
	if len(req.Principals) != 2 || req.Principals[0] != (grantsPrincipal("machine", "m1")) || req.Principals[1] != grantsPrincipal("workspace", "ws1") {
		t.Fatalf("principals = %+v", req.Principals)
	}

	// Refusals: other hosts, missing repo path, broker denial.
	if _, err := srv.HandleNodeFrame(id, frame(node.FrameCredential, node.CredentialRequestPayload{Protocol: "https", Host: "gitlab.com", Path: "a/b"})); err == nil {
		t.Fatal("non-github host accepted")
	}
	if _, err := srv.HandleNodeFrame(id, frame(node.FrameCredential, node.CredentialRequestPayload{Protocol: "https", Host: "github.com"})); err == nil {
		t.Fatal("missing repo path accepted")
	}
	if _, err := srv.HandleNodeFrame(id, frame(node.FrameCredential, node.CredentialRequestPayload{Protocol: "https", Host: "github.com", Path: "a/b", Action: ""})); err == nil {
		t.Fatal("empty action accepted")
	}
	denying := NewServer(Dependencies{})
	if _, err := denying.HandleNodeFrame(id, frame(node.FrameCredential, node.CredentialRequestPayload{Protocol: "https", Host: "github.com", Path: "a/b", Action: "read"})); err == nil || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("NoopBroker must deny, got %v", err)
	}
	if _, err := srv.HandleNodeFrame(id, node.Frame{Type: "node.unknown"}); err == nil {
		t.Fatal("unknown frame accepted")
	}
}

func TestNodeFramesOverWebSocket(t *testing.T) {
	sink := &recordingSink{}
	hub := node.NewNodeHub("default", func(protocol.NodeInfo) {})
	srv := NewServer(Dependencies{NodeHub: hub, Telemetry: sink, Grants: &fakeBroker{}})
	hub.SetFrameHandler(srv.HandleNodeFrame)
	ts := httptest.NewServer(srv.Router())
	defer ts.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client := node.NewDaemonClient(node.DaemonConfig{
		ServerWSURL: "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/nodes",
		NodeID:      "machine-m7",
		Kind:        "machine",
		MachineID:   "m7",
		Generation:  2,
		Version:     "test",
		Token:       "ton_nt_test",
		Logger:      discardLogger(),
	})
	go func() { _ = client.RunOnce(ctx) }()

	deadline := time.Now().Add(5 * time.Second)
	for {
		if id, ok := hub.Identity("machine-m7"); ok {
			if id.MachineID != "m7" || id.Generation != 2 || id.Kind != "machine" {
				t.Fatalf("identity = %+v", id)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("daemon never registered")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cred, err := client.RequestCredential(ctx, node.CredentialRequestPayload{Protocol: "https", Host: "github.com", Path: "acme/widgets", Action: "read"})
	if err != nil || cred.Password != "ghs_fake" {
		t.Fatalf("credential over ws = %+v, %v", cred, err)
	}
	if _, err := client.RequestCredential(ctx, node.CredentialRequestPayload{Protocol: "https", Host: "example.com", Path: "a/b"}); err == nil {
		t.Fatal("expected refusal for unknown host over ws")
	}
	// boot.ready arrives as a telemetry event.
	for time.Now().Before(deadline) {
		sink.mu.Lock()
		n := len(sink.events)
		sink.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.events) == 0 || sink.events[0].Type != "daemon.boot.ready" || sink.events[0].MachineID != "m7" {
		t.Fatalf("events = %+v", sink.events)
	}
}

type fakeBroker struct {
	grants.NoopBroker
	mu   sync.Mutex
	last grants.Request
}

func (b *fakeBroker) Credential(_ context.Context, req grants.Request) (grants.Credential, error) {
	b.mu.Lock()
	b.last = req
	b.mu.Unlock()
	exp := time.Now().Add(time.Hour)
	return grants.Credential{Secret: "ghs_fake", ExpiresAt: &exp, AccountID: "acct-1"}, nil
}

func grantsPrincipal(typ, id string) grants.PrincipalRef {
	return grants.PrincipalRef{Type: typ, ID: id}
}

func discardLogger() *log.Logger { return log.New(io.Discard, "", 0) }
