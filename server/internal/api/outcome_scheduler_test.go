package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestOutcomeChecksRunAsAutomations wires the real automations service through SetAutomations and
// walks an outcome through its check's life: tracking with a cadence creates one captain-targeted
// automation, a cadence change updates that same automation, a manual pause keeps checks on,
// stop deletes it, and a captain's proposal creates nothing.
func TestOutcomeChecksRunAsAutomations(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()
	f.srv.SetAutomations(automations.NewService(f.store, automations.Hooks{}, automations.Options{Logf: func(string, ...any) {}}))
	if _, ok := f.srv.outcomeScheduler.(automationsOutcomeScheduler); !ok {
		t.Fatalf("SetAutomations must wire the outcome scheduler, got %T", f.srv.outcomeScheduler)
	}
	captain := f.thread("workspace", true)
	ws := f.teamWS.ID
	decode := func(raw []byte) protocol.Outcome {
		t.Helper()
		var o protocol.Outcome
		if err := json.Unmarshal(raw, &o); err != nil {
			t.Fatalf("decode outcome: %v (%s)", err, raw)
		}
		return o
	}
	check := func(o protocol.Outcome) db.AutomationRecord {
		t.Helper()
		st, err := f.store.GetOutcome(ctx, ws, o.ID)
		if err != nil {
			t.Fatal(err)
		}
		if st.Outcome.CheckAutomationID == "" {
			t.Fatalf("outcome %s has no check automation", o.Code)
		}
		a, err := f.store.GetAutomationAnyWorkspace(ctx, st.Outcome.CheckAutomationID)
		if err != nil {
			t.Fatalf("check automation: %v", err)
		}
		return a
	}

	// The captain's proposal is only a card: no check until a person tracks it.
	capTok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, "tu-ocs-"+randomHex(3), "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	rec := f.do(capTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{Definition: testOutcomeDefinition(), Metric: "Flaky tests", Unit: "count", Direction: "lower", Cadence: "daily"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("propose: %d %s", rec.Code, rec.Body)
	}
	proposed := decode(rec.Body.Bytes())
	if _, err := f.store.GetAutomationByOutcome(ctx, proposed.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("a proposal must not schedule a check: %v", err)
	}

	// Tracking it (a person) schedules the daily check on the captain, run as that person.
	rec = f.do(f.editorTok, ws, "POST", "/api/outcomes/"+proposed.ID+"/track", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("track: %d %s", rec.Code, rec.Body)
	}
	o := decode(rec.Body.Bytes())
	a := check(o)
	t.Cleanup(func() { _ = f.store.DeleteAutomation(context.Background(), a.WorkspaceID, a.ID) })
	if a.OutcomeID != o.ID || a.CaptainID != captain.ID || a.WorkspaceID != ws || a.TargetKind != string(protocol.AutomationTargetCaptain) ||
		a.RunAsUserID != f.editor.ID || !a.Enabled || a.OutcomeMetric != "Flaky tests" {
		t.Fatalf("check automation = %+v", a.AutomationRow)
	}
	if len(a.Triggers) != 1 || a.Triggers[0].Cron != protocol.CadenceCron("daily") {
		t.Fatalf("triggers = %+v", a.Triggers)
	}

	// A cadence change updates the same automation.
	hourly := "hourly"
	if rec := f.do(f.editorTok, ws, "PATCH", "/api/outcomes/"+o.ID, protocol.UpdateOutcomeRequest{Cadence: &hourly}); rec.Code != http.StatusOK {
		t.Fatalf("patch cadence: %d %s", rec.Code, rec.Body)
	}
	b := check(o)
	if b.ID != a.ID || len(b.Triggers) != 1 || b.Triggers[0].Cron != protocol.CadenceCron("hourly") {
		t.Fatalf("after cadence change = %s %+v, want %s hourly", b.ID, b.Triggers, a.ID)
	}

	// Budget approval re-syncs the same check; a manual pause keeps measuring; stop removes it.
	if rec := f.do(capTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/request", protocol.RequestOutcomeBudgetRequest{OneTimeUSD: 50}); rec.Code != http.StatusOK {
		t.Fatalf("budget request: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.editorTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/decide", protocol.DecideOutcomeBudgetRequest{Approve: true}); rec.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body)
	}
	if c := check(o); c.ID != a.ID {
		t.Fatalf("approval made a second check %s, want %s", c.ID, a.ID)
	}
	if rec := f.do(f.editorTok, ws, "POST", "/api/outcomes/"+o.ID+"/pause", nil); rec.Code != http.StatusOK {
		t.Fatalf("pause: %d %s", rec.Code, rec.Body)
	}
	if c := check(o); !c.Enabled {
		t.Fatal("checks continue while an outcome is paused")
	}
	if rec := f.do(f.editorTok, ws, "POST", "/api/outcomes/"+o.ID+"/stop", nil); rec.Code != http.StatusOK {
		t.Fatalf("stop: %d %s", rec.Code, rec.Body)
	}
	if _, err := f.store.GetAutomationAnyWorkspace(ctx, a.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("stop must delete the check automation: %v", err)
	}
}
