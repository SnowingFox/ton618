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
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, CreatedByUserID: db.DefaultUserID, Cwd: base,
		BotHome: filepath.Join(base, "bot-home"), Title: "ReplyBot " + suffix, TitleSource: "user",
		Harness: protocol.HarnessClaudeCode, IsCaptain: true,
	})
	if err != nil {
		t.Fatalf("CreateThread bot: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), bot.ID) })
	crew, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, CreatedByUserID: db.DefaultUserID, Cwd: base,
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

	// `--done` is for a crew's own captain, and a mark needs a running turn of the captain itself (TON-357).
	for _, tc := range []struct {
		token, path, body string
		want              int
	}{
		{"ton_tt_bot", "/api/threads/" + crew.ID + "/messages", `{"message":"x","done":true}`, http.StatusBadRequest},
		{"ton_tt_crew", "/api/threads/" + bot.ID + "/messages", `{"message":"x","done":true,"noReply":true}`, http.StatusBadRequest},
		{"ton_tt_crew", "/api/threads/" + bot.ID + "/messages", `{"message":"x","now":true,"noReply":true}`, http.StatusBadRequest},
		{"ton_tt_bot", "/api/threads/" + crew.ID + "/messages", `{"message":"it is live","noReply":true}`, http.StatusAccepted},
		{"ton_tt_bot", "/api/threads/" + bot.ID + "/for-owner", ``, http.StatusConflict},
		{"ton_tt_crew", "/api/threads/" + bot.ID + "/for-owner", ``, http.StatusForbidden},
		{"ton_tt_crew", "/api/threads/" + crew.ID + "/for-owner", ``, http.StatusForbidden},
	} {
		if rec := post(tc.token, tc.path, tc.body); rec.Code != tc.want {
			t.Fatalf("%s %s: %d %s, want %d", tc.token, tc.path, rec.Code, rec.Body, tc.want)
		}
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
	// The captain marks that turn for its owner, and asks its owner on an issue. Calls with the token of an
	// earlier turn mark nothing (review of #362, M2).
	tokens["ton_tt_live"] = auth.Principal{Kind: auth.PrincipalTurn, WorkspaceID: db.DefaultWorkspaceID, ThreadID: bot.ID, TurnID: capTurn.ID}
	if rec := post("ton_tt_bot", "/api/threads/"+bot.ID+"/for-owner", ``); rec.Code != http.StatusConflict {
		t.Fatalf("mark from an earlier turn: %d %s", rec.Code, rec.Body)
	}
	if rec := post("ton_tt_live", "/api/threads/"+bot.ID+"/for-owner", ``); rec.Code != http.StatusNoContent {
		t.Fatalf("mark for the owner: %d %s", rec.Code, rec.Body)
	}
	iss, err := store.CreateIssue(ctx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, Title: "Which one?", CaptainID: bot.ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"ton_tt_bot", "ton_tt_live"} {
		if rec := post(token, "/api/issues/"+iss.ID+"/ask", `{"question":"A or B?"}`); rec.Code != http.StatusCreated {
			t.Fatalf("ask with %s: %d %s", token, rec.Code, rec.Body)
		}
	}
	// The CLI on the local server has no turn token: it names its thread and turn.
	for turnID, want := range map[string]int{capTurn.ID: http.StatusNoContent, "tu-b": http.StatusConflict, "": http.StatusConflict} {
		req := httptest.NewRequest(http.MethodPost, "/api/threads/"+bot.ID+"/for-owner", nil)
		req.RemoteAddr, req.Host = "127.0.0.1:50000", "127.0.0.1:8618"
		req.Header.Set(ActingThreadHeader, bot.ID)
		req.Header.Set(ActingTurnHeader, turnID)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("mark by the CLI from turn %q: %d %s, want %d", turnID, rec.Code, rec.Body, want)
		}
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
	var marks []any
	for _, b := range blocks {
		if b.ToolName == protocol.ForOwnerToolName {
			marks = append(marks, b.Input["via"])
		}
		if b.Kind == protocol.BlockKindToolCall && b.ToolName == protocol.CrewReplyToolName {
			replies = append(replies, b)
		}
	}
	if len(marks) != 3 || marks[0] != turn.ForOwnerMarked || marks[1] != turn.ForOwnerAsked || marks[2] != turn.ForOwnerMarked {
		t.Fatalf("marks for the owner = %v", marks)
	}
	if len(replies) != 1 {
		t.Fatalf("captain turn has %d crew reply records, want 1 (blocks=%+v)", len(replies), blocks)
	}
	in := replies[0].Input
	if in["threadId"] != crew.ID || in["via"] != "tell" || in["turnId"] == nil {
		t.Fatalf("crew reply input = %+v", in)
	}
	// H1: ids only. The reply text and the crew's title never enter the captain's turn.
	raw, _ := json.Marshal(in)
	if strings.Contains(string(raw), "Use 087") || strings.Contains(string(raw), crew.Title) {
		t.Fatalf("crew reply record leaks crew content: %s", raw)
	}
	if replies[0].Display != protocol.ToolDisplayHidden {
		t.Fatalf("crew reply display = %q, want hidden", replies[0].Display)
	}
	// The crew turn names its own captain as the sender (M4: relation=captain).
	crewTurns, _ := store.ListTurns(ctx, crew.ID)
	if len(crewTurns) == 0 || crewTurns[0].Source == nil || crewTurns[0].Source.Relation != "captain" {
		t.Fatalf("captain tell to its crew: source = %+v, want relation=captain", crewTurns)
	}
	// The owner (local) resolves the reply text through the crew-access-checked read.
	get := httptest.NewRequest(http.MethodGet, "/api/threads/"+bot.ID+"/crew-replies/"+replies[0].CallID, nil)
	get.RemoteAddr, get.Host = "127.0.0.1:50000", "127.0.0.1:8618"
	got := httptest.NewRecorder()
	router.ServeHTTP(got, get)
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), "Use 087 and restack on main.") || strings.Contains(got.Body.String(), `"private":true`) {
		t.Fatalf("crew reply read: %d %s", got.Code, got.Body)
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
	if src == nil || src.Kind != protocol.MessageSourceThread || src.ThreadID != bot.ID || !src.IsBot || src.Relation != "captain" {
		t.Fatalf("brief source = %+v, want the captain %s", src, bot.ID)
	}
	// M5: the brief carries the exact sender envelope, so "[Sprint 7] ..." survives the strip.
	if want := threadMessageHeader(bot) + "\nMap server packages."; turns[0].UserMessage != want {
		t.Fatalf("brief message = %q, want %q", turns[0].UserMessage, want)
	}
}
