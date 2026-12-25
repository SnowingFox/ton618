package connectors

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
)

func TestAnAgentsReplyHasNoToken(t *testing.T) {
	const token = "ghs_A1b2A1b2A1b2A1b2A1b2A1b2A1b2A1b2A1b2"
	g := newChatGroup(t)
	m := g.server()
	tr := g.turn()
	if _, err := g.reply(m, tr, "It is "+token+"."); err != nil {
		t.Fatal(err)
	}
	g.said(hiddentoken.ShownGitHub)
	var stored, logged string
	if err := g.store.Pool().QueryRow(context.Background(), `SELECT content::text FROM chat_answers WHERE turn_id = $1`, tr.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	msgs, err := g.store.ListConversationMessages(context.Background(), g.conv.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(msgs)
	logged = string(raw)
	for what, s := range map[string]string{"stored": stored, "logged": logged, "sent": g.lark.replies[0].content} {
		if strings.Contains(s, "A1b2") {
			t.Errorf("%s: %s", what, s)
		}
	}

	// What a person writes there goes out as it is.
	if _, err := m.ReplyWith(context.Background(), g.conv.ID, ReplyInput{Text: "mine " + token, FromOwner: true}); err != nil {
		t.Fatal(err)
	}
	g.said(hiddentoken.ShownGitHub, "mine "+token)
}
