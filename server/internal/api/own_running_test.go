package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// How many sandboxes of a person run (TON-495): the person reads it, and a captain, who hears it with every new crew in Cloud.
// Other agents and other people don't.
func TestWhoHearsHowManySandboxesRun(t *testing.T) {
	var drv sandbox.Driver
	d := newSharedDisk(t, "https://github.com/acme/widgets.git", func(f *fake.Driver) sandbox.Driver { drv = halfFull{f}; return drv })
	ctx := context.Background()
	d.sql(`UPDATE threads SET target_id = $2 WHERE id = $1`, d.owner.CaptainID, db.CloudTargetID(d.teamWS.ID))
	d.sql(`UPDATE cloud_sandboxes SET owner_user_id = $2 WHERE id = $1`, d.st.Row.ID, d.creator.ID)
	limit := func(most int) {
		t.Helper()
		cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
		cfg.Provider, cfg.ShareCrew, cfg.Person.Running = "e2b", true, most
		svc := sandbox.New(sandbox.Options{Store: d.store, Config: cfg, Scope: d.svc.Scope(), Tokens: d.authn, ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud.example", Nodes: hubSandboxNodes{hub: d.srv.nodeHub},
			Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
				if r.ID != d.st.Row.ServiceID {
					return nil, errors.New("unrelated test service")
				}
				return drv, nil
			}}})
		if err := svc.LoadServices(ctx); err != nil {
			t.Fatal(err)
		}
		d.srv.SetCloud(svc)
	}
	type answer struct {
		ID      string                 `json:"id"`
		Crew    *protocol.CrewSandbox  `json:"crewSandbox"`
		Running *protocol.CloudRunning `json:"ownRunning"`
	}
	ask := func(token, method, path string, body map[string]any, code int) (out answer) {
		t.Helper()
		rec := d.do(token, d.teamWS.ID, method, path, body)
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != code {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
		return out
	}
	captain, crew := d.agentToken(d.owner.CaptainID, nil), d.agentToken(d.owner.ID, nil)
	create := func(token, choice string, more map[string]any) answer {
		t.Helper()
		body := map[string]any{"title": "crew", "captainId": d.owner.CaptainID, "projectId": d.owner.ProjectID, "runOn": "cloud", "sandbox": choice}
		for k, v := range more {
			body[k] = v
		}
		return ask(token, http.MethodPost, "/api/threads", body, http.StatusCreated)
	}
	is := func(what string, got *protocol.CloudRunning, want *protocol.CloudRunning) {
		t.Helper()
		if (got == nil) != (want == nil) || got != nil && *got != *want {
			t.Errorf("%s: %+v, want %+v", what, got, want)
		}
	}

	limit(16)
	one := &protocol.CloudRunning{Running: 1, Allowed: 16} // two threads work in it
	for who, tc := range map[string]struct {
		token string
		want  *protocol.CloudRunning
	}{"the person": {d.creatorTok, one}, "somebody else": {d.viewerTok, &protocol.CloudRunning{Allowed: 16}}, "their captain": {captain, one}, "its crew": {crew, nil}} {
		is(who, ask(tc.token, http.MethodGet, "/api/cloud", nil, http.StatusOK).Running, tc.want)
	}
	is("a new crew", create(captain, "", nil).Running, one)
	is("a new crew that the person starts", create(d.creatorTok, "", nil).Running, one)
	if got := create(crew, "", nil); got.ID == "" || got.Running != nil { // it works, and says nothing about the number (TH-2784, #466)
		t.Errorf("a crew starts another one: %+v, %+v", got.ID, got.Running)
	}
	if got := create(captain, "share", nil); got.Crew == nil || !got.Crew.Shared {
		t.Errorf("share: %+v", got.Crew)
	} else {
		is("one that shares needs no place", got.Running, nil)
	}
	if got := create(captain, "share", nil); got.Crew == nil || got.Crew.Shared {
		t.Errorf("a fourth: %+v", got.Crew)
	} else {
		is("one that can't share", got.Running, one)
	}
	is("a thread without a captain", create(d.creatorTok, "", map[string]any{"captainId": ""}).Running, nil)

	limit(1)
	is("at the limit", create(captain, "", nil).Running, &protocol.CloudRunning{Running: 1, Allowed: 1})
	limit(0)
	is("without a limit", create(captain, "", nil).Running, nil)
	is("without a limit, the person", ask(d.creatorTok, http.MethodGet, "/api/cloud", nil, http.StatusOK).Running, nil)
}
