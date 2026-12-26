package api

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b/e2btest"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// twoServers is one sandbox behind two servers with one database, as during a change of servers.
func twoServers(t *testing.T, grace time.Duration) (first, second *joinFixture, alive func(pid uint32) bool) {
	t.Helper()
	before := shellDetachGraceNS.Swap(int64(grace))
	t.Cleanup(func() { shellDetachGraceNS.Store(before) })
	sim := e2btest.New(e2btest.Options{APIKey: "test-e2b-key"})
	t.Cleanup(sim.Close)
	f, ts, box := setupShellTestEnv(t, sim.URL)
	row, err := f.store.GetCloudSandbox(f.ctx, box.ID)
	if err != nil {
		t.Fatal(err)
	}
	hub := node.NewNodeHub(f.teamWS.ID, nil)
	other := NewServer(Dependencies{Config: f.srv.cfg, DB: f.store, Auth: f.authn, KV: f.srv.kv, NodeHub: hub,
		Coordinator: turn.NewCoordinator(f.store, hub, harness.NewRegistry(nil), nil, nil), RealtimeHub: realtime.NewHub(f.store)})
	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider, cfg.IdleAction = "e2b", sandbox.IdlePause
	svc := sandbox.New(sandbox.Options{Store: f.store, Config: cfg, Scope: "shell-reg-test", Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
		sandbox.ProviderE2B: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if r.ID != row.ServiceID {
				return nil, fmt.Errorf("not this test's service")
			}
			return e2b.New(e2b.Config{APIKey: r.APIKey, APIURL: sim.URL, SandboxURL: sim.URL, Template: "ton618-agent"})
		},
	}})
	if err := svc.LoadServices(f.ctx); err != nil {
		t.Fatal(err)
	}
	other.SetCloud(svc)
	ts2 := httptest.NewServer(other.Router())
	t.Cleanup(ts2.Close)
	return &joinFixture{f, ts.URL, box}, &joinFixture{f, ts2.URL, box}, func(pid uint32) bool { return sim.PTYAlive(box.ProviderRef, pid) }
}

// Somebody who joined a shell on another server leaves only themselves, also with the X of their tab. It ends once, when
// nobody is in it on any server.
func TestAVisitorOnAnotherServerLeavesOnlyThemselves(t *testing.T) {
	for _, how := range []string{"the connection ends", "the tab is closed"} {
		t.Run(how, func(t *testing.T) {
			const grace = 200 * time.Millisecond
			first, second, alive := twoServers(t, grace)
			mine, opened := first.shell(first.creatorTok, 0)
			theirs := second.join(second.editorTok, opened.PID)
			if how == "the tab is closed" {
				if err := theirs.WriteJSON(shellClientMsg{Type: "terminate"}); err != nil {
					t.Fatal(err)
				}
			}
			_ = theirs.Close()
			time.Sleep(5 * grace)
			first.answers(mine, "still-mine")
			first.want("the visitor has left", "opened creator", "joined editor creator")

			_ = mine.Close()
			eventually(t, "the empty shell ends", func() bool { return !alive(opened.PID) })
			time.Sleep(4 * grace) // the other server looks as well
			first.want("nobody is in it", "opened creator", "joined editor creator", "closed creator")
		})
	}
}

// On one server the X of a visitor is only theirs too, and that of the opener ends the shell for both.
func TestOnlyTheOpenerClosesAShell(t *testing.T) {
	first, _, alive := twoServers(t, time.Minute)
	mine, opened := first.shell(first.creatorTok, 0)
	theirs := first.join(first.editorTok, opened.PID)
	if err := theirs.WriteJSON(shellClientMsg{Type: "terminate"}); err != nil {
		t.Fatal(err)
	}
	_ = theirs.SetReadDeadline(time.Now().Add(5 * time.Second))
	for err := error(nil); err == nil; {
		_, _, err = theirs.ReadMessage()
	}
	first.answers(mine, "still-mine")
	if err := mine.WriteJSON(shellClientMsg{Type: "terminate"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "its opener ends it", func() bool { return !alive(opened.PID) })
}

// The opener comes back on another server within the grace time.
func TestAShellGoesOnWhenItsOpenerChangesTheServer(t *testing.T) {
	const grace = 200 * time.Millisecond
	first, second, _ := twoServers(t, grace)
	mine, opened := first.shell(first.creatorTok, 0)
	again := second.join(second.creatorTok, opened.PID)
	_ = mine.Close()
	time.Sleep(5 * grace)
	second.answers(again, "still-mine")
}

func TestClaimingAnIdleShell(t *testing.T) {
	first, second, _ := twoServers(t, time.Minute)
	f := first
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.store.Pool().Exec(f.ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	const grace = 30 * time.Second
	for name, tc := range map[string]struct {
		row  string // seen_at, left_at
		want shellIdle
	}{
		"somebody is in it":                       {"now(), NULL", shellWaits},
		"a stopped server left its row":           {"now() - interval '50 seconds', NULL", shellEnds},
		"somebody left a moment ago":              {"now(), now() - interval '10 seconds'", shellWaits},
		"the last one left one grace time ago":    {"now(), now() - interval '30 seconds'", shellEnds},
		"another server has claimed it already":   {"", shellGone},
		"somebody is in it, another one has left": {"now(), NULL), ('b', $1, 7, now(), now() - interval '1 hour'", shellWaits},
	} {
		exec(`DELETE FROM cloud_shell_connections`)
		if tc.row != "" {
			exec(`INSERT INTO cloud_shell_connections (id, sandbox_id, pid, seen_at, left_at) VALUES ('a', $1, 7, `+tc.row+`)`, f.box.ID)
		}
		if got := f.srv.shellIdleNow(f.box.ID, 7, grace); got != tc.want {
			t.Errorf("%s: %d, want %d", name, got, tc.want)
		}
	}
	exec(`INSERT INTO cloud_shell_connections (id, sandbox_id, pid, left_at) VALUES ('c', $1, 7, now() - interval '1 hour')`, f.box.ID)
	for state, want := range map[string]shellIdle{"pausing": shellWaits, "paused": shellGone, "killed": shellGone} {
		exec(`UPDATE cloud_sandboxes SET state = $2 WHERE id = $1`, f.box.ID, state)
		if got := second.srv.shellIdleNow(f.box.ID, 7, grace); got != want {
			t.Errorf("a sandbox that is %s: %d, want %d", state, got, want)
		}
	}
	if got := f.srv.shellIdleNow("sbx_unknown", 7, grace); got != shellGone {
		t.Errorf("no such sandbox: %d", got)
	}
}

// The page of a sandbox has the newest events, and the older ones page by page, without a gap. A turn keeps its number.
func TestTheNewestEventsOfASandboxComeFirst(t *testing.T) {
	f := newJoinFixture(t)
	if _, err := f.store.Pool().Exec(f.ctx, `DELETE FROM cloud_sandbox_events WHERE sandbox_id = $1`, f.box.ID); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	for i := range 130 { // three at a time have the same time
		if err := f.store.AppendCloudSandboxEvent(f.ctx, db.CloudEventRow{SandboxID: f.box.ID, Type: protocol.CloudEventTurnEnded,
			TurnID: fmt.Sprintf("turn-%d", i/10+1), Reason: fmt.Sprint(i), At: at.Add(time.Duration(i/3) * time.Second)}); err != nil {
			t.Fatal(err)
		}
	}
	type page struct {
		Events []protocol.CloudSandboxEvent
		Older  string
	}
	read := func(path string) (p page) {
		t.Helper()
		getJSON(t, f, "/api/cloud/sandboxes/"+f.box.ID+path, &p)
		return p
	}
	p := read("")
	if len(p.Events) != 50 || p.Events[49].Reason != "129" || p.Events[49].TurnNo != 13 {
		t.Fatalf("the page: %d events, the last %+v", len(p.Events), p.Events[len(p.Events)-1])
	}
	all := p.Events
	for pages := 0; p.Older != ""; pages++ {
		if pages > 5 {
			t.Fatal("no end")
		}
		p = read("/events?limit=30&before=" + p.Older)
		all = append(p.Events, all...)
	}
	if len(all) != 130 {
		t.Fatalf("%d events in all", len(all))
	}
	for i, e := range all {
		if e.Reason != fmt.Sprint(i) || e.TurnNo != i/10+1 {
			t.Fatalf("event %d: %s, turn %d", i, e.Reason, e.TurnNo)
		}
	}
	if got := read("/events?before=0&limit=5"); len(got.Events) != 5 || got.Events[4].Reason != "129" {
		t.Errorf("from the newest: %+v", got)
	}
	if rec := f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/cloud/sandboxes/"+f.box.ID+"/events?before=x", nil); rec.Code != 400 {
		t.Errorf("no id: %d", rec.Code)
	}
	if got := read("/events?limit=5"); len(got.Events) != 5 || got.Events[0].Reason != "0" { // as before, for older clients
		t.Errorf("by cursor: %+v", got)
	}
}

func getJSON(t *testing.T, f *joinFixture, path string, out any) {
	t.Helper()
	rec := f.do(f.creatorTok, f.teamWS.ID, "GET", path, nil)
	if rec.Code != 200 {
		t.Fatalf("%s: %d %s", path, rec.Code, strings.TrimSpace(rec.Body.String()))
	}
	if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
		t.Fatal(err)
	}
}
