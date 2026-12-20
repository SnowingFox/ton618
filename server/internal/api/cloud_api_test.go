package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Cloud routes and Continue in cloud (TON-203): PATCH runOn=cloud moves a thread to the
// workspace cloud target with its own branch; viewers of a cloud thread can't run git writes
// in its sandbox; a thread's sandbox reads are scoped; operator routes refuse workspace admins.
func TestCloudContinueInCloudAndAccess(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()

	// Cloud off: runOn=cloud is a calm 503.
	th := f.thread("workspace", false)
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{"runOn": "cloud"}); rec.Code != http.StatusServiceUnavailable || codeOf(rec) != protocol.CloudErrUnavailable {
		t.Fatalf("Cloud off: %d %s", rec.Code, rec.Body)
	}

	// Cloud on: a fake (recorded) service on this database.
	svcID := fmt.Sprintf("svc_api_%d", time.Now().UnixNano())
	drv := fake.New(fake.Options{Record: true})
	t.Cleanup(drv.Close)
	if _, err := f.store.UpsertCloudService(ctx, db.CloudServiceRow{ID: svcID, Name: svcID, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`)}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})
	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	svc := sandbox.New(sandbox.Options{Store: f.store, Config: cfg, Scope: "api-test",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if r.ID != svcID {
				return nil, errors.New("not this test's service")
			}
			return drv, nil
		}},
		ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud.example"})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	f.srv.SetCloud(svc)

	// The viewer can't move someone else's thread; the creator can.
	if rec := f.do(f.viewerTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{"runOn": "cloud"}); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer moved the thread: %d %s", rec.Code, rec.Body)
	}
	rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{"runOn": "cloud"})
	if rec.Code != http.StatusOK {
		t.Fatalf("Continue in cloud: %d %s", rec.Code, rec.Body)
	}
	var moved protocol.Thread
	_ = json.Unmarshal(rec.Body.Bytes(), &moved)
	if moved.RunOn != "cloud" || moved.TargetID != db.CloudTargetID(f.teamWS.ID) || !strings.HasPrefix(moved.Branch, "ton618/") {
		t.Fatalf("moved thread: runOn=%q target=%q branch=%q", moved.RunOn, moved.TargetID, moved.Branch)
	}
	// The cloud target never shows in target lists.
	rec = f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/targets", nil)
	if strings.Contains(rec.Body.String(), db.CloudTargetID(f.teamWS.ID)) {
		t.Fatal("GET /targets lists the cloud target")
	}

	// A sandbox for it (running), then the routes.
	st, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: f.teamWS.ID, OwnerUserID: f.creator.ID, ThreadID: th.ID, Kind: protocol.CloudSandboxKindThread})
	if err == nil {
		// Recorded fake: no agent ever connects, so Ensure may fail at bootstrap; either way a row exists.
		_ = st
	}
	row, err := f.store.GetLiveThreadSandbox(ctx, th.ID)
	if err != nil {
		rows, _, _ := f.store.ListCloudSandboxes(ctx, db.CloudSandboxFilter{WorkspaceID: f.teamWS.ID, ThreadID: th.ID, Limit: 1})
		if len(rows) == 0 {
			t.Fatalf("no sandbox row: %v", err)
		}
		row = rows[0]
	}
	// Owner: full view; viewer of the workspace thread: state only (no cost).
	rec = f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/cloud/sandboxes/"+row.ID, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"canManage":true`) {
		t.Fatalf("owner detail: %d %s", rec.Code, rec.Body)
	}
	rec = f.do(f.viewerTok, f.teamWS.ID, "GET", "/api/cloud/sandboxes/"+row.ID, nil)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"canManage":true`) || strings.Contains(rec.Body.String(), `"events":[{`) {
		t.Fatalf("viewer detail must be state only: %d %s", rec.Code, rec.Body)
	}
	// The viewer can't act on it; another workspace can't see it.
	if rec := f.do(f.viewerTok, f.teamWS.ID, "POST", "/api/cloud/sandboxes/"+row.ID+"/kill", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer killed the sandbox: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.outsideTok, f.otherWS.ID, "GET", "/api/cloud/sandboxes/"+row.ID, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("other workspace saw the sandbox: %d", rec.Code)
	}
	// Git writes in the sandbox through the shared cloud target need write access to the thread.
	path := "/api/targets/" + db.CloudTargetID(f.teamWS.ID) + "/branches?threadId=" + th.ID
	rec = f.do(f.viewerTok, f.teamWS.ID, "DELETE", path, map[string]any{"cwd": "/workspace/x", "branch": "feature", "force": true})
	if codeOf(rec) != "sandbox_not_running" && rec.Code != http.StatusForbidden && rec.Code != http.StatusNotFound {
		t.Fatalf("viewer git write reached the sandbox: %d %s", rec.Code, rec.Body)
	}
	// Operator routes: a workspace admin is not the operator.
	if rec := f.do(f.adminTok, f.teamWS.ID, "GET", "/api/admin/cloud", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("workspace admin reached the operator page: %d %s", rec.Code, rec.Body)
	}
	// GET /api/cloud: enabled, with the service summary and no endpoints or keys.
	rec = f.do(f.viewerTok, f.teamWS.ID, "GET", "/api/cloud", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"enabled":true`) || strings.Contains(rec.Body.String(), "apiKey") {
		t.Fatalf("GET /api/cloud: %d %s", rec.Code, rec.Body)
	}
	// Leaving the cloud ends the sandbox (moved).
	rec = f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{"targetId": "tgt-" + f.teamWS.ID})
	if rec.Code != http.StatusOK {
		t.Fatalf("back to the device: %d %s", rec.Code, rec.Body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		r, _ := f.store.GetCloudSandbox(ctx, row.ID)
		if r.State.Terminal() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("sandbox still %s after leaving the cloud", r.State)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// stubCloudPeer stands in for a draining peer running a live turn on a cloud thread so tests
// verify that both /btw and /context reach the peer on a valid BYOK route and are blocked
// BEFORE reaching it on refused routes (subscriptions, foreign personal keys, deleted routes).
type stubCloudPeer struct {
	threadID     string
	btwCalls     int
	contextCalls int
}

func (p *stubCloudPeer) ActiveTurnID(threadID string) string {
	if threadID == p.threadID {
		return "turn-live"
	}
	return ""
}
func (p *stubCloudPeer) DrainingTurnCount() int { return 1 }
func (p *stubCloudPeer) SteerTurn(context.Context, string, string, []protocol.TurnAttachment) (protocol.SteerReceipt, error) {
	return protocol.SteerReceipt{}, nil
}
func (p *stubCloudPeer) CancelSteer(context.Context, string, string) error { return nil }
func (p *stubCloudPeer) CancelTurn(context.Context, string) error          { return nil }
func (p *stubCloudPeer) DecideApproval(context.Context, string, string, protocol.ApprovalDecision) error {
	return nil
}
func (p *stubCloudPeer) AnswerQuestion(context.Context, string, string, protocol.QuestionAnswers, bool) error {
	return nil
}
func (p *stubCloudPeer) StopTask(context.Context, string, string) error { return nil }
func (p *stubCloudPeer) AskBtw(_ context.Context, threadID, question string, _ []protocol.TurnAttachment) (protocol.BtwAnswer, error) {
	p.btwCalls++
	return protocol.BtwAnswer{ID: "btw-peer", ThreadID: threadID, Question: question, Answer: "peer-ok"}, nil
}
func (p *stubCloudPeer) GetContextUsage(context.Context, string) (*protocol.ThreadContextUsage, error) {
	p.contextCalls++
	return &protocol.ThreadContextUsage{Source: "claude_live", UsedTokens: 1234, MaxTokens: 200000, Percent: 1}, nil
}

// Reject a subscription side question as a route choice (never hitting a live peer/sandbox),
// return only the local context estimate for refused cloud routes, and prove the positive
// BYOK control reaches the live peer when the route is allowed.
func TestCloudSubscriptionSideQuestion(t *testing.T) {
	f := newSharingFixture(t)
	f.srv.coordinator.SetTurnTokenIssuer(f.authn)

	sharedBYOK, err := f.store.CreateProviderConfig(f.ctx, protocol.ProviderConfig{
		WorkspaceID: f.teamWS.ID, Name: "Shared BYOK", Kind: "openai", BaseURL: "https://llm.example/v1",
		APIKey: "sk-shared", RouteKind: protocol.RouteKindBYOK, Scope: "workspace", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	personalBYOK, err := f.store.CreateProviderConfig(f.ctx, protocol.ProviderConfig{
		WorkspaceID: f.teamWS.ID, OwnerUserID: f.creator.ID, Name: "Creator Key", Kind: "openai", BaseURL: "https://llm.example/v1",
		APIKey: "sk-personal", RouteKind: protocol.RouteKindBYOK, Scope: "personal", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	target, err := f.store.EnsureCloudTarget(f.ctx, f.teamWS.ID)
	if err != nil {
		t.Fatal(err)
	}
	th := f.thread("workspace", false)
	th.TargetID, th.RouteID, th.HarnessSessionID = target.ID, sharedBYOK.ID, "sess-cloud-1"
	if _, err := f.store.UpdateThread(f.ctx, th); err != nil {
		t.Fatal(err)
	}
	peer := &stubCloudPeer{threadID: th.ID}
	f.srv.coordinator.SetPeerProxy(peer)
	btwPath := "/api/threads/" + th.ID + "/btw"
	ctxPath := "/api/threads/" + th.ID + "/context"

	// Positive BYOK control: both /btw and /context reach the active peer.
	if rec := f.do(f.creatorTok, f.teamWS.ID, "POST", btwPath, map[string]string{"question": "hello"}); rec.Code != http.StatusOK || peer.btwCalls != 1 {
		t.Fatalf("BYOK /btw control: %d calls=%d body=%s", rec.Code, peer.btwCalls, rec.Body.String())
	}
	if rec := f.do(f.creatorTok, f.teamWS.ID, "GET", ctxPath, nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"source":"claude_live"`) || peer.contextCalls != 1 {
		t.Fatalf("BYOK /context control: %d calls=%d body=%s", rec.Code, peer.contextCalls, rec.Body.String())
	}

	// Switch to subscription:claude -> both /btw and /context stop before the peer.
	th.RouteID = "subscription:claude"
	if _, err := f.store.UpdateThread(f.ctx, th); err != nil {
		t.Fatal(err)
	}
	f.srv.InvalidateThreadContextCache(th.ID)
	for _, tok := range []string{f.creatorTok, f.editorTok} {
		rec := f.do(tok, f.teamWS.ID, "POST", btwPath, map[string]string{"question": "hello"})
		if rec.Code != http.StatusBadRequest || codeOf(rec) != "cloud_subscription" {
			t.Fatalf("side question: %d %s", rec.Code, codeOf(rec))
		}
	}
	if rec := f.do(f.viewerTok, f.teamWS.ID, "POST", btwPath, map[string]string{"question": "hello"}); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer: %d", rec.Code)
	}
	if rec := f.do(f.creatorTok, f.teamWS.ID, "GET", ctxPath, nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"source":"estimate"`) {
		t.Fatalf("subscription /context: %d %s", rec.Code, rec.Body.String())
	}
	if peer.btwCalls != 1 || peer.contextCalls != 1 {
		t.Fatalf("subscription route reached live peer: btw=%d ctx=%d", peer.btwCalls, peer.contextCalls)
	}

	// Deleted/unknown BYOK provider ID -> cloud_no_route (NOT cloud_subscription), and /context stays estimate.
	th.RouteID, th.ModelKey = "prov_deleted_123", "deepseek-flash"
	if _, err := f.store.UpdateThread(f.ctx, th); err != nil {
		t.Fatal(err)
	}
	f.srv.InvalidateThreadContextCache(th.ID)
	if rec := f.do(f.creatorTok, f.teamWS.ID, "POST", btwPath, map[string]string{"question": "hello"}); rec.Code != http.StatusBadRequest || codeOf(rec) != "cloud_no_route" {
		t.Fatalf("deleted BYOK /btw: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(f.creatorTok, f.teamWS.ID, "GET", ctxPath, nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"source":"estimate"`) {
		t.Fatalf("deleted BYOK /context: %d %s", rec.Code, rec.Body.String())
	}

	// Empty routeId with no model -> 400 cloud_no_route.
	th.RouteID, th.ModelKey = "", ""
	if _, err := f.store.UpdateThread(f.ctx, th); err != nil {
		t.Fatal(err)
	}
	if rec := f.do(f.creatorTok, f.teamWS.ID, "POST", btwPath, map[string]string{"question": "hello"}); rec.Code != http.StatusBadRequest || codeOf(rec) != "cloud_no_route" {
		t.Fatalf("no-route /btw: %d %s", rec.Code, codeOf(rec))
	}

	// Personal BYOK of creator -> creator populates the live context cache, yet editor immediately
	// gets estimate (no cross-user cache leak) and 400 personal_route_not_yours on /btw.
	th.RouteID, th.ModelKey = personalBYOK.ID, "deepseek-flash"
	if _, err := f.store.UpdateThread(f.ctx, th); err != nil {
		t.Fatal(err)
	}
	f.srv.InvalidateThreadContextCache(th.ID)
	if rec := f.do(f.creatorTok, f.teamWS.ID, "GET", ctxPath, nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"source":"claude_live"`) || peer.contextCalls != 2 {
		t.Fatalf("creator personal BYOK /context: %d calls=%d body=%s", rec.Code, peer.contextCalls, rec.Body.String())
	}
	if rec := f.do(f.editorTok, f.teamWS.ID, "POST", btwPath, map[string]string{"question": "hello"}); rec.Code != http.StatusBadRequest || codeOf(rec) != turn.ErrorCodePersonalRouteNotYours {
		t.Fatalf("foreign personal /btw: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(f.editorTok, f.teamWS.ID, "GET", ctxPath, nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"source":"estimate"`) {
		t.Fatalf("foreign personal /context: %d %s", rec.Code, rec.Body.String())
	}
	// Switching via PATCH invalidates the context cache immediately so the creator sees estimate.
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{"routeId": "subscription:claude", "modelKey": "claude-opus-5-5"}); rec.Code != http.StatusOK {
		t.Fatalf("PATCH to subscription: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(f.creatorTok, f.teamWS.ID, "GET", ctxPath, nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"source":"estimate"`) {
		t.Fatalf("post-PATCH subscription /context: %d %s", rec.Code, rec.Body.String())
	}
	if peer.btwCalls != 1 || peer.contextCalls != 2 {
		t.Fatalf("refused routes reached live peer: btw=%d ctx=%d", peer.btwCalls, peer.contextCalls)
	}
}

// TON-301: GET /api/admin/cloud/sandboxes?workspaceId=<targetWS> filters by workspace for a
// server operator who is NOT a member of <targetWS> when X-Workspace-ID is omitted (both
// human session and pinned admin API key). Sending a foreign X-Workspace-ID header still fails
// closed with 404/403.
func TestAdminCloudSandboxesWorkspaceIdQueryForNonMemberOperator(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()

	// Designate f.outsider (owner of f.otherWS, NOT a member of f.teamWS) as server operator.
	f.srv.cfg.OfficialGateway.OwnerUserID = f.outsider.ID

	svcID := fmt.Sprintf("svc_op_%d", time.Now().UnixNano())
	drv := fake.New(fake.Options{Record: true})
	t.Cleanup(drv.Close)
	if _, err := f.store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: svcID, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`),
	}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})
	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	svc := sandbox.New(sandbox.Options{
		Store: f.store, Config: cfg, Scope: "op-ws-query-test",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if r.ID != svcID {
				return nil, errors.New("not this test's service")
			}
			return drv, nil
		}},
		ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud.example",
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	f.srv.SetCloud(svc)

	// Seed one sandbox in teamWS and one in otherWS.
	now := time.Now().UTC()
	teamSB, err := f.store.CreateCloudSandbox(ctx, db.CloudSandboxRow{
		ID: "sbx_team_" + randomHex(4), RequestID: sandbox.NewRequestID(),
		WorkspaceID: f.teamWS.ID, ServiceID: svcID, Provider: "fake", Kind: string(protocol.CloudSandboxKindThread),
		OwnerUserID: f.creator.ID, State: protocol.CloudSandboxRunning, RequestedAt: now, StartedAt: &now,
	}, db.CloudEventRow{Type: protocol.CloudEventCreated, ToState: string(protocol.CloudSandboxRunning), ActorKind: protocol.CloudActorSystem})
	if err != nil {
		t.Fatal(err)
	}
	otherSB, err := f.store.CreateCloudSandbox(ctx, db.CloudSandboxRow{
		ID: "sbx_other_" + randomHex(4), RequestID: sandbox.NewRequestID(),
		WorkspaceID: f.otherWS.ID, ServiceID: svcID, Provider: "fake", Kind: string(protocol.CloudSandboxKindThread),
		OwnerUserID: f.outsider.ID, State: protocol.CloudSandboxRunning, RequestedAt: now, StartedAt: &now,
	}, db.CloudEventRow{Type: protocol.CloudEventCreated, ToState: string(protocol.CloudSandboxRunning), ActorKind: protocol.CloudActorSystem})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Operator session calling GET /api/admin/cloud/sandboxes?workspaceId=<teamWS> WITHOUT X-Workspace-ID.
	rec := f.do(f.outsideTok, "", "GET", "/api/admin/cloud/sandboxes?workspaceId="+f.teamWS.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("operator session ?workspaceId=teamWS without X-Workspace-ID: %d %s", rec.Code, rec.Body)
	}
	var page protocol.CloudSandboxPage
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode page: %v", err)
	}
	if len(page.Sandboxes) != 1 || page.Sandboxes[0].ID != teamSB.ID {
		t.Fatalf("expected only team sandbox %s, got %+v", teamSB.ID, page.Sandboxes)
	}

	// 2. Operator admin API key pinned to f.otherWS calling GET /api/admin/cloud/sandboxes?workspaceId=<teamWS>.
	opKey, err := f.authn.CreateAPIKey(ctx, auth.Principal{
		Kind: auth.PrincipalUser, WorkspaceID: f.otherWS.ID, UserID: f.outsider.ID,
		Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll},
	}, auth.CreateAPIKeyInput{Name: "op-admin", Scopes: []auth.Scope{auth.ScopeAdmin}})
	if err != nil {
		t.Fatal(err)
	}
	rec = f.do(opKey.Secret, "", "GET", "/api/admin/cloud/sandboxes?workspaceId="+f.teamWS.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("operator admin API key ?workspaceId=teamWS: %d %s", rec.Code, rec.Body)
	}
	page = protocol.CloudSandboxPage{}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode api-key page: %v", err)
	}
	if len(page.Sandboxes) != 1 || page.Sandboxes[0].ID != teamSB.ID {
		t.Fatalf("api-key expected only team sandbox %s, got %+v", teamSB.ID, page.Sandboxes)
	}

	// 3. Explicit foreign X-Workspace-ID header still fails closed (404 for session, 403 for pinned API key).
	if rec := f.do(f.outsideTok, f.teamWS.ID, "GET", "/api/admin/cloud/sandboxes", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("foreign X-Workspace-ID session must 404: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(opKey.Secret, f.teamWS.ID, "GET", "/api/admin/cloud/sandboxes", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("foreign X-Workspace-ID pinned API key must 403: %d %s", rec.Code, rec.Body)
	}

	// 4. Querying with otherWS returns only otherSB.
	rec = f.do(f.outsideTok, "", "GET", "/api/admin/cloud/sandboxes?workspaceId="+f.otherWS.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("operator ?workspaceId=otherWS: %d %s", rec.Code, rec.Body)
	}
	page = protocol.CloudSandboxPage{}
	_ = json.Unmarshal(rec.Body.Bytes(), &page)
	if len(page.Sandboxes) != 1 || page.Sandboxes[0].ID != otherSB.ID {
		t.Fatalf("expected only other sandbox %s, got %+v", otherSB.ID, page.Sandboxes)
	}

	// 5. Non-operator workspace admin is still refused 403.
	if rec := f.do(f.adminTok, "", "GET", "/api/admin/cloud/sandboxes?workspaceId="+f.otherWS.ID, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("non-operator admin must get 403, got %d %s", rec.Code, rec.Body)
	}
}
