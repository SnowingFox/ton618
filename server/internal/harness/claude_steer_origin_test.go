package harness_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

const tinyPNGDataURL = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

func pngAttachment(id string) protocol.TurnAttachment {
	return protocol.TurnAttachment{ID: id, Kind: "image", Name: "image.png", MimeType: "image/png", DataURL: tinyPNGDataURL}
}

// steerQueueCLI is a Claude Code stand-in that keeps the main agent busy on a tool call, queues
// every steer frame it receives (answering cancel_async_message like the real CLI), and once
// `want` user frames have arrived takes in the ones still queued in a single model request.
type steerQueueCLI struct {
	want  int
	ready chan struct{}

	mu        sync.Mutex
	frames    []map[string]any
	cancelled map[string]bool
}

func newSteerQueueCLI(want int) *steerQueueCLI {
	return &steerQueueCLI{want: want, ready: make(chan struct{}), cancelled: map[string]bool{}}
}

func (c *steerQueueCLI) handler(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
	sc := bufio.NewScanner(stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for i := 0; i < 2 && sc.Scan(); i++ { // initialize + prompt
	}
	writeJSON(stdout, map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
		map[string]any{"type": "tool_use", "id": "call_busy", "name": "Bash", "input": map[string]any{"command": "make test"}},
	}}})
	close(c.ready)
	for sc.Scan() {
		var frame map[string]any
		if json.Unmarshal(sc.Bytes(), &frame) != nil {
			continue
		}
		switch frame["type"] {
		case "control_request":
			reqID, _ := frame["request_id"].(string)
			req, _ := frame["request"].(map[string]any)
			resp := map[string]any{}
			if req["subtype"] == "cancel_async_message" {
				uid, _ := req["message_uuid"].(string)
				c.mu.Lock()
				c.cancelled[uid] = true
				c.mu.Unlock()
				writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": uid, "state": "cancelled"})
				resp["cancelled"] = true
			}
			writeJSON(stdout, map[string]any{"type": "control_response", "response": map[string]any{
				"subtype": "success", "request_id": reqID, "response": resp,
			}})
		case "user":
			c.mu.Lock()
			c.frames = append(c.frames, frame)
			done := len(c.frames) >= c.want
			c.mu.Unlock()
			if !done {
				continue
			}
			queued := c.queuedUUIDs()
			for _, uid := range queued {
				writeJSON(stdout, map[string]any{"type": "command_lifecycle", "command_uuid": uid, "state": "started"})
			}
			writeJSON(stdout, map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
				map[string]any{"type": "text", "text": "Looking into both."},
			}}})
			writeJSON(stdout, map[string]any{"type": "result", "subtype": "success", "is_error": false,
				"num_turns": 1, "stop_reason": "end_turn", "user_message_uuids": queued})
			return nil
		}
	}
	return nil
}

// queuedUUIDs lists the steer frames still queued (not withdrawn by cancel_async_message).
func (c *steerQueueCLI) queuedUUIDs() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, f := range c.frames {
		if uid, _ := f["uuid"].(string); uid != "" && !c.cancelled[uid] {
			out = append(out, uid)
		}
	}
	return out
}

func (c *steerQueueCLI) cancelCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.cancelled)
}

// frameText returns the text and image count of the user frame with uuid.
func (c *steerQueueCLI) frameText(uuid string) (string, int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, f := range c.frames {
		if f["uuid"] != uuid {
			continue
		}
		msg, _ := f["message"].(map[string]any)
		switch content := msg["content"].(type) {
		case string:
			return content, 0, true
		case []any:
			var text string
			images := 0
			for _, raw := range content {
				blk, _ := raw.(map[string]any)
				switch blk["type"] {
				case "image":
					images++
				case "text":
					text, _ = blk["text"].(string)
				}
			}
			return text, images, true
		}
	}
	return "", 0, false
}

func startSteerQueueTurn(t *testing.T, cli *steerQueueCLI) (harness.SteerableTurn, harness.ActiveTurn, func() []protocol.StreamEvent) {
	t.Helper()
	var mu sync.Mutex
	var steered []protocol.StreamEvent
	active, err := harness.NewClaudeRunner(nil).StartTurn(context.Background(), &mockExecTarget{handler: cli.handler},
		harness.TurnRequest{ThreadID: "thr-ton332", TurnID: "turn-ton332", Prompt: "ship wave 1"},
		harness.Callbacks{OnEvent: func(ev protocol.StreamEvent) {
			if ev.Type == "turn_steered" {
				mu.Lock()
				steered = append(steered, ev)
				mu.Unlock()
			}
		}})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	select {
	case <-cli.ready:
	case <-time.After(3 * time.Second):
		t.Fatal("CLI never started its tool call")
	}
	return active.(harness.SteerableTurn), active, func() []protocol.StreamEvent {
		mu.Lock()
		defer mu.Unlock()
		return append([]protocol.StreamEvent(nil), steered...)
	}
}

func waitSteerQueueTurn(t *testing.T, active harness.ActiveTurn) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		_, _ = active.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("turn never finished")
	}
}

// TON-332: the owner's steer (text + image) and a crew thread's message that are both still queued
// in Claude Code must stay two messages. Folding them made one turn_steered with the owner's text
// and image under the crew thread's source, and the transcript drew it as a one-line
// "Message from TH-2783" row: the owner's message disappeared.
func TestClaudeSteerNeverFoldsAPersonAndAnAgentTogether(t *testing.T) {
	cli := newSteerQueueCLI(2)
	st, active, events := startSteerQueueTurn(t, cli)

	humanText := "我看这些节点流转的也不是很及时啊，咋回事"
	crewText := "[message from TH-2783 \"Security & code review: PR #294\"]\nPR #294 head daee70ee is CONFLICTING against main."
	if _, err := st.SteerWithOptions(context.Background(), harness.SteerInput{
		SteerID: "s-human", Text: humanText, Attachments: []protocol.TurnAttachment{pngAttachment("img-37")},
		FromPerson: true, Origin: "person:",
	}); err != nil {
		t.Fatalf("human steer: %v", err)
	}
	if _, err := st.SteerWithOptions(context.Background(), harness.SteerInput{
		SteerID: "s-crew", Text: crewText, Origin: "thread:crew-2783",
	}); err != nil {
		t.Fatalf("crew steer: %v", err)
	}
	waitSteerQueueTurn(t, active)

	if n := cli.cancelCount(); n != 0 {
		t.Fatalf("the owner's queued steer was withdrawn to fold it into the crew message (%d cancel_async_message)", n)
	}
	if text, images, ok := cli.frameText("s-human"); !ok || text != humanText || images != 1 {
		t.Fatalf("owner frame = %q images=%d ok=%v, want the owner's own text and image", text, images, ok)
	}
	if text, images, ok := cli.frameText("s-crew"); !ok || text != crewText || images != 0 {
		t.Fatalf("crew frame = %q images=%d ok=%v, want only the crew message", text, images, ok)
	}

	got := events()
	if len(got) != 2 {
		t.Fatalf("want 2 turn_steered (owner, crew), got %d: %+v", len(got), got)
	}
	human, crew := got[0], got[1]
	if human.SteerID != "s-human" || human.SteerText != humanText || len(human.Attachments) != 1 || human.Attachments[0].ID != "img-37" {
		t.Fatalf("owner steer event = %+v", human)
	}
	if crew.SteerID != "s-crew" || crew.SteerText != crewText || len(crew.Attachments) != 0 {
		t.Fatalf("crew steer event = %+v", crew)
	}
	for _, ev := range got {
		if len(ev.MergedSteerIDs) > 0 {
			t.Fatalf("separate steers must not claim to be merged: %+v", ev)
		}
	}
}

// Steers from the same sender still reach Claude as one frame (one model request instead of
// several), but each one is reported on its own turn_steered with its own text and images, so
// the transcript shows every message the way it was sent.
func TestClaudeSteerFoldsOneSendersSteersButReportsEachOne(t *testing.T) {
	cli := newSteerQueueCLI(2)
	st, active, events := startSteerQueueTurn(t, cli)

	if _, err := st.SteerWithOptions(context.Background(), harness.SteerInput{
		SteerID: "s1", Text: "first point", Attachments: []protocol.TurnAttachment{pngAttachment("img-1")},
		FromPerson: true, Origin: "person:u-owner",
	}); err != nil {
		t.Fatalf("steer 1: %v", err)
	}
	if _, err := st.SteerWithOptions(context.Background(), harness.SteerInput{
		SteerID: "s2", Text: "second point", FromPerson: true, Origin: "person:u-owner",
	}); err != nil {
		t.Fatalf("steer 2: %v", err)
	}
	waitSteerQueueTurn(t, active)

	if n := cli.cancelCount(); n != 1 {
		t.Fatalf("same-sender steers should fold into one frame (1 cancel), got %d", n)
	}
	if text, images, ok := cli.frameText("s2"); !ok || text != "first point\n\nsecond point" || images != 1 {
		t.Fatalf("folded frame = %q images=%d ok=%v", text, images, ok)
	}
	got := events()
	if len(got) != 2 {
		t.Fatalf("want one turn_steered per steer, got %d: %+v", len(got), got)
	}
	if got[0].SteerID != "s1" || got[0].SteerText != "first point" || len(got[0].Attachments) != 1 {
		t.Fatalf("steer 1 event = %+v", got[0])
	}
	if got[1].SteerID != "s2" || got[1].SteerText != "second point" || len(got[1].Attachments) != 0 {
		t.Fatalf("steer 2 event = %+v", got[1])
	}
	if strings.Contains(got[0].SteerText, "second") || strings.Contains(got[1].SteerText, "first") {
		t.Fatalf("each event must carry only its own text: %+v", got)
	}
}
