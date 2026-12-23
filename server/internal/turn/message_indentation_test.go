package turn

import (
	"context"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Messages sent while the turn is still preparing are queued, then folded into its prompt
// (TON-220): a pasted snippet keeps the indentation of its first line on both steps.
func TestQueuedSteersKeepFirstLineIndentation(t *testing.T) {
	const snippet = "    if ok:\n\n        run()\n    # end"
	reply := &protocol.TurnReplyRef{TurnID: "t0", SenderName: "Ada", Preview: "hi"}
	m := &managedTurn{turnID: "t1"}
	m.openPending()
	c := &Coordinator{active: map[string]*managedTurn{"thr": m}}
	queue := func(text string, replyTo *protocol.TurnReplyRef) bool {
		_, ok, _ := c.queueWhilePreparing(context.Background(), "thr", "", text, nil, nil, "", replyTo)
		return ok
	}
	if queue(" \n\t ", nil) {
		t.Fatal("a message with only whitespace must not be queued")
	}
	if !queue("\n  \n"+snippet+"\n\n", nil) || !queue(snippet, reply) || !queue(" /compact", reply) {
		t.Fatal("messages must be queued while the turn is preparing")
	}
	pending := m.drainPending()
	if len(pending) != 3 || pending[0].text != snippet || pending[2].text != "/compact" {
		t.Fatalf("queued = %+v", pending)
	}
	comment := StartTurnInput{Message: "start"}
	foldPending(context.Background(), nil, "t1", &comment, []pendingSend{{text: "    // note", replyTo: reply}})
	if want := "start\n\n[Replying to Ada: hi]\n    // note"; comment.Message != want {
		t.Fatalf("folded comment = %q, want %q", comment.Message, want)
	}
	in := StartTurnInput{Message: "start"}
	// Folding drops the blank lines around a message by itself.
	pending[0].text = "\n" + snippet + "\n"
	foldPending(context.Background(), nil, "t1", &in, pending)
	want := "start\n\n" + snippet + "\n\n[Replying to Ada: hi]\n" + snippet + "\n\n/compact"
	if in.Message != want {
		t.Fatalf("folded prompt = %q, want %q", in.Message, want)
	}
}
