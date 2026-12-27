package turn_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/bothome"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// A turn that can't read MEMORY.md runs, says so to the agent, and doesn't pass an empty memory on: that would be imported once
// and for all (TON-566).
func TestTurnWithAnUnreadableMemoryFile(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads every file")
	}
	ctx := context.Background()
	tgt := &shellTarget{home: t.TempDir()}
	home, err := bothome.Ensure(ctx, tgt, bothome.Spec{ID: "cap-shut", Name: "Ops"})
	if err != nil {
		t.Fatal(err)
	}
	store := newMemStore()
	store.threads["cap-shut"] = protocol.Thread{ID: "cap-shut", WorkspaceID: "default", TargetID: "local-target", Cwd: home.Dir, BotHome: home.Dir, Title: "Ops",
		Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, IsCaptain: true}
	var got []harness.TurnRequest
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		got = append(got, req)
		return &harness.TurnOutcome{FinalText: "ok"}, nil
	}})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: tgt}}, reg, nil, nil)
	var read []*string
	coord.SetCaptainMemoryProvider(func(_ context.Context, _ protocol.Thread, legacy *string) ([]protocol.CaptainMemory, int, bool, error) {
		read = append(read, legacy)
		return nil, 0, true, nil
	})
	run := func() {
		t.Helper()
		if _, err := coord.StartTurn(ctx, "cap-shut", turn.StartTurnInput{Message: "go"}); err != nil {
			t.Fatal(err)
		}
		_ = coord.WaitThreadIdle(ctx, "cap-shut")
	}

	file := filepath.Join(home.Dir, bothome.MemoryFile)
	if err := os.Chmod(file, 0); err != nil {
		t.Fatal(err)
	}
	run()
	if len(got) != 1 || !strings.Contains(got[0].SystemInstructions+got[0].Prompt, "MEMORY.md: the file can't be read") {
		t.Errorf("%d turns, and the agent isn't told", len(got))
	}
	for _, legacy := range read {
		if legacy != nil {
			t.Errorf("an unread file was passed on as %q", *legacy)
		}
	}
	if err := os.Chmod(file, 0o600); err != nil {
		t.Fatal(err)
	}
	read = nil
	run()
	if len(read) == 0 || read[0] == nil || *read[0] != bothome.MemorySeed {
		t.Errorf("the file that can be read again wasn't passed on: %v", read)
	}
}
