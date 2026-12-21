package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestOutcomeKickoffLinksTheCommandTurn (TON-176): a person's "new outcome" command is a turn
// marked intent=outcome_new (the harness still gets the plain text). When the captain then
// proposes, the outcome remembers that turn and its Activity opens with "started_from_chat"
// pointing back at it. Unknown intents are dropped; once tracked, the kickoff is spent.
func TestOutcomeKickoffLinksTheCommandTurn(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	ws := f.teamWS.ID
	captain := f.thread("workspace", true)

	if got := protocol.NormalizeTurnIntent(" outcome_new "); got != protocol.TurnIntentOutcomeNew {
		t.Fatalf("normalize = %q", got)
	}
	if got := protocol.NormalizeTurnIntent("drop_tables"); got != "" {
		t.Fatalf("unknown intent kept: %q", got)
	}

	// The command turn as the coordinator stores it (StartTurnInput.Intent → TurnRecord.Intent).
	kick, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID: captain.ID, UserID: f.creator.ID, UserMessage: "New outcome: cut CI time",
		Intent: protocol.TurnIntentOutcomeNew, Status: protocol.TurnStatusCompleted,
	})
	if err != nil {
		t.Fatal(err)
	}
	if kick.Intent != protocol.TurnIntentOutcomeNew {
		t.Fatalf("created turn intent = %q", kick.Intent)
	}
	got, err := f.store.GetTurn(ctx, kick.ID)
	if err != nil || got.Intent != protocol.TurnIntentOutcomeNew || got.Source != nil {
		t.Fatalf("stored turn intent=%q source=%v err=%v (an intent never makes it someone else's)", got.Intent, got.Source, err)
	}
	// A later plain message doesn't count as a kickoff.
	plainTurn, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID: captain.ID, UserID: f.creator.ID, UserMessage: "thanks", Status: protocol.TurnStatusCompleted,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Token bound strictly to the kickoff command turn claims that turn's kickoff (TON-336).
	capTok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, kick.ID, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	rec := f.do(capTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{Metric: "CI p90", Unit: "min", Direction: "lower"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("propose: %d %s", rec.Code, rec.Body)
	}
	var o protocol.Outcome
	_ = json.Unmarshal(rec.Body.Bytes(), &o)
	if o.KickoffTurnID != kick.ID || o.KickoffThreadID != captain.ID {
		t.Fatalf("kickoff = thread %q turn %q, want %s / %s", o.KickoffThreadID, o.KickoffTurnID, captain.ID, kick.ID)
	}

	rec = f.do(f.creatorTok, ws, "GET", "/api/outcomes/"+o.ID, nil)
	var detail protocol.OutcomeDetail
	_ = json.Unmarshal(rec.Body.Bytes(), &detail)
	if len(detail.Events) < 2 || detail.Events[0].Kind != "started_from_chat" {
		t.Fatalf("events = %+v", detail.Events)
	}
	first := detail.Events[0]
	if first.TurnID != kick.ID || first.ThreadID != captain.ID {
		t.Fatalf("started_from_chat links %s/%s", first.ThreadID, first.TurnID)
	}
	if at, _ := time.Parse(time.RFC3339Nano, first.CreatedAt); at.IsZero() {
		t.Fatalf("started_from_chat time = %q", first.CreatedAt)
	}

	// Tracked and stopped: a proposal from a separate plain turn never reuses kick's command.
	if rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/track", nil); rec.Code != http.StatusOK {
		t.Fatalf("track: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/stop", nil); rec.Code != http.StatusOK {
		t.Fatalf("stop: %d %s", rec.Code, rec.Body)
	}
	plainTok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, plainTurn.ID, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	rec = f.do(plainTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{Metric: "Flaky tests", Direction: "lower"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("second propose: %d %s", rec.Code, rec.Body)
	}
	var o2 protocol.Outcome
	_ = json.Unmarshal(rec.Body.Bytes(), &o2)
	if o2.KickoffTurnID != "" {
		t.Fatalf("spent kickoff reused by %s", o2.Code)
	}
}
