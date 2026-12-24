package api

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

func TestWorkspaceModelsAcceptEndpointsOnly(t *testing.T) {
	f := newConfigRolesFixture(t)
	body := func(kind, route, scope string) map[string]any {
		return map[string]any{"kind": kind, "routeKind": route, "name": "Edge", "scope": scope,
			"baseUrl": "https://models.example.com/v1", "apiKey": "private-test-key",
			"headers": map[string]string{"X-Team": "private-test-header"}, "models": []string{"edge-large"},
		}
	}
	f.expect(403, f.memberSess, "POST", "/api/providers", body("custom", "byok", "workspace"))
	f.expect(400, f.adminSess, "POST", "/api/providers", map[string]any{"name": "No URL", "scope": "workspace"})
	for _, v := range [][2]string{{"Magpie", "byok"}, {"magpie-gateway", "byok"}, {"custom", "magpie"}, {"openai", "subscription"}, {"subscription:codex", "byok"}, {"claude-code", "byok"}, {"custom", "official"}} {
		f.expect(400, f.adminSess, "POST", "/api/providers", body(v[0], v[1], "workspace"))
	}
	for _, path := range []string{"model-connections/codex/device", "providers/discover", "providers/magpie/refresh", "providers/magpie/reconnect", "providers/codex/reconnect"} {
		f.expect(400, f.adminSess, "POST", "/api/"+path, map[string]string{"scope": "workspace"})
	}
	f.expect(410, f.adminSess, "POST", "/api/model-connections/claude", map[string]string{"scope": "workspace"}) // taken down (TON-481)
	rec := f.expect(201, f.adminSess, "POST", "/api/providers", body("openai", "byok", "workspace"))
	if strings.Contains(rec.Body.String(), "private-test-") {
		t.Fatal("key or header in provider response")
	}
	shared := decodeAs[protocol.ProviderConfig](t, rec)
	for _, patch := range []map[string]any{{"kind": "magpie"}, {"routeKind": "subscription"}, {"baseUrl": ""}} {
		f.expect(400, f.adminSess, "PATCH", "/api/providers/"+shared.ID, patch)
	}
	f.expect(200, f.adminSess, "PATCH", "/api/providers/"+shared.ID, map[string]any{"models": []string{"edge-v2"}})
	personal := decodeAs[protocol.ProviderConfig](t, f.expect(201, f.adminSess, "POST", "/api/providers", body("magpie", "byok", "personal")))
	for _, patch := range []map[string]any{{"scope": "workspace"}, {"scope": "workspace", "kind": "custom"}} {
		f.expect(400, f.adminSess, "PATCH", "/api/providers/"+personal.ID, patch)
	}
	f.expect(404, f.ownerSess, "PATCH", "/api/providers/"+personal.ID, map[string]any{"enabled": false})
	f.expect(404, f.memberSess, "DELETE", "/api/providers/"+personal.ID, nil)
}

func TestPersonalRouteCatalogAndLegacyWorkspaceMagpie(t *testing.T) {
	f := newConfigRolesFixture(t)
	ctx := context.Background()
	add := func(kind, scope, owner, model string) protocol.ProviderConfig {
		p, err := f.store.CreateProviderConfig(ctx, protocol.ProviderConfig{
			WorkspaceID: f.team.ID, OwnerUserID: owner, Scope: scope, Name: "Studio", Kind: kind,
			RouteKind: protocol.RouteKindBYOK, BaseURL: "https://studio.example.com/v1", APIKey: "key-" + model,
			Models: []string{"common", model}, Enabled: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	old := add("magpie", "workspace", "", "legacy-model")
	mine := add("custom", "personal", f.member.ID, "solo-model")
	// Deliberately feed discovery a source with the other person's data.
	f.srv.aggregator = provider.NewAggregator(f.team.ID, nil, serverBYOK{provider.NewBYOKSource(scopeConfigs{old, mine}, f.team.ID)})
	f.expect(200, f.adminSess, "PATCH", "/api/providers/"+old.ID, map[string]any{"name": "Studio"})
	f.expect(200, f.adminSess, "POST", "/api/providers/magpie/disconnect", nil)
	for _, rq := range [][2]string{{"GET", "providers"}, {"GET", "models"}, {"GET", "bootstrap"}, {"POST", "providers/discover"}} {
		for _, token := range []string{f.memberSess, f.adminSess} {
			out := f.expect(200, token, rq[0], "/api/"+rq[1], nil).Body.String()
			if !strings.Contains(out, "legacy-model") || strings.Contains(out, "solo-model") != (token == f.memberSess) ||
				(token == f.adminSess && strings.Contains(out, mine.ID)) || strings.Contains(out, "key-legacy-model") {
				t.Errorf("%s: wrong saved models for owner=%t", rq[1], token == f.memberSess)
			}
		}
	}
	entries := f.srv.getOrDiscoverForCaller(ctx, f.team.ID, f.member.ID, "", "", false).Models
	scopes := map[string]string{}
	for _, m := range entries {
		if m.Key == "common" {
			scopes[m.RouteID] = m.RouteScope
		}
	}
	if scopes[old.ID] != "workspace" || scopes[mine.ID] != "personal" {
		t.Fatalf("duplicate scopes: %v", scopes)
	}
	for _, uid := range []string{f.member.ID, f.admin.ID, ""} {
		oldRoute := f.srv.ResolveModelRouteForUser(ctx, f.team.ID, uid, old.ID, "common")
		if oldRoute.Meta.APIKey != "key-legacy-model" {
			t.Error("shared Magpie no longer usable")
		}
		for _, key := range []string{"common", "uncatalogued"} {
			route := f.srv.ResolveModelRouteForUser(ctx, f.team.ID, uid, mine.ID, key)
			if uid == f.member.ID {
				if route.Meta.APIKey != "key-solo-model" {
					t.Error("owner cannot use own key")
				}
			} else if !route.ForeignPersonal || route.Meta.APIKey != "" {
				t.Error("foreign personal route resolved")
			}
		}
	}
}

type serverBYOK struct{ *provider.BYOKSource }

func (serverBYOK) ServerSide() bool { return true }

type scopeConfigs []protocol.ProviderConfig

func (configs scopeConfigs) ListProviderConfigs(context.Context, string) ([]protocol.ProviderConfig, error) {
	return configs, nil
}

func TestPersonalRouteInSharedCaptainCrewAndUsage(t *testing.T) {
	f := newConfigRolesFixture(t)
	ctx := context.Background()
	saved, err := f.store.CreateProviderConfig(ctx, protocol.ProviderConfig{
		WorkspaceID: f.team.ID, Scope: "personal", OwnerUserID: f.admin.ID, Name: "Private", Kind: "custom",
		RouteKind: protocol.RouteKindBYOK, BaseURL: "https://private.example.com",
		Models: []string{"only-ada"}, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	nodeID := "node-" + randomHex(4)
	if _, err = f.store.UpsertNode(ctx, protocol.NodeInfo{ID: nodeID, WorkspaceID: f.team.ID, Name: "Node", Kind: "daemon", Access: "shared", Status: protocol.NodeStatusOnline}); err != nil {
		t.Fatal(err)
	}
	tgt, err := f.store.CreateTarget(ctx, protocol.ExecutionTarget{
		ID: "tgt-" + randomHex(4), WorkspaceID: f.team.ID, NodeID: nodeID, Name: "Team",
		Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline, DefaultCwd: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	makeThread := func(parent string) protocol.Thread {
		in := protocol.Thread{
			WorkspaceID: f.team.ID, TargetID: tgt.ID, Cwd: tgt.DefaultCwd, Title: "Shared",
			Visibility: "workspace", CreatedByUserID: f.admin.ID, EditorUserIDs: []string{f.member.ID},
			IsCaptain: parent == "", CaptainID: parent, Harness: protocol.HarnessCodex, RouteID: saved.ID,
			ModelKey: "only-ada",
		}
		if parent == "" {
			in.BotConfig = &protocol.BotConfig{CrewModelKey: "only-ada", CrewRouteID: saved.ID}
		}
		th, err := f.store.CreateThread(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = f.store.Pool().Exec(ctx, "DELETE FROM threads WHERE id=$1", th.ID) })
		return th
	}
	captain := makeThread("")
	crew := makeThread(captain.ID)
	_, err = f.srv.createAutomationRunThread(ctx, db.AutomationRecord{AutomationRow: db.AutomationRow{
		TargetKind: string(protocol.AutomationTargetCaptain), WorkspaceID: f.team.ID,
		CaptainID: captain.ID, RunAsUserID: f.member.ID,
	}}, "Scheduled")
	if err == nil || !strings.Contains(err.Error(), "personal key") {
		t.Fatalf("inherited automation route: %v", err)
	}

	for i, pair := range [][2]string{{saved.ID, "only-ada"}, {"team-route", "team-model"}} {
		tr, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
			ThreadID: crew.ID, UserID: f.admin.ID, TurnIndex: i + 1, ModelKey: pair[1], RouteID: pair[0],
			Harness: crew.Harness, Status: protocol.TurnStatusCompleted,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.store.InsertTurnUsage(ctx, protocol.TurnUsage{
			TurnID: tr.ID, ThreadID: crew.ID, Provider: "custom", ModelKey: pair[1], InputTokens: 100,
			TotalTokens: 100,
		}); err != nil {
			t.Fatal(err)
		}
	}
	checkViews := func(t *testing.T) {
		for _, path := range []string{
			"threads", "threads/" + crew.ID, "threads/" + crew.ID + "/history?beforeTurnIndex=10",
			"threads/" + crew.ID + "/activity", "threads/" + crew.ID + "/context", "captains", "bots/" + captain.ID,
			"captains/" + captain.ID + "/crew?usage=true", "fleet/summary",
			"usage?range=all", "usage/summary", "bootstrap",
		} {
			peer := f.expect(200, f.memberSess, "GET", "/api/"+path, nil).Body.String()
			if strings.Contains(peer, "only-ada") || strings.Contains(peer, saved.ID) {
				t.Errorf("%s showed another person's model", path)
			}
			admin := f.expect(200, f.adminSess, "GET", "/api/"+path, nil).Body.String()
			if !strings.Contains(admin, "only-ada") {
				t.Errorf("%s missing own model", path)
			}
			if strings.HasPrefix(path, "usage") && !strings.Contains(peer, "team-model") {
				t.Errorf("%s missing shared usage", path)
			}
		}
	}
	t.Run("enabled", checkViews)
	for _, body := range []map[string]any{{"targetId": tgt.ID, "routeId": saved.ID}, {"targetId": tgt.ID, "botConfig": map[string]any{"crewRouteId": saved.ID}}} {
		f.expect(403, f.memberSess, "POST", "/api/captains", body)
	}
	// A captain or one of its crew acting for Max has his permissions, even
	// though the captain and its default route both belong to Ada.
	for _, actor := range []protocol.Thread{captain, crew} {
		token, err := f.authSvc.IssueTurnTokenForUser(ctx, f.team.ID, f.member.ID, actor.ID, "tu-"+randomHex(4), "", "", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		rec := f.expect(403, token, "POST", "/api/threads", map[string]any{"captainId": captain.ID, "targetId": tgt.ID})
		if !strings.Contains(rec.Body.String(), "personal_route_not_yours") {
			t.Fatalf("wrong reason for denying inherited route: %s", rec.Body)
		}
	}
	f.expect(403, f.memberSess, "POST", "/api/threads", map[string]any{"captainId": captain.ID, "targetId": tgt.ID})

	f.expect(200, f.adminSess, "PATCH", "/api/providers/"+saved.ID, map[string]any{"enabled": false})
	t.Run("disabled", checkViews)
	f.expect(204, f.adminSess, "DELETE", "/api/providers/"+saved.ID, nil)
	t.Run("removed", checkViews)
	if _, err := f.store.GetProviderConfig(ctx, saved.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("deleted connection still present: %v", err)
	}
	if !f.srv.ResolveModelRouteForUser(ctx, f.team.ID, f.member.ID, saved.ID, "only-ada").ForeignPersonal {
		t.Fatal("deleted personal route fell back to a teammate's login")
	}
}

func TestPersonalRouteOnSharedComputer(t *testing.T) {
	f := newConfigRolesFixture(t)
	ctx := context.Background()
	nodeID, _ := newDeviceNodeID("device")
	dev, err := f.store.CreatePairedDevice(ctx, db.PairedDeviceRow{
		NodeID: nodeID, WorkspaceID: f.team.ID, Name: "Shared Mac", Hostname: "mac", OS: "darwin",
		Arch: "arm64", Kind: "device", Access: "shared", OwnerUserID: f.admin.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	tgt, err := f.store.EnsureDeviceTarget(ctx, dev)
	if err != nil {
		t.Fatal(err)
	}
	if !f.srv.nodeVisibleTo(ctx, f.team.ID, f.member.ID, dev.NodeID) {
		t.Fatal("computer is not shared")
	}
	if f.srv.modelNodeVisibleTo(ctx, f.team.ID, f.member.ID, dev.NodeID) {
		t.Fatal("sharing a device also shared discovery of the owner's logins")
	}
	_, err = f.store.UpsertQuota(ctx, protocol.QuotaStatus{
		WorkspaceID: f.team.ID, NodeID: dev.NodeID, TargetID: tgt.ID, Provider: "codex",
		Source: protocol.QuotaSourceCLI, AuthState: protocol.AuthStateSubscription,
		AccountLabel: "ada-private-account",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{"/api/quotas", "/api/bootstrap"} {
		for _, tok := range []string{f.adminSess, f.memberSess} {
			out := f.expect(200, tok, "GET", url, nil).Body.String()
			if strings.Contains(out, "ada-private-account") != (tok == f.adminSess) {
				t.Fatalf("%s wrong account visibility for owner=%t", url, tok == f.adminSess)
			}
		}
	}
}

func TestPersonalRouteProjectAndPreferences(t *testing.T) {
	f := newConfigRolesFixture(t)
	proj := f.project("Research")
	p := decodeAs[protocol.ProviderConfig](t, f.expect(201, f.adminSess, "POST", "/api/providers", map[string]any{
		"name": "Ada", "scope": "personal", "baseUrl": "https://research.example.com", "models": []string{"ada-solo"},
	}))
	defaults := map[string]any{"defaultRouteId": p.ID, "defaultModelKey": "ada-solo"}
	path := "/api/projects/" + proj.ID
	for _, url := range []string{path, "/api/preferences"} {
		f.expect(403, f.ownerSess, "PATCH", url, defaults)
		f.expect(200, f.adminSess, "PATCH", url, defaults)
	}
	for _, url := range []string{"/api/projects", "/api/bootstrap"} {
		out := f.expect(200, f.memberSess, "GET", url, nil).Body.String()
		if !strings.Contains(out, proj.ID) || strings.Contains(out, p.ID) || strings.Contains(out, "ada-solo") {
			t.Errorf("%s must show the project without its private default", url)
		}
	}
}
