package turn

import (
	"context"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// gatherFor is how long the pieces of a tool call's input and output are put together before they are stored and sent. An agent
// writes up to 60 of them a second, and each was a row of the event log: 9 of 10 rows, 17 million on one computer (TON-635). In
// steps of a tenth of a second the page looks the same, with a fortieth of the rows.
const gatherFor = 100 * time.Millisecond

// gathered is the part of one call that waits.
type gathered struct {
	ev    protocol.StreamEvent
	at    time.Time
	timer *time.Timer
}

// onlyPieces: ev has nothing but more of a tool call's input, or of what the tool printed.
func onlyPieces(ev protocol.StreamEvent) bool {
	return ev.Type == "tool_call_delta" && len(ev.Input) == 0 && ev.Status == "" && (ev.InputDelta != "") != (ev.OutputDelta != "")
}

// StoreEveryPiece stores each piece at once, for tests that look at the log after every event.
func (n *Normalizer) StoreEveryPiece() {
	n.emitMu.Lock()
	n.everyPiece = true
	n.emitMu.Unlock()
}

// samePlace: a and b are pieces of one text. Input and output never share an event: the pieces of the input leave the log some
// days after the turn (TON-562), and what a tool printed stays.
func samePlace(a, b protocol.StreamEvent) bool {
	return a.TurnID == b.TurnID && a.BlockID == b.BlockID && a.CallID == b.CallID && (a.InputDelta != "") == (b.InputDelta != "")
}

// gather keeps ev back when a piece of the same text was sent just now. Callers hold emitMu and have sent what waits of others.
func (n *Normalizer) gather(ev protocol.StreamEvent) (kept bool) {
	if !onlyPieces(ev) || n.everyPiece {
		return false
	}
	if g := n.waits; g != nil {
		g.ev.InputDelta, g.ev.OutputDelta = g.ev.InputDelta+ev.InputDelta, g.ev.OutputDelta+ev.OutputDelta
		return true
	}
	if !samePlace(n.lastPiece, ev) || time.Since(n.lastPieceAt) >= gatherFor {
		n.lastPiece, n.lastPieceAt = ev, time.Now()
		return false // the first one shows at once
	}
	g := &gathered{ev: ev, at: time.Now()}
	n.waits = g
	g.timer = time.AfterFunc(gatherFor-time.Since(n.lastPieceAt), func() {
		n.emitMu.Lock()
		defer n.emitMu.Unlock()
		if n.waits == g {
			n.sendGathered(context.Background())
		}
	})
	return true
}

// sendGathered sends what waits. Everything that comes after it, and the end of the turn, calls it first. Callers hold emitMu.
func (n *Normalizer) sendGathered(ctx context.Context) {
	g := n.waits
	if g == nil {
		return
	}
	g.timer.Stop()
	n.waits, n.lastPieceAt = nil, time.Now()
	_, _ = n.put(ctx, &emitted{ev: g.ev, at: g.at})
}
