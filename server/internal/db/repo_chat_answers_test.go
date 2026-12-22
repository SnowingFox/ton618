package db_test

import (
	"context"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// How a turn ended and what it says in a chat are stored together. With only the answer stored, a restart
// would let the turn go on and answer a second time.
func TestTurnEndAndChatAnswerAreStoredTogether(t *testing.T) {
	store, th := holdStore(t)
	ctx := context.Background()
	tr, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "hi", Status: protocol.TurnStatusRunning})
	if err != nil {
		t.Fatal(err)
	}
	c, err := store.CreateConnector(ctx, protocol.Connector{WorkspaceID: th.WorkspaceID, Kind: protocol.ConnectorKindGitHub, Name: "x", BotID: th.ID, GitHub: &protocol.GitHubConnectorConfig{Repos: []string{"a/b"}}})
	if err != nil {
		t.Fatal(err)
	}
	conv, err := store.UpsertExternalConversation(ctx, protocol.ExternalConversation{ConnectorID: c.ID, ExternalKey: "x", ThreadID: th.ID})
	if err != nil {
		t.Fatal(err)
	}
	src := &protocol.MessageSource{Kind: protocol.MessageSourceConnector, ConversationID: conv.ID}
	answers := db.ChatAnswersFor(th, tr.ID, db.ChatAnswerCompleted, "done", "", src)
	state := func() (string, int) {
		t.Helper()
		var status string
		var n int
		if err := store.Pool().QueryRow(ctx, `SELECT status, (SELECT COUNT(*) FROM chat_answers WHERE ending->>'turnId' = $1) FROM turns WHERE id = $1`, tr.ID).Scan(&status, &n); err != nil {
			t.Fatal(err)
		}
		return status, n
	}
	// The database goes away between the two writes.
	if _, err := store.Pool().Exec(ctx, `ALTER TABLE chat_answers RENAME TO chat_answers_away`); err != nil {
		t.Fatal(err)
	}
	err = store.EndTurnWithAnswers(ctx, tr.ID, protocol.TurnStatusCompleted, "", "", nil, answers)
	if _, back := store.Pool().Exec(ctx, `ALTER TABLE chat_answers_away RENAME TO chat_answers`); back != nil {
		t.Fatal(back)
	}
	if status, n := state(); err == nil || status != "running" || n != 0 {
		t.Fatalf("after a failed end: %q, %d answers, %v", status, n, err)
	}
	for range 2 { // again after a lost answer from the database
		if err := store.EndTurnWithAnswers(ctx, tr.ID, protocol.TurnStatusCompleted, "", "", nil, answers); err != nil {
			t.Fatal(err)
		}
	}
	if status, n := state(); status != "completed" || n != 1 {
		t.Fatalf("after the end: %q, %d answers", status, n)
	}
}
