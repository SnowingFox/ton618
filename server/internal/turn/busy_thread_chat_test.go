package turn_test

import (
	"context"
	"slices"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// A chat writes twice, and the agent doesn't take the second message while it works. Each of the two turns
// then has one answer, for its own message (TON-381, TON-395).
func TestQueuedChatMessageGetsItsOwnAnswer(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	th := e.thread(true)
	conn, err := e.store.CreateConnector(ctx, protocol.Connector{WorkspaceID: e.ws, Kind: protocol.ConnectorKindGitHub, Name: "x", BotID: th.ID, GitHub: &protocol.GitHubConnectorConfig{Repos: []string{"a/b"}}})
	if err != nil {
		t.Fatal(err)
	}
	conv, err := e.store.UpsertExternalConversation(ctx, protocol.ExternalConversation{ConnectorID: conn.ID, ExternalKey: "x", ThreadID: th.ID})
	if err != nil {
		t.Fatal(err)
	}
	r := &busyRunner{started: make(chan *busyTurn, 4), finish: make(chan struct{}, 4)}
	reg := harness.NewRegistry(nil)
	reg.Register(r)
	c := turn.NewCoordinator(e.store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	t.Cleanup(func() { e.stop(c) })
	ask := func(id string) turn.SendResult {
		t.Helper()
		res, err := c.SendOrSteer(ctx, th.ID, turn.StartTurnInput{Message: id, UserID: db.DefaultUserID,
			Source: &protocol.MessageSource{Kind: protocol.MessageSourceConnector, Via: "github", ConversationID: conv.ID, ExternalMessageID: id}})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	ask("om_1")
	(<-r.started).set(false, harness.ErrInputRefused)
	if res := ask("om_2"); res.Queued == nil {
		t.Fatalf("second message = %+v, want it queued", res)
	}
	r.finish <- struct{}{}
	<-r.started
	r.finish <- struct{}{}
	if err := c.WaitAllIdle(ctx); err != nil {
		t.Fatal(err)
	}
	rows, err := e.store.Pool().Query(ctx, `SELECT t.user_message || ' -> ' || (a.content->'messageIds')::text FROM chat_answers a JOIN turns t ON t.id = a.turn_id WHERE t.thread_id = $1 ORDER BY t.turn_index`, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		got = append(got, s)
	}
	if want := []string{`om_1 -> ["om_1"]`, `om_2 -> ["om_2"]`}; !slices.Equal(got, want) {
		t.Fatalf("answers = %q, want %q", got, want)
	}
}
