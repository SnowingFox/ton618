package turn_test

import (
	"context"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TON-332 M2 (review v3): while Alice's workstream turn runs, Bob's crew agent (its `ton` CLI on
// Bob's identity) and Bob himself both write. Every queued message must keep who sent it, and the
// queue must drain them as separate runs: agent, person, agent. Never one "[from Bob]" prompt
// that hands the agent's words (and attachments) to Bob.
func TestWorkstreamQueueKeepsAgentAndPersonApart(t *testing.T) {
	e := newWorkstreamEnv(t)
	ctx := context.Background()
	if res, err := e.coord.SendOrQueue(ctx, wsThreadID, turn.StartTurnInput{Message: "plan the cutover", UserID: "u-alice"}); err != nil || res.Turn == nil {
		t.Fatalf("alice: %+v %v", res, err)
	}
	e.waitStarted(t)

	crew := &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: "crew-7", ThreadCode: "TH-7", Title: "Build checks"}
	other := &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: "crew-8", ThreadCode: "TH-8", Title: "Docs"}
	asAgent := func(src *protocol.MessageSource) context.Context { return turn.WithSteerSource(ctx, src, false) }
	asPerson := turn.WithSteerSource(ctx, nil, true)
	img := func(id string) []protocol.TurnAttachment {
		return []protocol.TurnAttachment{{ID: id, Kind: "image", Name: id + ".png", MimeType: "image/png", DataURL: ton332PNG}}
	}
	sends := []struct {
		ctx  context.Context
		text string
		atts []protocol.TurnAttachment
		src  *protocol.MessageSource
	}{
		{asAgent(crew), "build is green", img("agent-shot"), crew},
		{asPerson, "ship it after review", img("bob-shot"), nil},
		{asAgent(crew), "lint is green too", nil, crew},
		{asAgent(other), "docs updated", nil, other},
	}
	for _, s := range sends {
		r, err := e.coord.SendOrQueue(s.ctx, wsThreadID, turn.StartTurnInput{Message: s.text, UserID: "u-bob", Attachments: s.atts})
		if err != nil || r.Queued == nil {
			t.Fatalf("queue %q: %+v %v", s.text, r, err)
		}
		got := r.Queued.Source
		if (s.src == nil) != (got == nil) || (s.src != nil && got.ThreadID != s.src.ThreadID) {
			t.Fatalf("queued %q with source %+v, want %+v", s.text, got, s.src)
		}
	}

	// Alice's turn ends: the queue drains one sender run at a time.
	want := []struct {
		has, hasNot []string
	}{
		{[]string{"build is green"}, []string{"ship it after review", "lint is green too", "[from Bob]"}},
		{[]string{"[from Bob]", "ship it after review"}, []string{"build is green", "lint is green too"}},
		{[]string{"lint is green too"}, []string{"ship it after review", "docs updated", "[from Bob]"}},
		{[]string{"docs updated"}, []string{"lint is green too", "[from Bob]"}},
	}
	for i, w := range want {
		e.release <- struct{}{}
		e.waitStarted(t)
		e.mu.Lock()
		prompt := e.prompts[len(e.prompts)-1]
		e.mu.Unlock()
		// Only this run's own message counts: earlier turns are replayed above it as carried-over
		// history when the session can't resume.
		if i := strings.LastIndex(prompt, "</prior_conversation>"); i >= 0 {
			prompt = prompt[i:]
		}
		for _, s := range w.has {
			if !strings.Contains(prompt, s) {
				t.Fatalf("run %d prompt lacks %q: %q", i+1, s, prompt)
			}
		}
		for _, s := range w.hasNot {
			if strings.Contains(prompt, s) {
				t.Fatalf("run %d prompt mixes in %q: %q", i+1, s, prompt)
			}
		}
	}
	e.release <- struct{}{}
	if err := e.coord.WaitThreadIdle(ctx, wsThreadID); err != nil {
		t.Fatal(err)
	}

	// Each run's turn keeps its own sender and attachments.
	e.store.mu.Lock()
	defer e.store.mu.Unlock()
	bySrc := map[string]protocol.TurnRecord{}
	for _, tr := range e.store.turns {
		if tr.ThreadID != wsThreadID || tr.UserID != "u-bob" {
			continue
		}
		key := "person"
		if tr.Source != nil {
			key = tr.Source.ThreadID + ":" + strings.TrimSpace(tr.UserMessage)
		}
		bySrc[key] = tr
	}
	if p, ok := bySrc["person"]; !ok || len(p.Attachments) != 1 || p.Attachments[0].ID != "bob-shot" {
		t.Fatalf("bob's own turn = %+v", p)
	}
	if a, ok := bySrc["crew-7:build is green"]; !ok || len(a.Attachments) != 1 || a.Attachments[0].ID != "agent-shot" {
		t.Fatalf("crew agent's first turn = %+v (turns %v)", a, keys(bySrc))
	}
}

func keys(m map[string]protocol.TurnRecord) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
