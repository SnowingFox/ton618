package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// heldTurnRunner keeps every turn open until release is closed, so a test can act while the
// captain's turn is live.
type heldTurnRunner struct {
	release chan struct{}
	started chan string
}

func (r *heldTurnRunner) ID() protocol.HarnessID { return protocol.HarnessClaudeCode }

func (r *heldTurnRunner) StartTurn(_ context.Context, _ target.ExecutionTarget, req harness.TurnRequest, _ harness.Callbacks) (harness.ActiveTurn, error) {
	select {
	case r.started <- req.ThreadID:
	default:
	}
	return &heldTurn{release: r.release}, nil
}

type heldTurn struct{ release chan struct{} }

func (*heldTurn) Steer(context.Context, string) error { return nil }
func (*heldTurn) Cancel(context.Context) error        { return nil }

// SteerWithOptions accepts steers like a live Claude turn does.
func (*heldTurn) SteerWithOptions(_ context.Context, in harness.SteerInput) (harness.SteerReceipt, error) {
	return harness.SteerReceipt{SteerID: in.SteerID, Status: "queued"}, nil
}
func (*heldTurn) CancelSteer(context.Context, string) error { return nil }
func (t *heldTurn) Wait() (*harness.TurnOutcome, error) {
	<-t.release
	return &harness.TurnOutcome{FinalText: "[no-reply]"}, nil
}

// TestCaptainTellRecordsCrewReplyAndBriefSource (TON-349): a captain's `ton threads tell` to its
// crew adds a hidden crew-reply record to the captain's live turn; a crew thread's tell to the
// captain records nothing; a crew brief created from the captain's turn carries the captain as
// its source (drawn in the crew thread as the captain's message).
func TestCaptainTellRecordsCrewReplyAndBriefSource(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	base := t.TempDir()
	suffix := uuid.NewString()[:6]

	bot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Cwd: base,
		BotHome: filepath.Join(base, "bot-home"), Title: "ReplyBot " + suffix, TitleSource: "user",
		Harness: protocol.HarnessClaudeCode, IsCaptain: true,
	})
	if err != nil {
		t.Fatalf("CreateThread bot: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), bot.ID) })
	crew, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Cwd: base,
		Title: "Reply Crew " + suffix, TitleSource: "user", Harness: protocol.HarnessClaudeCode, CaptainID: bot.ID,
	})
	if err != nil {
		t.Fatalf("CreateThread crew: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), crew.ID) })

	runner := &heldTurnRunner{release: make(chan struct{}), started: make(chan string, 8)}
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "", filepath.Join(base, "wt")))
	reg := harness.NewRegistry(nil)
	reg.Register(runner)
	coord := turn.NewCoordinator(store, hub, reg, nil, nil)
	coord.SetCrewWakeDebounce(10 * time.Second)
	released := false
	release := func() {
		if !released {
			released = true
			close(runner.release)
		}
	}
	t.Cleanup(func() {
		release()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		coord.Shutdown(shutCtx)
	})
	tokens := map[string]auth.Principal{
		"ton_tt_bot":  {Kind: auth.PrincipalTurn, WorkspaceID: db.DefaultWorkspaceID, ThreadID: bot.ID, TurnID: "tu-b"},
		"ton_tt_crew": {Kind: auth.PrincipalTurn, WorkspaceID: db.DefaultWorkspaceID, ThreadID: crew.ID, TurnID: "tu-c"},
	}
	router := NewServer(Dependencies{
		Config: config.Config{AuthMode: "local"}, DB: store, NodeHub: hub, Coordinator: coord,
		Auth: fakeResolver{tokens: tokens},
	}).Router()
	post := func(token, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "192.168.5.2:1"
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// The captain is working on a crew update.
	capTurn, err := coord.StartTurn(ctx, bot.ID, turn.StartTurnInput{
		Message: "[crew update]\n- " + crew.Code, AutoWake: true,
		Source: &protocol.MessageSource{Kind: protocol.MessageSourceCrewUpdate},
	})
	if err != nil {
		t.Fatalf("StartTurn captain: %v", err)
	}
	waitStarted := func(id string) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case got := <-runner.started:
				if got == id {
					return
				}
			case <-deadline:
				t.Fatalf("turn on %s never started", id)
			}
		}
	}
	waitStarted(bot.ID)

	// Crew -> captain: a message, never a crew reply record.
	if rec := post("ton_tt_crew", "/api/threads/"+bot.ID+"/messages", `{"message":"Blocked on the migration number."}`); rec.Code != http.StatusAccepted {
		t.Fatalf("crew -> captain: %d %s", rec.Code, rec.Body)
	}
	// Captain -> crew.
	if rec := post("ton_tt_bot", "/api/threads/"+crew.ID+"/messages", `{"message":"Use 087 and restack on main."}`); rec.Code != http.StatusCreated {
		t.Fatalf("captain -> crew: %d %s", rec.Code, rec.Body)
	}
	waitStarted(crew.ID)

	blocks, err := store.ListBlocksForTurn(ctx, bot.ID, capTurn.ID)
	if err != nil {
		t.Fatal(err)
	}
	var replies []protocol.ChatBlock
	for _, b := range blocks {
		if b.Kind == protocol.BlockKindToolCall && b.ToolName == protocol.CrewReplyToolName {
			replies = append(replies, b)
		}
	}
	if len(replies) != 1 {
		t.Fatalf("captain turn has %d crew reply records, want 1 (blocks=%+v)", len(replies), blocks)
	}
	in := replies[0].Input
	if in["threadId"] != crew.ID || in["threadCode"] != crew.Code || in["via"] != "tell" || in["text"] != "Use 087 and restack on main." {
		t.Fatalf("crew reply input = %+v", in)
	}
	if replies[0].Display != protocol.ToolDisplayHidden {
		t.Fatalf("crew reply display = %q, want hidden", replies[0].Display)
	}
	release()
	_ = coord.WaitThreadIdle(ctx, bot.ID)
	_ = coord.WaitThreadIdle(ctx, crew.ID)

	// A crew brief from the captain's turn: its first turn names the captain as sender.
	rec := post("ton_tt_bot", "/api/threads", `{"title":"Brief crew `+suffix+`","captainId":"`+bot.ID+`","targetId":"`+db.DefaultLocalTargetID+`","cwd":"`+base+`","initialMessage":"Map server packages."}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create crew with brief: %d %s", rec.Code, rec.Body)
	}
	var created protocol.Thread
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), created.ID) })
	_ = coord.WaitThreadIdle(ctx, created.ID)
	turns, err := store.ListTurns(ctx, created.ID)
	if err != nil || len(turns) == 0 {
		t.Fatalf("brief turn missing: %v (%d turns)", err, len(turns))
	}
	src := turns[0].Source
	if src == nil || src.Kind != protocol.MessageSourceThread || src.ThreadID != bot.ID || !src.IsBot {
		t.Fatalf("brief source = %+v, want the captain %s", src, bot.ID)
	}
}

func TestCrewDecisionWording(t *testing.T) {
	if got := crewAnswerText(protocol.QuestionAnswers{"q2": []any{"Postgres", "Redis"}, "q1": "087"}, false); got != "087\nPostgres, Redis" {
		t.Fatalf("crewAnswerText = %q", got)
	}
	if got := crewAnswerText(nil, true); got != "Skipped the question" {
		t.Fatalf("skipped = %q", got)
	}
	if got := crewApprovalText(protocol.ApprovalDecisionDeny); got != "Denied" {
		t.Fatalf("crewApprovalText = %q", got)
	}
	if got := crewPlanText(protocol.PlanDecisionRequestChanges, " split the migration "); got != "Asked for changes to the plan: split the migration" {
		t.Fatalf("crewPlanText = %q", got)
	}
}
