package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// An answer gets one topic, once, only for the person who sent the message in a thread nobody else
// can see. Every other caller gets a reason and never the message.
func TestClaimAnswerAd(t *testing.T) {
	f := newInviteLinkFixture(t)
	nia, ws := f.users["nia"].ID, f.personal["nia"].ID
	thread := func(ws, creator string, change func(*protocol.Thread)) protocol.Thread {
		t.Helper()
		id := randomHex(6)
		if _, err := f.store.UpsertNode(f.ctx, protocol.NodeInfo{ID: "node-" + id, WorkspaceID: ws, Name: "Node", Kind: "daemon", Access: "shared", Status: protocol.NodeStatusOnline}); err != nil {
			t.Fatalf("node: %v", err)
		}
		if _, err := f.store.CreateTarget(f.ctx, protocol.ExecutionTarget{ID: "tgt-" + id, WorkspaceID: ws, NodeID: "node-" + id, Name: "Target", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline}); err != nil {
			t.Fatalf("target: %v", err)
		}
		in := protocol.Thread{WorkspaceID: ws, TargetID: "tgt-" + id, CreatedByUserID: creator, Visibility: "private", Title: "Ad", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle}
		if change != nil {
			change(&in)
		}
		th, err := f.store.CreateThread(f.ctx, in)
		if err != nil {
			t.Fatalf("thread: %v", err)
		}
		return th
	}
	turn := func(th protocol.Thread, sender, message string, change func(*protocol.TurnRecord)) string {
		t.Helper()
		in := protocol.TurnRecord{ID: "turn-" + randomHex(8), ThreadID: th.ID, UserID: sender, UserMessage: message, Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusCompleted}
		if change != nil {
			change(&in)
		}
		out, err := f.store.CreateTurn(f.ctx, in)
		if err != nil {
			t.Fatalf("turn: %v", err)
		}
		return out.ID
	}
	claim := func(who string, th protocol.Thread, turnID string) string {
		t.Helper()
		rec := f.do(who, http.MethodPost, "/api/threads/"+th.ID+"/turns/"+turnID+"/ad-claim", map[string]any{})
		var out adClaim
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("claim: %d %s", rec.Code, rec.Body)
		}
		if strings.Contains(rec.Body.String(), "secret-word") {
			t.Fatalf("the message leaked: %s", rec.Body)
		}
		if out.Topic != "" {
			return out.Topic
		}
		return out.Reason
	}
	want := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s: got %q, want %q", what, got, want)
		}
	}
	const message, topic = "set up a postgres database, secret-word", "Databases for a web app"

	mine := thread(ws, nia, nil)
	id := turn(mine, nia, message, nil)
	want("somebody else", claim("ola", mine, id), "not_here")
	want("my finished answer", claim("nia", mine, id), topic)
	want("the same answer again", claim("nia", mine, id), "not_here")
	running := turn(mine, nia, message, func(r *protocol.TurnRecord) { r.Status = protocol.TurnStatusRunning })
	want("an older answer", claim("nia", mine, id), "not_here")
	want("the newest answer as it ends", claim("nia", mine, running), topic)

	want("no topic", claim("nia", mine, turn(mine, nia, "rename this function", nil)), "no_topic")
	want("personal", claim("nia", mine, turn(mine, nia, "database for my therapist", nil)), "no_topic")
	want("failed", claim("nia", mine, turn(mine, nia, message, func(r *protocol.TurnRecord) { r.Status = protocol.TurnStatusFailed })), "not_here")
	want("sent by somebody else", claim("nia", mine, turn(mine, f.users["ola"].ID, message, nil)), "not_here")
	want("sent by an integration", claim("nia", mine, turn(mine, nia, message, func(r *protocol.TurnRecord) { r.Source = &protocol.MessageSource{Kind: "connector"} })), "not_here")
	other := thread(ws, nia, nil)
	want("a turn of another thread", claim("nia", other, turn(mine, nia, message, nil)), "not_here")
	captain := thread(ws, nia, func(th *protocol.Thread) { th.IsCaptain = true })
	want("a captain", claim("nia", captain, turn(captain, nia, message, nil)), "not_here")

	olive := f.users["olive"].ID
	open := thread(f.team.ID, olive, func(th *protocol.Thread) { th.Visibility = "workspace" })
	want("open in a team", claim("olive", open, turn(open, olive, message, nil)), "not_here")
	shared := thread(f.team.ID, olive, func(th *protocol.Thread) { th.EditorUserIDs = []string{f.users["max"].ID} })
	want("shared with an editor", claim("olive", shared, turn(shared, olive, message, nil)), "not_here")
}

func TestAnswerAdLimits(t *testing.T) {
	f := newInviteLinkFixture(t)
	if _, err := f.store.Pool().Exec(f.ctx, `DELETE FROM ad_claims`); err != nil {
		t.Fatal(err)
	}
	take := func(turn, user string, want db.AdClaimResult) {
		t.Helper()
		got, err := f.store.ClaimAnswerAd(f.ctx, turn, user, 2, 3)
		if err != nil || got != want {
			t.Errorf("%s for %s: got %q %v, want %q", turn, user, got, err, want)
		}
	}
	take("a1", "ann", db.AdClaimed)
	take("a1", "ann", db.AdAlreadyAsked)
	take("a2", "ann", db.AdClaimed)
	take("a3", "ann", db.AdLimitReached)
	take("b1", "bob", db.AdClaimed)
	take("b2", "bob", db.AdLimitReached)
	if _, err := f.store.Pool().Exec(f.ctx, `UPDATE ad_claims SET day = day - 3`); err != nil {
		t.Fatal(err)
	}
	take("a4", "ann", db.AdClaimed)
	var left int
	if err := f.store.Pool().QueryRow(f.ctx, `SELECT COUNT(*) FROM ad_claims`).Scan(&left); err != nil || left != 1 {
		t.Errorf("old claims stay: %d %v", left, err)
	}

	// Many at once never get more than the limit.
	results := make(chan db.AdClaimResult, 12)
	for i := range 12 {
		go func() {
			got, _ := f.store.ClaimAnswerAd(f.ctx, "c"+string(rune('a'+i)), "cyd", 4, 100)
			results <- got
		}()
	}
	claimed := 0
	for range 12 {
		if <-results == db.AdClaimed {
			claimed++
		}
	}
	if claimed != 4 {
		t.Errorf("12 at once: %d claimed, want 4", claimed)
	}
}
