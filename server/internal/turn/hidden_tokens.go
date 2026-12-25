package turn

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Tokens never get into the transcript, the event log or another client (TON-348, TON-508): the Normalizer replaces them in
// every event before it is stored or sent. Text also arrives in pieces, and a token can be cut by them. So the end of a
// piece that can be the start of a token waits for the next piece, or for the end of its block.

// openTextGap is how long an end waits that tells nothing yet, like the "t" of "agent". More of a token waits as long as
// its block is open.
var openTextGap = 250 * time.Millisecond

type textKind int

const (
	textPiece textKind = iota
	thinkingPiece
	inputPiece
	outputPiece
	taskPiece
)

// openText is the end of one streaming text that can still become a token.
type openText struct {
	kind  textKind
	id    string // the block of a text, "" when the harness doesn't name it; the call or task of an output
	raw   string // from the start of the possible token
	sent  int    // that much of raw was sent because it told nothing
	after int    // characters of raw after the prefix
	since time.Time
	like  protocol.StreamEvent // the piece it came with, without its text
}

func (o *openText) harmless() bool { return o.after <= hiddentoken.ShortForm }

func (o *openText) event(text string) protocol.StreamEvent {
	ev := o.like
	switch o.kind {
	case textPiece, thinkingPiece:
		ev.Delta = text
	case inputPiece:
		ev.InputDelta = text
	case outputPiece, taskPiece:
		ev.OutputDelta = text
	}
	return ev
}

// agentWrote reports whether a message with this source holds an agent's words. What a person wrote stays as it is: the
// agent needs what they pasted.
func agentWrote(src *protocol.MessageSource) bool {
	if src == nil {
		return false
	}
	switch src.Kind {
	case protocol.MessageSourceThread, protocol.MessageSourceCrewUpdate, protocol.MessageSourceTimer, protocol.MessageSourceFlow, protocol.MessageSourcePullRequest:
		return true
	case protocol.MessageSourceIssueComment:
		return !strings.EqualFold(strings.TrimSpace(src.AuthorKind), string(protocol.IssueActorUser)) && len(src.Items) == 0
	}
	return false
}

// withoutTokens is input as it is stored and passed on.
func (input StartTurnInput) withoutTokens() StartTurnInput {
	if agentWrote(input.Source) {
		input.Message = hiddentoken.Hide(input.Message)
		input.Source = hiddentoken.In(input.Source)
	}
	return input
}

// withoutTokens is how a turn ended as it is stored: its captain, its chats and the thread's readers see these texts.
func (e turnEnd) withoutTokens() turnEnd {
	e.message, e.summary, e.answers = hiddentoken.Hide(e.message), hiddentoken.Hide(e.summary), hiddentoken.In(e.answers)
	return e
}

// hideInEvent returns ev without tokens, apart from the pieces of streaming text (passPieces).
func hideInEvent(ev protocol.StreamEvent) protocol.StreamEvent {
	out := hiddentoken.In(ev)
	out.Delta, out.InputDelta, out.OutputDelta = ev.Delta, ev.InputDelta, ev.OutputDelta
	out.Answers, out.Feedback = ev.Answers, ev.Feedback // a person's
	switch ev.Type {
	case "turn_started", "turn_steered", "steer_cancelled":
		if !agentWrote(ev.Source) {
			out.UserMessage, out.Text, out.SteerText, out.Attachments, out.ReplyTo = ev.UserMessage, ev.Text, ev.SteerText, ev.Attachments, ev.ReplyTo
		}
	case "thinking_delta":
		out.Title = hiddentoken.HideGrowing(ev.Title)
	}
	if s := ev.Step; s != nil && s.Streaming != nil && *s.Streaming { // the whole text so far, each time
		step := *out.Step
		step.Content, step.Title = hiddentoken.HideGrowing(s.Content), hiddentoken.HideGrowing(s.Title)
		out.Step, out.LiveActivity = &step, hiddentoken.HideGrowing(ev.LiveActivity)
	}
	return out
}

// hideInBlock is hideInEvent for a stored block that goes into another session.
func hideInBlock(b protocol.ChatBlock) protocol.ChatBlock {
	if b.Kind == protocol.BlockKindSteer && !agentWrote(b.Source) {
		return b
	}
	out := hiddentoken.In(b)
	out.Answers, out.Feedback = b.Answers, b.Feedback
	return out
}

// passPieces takes the streaming text of ev through the open ends. send is false when all that ev has to say waits.
// Callers hold emitMu.
func (n *Normalizer) passPieces(ev protocol.StreamEvent) (out protocol.StreamEvent, send bool) {
	switch ev.Type {
	case "text_delta", "thinking_delta":
		if ev.Delta == "" {
			return ev, true
		}
		kind := textPiece
		if ev.Type == "thinking_delta" {
			kind = thinkingPiece
		}
		ev = n.pass(kind, ev.BlockID, ev.Delta, ev)
		return ev, ev.Delta != ""
	case "tool_call_delta":
		id := firstNonEmptyStr(ev.CallID, ev.BlockID)
		had := ev.InputDelta != "" || ev.OutputDelta != ""
		if ev.InputDelta != "" {
			ev = n.pass(inputPiece, id, ev.InputDelta, ev)
		}
		if ev.OutputDelta != "" {
			ev = n.pass(outputPiece, id, ev.OutputDelta, ev)
		}
		return ev, !had || ev.InputDelta != "" || ev.OutputDelta != "" || len(ev.Input) > 0 || ev.Status != ""
	case "task_updated":
		if ev.OutputDelta == "" {
			return ev, true
		}
		ev = n.pass(taskPiece, taskOf(ev), ev.OutputDelta, ev)
		return ev, ev.OutputDelta != "" || ev.Task != nil || ev.Step != nil || ev.Status != "" || ev.Summary != "" || ev.LiveActivity != ""
	}
	ev.Delta, ev.InputDelta, ev.OutputDelta = hiddentoken.Hide(ev.Delta), hiddentoken.Hide(ev.InputDelta), hiddentoken.Hide(ev.OutputDelta)
	return ev, true
}

func taskOf(ev protocol.StreamEvent) string {
	id := strings.TrimSpace(ev.TaskID)
	if id == "" && ev.Task != nil {
		id = strings.TrimSpace(ev.Task.ID)
	}
	return firstNonEmptyStr(id, strings.TrimSpace(ev.CallID), ev.BlockID)
}

// pass returns ev with what can be sent of its piece, together with what waited before it.
func (n *Normalizer) pass(kind textKind, id, piece string, ev protocol.StreamEvent) protocol.StreamEvent {
	s, sent := piece, 0
	i := slices.IndexFunc(n.open, func(o *openText) bool { return o.kind == kind && o.id == id })
	if i >= 0 {
		s, sent = n.open[i].raw+piece, n.open[i].sent
		if ev.Title == "" {
			ev.Title = n.open[i].like.Title
		}
		n.open = slices.Delete(n.open, i, i+1)
	}
	from, after := hiddentoken.OpenEnd(s)
	text := ""
	if from >= sent {
		text, sent = hiddentoken.HideAfter(s[:from], sent), 0
	} else {
		sent -= from
	}
	o := &openText{kind: kind, id: id, raw: s[from:], sent: sent, after: after, since: time.Now(),
		like: protocol.StreamEvent{Type: ev.Type, TurnID: ev.TurnID, BlockID: ev.BlockID, CallID: ev.CallID, TaskID: ev.TaskID, ToolName: ev.ToolName}}
	if text == "" {
		o.like.Title = ev.Title // it waits too
	}
	if o.raw != "" {
		n.open = append(n.open, o)
		n.watchOpen()
	}
	switch kind {
	case textPiece, thinkingPiece:
		ev.Delta = text
	case inputPiece:
		ev.InputDelta = text
	case outputPiece, taskPiece:
		ev.OutputDelta = text
	}
	return ev
}

// watchOpen sends ends that tell nothing after openTextGap. Callers hold emitMu.
func (n *Normalizer) watchOpen() {
	if n.watching || !slices.ContainsFunc(n.open, func(o *openText) bool { return o.harmless() && o.sent < len(o.raw) }) {
		return
	}
	n.watching = true
	time.AfterFunc(openTextGap, func() {
		n.emitMu.Lock()
		defer n.emitMu.Unlock()
		n.watching = false
		for _, o := range n.open {
			if time.Since(o.since) >= openTextGap {
				n.sendHarmless(context.Background(), o)
			}
		}
		n.watchOpen()
	})
}

// sendHarmless sends an end that tells nothing, and keeps in mind that it can still become a token.
func (n *Normalizer) sendHarmless(ctx context.Context, o *openText) {
	if o.harmless() && o.sent < len(o.raw) {
		text := o.raw[o.sent:]
		o.sent = len(o.raw)
		_, _ = n.put(ctx, &emitted{ev: o.event(text), at: time.Now()})
	}
}

// endOpen sends the open ends of the texts that are over with ev. Callers hold emitMu.
func (n *Normalizer) endOpen(ctx context.Context, ev protocol.StreamEvent) {
	if len(n.open) == 0 {
		return
	}
	n.endOpenIf(ctx, func(o *openText) bool {
		switch ev.Type {
		case "turn_completed", "turn_failed", "turn_cancelled":
			return true
		}
		switch o.kind {
		case textPiece, thinkingPiece:
			switch ev.Type {
			case "text_delta":
				return o.kind == thinkingPiece || ev.BlockID != o.id
			case "thinking_delta":
				return o.kind == textPiece || ev.BlockID != o.id
			case "thinking_done":
				return o.kind == thinkingPiece
			case "turn_waiting":
				return ev.WaitingOn != nil && ev.Retrying == nil && ev.Reconnecting == nil // the main agent has nothing more to say
			case "question_requested", "plan_proposed":
				return true
			case "tool_call_started":
				if !strings.HasPrefix(ev.ToolName, "ton618_") {
					return true
				}
				fallthrough // a note of ton618's own, beside what the agent writes
			case "task_started", "approval_requested", "turn_steered", "diff_snapshot":
				// These can come from beside the agent while it writes, and its text goes on in the same block.
				if o.id == "" {
					return true
				}
				n.sendHarmless(ctx, o)
			}
			return false
		case inputPiece, outputPiece:
			if o.id != firstNonEmptyStr(ev.CallID, ev.BlockID) {
				return false
			}
			return ev.Type == "tool_call_completed" || (o.kind == inputPiece && ev.Type == "tool_call_delta" && len(ev.Input) > 0)
		default:
			return ev.Type == "task_completed" && o.id == taskOf(ev)
		}
	})
}

func (n *Normalizer) endOpenIf(ctx context.Context, over func(*openText) bool) {
	var left []*openText
	for _, o := range n.open {
		if !over(o) {
			left = append(left, o)
		} else if text := hiddentoken.HideAfter(o.raw, o.sent); text != "" || o.like.Title != "" {
			_, _ = n.put(ctx, &emitted{ev: o.event(text), at: time.Now()})
		}
	}
	n.open = left
}

// EndTexts sends what still waits: the agent has ended.
func (n *Normalizer) EndTexts(ctx context.Context) {
	n.emitMu.Lock()
	defer n.emitMu.Unlock()
	n.endOpenIf(ctx, func(*openText) bool { return true })
}

// put stores an event, or lets it wait while the database is away. Callers hold emitMu.
func (n *Normalizer) put(ctx context.Context, e *emitted) (protocol.ThreadEventRecord, error) {
	if len(n.held.events) == 0 {
		if rec, err := n.storeEvent(ctx, e); !db.Away(err) {
			return rec, err
		}
	}
	n.hold(e)
	return protocol.ThreadEventRecord{}, nil
}
