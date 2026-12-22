package turn_test

import (
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

func init() {
	wireDeviceConnection = func(h *node.NodeHub, c *turn.Coordinator) {
		h.SetStreamsHeldHandler(c.DeviceStreamsHeld)
		h.SetStreamsLostHandler(c.DeviceStreamsLost)
	}
}

func (d *deviceTurn) reconnectingEvents() (got []bool) {
	d.store.mu.Lock()
	defer d.store.mu.Unlock()
	for _, rec := range d.store.events["th"] {
		if ev := rec.Event; ev.Type == "turn_waiting" && ev.Reconnecting != nil {
			got = append(got, *ev.Reconnecting)
		}
	}
	return got
}

// The chat says "Reconnecting" during a longer gap, and nothing during a short one.
func TestReconnectingShowsOnlyInALongerGap(t *testing.T) {
	for _, tc := range []struct {
		name  string
		delay time.Duration
		want  int
	}{{"longer gap", 100 * time.Millisecond, 2}, {"short gap", 20 * time.Second, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			defer turn.SetReconnectNoticeDelay(tc.delay)()
			d := startDeviceTurn(t, time.Minute, turn.StartTurnInput{Message: "TOOL"})
			d.until("the tool call", func() bool { return d.sawEvent("tool_call_started") })
			d.drop() // the daemon dials again after 1 s; the tool runs for 2 s
			d.wantCompleted(wordRange(0, 5))
			got := d.reconnectingEvents()
			if len(got) != tc.want || (tc.want == 2 && (!got[0] || got[1])) {
				t.Fatalf("reconnecting events = %v, want %d", got, tc.want)
			}
		})
	}
}

// When the work is given up, the turn says why and its thread takes the next message.
func TestTurnEndsWithAReasonWhenTheDeviceIsGivenUp(t *testing.T) {
	for _, tc := range []struct {
		name  string
		grace time.Duration
		act   func(*deviceTurn)
		want  string
	}{
		{"away for too long", 300 * time.Millisecond, func(d *deviceTurn) { d.srv.cut() }, "stayed offline for too long"},
		{"revoked while away", time.Minute, func(d *deviceTurn) {
			d.srv.cut()
			d.until("the drop", func() bool { _, ok := d.hub.GetNode("device-t"); return !ok })
			d.hub.Disconnect("device-t")
		}, "was disconnected from this workspace"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := startDeviceTurn(t, tc.grace, turn.StartTurnInput{Message: "WAIT"})
			d.until("first words", func() bool { return strings.Contains(d.text(), "w4 ") })
			tc.act(d)
			tr := d.finish()
			if tr.Status != protocol.TurnStatusFailed || tr.ErrorCode != turn.ErrorCodeDeviceOffline || !strings.Contains(tr.ErrorMessage, tc.want) {
				t.Fatalf("turn = %s %s %q", tr.Status, tr.ErrorCode, tr.ErrorMessage)
			}
			d.waitOnline()
			if _, err := d.coord.StartTurn(t.Context(), "th", turn.StartTurnInput{Message: "STEERED"}); err != nil {
				t.Fatalf("next message: %v", err)
			}
			if tr := d.finish(); tr.Status != protocol.TurnStatusCompleted {
				t.Fatalf("next turn = %s %s", tr.Status, tr.ErrorMessage)
			}
		})
	}
}
