package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// The usage reports name a thread only to a person who may open it. Their totals are the same for everybody.
func TestUsageReportsNameThreadsForTheirReader(t *testing.T) {
	f := newSharingFixture(t)
	l := billing.NewLedger(f.store, billing.Options{})
	f.srv.ledger = l
	cb := billing.NewCloudBilling(l)
	if _, err := l.ChangePlan(f.ctx, f.teamWS.ID, billing.PlanLite, billing.Actor{}); err != nil { // credits, so that something is billed
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.store.Pool().Exec(f.ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC() // the server's clock, also for the usage: the database's can be ahead of it
	used := func(visibility string) protocol.Thread {
		t.Helper()
		th, box := f.thread(visibility, false), "sbx_reader_"+randomHex(6)
		if err := l.RecordModelUsage(f.ctx, billing.ModelUsage{WorkspaceID: f.teamWS.ID, UserID: f.creator.ID, ThreadID: th.ID, TurnID: "turn-" + th.ID, ModelKey: "opus",
			InputTokens: 10, OutputTokens: 5, CostMicros: 1000, IdempotencyKey: "m:" + th.ID}); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO cloud_sandboxes (id, request_id, workspace_id, owner_user_id, kind, thread_id, state) VALUES ($1, 'req_' || $1, $2, $3, 'thread', $4, 'killed')`,
			box, f.teamWS.ID, f.creator.ID, th.ID)
		if err := cb.RecordSandboxUsage(f.ctx, sandbox.SandboxUsage{WorkspaceID: f.teamWS.ID, SandboxID: box, OwnerUserID: f.creator.ID, ThreadID: th.ID, RequestID: "req_" + box,
			Seconds: 60, VCPU: 2, MemoryMB: 4096, Micros: 42, From: now.Add(-time.Minute), To: now}); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO turns (id, thread_id, user_id, status) VALUES ($1, $2, $3, 'completed')`, "turn-"+th.ID, th.ID, f.creator.ID)
		exec(`INSERT INTO turn_usage (id, turn_id, thread_id, input_tokens, total_tokens, created_at) VALUES ($1, $1, $2, 5, 5, $3)`, "turn-"+th.ID, th.ID, now)
		th.Title += " " + randomHex(4)
		exec(`UPDATE threads SET title = $2 WHERE id = $1`, th.ID, th.Title)
		return th
	}
	shared, private := used("workspace"), used("private")
	// A side thread is open to whoever may open its parent, whatever it says itself.
	side, err := f.store.CreateThread(f.ctx, protocol.Thread{WorkspaceID: f.teamWS.ID, TargetID: "tgt-" + f.teamWS.ID, CreatedByUserID: f.creator.ID, Visibility: "workspace",
		ParentThreadID: private.ID, Title: "side " + randomHex(4), Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle})
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO turns (id, thread_id, user_id, status) VALUES ($1, $2, $3, 'completed')`, "turn-"+side.ID, side.ID, f.creator.ID)
	exec(`INSERT INTO turn_usage (id, turn_id, thread_id, input_tokens, total_tokens, created_at) VALUES ($1, $1, $2, 5, 5, $3)`, "turn-"+side.ID, side.ID, now)
	key := func(kind string) string {
		k, err := f.authn.CreateAPIKey(f.ctx, auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: f.teamWS.ID, UserID: f.creator.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}},
			auth.CreateAPIKeyInput{Name: kind, Kind: kind, Scopes: []auth.Scope{auth.ScopeRead}})
		if err != nil {
			t.Fatal(err)
		}
		return k.Secret
	}
	agent, err := f.authn.IssueTurnTokenForUser(f.ctx, f.teamWS.ID, f.creator.ID, private.ID, "tu-"+randomHex(4), "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	type reader struct {
		name, token     string
		person          bool
		shared, private bool // may open it
		time            bool // sees sandbox time on the thread itself
	}
	check := func(who reader) {
		t.Helper()
		names := func(raw string, th protocol.Thread) bool {
			return strings.Contains(raw, th.ID) || strings.Contains(raw, th.Title) || strings.Contains(raw, "· "+th.Code+" ·")
		}

		rec := f.do(who.token, f.teamWS.ID, http.MethodGet, "/api/billing/usage?groupBy=thread", nil)
		var report billing.UsageReport
		if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s, by thread: %d %.200s", who.name, rec.Code, rec.Body)
		}
		raw := rec.Body.String()
		if report.Totals.ModelMicros != 2000 || report.Totals.InputTokens != 20 {
			t.Errorf("%s, by thread: totals %+v", who.name, report.Totals)
		}
		if names(raw, shared) != who.shared || names(raw, private) != who.private {
			t.Errorf("%s, by thread: shared %v, private %v: %s", who.name, names(raw, shared), names(raw, private), raw)
		}
		var listed int64
		for _, b := range report.Buckets {
			listed += b.ModelMicros
		}
		if want := map[bool]int64{true: 2000}[who.person]; listed != want {
			t.Errorf("%s, by thread: the lines are %d, want %d", who.name, listed, want)
		}

		rec = f.do(who.token, f.teamWS.ID, http.MethodGet, "/api/billing/ledger?limit=100", nil)
		if who.token == agent {
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s, ledger: %d, want 403 as before", who.name, rec.Code)
			}
		} else {
			var entries []billing.LedgerEntry
			if err := json.Unmarshal(rec.Body.Bytes(), &entries); err != nil || rec.Code != http.StatusOK {
				t.Fatalf("%s, ledger: %d %.200s", who.name, rec.Code, rec.Body)
			}
			var model, seconds float64
			for _, e := range entries {
				one, _ := json.Marshal(e)
				seesShared, seesPrivate := who.shared, who.private
				if e.EntryType == billing.EntrySandboxTime {
					seesShared, seesPrivate = seesShared && who.time, seesPrivate && who.time
					if s, ok := e.Quantity["seconds"].(float64); ok {
						seconds += s
					}
					if e.ThreadID == "" && (e.MachineID != "" || strings.Contains(string(one), "sbx_reader_") || strings.Contains(e.Description, "TH-") || !strings.HasPrefix(e.Description, "Cloud sandbox · ")) {
						t.Errorf("%s, ledger: %s", who.name, one)
					}
				}
				if e.EntryType == billing.EntryModelUsage {
					model -= float64(e.AmountMicros)
					if q, ok := e.Quantity["unbilledMicros"].(float64); ok {
						model += q
					}
				}
				if (names(string(one), shared) && !seesShared) || (names(string(one), private) && !seesPrivate) || (e.ThreadID == "" && e.TurnID != "") {
					t.Errorf("%s, ledger: names a thread: %s", who.name, one)
				}
			}
			all := rec.Body.String()
			if names(all, shared) != who.shared || names(all, private) != who.private || model != 2000 || seconds != 120 {
				t.Errorf("%s, ledger: shared %v, private %v, model %v, seconds %v", who.name, names(all, shared), names(all, private), model, seconds)
			}
		}

		rec = f.do(who.token, f.teamWS.ID, http.MethodGet, "/api/usage", nil)
		var usage protocol.UsageAnalyticsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &usage); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s, turns: %d %.200s", who.name, rec.Code, rec.Body)
		}
		if raw = rec.Body.String(); names(raw, shared) != who.shared || names(raw, private) != who.private || names(raw, side) != who.private || usage.Turns == nil {
			t.Errorf("%s, turns: shared %v, private %v, its side thread %v, %d turns", who.name, names(raw, shared), names(raw, private), names(raw, side), len(usage.Turns))
		}
	}
	editor := reader{"editor", f.editorTok, true, true, true, false}
	for _, who := range []reader{
		{"creator", f.creatorTok, true, true, true, true},
		editor,
		{"viewer", f.viewerTok, true, true, false, false},
		{"admin", f.adminTok, true, true, false, true},
		{"workspace service", key("service"), false, false, false, false},
		{"API key of the creator", key("user"), false, false, false, false},
		{"agent of the creator", agent, false, false, false, false},
	} {
		check(who)
	}
	// The private thread is taken from the editor.
	exec(`UPDATE threads SET editor_user_ids = '{}' WHERE id = $1`, private.ID)
	editor.name, editor.private = "editor who lost access", false
	check(editor)
	for _, path := range []string{"/api/billing/usage?groupBy=thread", "/api/billing/ledger", "/api/usage"} {
		if rec := f.do(f.outsideTok, f.teamWS.ID, http.MethodGet, path, nil); rec.Code != http.StatusNotFound {
			t.Errorf("somebody of another workspace, %s: %d", path, rec.Code)
		}
		if raw := f.do(f.outsideTok, f.otherWS.ID, http.MethodGet, path, nil).Body.String(); strings.Contains(raw, shared.ID) || strings.Contains(raw, private.ID) || strings.Contains(raw, shared.Title) {
			t.Errorf("another workspace names a thread, %s", path)
		}
	}
}
