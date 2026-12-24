// Package turnblocks builds a turn's transcript blocks from its events. The process that runs the
// turn, a thread read and the repair after a crash all use it, so they always agree (TON-357).
package turnblocks

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// PlanDecidedStopReason is the stop reason of a planning turn the user decided while it was still
// live (TON-92).
const PlanDecidedStopReason = "plan_decided"

// State is a turn's blocks after some of its events. It is not safe for concurrent use.
type State struct {
	threadID string
	blocks   map[string]*protocol.ChatBlock
	// changed holds the blocks that differ from their stored rows.
	changed map[string]bool
	saveNow bool

	activeTextBlockID     string
	activeThinkingBlockID string
	toolBlockByCallID     map[string]string
	taskBlockByTaskID     map[string]string
	planBlockByPlanID     map[string]string
	approvalBlockByID     map[string]string
	questionBlockByID     map[string]string
}

// New is a turn before its first event.
func New(threadID string) *State {
	return &State{
		threadID:          threadID,
		blocks:            make(map[string]*protocol.ChatBlock),
		changed:           make(map[string]bool),
		toolBlockByCallID: make(map[string]string),
		taskBlockByTaskID: make(map[string]string),
		planBlockByPlanID: make(map[string]string),
		approvalBlockByID: make(map[string]string),
		questionBlockByID: make(map[string]string),
	}
}

// Load continues a turn from its stored blocks, which it takes over: apply the events after the
// last one they contain.
func Load(threadID string, stored []protocol.ChatBlock) *State {
	s := New(threadID)
	for i := range stored {
		blk := &stored[i]
		s.blocks[blk.ID] = blk
		streaming := blk.Streaming != nil && *blk.Streaming
		switch blk.Kind {
		case protocol.BlockKindText:
			if streaming {
				s.activeTextBlockID = blk.ID
			}
		case protocol.BlockKindThinking:
			if streaming {
				s.activeThinkingBlockID = blk.ID
			}
		case protocol.BlockKindToolCall:
			s.toolBlockByCallID[blk.CallID] = blk.ID
		case protocol.BlockKindTask:
			if blk.Task != nil {
				s.taskBlockByTaskID[blk.Task.ID] = blk.ID
			}
		case protocol.BlockKindPlan:
			s.planBlockByPlanID[blk.PlanID] = blk.ID
		case protocol.BlockKindApproval:
			s.approvalBlockByID[blk.ApprovalID] = blk.ID
		case protocol.BlockKindQuestion:
			s.questionBlockByID[blk.QuestionID] = blk.ID
		}
	}
	return s
}

// Changed returns copies of the blocks that differ from their stored rows, oldest first.
func (s *State) Changed() []protocol.ChatBlock {
	out := make([]protocol.ChatBlock, 0, len(s.changed))
	for id := range s.changed {
		if blk, ok := s.blocks[id]; ok {
			out = append(out, cloneChatBlock(blk))
		}
	}
	slices.SortFunc(out, func(a, b protocol.ChatBlock) int { return cmp.Compare(a.Seq, b.Seq) })
	return out
}

// MarkStored records that the rows now hold every block as it is.
func (s *State) MarkStored() { clear(s.changed) }

// Each calls fn for every block until fn returns false.
func (s *State) Each(fn func(*protocol.ChatBlock) bool) {
	for _, blk := range s.blocks {
		if !fn(blk) {
			return
		}
	}
}

// Said returns the texts the turn's parts end on, and where somebody was last owed an answer: where a person wrote,
// or where the captain marked the turn for its owner (protocol.AnswerOf). personAsked: whoever started the turn is owed
// one. marked: a text in the turn is silent.
func (s *State) Said(personAsked bool) (ends []protocol.TurnText, asked int64, marked bool) {
	asked = protocol.NobodyAsked
	if personAsked {
		asked = 0
	}
	newPart := true
	for _, blk := range slices.SortedFunc(maps.Values(s.blocks), func(a, b *protocol.ChatBlock) int { return cmp.Compare(a.Seq, b.Seq) }) {
		switch {
		case blk.Kind == protocol.BlockKindSteer:
			newPart = true
			if blk.Source.FromPerson() {
				asked = blk.Seq
			}
		case blk.Kind == protocol.BlockKindToolCall && blk.ToolName == protocol.ForOwnerToolName && blk.Input["via"] != "ask":
			asked = blk.Seq
		case blk.Kind == protocol.BlockKindText && strings.TrimSpace(blk.Content) != "":
			if newPart {
				ends, newPart = append(ends, protocol.TurnText{}), false
			}
			ends[len(ends)-1] = protocol.TurnText{Seq: blk.Seq, Text: blk.Content}
			_, silent := protocol.SilentReply(blk.Content)
			marked = marked || silent
		}
	}
	return ends, asked, marked
}

// EndStreaming ends the text and thinking that still stream.
func (s *State) EndStreaming(ts string) { s.closeStreaming(true, true, ts) }

// Cancel ends everything still open, like the turn_cancelled event a crashed server never wrote.
func (s *State) Cancel(ts string) {
	s.apply(protocol.StreamEvent{Type: "turn_cancelled"}, 0, ts)
}

func (s *State) save(blk *protocol.ChatBlock) {
	s.changed[blk.ID] = true
	s.saveNow = true
}

func (s *State) closeStreaming(closeText, closeThinking bool, ts string) {
	end := func(id string) {
		if blk, ok := s.blocks[id]; ok {
			f := false
			blk.Streaming = &f
			blk.UpdatedAt = ts
			s.save(blk)
		}
	}
	if closeText && s.activeTextBlockID != "" {
		end(s.activeTextBlockID)
		s.activeTextBlockID = ""
	}
	if closeThinking && s.activeThinkingBlockID != "" {
		end(s.activeThinkingBlockID)
		s.activeThinkingBlockID = ""
	}
}

// Clone returns a copy of b that shares nothing a State changes.
func Clone(b protocol.ChatBlock) protocol.ChatBlock { return cloneChatBlock(&b) }

func cloneChatBlock(blk *protocol.ChatBlock) protocol.ChatBlock {
	if blk == nil {
		return protocol.ChatBlock{}
	}
	cp := *blk
	if blk.Streaming != nil {
		b := *blk.Streaming
		cp.Streaming = &b
	}
	if blk.DurationMS != nil {
		d := *blk.DurationMS
		cp.DurationMS = &d
	}
	if len(blk.Input) > 0 {
		m := make(map[string]any, len(blk.Input))
		for k, v := range blk.Input {
			m[k] = v
		}
		cp.Input = m
	}
	if len(blk.Diff) > 0 {
		cp.Diff = append(json.RawMessage(nil), blk.Diff...)
	}
	if blk.Task != nil {
		tCopy := *blk.Task
		if len(blk.Task.Steps) > 0 {
			tCopy.Steps = make([]protocol.ChatBlock, len(blk.Task.Steps))
			for i := range blk.Task.Steps {
				tCopy.Steps[i] = cloneChatBlock(&blk.Task.Steps[i])
			}
		}
		cp.Task = &tCopy
	}
	return cp
}
