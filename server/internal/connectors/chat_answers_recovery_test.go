package connectors

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// later makes every delivery of the group look n days older.
func (g *chatGroup) later(days int) {
	g.t.Helper()
	if _, err := g.store.Pool().Exec(context.Background(), `UPDATE chat_answers SET created_at = created_at - make_interval(days => $2),
		settled_at = settled_at - make_interval(days => $2) WHERE conversation_id = $1`, g.conv.ID, days); err != nil {
		g.t.Fatal(err)
	}
}

// Nobody in a group wants an answer from last week: after a day it isn't sent any more, and the thread says so once.
func TestOldAnswerIsNotSent(t *testing.T) {
	g := newChatGroup(t)
	m := g.server()
	tr := g.turn()
	g.end(tr, "All green.")
	g.later(1)
	for range 3 {
		g.round(m)
		g.due()
	}
	g.said()
	if got := g.lines(tr); len(got) != 1 || !strings.Contains(got[0], "could not be sent: it is more than a day old") {
		t.Fatalf("the thread says %q", got)
	}
}

// Clean-up keeps the captain's reply while the text of its turn could still follow it into the group.
func TestCleanUpDoesNotBringBackTheTextOfTheTurn(t *testing.T) {
	g := newChatGroup(t)
	ctx := context.Background()
	m := g.server()
	tr := g.turn()
	prune := func(status protocol.TurnStatus) {
		t.Helper()
		if _, err := g.store.Pool().Exec(ctx, `UPDATE turns SET status = $2 WHERE id = $1`, tr.ID, status); err != nil {
			t.Fatal(err)
		}
		if err := g.store.PruneChatAnswers(ctx, answersKept); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := g.reply(m, tr, "captain's answer"); err != nil {
		t.Fatal(err)
	}
	g.later(8)
	prune(protocol.TurnStatusRunning)
	g.end(tr, "turn summary") // new, so its age doesn't stop it
	prune(protocol.TurnStatusCompleted)
	g.round(g.server())
	g.said("captain's answer")
	if got := g.lines(tr); len(got) != 0 {
		t.Fatalf("the thread says %q", got)
	}
	g.later(8)
	prune(protocol.TurnStatusCompleted)
	var left int
	if err := g.store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM chat_answers WHERE turn_id = $1`, tr.ID).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d rows left, %v", left, err)
	}
}

type noSettlement struct{ Store }

func (s noSettlement) SettleChatAnswer(ctx context.Context, a db.ChatAnswer, why string) error {
	if a.Own {
		return errors.New("settlement unavailable")
	}
	return s.Store.SettleChatAnswer(ctx, a, why)
}

// Every message is noted as sent, only the end of the delivery is not: it arrived.
func TestCompleteReplyIsNotCalledAFailure(t *testing.T) {
	g := newChatGroup(t)
	m := g.server()
	m.deps.Store = noSettlement{m.deps.Store}
	tr := g.turn()
	if _, err := g.reply(m, tr, "all sent"); err != nil {
		t.Fatal(err)
	}
	g.end(tr, "summary")
	g.due()
	g.round(g.server())
	g.said("all sent")
	if got := g.lines(tr); len(got) != 0 {
		t.Fatalf("the thread says %q", got)
	}
}

// The line in the thread says how to send the rest, also when the reason is long, and goes when it is sent.
func TestLineAboutAReplyThatBrokeOff(t *testing.T) {
	g := newChatGroup(t)
	m := g.server()
	tr := g.turn()
	g.lark.onReply = func(content, _ string) error {
		if strings.Contains(content, "TWO") {
			return errors.New("refused " + strings.Repeat("x", 500))
		}
		return nil
	}
	id, err := g.reply(m, tr, threeParts())
	if err == nil || id == "" {
		t.Fatal("want an incomplete reply")
	}
	g.end(tr, "summary")
	g.round(m)
	if got := g.lines(tr); len(got) != 1 || !strings.Contains(got[0], "(1 of 3 messages are): `ton connectors reply "+g.conv.ID+" --retry "+id+"`") {
		t.Fatalf("the thread says %.400q", got)
	}
	g.lark.onReply = nil
	if _, err := m.RetryReply(context.Background(), g.conv.ID, id); err != nil {
		t.Fatal(err)
	}
	g.said("ONE", "TWO", "THREE")
	if got := g.lines(tr); len(got) != 0 {
		t.Fatalf("after the retry the thread still says %.300q", got)
	}
}

// A retry leaves the typing sign of a newer question alone.
func TestRetryLeavesANewerTypingSign(t *testing.T) {
	g := newChatGroup(t)
	m := g.server()
	g.lark.onReply = func(string, string) error { return errors.New("refused") }
	id, err := g.reply(m, g.turn(), "first reply")
	if err == nil || id == "" {
		t.Fatal("want an incomplete reply")
	}
	g.lark.onReply = nil
	newer := g.conv.Meta.ReplyToMessageID
	m.rememberTyping(g.conv.ID, ChatTypingHandle{MessageID: newer, ReactionID: "newer"})
	if _, err := m.RetryReply(context.Background(), g.conv.ID, id); err != nil {
		t.Fatal(err)
	}
	g.said("first reply")
	if _, ok := m.takeTyping(g.conv.ID, newer); !ok {
		t.Fatal("the retry took the typing sign of a newer message")
	}
}
