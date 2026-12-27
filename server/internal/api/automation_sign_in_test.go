package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// An automation goes back to how it was made, approved and changed, the weakest of these, and so do its runs (TON-528).
func TestAnAutomationKeepsHowItWasMade(t *testing.T) {
	f, svc, sent := newAutomationSecurityFixture(t)
	captain := f.thread("workspace", true)
	session := func(kind string) string {
		tok, _, _, err := f.authn.CreateSessionWithKind(f.ctx, f.teamWS.ID, f.creator.ID, "test", kind)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	key, err := f.authn.CreateAPIKey(f.ctx, auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: f.teamWS.ID, UserID: f.creator.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}}, auth.CreateAPIKeyInput{Name: "k", Scopes: []auth.Scope{auth.ScopeAll}})
	if err != nil {
		t.Fatal(err)
	}
	web, desktop, cli := session("web"), session("desktop"), session("cli")
	agentOf := func(c protocol.Cause) string {
		tok, err := f.authn.IssueTurnTokenForUser(auth.WithCauseOf(f.ctx, c), f.teamWS.ID, f.creator.ID, captain.ID, "tu-"+randomHex(4), "", "", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	do := func(token, method, path string, body any, want int) (a protocol.Automation) {
		t.Helper()
		ws := f.teamWS.ID
		rec := f.do(token, ws, method, "/api/automations"+path, body)
		if rec.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &a)
		return a
	}
	made := func(token string) string {
		t.Helper()
		return do(token, "POST", "", map[string]any{"name": "Sweep " + randomHex(3), "instructions": "look", "captainId": captain.ID, "threadMode": "single",
			"triggers": []map[string]any{{"kind": "schedule", "cron": "0 9 * * *", "timezone": "UTC"}}}, http.StatusCreated).ID
	}
	via := func(what, id string, want protocol.SignIn) {
		t.Helper()
		a, err := f.store.GetAutomation(f.ctx, f.teamWS.ID, id)
		if err != nil || a.CausedVia != want {
			t.Errorf("%s: %q, %v, want %q", what, a.CausedVia, err, want)
		}
	}
	id := made(web)
	via("made in the browser", id, protocol.SignInWeb)
	do(desktop, "PATCH", "/"+id, map[string]any{"instructions": "look closer"}, http.StatusOK)
	via("changed in the desktop app", id, protocol.SignInWeb)
	do(web, "POST", "/"+id+"/run", nil, http.StatusAccepted)
	do(cli, "PATCH", "/"+id, map[string]any{"name": "Do this instead"}, http.StatusOK)
	via("changed from the CLI", id, protocol.SignInCLI)
	do(web, "PATCH", "/"+id, map[string]any{"instructions": "look again"}, http.StatusOK)
	via("changed in the browser again", id, protocol.SignInCLI)
	do(web, "POST", "/"+id+"/run", nil, http.StatusAccepted)
	a, err := f.store.GetAutomation(f.ctx, f.teamWS.ID, id)
	if err != nil {
		t.Fatal(err)
	}
	do(key.Secret, "PATCH", "/"+id, map[string]any{"instructions": "with a key"}, http.StatusOK)
	via("changed with a key", id, protocol.SignInAPIKey)
	do(web, "POST", "/"+id+"/approve", nil, http.StatusOK)
	via("changed with a key, approved in the browser", id, protocol.SignInAPIKey)
	// An older copy of it, stored by somebody who read it before that, doesn't bring the stronger one back.
	if _, err := f.store.UpdateAutomation(f.ctx, a.AutomationRow, a.UpdatedAt, nil); !errors.Is(err, db.ErrConflict) {
		t.Fatalf("stored from an older copy: %v", err)
	}
	via("after an older copy", id, protocol.SignInAPIKey)
	via("made with a key", made(key.Secret), protocol.SignInAPIKey)

	creator := func(v protocol.SignIn, directly bool) protocol.Cause {
		return protocol.Cause{By: f.creator.ID, Via: v, Directly: directly}
	}
	draft := made(agentOf(creator(protocol.SignInWeb, true)))
	do(web, "POST", "/"+draft+"/approve", nil, http.StatusOK)
	via("a captain's, from the browser, approved there", draft, protocol.SignInWeb)
	draft = made(agentOf(creator(protocol.SignInAPIKey, true)))
	do(web, "POST", "/"+draft+"/approve", nil, http.StatusOK)
	via("a captain's, from a key, approved in the browser", draft, protocol.SignInAPIKey)
	draft = made(agentOf(protocol.Cause{}))
	do(web, "POST", "/"+draft+"/approve", nil, http.StatusOK)
	via("a captain's, nobody known, approved in the browser", draft, protocol.SignInUnknown)

	// Its runs: the first after the change in the desktop app, the second after the one from the CLI, then its schedule.
	a, err = f.store.GetAutomation(f.ctx, f.teamWS.ID, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Launch(f.ctx, a, automations.LaunchInput{TriggerKind: "schedule", TriggerID: a.Triggers[0].ID}); err != nil {
		t.Fatal(err)
	}
	want := []protocol.Cause{creator(protocol.SignInWeb, false), creator(protocol.SignInCLI, false), creator(protocol.SignInAPIKey, false)}
	sent.mu.Lock()
	defer sent.mu.Unlock()
	var got []protocol.Cause
	for _, c := range sent.calls {
		if c.input.Source != nil && c.input.Source.AutomationID == id {
			got = append(got, c.input.Cause())
		}
	}
	if len(got) != len(want) {
		t.Fatalf("runs: %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("run %d: %+v, want %+v", i, got[i], want[i])
		}
	}
}
