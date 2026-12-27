package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// An automation is switched on in the app only (TON-565). What the command line or an API key makes, copies or changes waits there
// for a click. What needs no approval stays free, and what runs goes on running.
func TestAutomationsAreSwitchedOnInTheApp(t *testing.T) {
	f := newSharingFixture(t)
	f.srv.SetAutomations(automations.NewService(f.store, f.srv.AutomationHooks(), automations.Options{Logf: func(string, ...any) {}}))
	ws, captain := f.teamWS.ID, f.thread("workspace", true)
	session := func(kind string) string {
		tok, _, _, err := f.authn.CreateSessionWithKind(f.ctx, ws, f.creator.ID, "test", kind)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	key, err := f.authn.CreateAPIKey(f.ctx, auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: ws, UserID: f.creator.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}},
		auth.CreateAPIKeyInput{Name: "k", Scopes: []auth.Scope{auth.ScopeAll}})
	if err != nil {
		t.Fatal(err)
	}
	web, cli := session("web"), session("cli")
	for _, who := range []struct {
		name, tok string
		names     bool // the request names the captain's thread
		inApp     bool
	}{
		{"web", web, false, true}, {"desktop app", session("desktop"), false, true},
		{"CLI", cli, false, false}, {"CLI that names the captain", cli, true, false}, {"API key", key.Secret, false, false},
	} {
		t.Run(who.name, func(t *testing.T) {
			ask := func(method, path string, body any) (a protocol.Automation, code int, errCode string) {
				t.Helper()
				h := map[string]string{}
				if who.names {
					h[ActingThreadHeader] = captain.ID
				}
				rec := f.doWith(who.tok, ws, method, "/api/automations"+path, body, h)
				_ = json.Unmarshal(rec.Body.Bytes(), &a)
				if code := codeOf(rec); code == errCodePeopleOnly && !strings.Contains(rec.Body.String(), " in the app: http://example.com/automations/") {
					t.Errorf("it doesn't say where: %s", rec.Body)
				}
				return a, rec.Code, codeOf(rec)
			}
			inApp := func(method, path string, body any) (a protocol.Automation) {
				t.Helper()
				rec := f.do(web, ws, method, "/api/automations"+path, body)
				if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil || rec.Code >= 300 {
					t.Fatalf("in the app: %s %s: %d %s", method, path, rec.Code, rec.Body)
				}
				return a
			}
			is := func(what string, a protocol.Automation, on bool, draft bool) {
				t.Helper()
				if a.Enabled != on || (a.Approval == protocol.AutomationApprovalPending) != draft {
					t.Errorf("%s: enabled %v, approval %q, want enabled %v, a draft %v", what, a.Enabled, a.Approval, on, draft)
				}
			}
			on := func() protocol.Automation {
				t.Helper()
				a := inApp("POST", "", automationInput(captain.ID))
				is("made in the app", a, true, false)
				return a
			}

			made, code, _ := ask("POST", "", automationInput(captain.ID))
			if code != http.StatusCreated {
				t.Fatalf("create: %d", code)
			}
			is("made", made, who.inApp, !who.inApp)
			if drafted := made.CreatedByThreadID == captain.ID; drafted != who.names {
				t.Errorf("the captain drafted it: %v", drafted)
			}
			if !who.inApp {
				for _, path := range []string{"/run", "/test"} {
					if _, code, _ := ask("POST", "/"+made.ID+path, nil); code != http.StatusConflict {
						t.Errorf("a draft, %s: %d", path, code)
					}
				}
				if _, code, errCode := ask("POST", "/"+made.ID+"/approve", nil); code != http.StatusForbidden || errCode != errCodePeopleOnly {
					t.Errorf("approves its own draft: %d %s", code, errCode)
				}
				is("approved in the app", inApp("POST", "/"+made.ID+"/approve", nil), true, false)
			}

			// A copy is off everywhere, and outside of the app it is a draft, also the copy of a draft.
			copied, _, _ := ask("POST", "/"+made.ID+"/duplicate", map[string]any{})
			is("copied", copied, false, !who.inApp)

			// Switching on what is off.
			off := on()
			off, _, _ = ask("PATCH", "/"+off.ID, map[string]any{"enabled": false})
			is("paused", off, false, false)
			for _, a := range []protocol.Automation{off, copied} {
				_, code, errCode := ask("PATCH", "/"+a.ID, map[string]any{"enabled": true})
				if done := code == http.StatusOK; done != who.inApp || !done && errCode != errCodePeopleOnly {
					t.Errorf("switched on: %d %s", code, errCode)
				}
			}
			if _, code, _ := ask("DELETE", "/"+copied.ID, nil); code != http.StatusNoContent {
				t.Errorf("delete: %d", code)
			}

			// Changing one that runs.
			for what, patch := range map[string]map[string]any{
				"instructions":                 {"instructions": "Something else"},
				"schedule":                     {"triggers": []map[string]any{{"kind": "schedule", "cron": "0 10 * * *", "timezone": "UTC"}}},
				"daily cap":                    {"maxRunsPerDay": 7},
				"instructions, and on at once": {"instructions": "Something else", "enabled": true},
			} {
				a, code, _ := ask("PATCH", "/"+on().ID, patch)
				if code != http.StatusOK {
					t.Fatalf("%s: %d", what, code)
				}
				is("changed "+what, a, who.inApp, !who.inApp)
			}
			for what, patch := range map[string]map[string]any{"name": {"name": "New name"}, "description": {"description": "New"}, "nothing": {"enabled": true}} {
				a, code, _ := ask("PATCH", "/"+on().ID, patch)
				if code != http.StatusOK {
					t.Fatalf("%s: %d", what, code)
				}
				is("changed "+what, a, true, false)
			}
			if _, code, _ := ask("POST", "/"+on().ID+"/run", nil); code != http.StatusAccepted {
				t.Errorf("runs one that is on: %d", code)
			}
		})
	}
}

// The same request again gives the same draft, also when it names the captain, and never one of somebody who made it another way.
func TestADraftIsMadeOnce(t *testing.T) {
	f := newSharingFixture(t)
	f.srv.SetAutomations(automations.NewService(f.store, f.srv.AutomationHooks(), automations.Options{Logf: func(string, ...any) {}}))
	ws, captain := f.teamWS.ID, f.thread("workspace", true)
	cli, _, _, err := f.authn.CreateSessionWithKind(f.ctx, ws, f.creator.ID, "test", "cli")
	if err != nil {
		t.Fatal(err)
	}
	make := func(names bool) (string, int) {
		h := map[string]string{"Idempotency-Key": "same"}
		if names {
			h[ActingThreadHeader] = captain.ID
		}
		var a protocol.Automation
		rec := f.doWith(cli, ws, "POST", "/api/automations", automationInput(captain.ID), h)
		_ = json.Unmarshal(rec.Body.Bytes(), &a)
		return a.ID, rec.Code
	}
	for _, names := range []bool{true, false} {
		first, code := make(names)
		again, code2 := make(names)
		if code != http.StatusCreated || code2 != http.StatusOK || first == "" || first != again {
			t.Errorf("names the captain %v: %d %s, then %d %s", names, code, first, code2, again)
		}
	}
}

// The scheduled check of an outcome is an automation too. Outside of the app only its times change: what somebody has deleted or
// switched off stays that way, and after the approval another measuring method is a proposal.
func TestTheCheckOfAnOutcomeWaitsForTheApp(t *testing.T) {
	f := newSharingFixture(t)
	f.srv.SetAutomations(automations.NewService(f.store, f.srv.AutomationHooks(), automations.Options{Logf: func(string, ...any) {}}))
	ws, captain, app := f.teamWS.ID, f.thread("workspace", true), f.creatorTok
	cli, _, _, err := f.authn.CreateSessionWithKind(f.ctx, ws, f.creator.ID, "test", "cli")
	if err != nil {
		t.Fatal(err)
	}
	turn, err := f.authn.IssueTurnTokenForUser(f.ctx, ws, f.creator.ID, captain.ID, "tu-"+randomHex(4), "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	base, target := 30.0, 10.0
	propose := func(t *testing.T) (o protocol.Outcome) {
		t.Helper()
		rec := f.do(turn, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{Metric: "Latency " + randomHex(3), Unit: "ms", Baseline: &base, Target: &target, Cadence: "daily", BudgetOneTimeUSD: 40})
		if err := json.Unmarshal(rec.Body.Bytes(), &o); err != nil || rec.Code >= 300 {
			t.Fatalf("propose: %d %s", rec.Code, rec.Body)
		}
		return o
	}
	do := func(t *testing.T, tok, method, path string, body map[string]any) {
		t.Helper()
		if rec := f.do(tok, ws, method, "/api"+path, body); rec.Code >= 300 {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
	}
	// is compares the check with "none", "on", "off" or "draft", its hour field, and whether it asks for the changed proof.
	is := func(t *testing.T, what, outcomeID, want, hour string, changed bool) string {
		t.Helper()
		a, err := f.store.GetAutomationByOutcome(f.ctx, outcomeID)
		if errors.Is(err, db.ErrNotFound) {
			if want != "none" {
				t.Errorf("%s: there is no check, want %s", what, want)
			}
			return ""
		} else if err != nil {
			t.Fatal(err)
		}
		got := map[bool]string{true: "on", false: "off"}[a.Enabled]
		if a.Approval == string(protocol.AutomationApprovalPending) {
			got = map[bool]string{true: "a draft that is on", false: "draft"}[a.Enabled]
		}
		if cron := strings.Fields(a.Triggers[0].Cron); got != want || cron[1] != hour || strings.Contains(a.Instructions, "the current sample") != changed {
			t.Errorf("%s: %s at %q, instructions %q, want %s at hour %s, changed %v", what, got, a.Triggers[0].Cron, a.Instructions, want, hour, changed)
		}
		return a.ID
	}
	hourly, proof := map[string]any{"cadence": "hourly"}, map[string]any{"proof": "Use the current sample"}
	pending := func(t *testing.T, outcomeID string) (o protocol.Outcome) {
		t.Helper()
		st, err := f.store.GetOutcome(f.ctx, ws, outcomeID)
		if err != nil {
			t.Fatal(err)
		}
		return st.Outcome
	}
	decide := func(t *testing.T, tok, outcomeID, requestID string, approve bool, want int, wantCode string) {
		t.Helper()
		rec := f.do(tok, ws, "POST", "/api/outcomes/"+outcomeID+"/proof/decide", map[string]any{"requestId": requestID, "approve": approve})
		if rec.Code != want || wantCode != "" && codeOf(rec) != wantCode {
			t.Errorf("decide %v: %d %s, want %d %s", approve, rec.Code, rec.Body, want, wantCode)
		}
	}

	t.Run("made", func(t *testing.T) {
		o := propose(t)
		do(t, cli, "POST", "/outcomes/"+o.ID+"/track", nil)
		is(t, "tracked by the command line", o.ID, "none", "", false)
		do(t, cli, "PATCH", "/outcomes/"+o.ID, hourly)
		is(t, "changed by the command line, without a budget", o.ID, "none", "", false)
		o = propose(t)
		do(t, app, "POST", "/outcomes/"+o.ID+"/approve", nil)
		is(t, "approved in the app", o.ID, "on", "9", false)
	})
	t.Run("times", func(t *testing.T) {
		o := propose(t)
		do(t, app, "POST", "/outcomes/"+o.ID+"/approve", nil)
		do(t, cli, "PATCH", "/outcomes/"+o.ID, hourly)
		id := is(t, "changed by the command line", o.ID, "on", "*", false)
		do(t, turn, "PATCH", "/outcomes/"+o.ID, map[string]any{"cadence": "daily"})
		is(t, "changed by the captain", o.ID, "on", "9", false)
		// Off stays off, a draft stays a draft, and what it says and as whom it runs stay as they are.
		do(t, app, "PATCH", "/automations/"+id, map[string]any{"enabled": false})
		do(t, cli, "PATCH", "/outcomes/"+o.ID, hourly)
		is(t, "switched off, changed by the command line", o.ID, "off", "*", false)
		do(t, cli, "PATCH", "/automations/"+id, map[string]any{"instructions": "Only use the current sample"})
		do(t, cli, "PATCH", "/outcomes/"+o.ID, map[string]any{"cadence": "daily"})
		is(t, "a draft, changed by the command line", o.ID, "draft", "9", true)
		do(t, cli, "POST", "/outcomes/"+o.ID+"/pause", nil)
		is(t, "paused by the command line", o.ID, "draft", "9", true)
		do(t, app, "POST", "/outcomes/"+o.ID+"/resume", nil)
		do(t, app, "POST", "/outcomes/"+o.ID+"/pause", nil)
		is(t, "resumed and paused in the app", o.ID, "draft", "9", false)
	})
	t.Run("switched off", func(t *testing.T) {
		o := propose(t)
		do(t, app, "POST", "/outcomes/"+o.ID+"/approve", nil)
		do(t, app, "PATCH", "/automations/"+is(t, "approved", o.ID, "on", "9", false), map[string]any{"enabled": false})
		do(t, cli, "POST", "/outcomes/"+o.ID+"/pause", nil)
		is(t, "paused by the command line", o.ID, "off", "9", false)
		do(t, app, "POST", "/outcomes/"+o.ID+"/resume", nil)
		do(t, app, "POST", "/outcomes/"+o.ID+"/pause", nil)
		is(t, "paused in the app: checks go on while it is paused", o.ID, "on", "9", false)
	})
	t.Run("deleted", func(t *testing.T) {
		for _, action := range []string{"approve", "track"} {
			o := propose(t)
			do(t, app, "POST", "/outcomes/"+o.ID+"/"+action, nil)
			do(t, app, "DELETE", "/automations/"+is(t, action, o.ID, "on", "9", false), nil)
			do(t, cli, "PATCH", "/outcomes/"+o.ID, hourly)
			is(t, action+", changed by the command line", o.ID, "none", "", false)
			do(t, turn, "PATCH", "/outcomes/"+o.ID, map[string]any{"cadence": "weekly"})
			is(t, action+", changed by the captain", o.ID, "none", "", false)
			do(t, app, "PATCH", "/outcomes/"+o.ID, hourly)
			is(t, action+", changed in the app", o.ID, "on", "*", false)
		}
	})
	t.Run("somebody else changes it", func(t *testing.T) {
		editor, _, _, err := f.authn.CreateSessionWithKind(f.ctx, ws, f.editor.ID, "test", "cli")
		if err != nil {
			t.Fatal(err)
		}
		for _, action := range []string{"track", "approve"} {
			for _, who := range []string{editor, f.editorTok} {
				o := propose(t)
				do(t, app, "POST", "/outcomes/"+o.ID+"/"+action, nil)
				id := is(t, action, o.ID, "on", "9", false)
				do(t, app, "PATCH", "/automations/"+id, map[string]any{"instructions": "Keep the current sample"})
				do(t, who, "PATCH", "/outcomes/"+o.ID, hourly)
				is(t, action+", another cadence: only the times change", o.ID, "on", "*", true)
				if a, err := f.store.GetAutomationByOutcome(f.ctx, o.ID); err != nil || a.RunAsUserID != f.creator.ID || a.Instructions != "Keep the current sample" {
					t.Errorf("%s, another cadence: runs as the owner %v, says %q, %v", action, a.RunAsUserID == f.creator.ID, a.Instructions, err)
				}
			}
			o := propose(t)
			do(t, app, "POST", "/outcomes/"+o.ID+"/"+action, nil)
			do(t, editor, "PATCH", "/outcomes/"+o.ID, proof)
			is(t, action+", another method: not under the name of the owner", o.ID, "on", "9", false)
			if a, err := f.store.GetAutomationByOutcome(f.ctx, o.ID); err != nil || a.RunAsUserID != f.creator.ID {
				t.Errorf("%s, another method: runs as the owner %v, %v", action, a.RunAsUserID == f.creator.ID, err)
			}
		}
	})
	// An editor's change waits for the approval, also when the owner then changes something else outside of the app.
	t.Run("two people, two changes", func(t *testing.T) {
		editor, _, _, err := f.authn.CreateSessionWithKind(f.ctx, ws, f.editor.ID, "test", "cli")
		if err != nil {
			t.Fatal(err)
		}
		for name, c := range map[string]struct {
			start         string // the proof of the proposed goal
			custom        string // the owner has written the text of the check; "…" is ours in it
			theirs, mine  map[string]any
			metric, proof string // in the check, before the approval
		}{
			"proof, then metric":           {"A", "", map[string]any{"proof": "B"}, map[string]any{"metric": "p95", "cadence": "hourly"}, "p95", "A"},
			"proof, then metric, had none": {"", "", map[string]any{"proof": "B"}, map[string]any{"metric": "p95"}, "p95", ""},
			"metric, then proof":           {"A", "", map[string]any{"metric": "p95"}, map[string]any{"proof": "B"}, "p50", "B"},
			"metric, then no proof":        {"A", "", map[string]any{"metric": "p95"}, map[string]any{"proof": " "}, "p50", ""},
			"proof, then both":             {"A", "", map[string]any{"proof": "B"}, map[string]any{"metric": "p95", "proof": "C"}, "p95", "C"},
			"both, then cadence":           {"A", "", map[string]any{"metric": "p95", "proof": "B"}, map[string]any{"cadence": "hourly"}, "p50", "A"},
			"own wording, then metric":     {"A", "Keep my wording", map[string]any{"proof": "B"}, map[string]any{"metric": "p95"}, "p50", "A"},
			"ours and more, then metric":   {"A", "… Tell me about it.", map[string]any{"proof": "B"}, map[string]any{"metric": "p95"}, "p50", "A"},
			"more and ours, then metric":   {"A", "Be brief. …", map[string]any{"proof": "B"}, map[string]any{"metric": "p95"}, "p50", "A"},
			"a proof like our text":        {"A) and note the window (B", "", map[string]any{"proof": "C"}, map[string]any{"metric": "p95"}, "p95", "A) and note the window (B"},
		} {
			for _, tok := range []string{cli, turn} {
				var o protocol.Outcome
				rec := f.do(turn, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{Metric: "p50", Unit: "ms", Baseline: &base, Target: &target, Cadence: "daily", Proof: c.start, BudgetOneTimeUSD: 40})
				if err := json.Unmarshal(rec.Body.Bytes(), &o); err != nil || rec.Code >= 300 {
					t.Fatalf("propose: %d %s", rec.Code, rec.Body)
				}
				do(t, app, "POST", "/outcomes/"+o.ID+"/track", nil)
				want := OutcomeCheckPrompt(protocol.Outcome{Code: o.Code, Metric: c.metric, Proof: c.proof})
				if c.custom != "" {
					want = strings.Replace(c.custom, "…", want, 1)
					do(t, app, "PATCH", "/automations/"+pending(t, o.ID).CheckAutomationID, map[string]any{"instructions": want})
				}
				says := func(when, metric, text string) {
					t.Helper()
					a, err := f.store.GetAutomationByOutcome(f.ctx, o.ID)
					if err != nil || a.Instructions != text || a.OutcomeMetric != metric || !strings.Contains(a.Name, metric) || a.RunAsUserID != f.creator.ID || !a.Enabled {
						t.Errorf("%s, %s: about %q, named %q, says %q, want %q, %v", name, when, a.OutcomeMetric, a.Name, a.Instructions, text, err)
					}
				}
				do(t, editor, "PATCH", "/outcomes/"+o.ID, c.theirs)
				do(t, tok, "PATCH", "/outcomes/"+o.ID, c.mine)
				says("before the approval", c.metric, want)
				do(t, turn, "POST", "/outcomes/"+o.ID+"/budget/request", map[string]any{"oneTimeUsd": 40})
				do(t, app, "POST", "/outcomes/"+o.ID+"/approve", nil)
				now := pending(t, o.ID)
				says("after it", now.Metric, OutcomeCheckPrompt(now))
			}
		}
	})
	// The metric is in the text of every check too.
	t.Run("metric", func(t *testing.T) {
		says := func(what, outcomeID, metric string) {
			t.Helper()
			a, err := f.store.GetAutomationByOutcome(f.ctx, outcomeID)
			if got := pending(t, outcomeID); err != nil || got.Metric != metric || !a.Enabled || !strings.Contains(a.Instructions, "("+metric+")") || a.RunAsUserID != f.creator.ID {
				t.Errorf("%s: metric %q, check on %v, says %q, %v", what, got.Metric, a.Enabled, a.Instructions, err)
			}
		}
		o := propose(t)
		do(t, app, "POST", "/outcomes/"+o.ID+"/track", nil)
		do(t, cli, "PATCH", "/outcomes/"+o.ID, map[string]any{"metric": "p90"})
		says("free before the approval", o.ID, "p90")
		o = propose(t)
		do(t, app, "POST", "/outcomes/"+o.ID+"/approve", nil)
		for _, tok := range []string{turn, cli} {
			rec := f.do(tok, ws, "PATCH", "/api/outcomes/"+o.ID, map[string]any{"metric": "p95", "cadence": "hourly"})
			if rec.Code != http.StatusConflict || codeOf(rec) != "goal_approved" {
				t.Errorf("after the approval: %d %s", rec.Code, rec.Body)
			}
			is(t, "refused as a whole", o.ID, "on", "9", false)
			do(t, tok, "PATCH", "/outcomes/"+o.ID, map[string]any{"metric": o.Metric, "title": "The same metric"})
		}
		says("after the approval", o.ID, o.Metric)
		do(t, app, "PATCH", "/outcomes/"+o.ID, map[string]any{"metric": "p99"})
		says("changed in the app", o.ID, "p99")
		if rec := f.do(app, ws, "PATCH", "/api/outcomes/"+o.ID, map[string]any{"metric": strings.Repeat("x", 201)}); rec.Code != http.StatusBadRequest {
			t.Errorf("too long: %d", rec.Code)
		}
		metric := "p50"
		if err := f.store.UpdateOutcome(f.ctx, o.ID, db.OutcomeUpdate{Metric: &metric, BeforeApproval: true}); !errors.Is(err, db.ErrConflict) {
			t.Errorf("read before the approval, stored after it: %v", err)
		}
	})
	// overlap sends two requests that have both read the outcome before the first one is stored.
	overlap := func(t *testing.T, outcomeID string, first, second func() int) (one, two int) {
		t.Helper()
		tx, err := f.store.Pool().Begin(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(f.ctx) }()
		if _, err := tx.Exec(f.ctx, `SELECT 1 FROM outcomes WHERE id = $1 FOR UPDATE`, outcomeID); err != nil {
			t.Fatal(err)
		}
		answers := []chan int{make(chan int, 1), make(chan int, 1)}
		for i, send := range []func() int{first, second} {
			go func() { answers[i] <- send() }()
			for until, waiting := time.Now().Add(20*time.Second), 0; waiting <= i; time.Sleep(5 * time.Millisecond) {
				if err := f.store.Pool().QueryRow(f.ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE '%FROM outcomes WHERE id%FOR UPDATE%'`).Scan(&waiting); err != nil {
					t.Fatal(err)
				}
				if time.Now().After(until) {
					t.Fatalf("%d requests wait, want %d", waiting, i+1)
				}
			}
		}
		if err := tx.Commit(f.ctx); err != nil {
			t.Fatal(err)
		}
		return <-answers[0], <-answers[1]
	}
	// The command line sends the method that it has read, and the app approves another one before that is stored.
	t.Run("the old method arrives late", func(t *testing.T) {
		o := propose(t)
		do(t, app, "POST", "/outcomes/"+o.ID+"/approve", nil)
		do(t, cli, "PATCH", "/outcomes/"+o.ID, proof)
		request := pending(t, o.ID).PendingProof.ID
		one, two := overlap(t, o.ID, func() int {
			return f.do(app, ws, "POST", "/api/outcomes/"+o.ID+"/proof/decide", map[string]any{"requestId": request, "approve": true}).Code
		}, func() int {
			return f.do(cli, ws, "PATCH", "/api/outcomes/"+o.ID, map[string]any{"title": "New title", "proof": ""}).Code
		})
		if got := pending(t, o.ID); one != http.StatusOK || two != http.StatusOK || got.Proof != "Use the current sample" || got.Title != "New title" || got.PendingProof != nil {
			t.Errorf("answers %d, %d, proof %q, title %q, proposed %+v", one, two, got.Proof, got.Title, got.PendingProof)
		}
		is(t, "approved", o.ID, "on", "9", true)
	})
	// Free when it was read, and the goal is approved before it is stored.
	t.Run("a change arrives after the approval", func(t *testing.T) {
		for _, change := range []map[string]any{{"metric": "p95"}, proof} {
			o := propose(t)
			one, two := overlap(t, o.ID, func() int {
				return f.do(app, ws, "POST", "/api/outcomes/"+o.ID+"/approve", map[string]any{}).Code
			}, func() int { return f.do(cli, ws, "PATCH", "/api/outcomes/"+o.ID, change).Code })
			if got := pending(t, o.ID); one != http.StatusOK || two != http.StatusConflict || got.Metric != o.Metric || got.Proof != "" {
				t.Errorf("%v: answers %d, %d, metric %q, proof %q", change, one, two, got.Metric, got.Proof)
			}
			is(t, "approved", o.ID, "on", "9", false)
		}
	})
	t.Run("method before the approval", func(t *testing.T) {
		o := propose(t)
		do(t, app, "POST", "/outcomes/"+o.ID+"/track", nil)
		do(t, turn, "PATCH", "/outcomes/"+o.ID, proof)
		is(t, "free", o.ID, "on", "9", true)
		if o := pending(t, o.ID); o.PendingProof != nil || o.Proof != proof["proof"] {
			t.Errorf("proposed %+v, proof %q", o.PendingProof, o.Proof)
		}
	})
	t.Run("method after the approval", func(t *testing.T) {
		o := propose(t)
		do(t, app, "POST", "/outcomes/"+o.ID+"/approve", nil)
		first := ""
		for _, tok := range []string{turn, cli} {
			do(t, tok, "PATCH", "/outcomes/"+o.ID, map[string]any{"cadence": "hourly", "proof": "Use the current sample"})
			is(t, "proposed, with another cadence", o.ID, "on", "*", false)
			got := pending(t, o.ID)
			if got.PendingProof == nil || got.PendingProof.Proof != "Use the current sample" || got.Proof != "" || got.Cadence != "hourly" {
				t.Fatalf("proposed %+v, proof %q, cadence %s", got.PendingProof, got.Proof, got.Cadence)
			}
			if first == "" {
				first = got.PendingProof.ID
			}
		}
		second := pending(t, o.ID).PendingProof.ID
		decide(t, app, o.ID, first, true, http.StatusConflict, "request_stale")
		decide(t, turn, o.ID, second, true, http.StatusForbidden, "")
		decide(t, cli, o.ID, second, true, http.StatusForbidden, errCodePeopleOnly)
		is(t, "nobody has approved it", o.ID, "on", "*", false)
		// A change that was read before the approval and is stored after it.
		late := "Too late"
		if err := f.store.UpdateOutcome(f.ctx, o.ID, db.OutcomeUpdate{Proof: &late, BeforeApproval: true}); !errors.Is(err, db.ErrConflict) {
			t.Errorf("stored after the approval: %v", err)
		}
		decide(t, app, o.ID, second, true, http.StatusOK, "")
		is(t, "approved in the app", o.ID, "on", "*", true)
		if got := pending(t, o.ID); got.PendingProof != nil || got.Proof != "Use the current sample" {
			t.Errorf("proposed %+v, proof %q", got.PendingProof, got.Proof)
		}
		do(t, cli, "PATCH", "/outcomes/"+o.ID, proof)
		if got := pending(t, o.ID); got.PendingProof != nil {
			t.Error("the same method again is a proposal")
		}
		do(t, cli, "PATCH", "/outcomes/"+o.ID, map[string]any{"proof": "Something else"})
		decide(t, cli, o.ID, pending(t, o.ID).PendingProof.ID, false, http.StatusOK, "")
		is(t, "declined", o.ID, "on", "*", true)
		do(t, app, "PATCH", "/outcomes/"+o.ID, map[string]any{"proof": "All samples"})
		is(t, "changed in the app", o.ID, "on", "*", false)
		if rec := f.do(cli, ws, "PATCH", "/api/outcomes/"+o.ID, map[string]any{"cadence": "weekly", "proof": strings.Repeat("x", 1001)}); rec.Code != http.StatusBadRequest {
			t.Errorf("too long: %d", rec.Code)
		}
		is(t, "too long: nothing of it is stored", o.ID, "on", "*", false)
	})
}

// Two changes at the same time: the one that comes too late is refused, and brings nothing back that the other has switched off.
func TestTwoChangesOfAnAutomationAtOnce(t *testing.T) {
	f := newSharingFixture(t)
	f.srv.SetAutomations(automations.NewService(f.store, f.srv.AutomationHooks(), automations.Options{Logf: func(string, ...any) {}}))
	ws, captain := f.teamWS.ID, f.thread("workspace", true)
	cli, _, _, err := f.authn.CreateSessionWithKind(f.ctx, ws, f.creator.ID, "test", "cli")
	if err != nil {
		t.Fatal(err)
	}
	hourly := []map[string]any{{"kind": "schedule", "cron": "0 * * * *", "timezone": "UTC"}}
	for name, c := range map[string]struct {
		one, two map[string]any
		approval protocol.AutomationApproval
		kept     func(a db.AutomationRecord) bool
	}{
		"schedule and name": {map[string]any{"triggers": hourly}, map[string]any{"name": "New"}, protocol.AutomationApprovalPending,
			func(a db.AutomationRecord) bool { return a.Triggers[0].Cron == "0 * * * *" }},
		"pause and name": {map[string]any{"enabled": false}, map[string]any{"name": "New"}, protocol.AutomationApprovalNone,
			func(a db.AutomationRecord) bool { return a.DisabledReason == "" }},
		"instructions and description": {map[string]any{"instructions": "Changed"}, map[string]any{"description": "New"}, protocol.AutomationApprovalPending,
			func(a db.AutomationRecord) bool { return a.Instructions == "Changed" }},
	} {
		t.Run(name, func(t *testing.T) {
			var a protocol.Automation
			if rec := f.do(f.creatorTok, ws, "POST", "/api/automations", automationInput(captain.ID)); json.Unmarshal(rec.Body.Bytes(), &a) != nil || !a.Enabled {
				t.Fatalf("create: %d %s", rec.Code, rec.Body)
			}
			// Both read the automation, then wait for its row: the second one has an older copy when it gets it.
			tx, err := f.store.Pool().Begin(f.ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(f.ctx) }()
			if _, err := tx.Exec(f.ctx, `SELECT 1 FROM automations WHERE id = $1 FOR UPDATE`, a.ID); err != nil {
				t.Fatal(err)
			}
			done := make(chan int, 2)
			for i, patch := range []map[string]any{c.one, c.two} {
				go func() { done <- f.do(cli, ws, "PATCH", "/api/automations/"+a.ID, patch).Code }()
				for until, waiting := time.Now().Add(20*time.Second), 0; waiting <= i; time.Sleep(5 * time.Millisecond) {
					if err := f.store.Pool().QueryRow(f.ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE '%FROM automations%FOR UPDATE%'`).Scan(&waiting); err != nil {
						t.Fatal(err)
					}
					if time.Now().After(until) {
						t.Fatalf("%d changes wait, want %d", waiting, i+1)
					}
				}
			}
			if err := tx.Commit(f.ctx); err != nil {
				t.Fatal(err)
			}
			if one, two := <-done, <-done; one+two != http.StatusOK+http.StatusConflict {
				t.Errorf("answers: %d, %d, want one 200 and one 409", one, two)
			}
			got, err := f.store.GetAutomation(f.ctx, ws, a.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Enabled || got.Approval != string(c.approval) || !c.kept(got) {
				t.Errorf("enabled %v, approval %q, name %q, description %q, instructions %q, at %q", got.Enabled, got.Approval, got.Name, got.Description, got.Instructions, got.Triggers[0].Cron)
			}
		})
	}
}
