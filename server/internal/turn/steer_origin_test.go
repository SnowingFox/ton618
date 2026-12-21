package turn_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

const ton332PNG = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

// busyClaudeCLI is a Claude Code stand-in: the main agent sits on a tool call while steers queue
// (cancel_async_message is honoured like the real CLI); once `want` steer frames arrived it
// takes in every frame still queued in one model request and finishes the turn.
type busyClaudeCLI struct {
	want int
	busy chan struct{}

	mu        sync.Mutex
	steers    []string
	cancelled map[string]bool
}

func (c *busyClaudeCLI) handle(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout io.Writer) error {
	write := func(v any) {
		b, _ := json.Marshal(v)
		_, _ = stdout.Write(append(b, '\n'))
	}
	sc := bufio.NewScanner(stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	var initUUID string
	for i := 0; i < 2 && sc.Scan(); i++ {
		var f map[string]any
		if json.Unmarshal(sc.Bytes(), &f) == nil && f["type"] == "user" {
			initUUID, _ = f["uuid"].(string)
		}
	}
	write(map[string]any{"type": "command_lifecycle", "command_uuid": initUUID, "state": "started"})
	write(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
		map[string]any{"type": "tool_use", "id": "toolu_busy", "name": "Bash", "input": map[string]any{"command": "make test"}},
	}}})
	close(c.busy)
	for sc.Scan() {
		var f map[string]any
		if json.Unmarshal(sc.Bytes(), &f) != nil {
			continue
		}
		switch f["type"] {
		case "control_request":
			reqID, _ := f["request_id"].(string)
			req, _ := f["request"].(map[string]any)
			resp := map[string]any{}
			if req["subtype"] == "cancel_async_message" {
				uid, _ := req["message_uuid"].(string)
				c.mu.Lock()
				c.cancelled[uid] = true
				c.mu.Unlock()
				write(map[string]any{"type": "command_lifecycle", "command_uuid": uid, "state": "cancelled"})
				resp["cancelled"] = true
			}
			write(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": reqID, "response": resp}})
		case "user":
			uid, _ := f["uuid"].(string)
			c.mu.Lock()
			c.steers = append(c.steers, uid)
			ready := len(c.steers) >= c.want
			var queued []string
			if ready {
				for _, id := range c.steers {
					if !c.cancelled[id] {
						queued = append(queued, id)
					}
				}
			}
			c.mu.Unlock()
			if !ready {
				continue
			}
			for _, id := range queued {
				write(map[string]any{"type": "command_lifecycle", "command_uuid": id, "state": "started"})
			}
			write(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
				map[string]any{"type": "text", "text": "Checking the flow timing and the PR conflict."},
			}}})
			write(map[string]any{"type": "result", "subtype": "success", "is_error": false, "num_turns": 2,
				"stop_reason": "end_turn", "user_message_uuids": append([]string{initUUID}, queued...)})
			return nil
		}
	}
	return nil
}

// TON-332 end to end: while a captain turn runs, the owner steers with text + an image and a crew
// thread messages the captain (`ton threads tell`) before Claude takes either in. Both must be
// broadcast live and persisted as two steer blocks: the owner's with its own text, image and no
// source; the crew's with its header and source. Folding them left the owner's message and image
// inside the crew row, invisible in the transcript (TH-74 turn 1aa789fa).
func TestOwnerSteerAndCrewMessageStayTwoSteerBlocks(t *testing.T) {
	pg, wsID := cloudFixture(t)
	ctx := context.Background()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	nodeID := "node-ton332-" + suffix
	if _, err := pg.UpsertNode(ctx, protocol.NodeInfo{ID: nodeID, WorkspaceID: wsID, Name: "Mac", Kind: "device", Access: "shared", Status: protocol.NodeStatusOnline}); err != nil {
		t.Fatal(err)
	}
	tgt, err := pg.CreateTarget(ctx, protocol.ExecutionTarget{ID: "tgt-ton332-" + suffix, WorkspaceID: wsID, NodeID: nodeID, Name: "Mac", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline})
	if err != nil {
		t.Fatal(err)
	}
	captain, err := pg.CreateThread(ctx, protocol.Thread{WorkspaceID: wsID, TargetID: tgt.ID, Cwd: "/repo", Title: "ton618", TitleSource: "user", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}

	cli := &busyClaudeCLI{want: 2, busy: make(chan struct{}), cancelled: map[string]bool{}}
	reg := harness.NewRegistry(nil)
	reg.Register(harness.NewClaudeRunner(nil))
	bc := &captureBroadcaster{}
	coord := turn.NewCoordinator(pg, stubNodeResolver{rt: &stubNodeRuntime{tgt: &streamExecTarget{handler: cli.handle}}}, reg, bc, nil)

	rec, err := coord.StartTurn(ctx, captain.ID, turn.StartTurnInput{Message: "Ship wave 1"})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	select {
	case <-cli.busy:
	case <-time.After(5 * time.Second):
		t.Fatal("turn never got busy")
	}

	humanText := "我看这些节点流转的也不是很及时啊，咋回事"
	human, err := coord.SendOrSteer(ctx, captain.ID, turn.StartTurnInput{
		Message:     humanText,
		Attachments: []protocol.TurnAttachment{{ID: "att-img37", Kind: "image", Name: "image.png", MimeType: "image/png", DataURL: ton332PNG}},
	})
	if err != nil || human.Steer == nil {
		t.Fatalf("owner steer: %+v %v", human, err)
	}
	crewText := "[message from TH-2783 \"Security & code review: PR #294\"]\nPR #294 head daee70ee is CONFLICTING against main."
	crewSource := &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: "crew-2783", ThreadCode: "TH-2783", Title: "Security & code review: PR #294"}
	crew, err := coord.SendOrSteer(ctx, captain.ID, turn.StartTurnInput{Message: crewText, AutoWake: true, Source: crewSource})
	if err != nil || crew.Steer == nil {
		t.Fatalf("crew steer: %+v %v", crew, err)
	}
	if err := coord.WaitThreadIdle(ctx, captain.ID); err != nil {
		t.Fatalf("WaitThreadIdle: %v", err)
	}

	// Live: what the WebSocket delivered.
	bc.mu.Lock()
	var live []protocol.StreamEvent
	for _, ev := range bc.threadEv {
		if ev.Type == "turn_steered" && ev.ThreadID == captain.ID {
			live = append(live, ev.Event)
		}
	}
	bc.mu.Unlock()
	if len(live) == 2 && (!live[0].FromPerson || live[1].FromPerson) {
		t.Fatalf("live: the owner's steer must carry fromPerson and the crew steer must not: %v / %v", live[0].FromPerson, live[1].FromPerson)
	}
	assertOwnerAndCrewSteers(t, "live turn_steered", humanText, crewText, human.Steer.SteerID, crew.Steer.SteerID,
		func(i int) (string, string, []protocol.TurnAttachment, *protocol.MessageSource, []string) {
			ev := live[i]
			return ev.SteerID, ev.SteerText, ev.Attachments, ev.Source, ev.MergedSteerIDs
		}, len(live))

	// Reload: what GET /threads/{id} returns from Postgres.
	detail, err := pg.GetThreadDetail(ctx, captain.ID)
	if err != nil {
		t.Fatalf("GetThreadDetail: %v", err)
	}
	var blocks []protocol.ChatBlock
	for _, b := range detail.Blocks {
		if b.Kind == protocol.BlockKindSteer && b.TurnID == rec.ID {
			blocks = append(blocks, b)
		}
	}
	if len(blocks) == 2 && (!blocks[0].FromPerson || blocks[1].FromPerson) {
		t.Fatalf("reload: the owner's block must carry fromPerson and the crew block must not: %v / %v", blocks[0].FromPerson, blocks[1].FromPerson)
	}
	assertOwnerAndCrewSteers(t, "persisted steer blocks", humanText, crewText, human.Steer.SteerID, crew.Steer.SteerID,
		func(i int) (string, string, []protocol.TurnAttachment, *protocol.MessageSource, []string) {
			b := blocks[i]
			return b.SteerID, b.SteerText, b.Attachments, b.Source, b.MergedSteerIDs
		}, len(blocks))
	var turnRec *protocol.TurnRecord
	for i := range detail.Turns {
		if detail.Turns[i].ID == rec.ID {
			turnRec = &detail.Turns[i]
		}
	}
	if turnRec == nil || len(turnRec.Steers) != 2 || turnRec.Steers[0] != humanText {
		t.Fatalf("turn.steers on reload = %+v, want the owner's text then the crew message", turnRec)
	}
}

func assertOwnerAndCrewSteers(
	t *testing.T, where, humanText, crewText, humanID, crewID string,
	at func(int) (string, string, []protocol.TurnAttachment, *protocol.MessageSource, []string), n int,
) {
	t.Helper()
	if n != 2 {
		t.Fatalf("%s: want 2 steers (owner, crew), got %d", where, n)
	}
	id, text, atts, src, merged := at(0)
	if id != humanID || text != humanText || src != nil || len(merged) > 0 {
		t.Fatalf("%s[0] owner: id=%q text=%q source=%+v merged=%v", where, id, text, src, merged)
	}
	if len(atts) != 1 || atts[0].ID != "att-img37" || atts[0].Kind != "image" {
		t.Fatalf("%s[0] owner image lost: %+v", where, atts)
	}
	id, text, atts, src, merged = at(1)
	if id != crewID || text != crewText || len(atts) != 0 || len(merged) > 0 {
		t.Fatalf("%s[1] crew: id=%q text=%q atts=%+v merged=%v", where, id, text, atts, merged)
	}
	if src == nil || src.Kind != protocol.MessageSourceThread || src.ThreadCode != "TH-2783" {
		t.Fatalf("%s[1] crew source = %+v", where, src)
	}
	if strings.Contains(crewText, humanText) {
		t.Fatalf("%s: fixture texts overlap", where)
	}
}

// TON-332 M2 (review v2): an agent that steers a captain directly (its `ton` CLI with the same
// user identity as the owner, no `[message from]` header) must stay the agent's message: never
// folded with the owner's steer, recorded with its thread as source, never drawn as the owner's.
func TestDirectAgentSteerNeverBecomesTheOwners(t *testing.T) {
	pg, wsID := cloudFixture(t)
	ctx := context.Background()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	nodeID := "node-ton332m2-" + suffix
	if _, err := pg.UpsertNode(ctx, protocol.NodeInfo{ID: nodeID, WorkspaceID: wsID, Name: "Mac", Kind: "device", Access: "shared", Status: protocol.NodeStatusOnline}); err != nil {
		t.Fatal(err)
	}
	tgt, err := pg.CreateTarget(ctx, protocol.ExecutionTarget{ID: "tgt-ton332m2-" + suffix, WorkspaceID: wsID, NodeID: nodeID, Name: "Mac", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline})
	if err != nil {
		t.Fatal(err)
	}
	captain, err := pg.CreateThread(ctx, protocol.Thread{WorkspaceID: wsID, TargetID: tgt.ID, Cwd: "/repo", Title: "ton618", TitleSource: "user", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	user, err := pg.CreateUser(ctx, protocol.User{WorkspaceID: wsID, Name: "Owner", Email: "owner-" + suffix + "@example.org"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pg.Pool().Exec(context.Background(), `DELETE FROM users WHERE id = $1`, user.ID) })
	uid := user.ID
	cli := &busyClaudeCLI{want: 2, busy: make(chan struct{}), cancelled: map[string]bool{}}
	reg := harness.NewRegistry(nil)
	reg.Register(harness.NewClaudeRunner(nil))
	bc := &captureBroadcaster{}
	coord := turn.NewCoordinator(pg, stubNodeResolver{rt: &stubNodeRuntime{tgt: &streamExecTarget{handler: cli.handle}}}, reg, bc, nil)
	rec, err := coord.StartTurn(ctx, captain.ID, turn.StartTurnInput{Message: "Ship wave 1", UserID: uid})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	select {
	case <-cli.busy:
	case <-time.After(5 * time.Second):
		t.Fatal("turn never got busy")
	}

	// The owner, from the app.
	owner, err := coord.SendOrSteer(turn.WithSteerSource(ctx, nil, true), captain.ID, turn.StartTurnInput{Message: "fix the sidebar", UserID: uid})
	if err != nil || owner.Steer == nil {
		t.Fatalf("owner steer: %+v %v", owner, err)
	}
	// A crew agent's direct steer through the API, same user identity, plain text.
	agentSrc := &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: "crew-77", ThreadCode: "TH-77", Title: "Build"}
	agent, err := coord.SteerTurnWithAttachments(turn.WithSender(turn.WithSteerSource(ctx, agentSrc, false), uid), captain.ID, "Checking build output", nil)
	if err != nil {
		t.Fatalf("agent steer: %v", err)
	}
	if err := coord.WaitThreadIdle(ctx, captain.ID); err != nil {
		t.Fatalf("WaitThreadIdle: %v", err)
	}

	cli.mu.Lock()
	cancelled := len(cli.cancelled)
	cli.mu.Unlock()
	if cancelled != 0 {
		t.Fatalf("the agent's steer was folded into the owner's (%d cancel_async_message)", cancelled)
	}

	check := func(where string, steers map[string]struct {
		text   string
		src    *protocol.MessageSource
		person bool
	}) {
		t.Helper()
		o, a := steers[owner.Steer.SteerID], steers[agent.SteerID]
		if o.text != "fix the sidebar" || !o.person || o.src != nil {
			t.Fatalf("%s owner steer = %+v", where, o)
		}
		if a.text != "Checking build output" || a.person || a.src == nil || a.src.ThreadCode != "TH-77" {
			t.Fatalf("%s agent steer = text %q person %v source %+v", where, a.text, a.person, a.src)
		}
	}
	type st = struct {
		text   string
		src    *protocol.MessageSource
		person bool
	}
	live := map[string]st{}
	bc.mu.Lock()
	for _, ev := range bc.threadEv {
		if ev.Type == "turn_steered" && ev.ThreadID == captain.ID {
			live[ev.Event.SteerID] = st{ev.Event.SteerText, ev.Event.Source, ev.Event.FromPerson}
		}
	}
	bc.mu.Unlock()
	check("live", live)

	detail, err := pg.GetThreadDetail(ctx, captain.ID)
	if err != nil {
		t.Fatalf("GetThreadDetail: %v", err)
	}
	reloaded := map[string]st{}
	for _, b := range detail.Blocks {
		if b.Kind == protocol.BlockKindSteer && b.TurnID == rec.ID {
			reloaded[b.SteerID] = st{b.SteerText, b.Source, b.FromPerson}
		}
	}
	check("reload", reloaded)
}
