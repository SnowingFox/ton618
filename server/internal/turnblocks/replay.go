package turnblocks

import (
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Replay applies logged events to a State. It joins runs of deltas for one block before it applies
// them, so a long reply is not copied once per word. Call Finish after the last event.
type Replay struct {
	state *State
	run   protocol.ThreadEventRecord // the joined deltas so far; its text is in text
	text  strings.Builder
	open  bool // the last event was a delta, so an equal one can join it
}

// NewReplay continues state.
func NewReplay(state *State) *Replay { return &Replay{state: state} }

// Add applies the turn's next event.
func (r *Replay) Add(rec protocol.ThreadEventRecord) {
	delta := growingText(&rec.Event)
	if delta != nil && r.open && rec.Event.Type == r.run.Event.Type && rec.Event.BlockID == r.run.Event.BlockID &&
		(rec.Event.InputDelta != "") == (r.run.Event.InputDelta != "") {
		r.text.WriteString(*delta)
		r.run.Seq, r.run.TS = rec.Seq, rec.TS
		return
	}
	r.Finish()
	// The first delta of a run goes in by itself: a new block keeps its first sequence and time.
	r.state.Apply(rec)
	if delta != nil {
		r.run, r.open = rec, true
	}
}

// Finish applies what is still joined.
func (r *Replay) Finish() {
	if r.open && r.text.Len() > 0 {
		*growingText(&r.run.Event) = r.text.String()
		r.state.Apply(r.run)
		r.text.Reset()
	}
	r.open = false
}

// growingText is the field an event only appends to its block, or nil when it does more.
func growingText(ev *protocol.StreamEvent) *string {
	switch ev.Type {
	case "text_delta", "thinking_delta":
		if ev.Title == "" {
			return &ev.Delta
		}
	case "tool_call_delta":
		if len(ev.Input) > 0 || ev.Status != "" {
			return nil
		}
		switch {
		case ev.InputDelta != "" && ev.OutputDelta == "":
			return &ev.InputDelta
		case ev.OutputDelta != "" && ev.InputDelta == "":
			return &ev.OutputDelta
		}
	case "task_updated":
		if ev.OutputDelta != "" && ev.Task == nil && ev.Step == nil && ev.Status == "" && ev.Summary == "" && ev.LiveActivity == "" {
			return &ev.OutputDelta
		}
	}
	return nil
}
