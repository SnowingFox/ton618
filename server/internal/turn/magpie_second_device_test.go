package turn_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

const (
	magpieLoopback = "http://127.0.0.1:3425"
	magpieModel    = "auto/claude-sonnet-5-5"
)

type magpieDeviceRun struct {
	started bool
	req     harness.TurnRequest
	failed  *protocol.StreamEvent
	issuer  *userIssuer
	turnID  string
	asked   []string // workspace|user|node per locator call
}

// runMagpieTurn runs one turn on device "box" whose Magpie route was found on magpieNode.
func runMagpieTurn(t *testing.T, serverURL, magpieNode, sender string, withTokens bool, locate turn.MagpieLocator) magpieDeviceRun {
	t.Helper()
	store := newMemStore()
	store.targets["tgt-box"] = protocol.ExecutionTarget{ID: "tgt-box", WorkspaceID: "ws", NodeID: "box", Name: "Box",
		Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline, DefaultCwd: "/tmp"}
	th := aliceThread("magpie")
	th.TargetID, th.ModelKey = "tgt-box", magpieModel
	store.threads[th.ID] = th

	var mu sync.Mutex
	out := magpieDeviceRun{issuer: &userIssuer{}}
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		mu.Lock()
		out.started, out.req = true, req
		mu.Unlock()
		return &harness.TurnOutcome{FinalText: "ok"}, nil
	}})
	coord := turn.NewCoordinator(store, idNodes{rt: map[string]node.NodeRuntime{"box": &stubNodeRuntime{tgt: &stubTarget{}}}}, reg, nil, nil)
	coord.SetCaptainConfig(serverURL, nil)
	coord.SetUserRouteResolver(func(context.Context, string, string, string, string) turn.RouteInfo {
		return turn.RouteInfo{RouteKind: protocol.RouteKindMagpie, MagpieNodeID: magpieNode,
			Meta: harness.RouteMeta{RouteID: "magpie", BaseURL: magpieLoopback, ProviderModelID: magpieModel}}
	})
	if withTokens {
		coord.SetTurnTokenIssuer(out.issuer)
	}
	if locate != nil {
		coord.SetMagpieLocator(func(ctx context.Context, ws, user, nodeID string) (string, bool) {
			mu.Lock()
			out.asked = append(out.asked, ws+"|"+user+"|"+nodeID)
			mu.Unlock()
			return locate(ctx, ws, user, nodeID)
		})
	}
	rec, err := coord.StartTurn(context.Background(), th.ID, turn.StartTurnInput{Message: "hi", UserID: sender})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	if err := coord.WaitThreadIdle(context.Background(), th.ID); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	out.turnID = rec.ID
	if !out.started {
		ev := lastTurnFailedEvent(t, store, th.ID)
		out.failed = &ev
	}
	return out
}

func locatorOf(localURL string, viaServer bool) turn.MagpieLocator {
	return func(context.Context, string, string, string) (string, bool) { return localURL, viaServer }
}

// TON-378: the owner's turn on their second computer, with Magpie on the first. The agent gets
// the server gateway and this turn's token, never the first computer's loopback address, and the
// token is revoked when the turn ends.
func TestMagpieTurnOnASecondDeviceGoesThroughTheServer(t *testing.T) {
	got := runMagpieTurn(t, "https://ton618.example.com", "mac", "u-alice", true, locatorOf("", true))
	if !got.started {
		t.Fatalf("turn failed: %+v", got.failed)
	}
	tok := "ton_tt_" + got.turnID
	if got.req.RouteMeta.BaseURL != "https://ton618.example.com/gateway/r/magpie" || got.req.RouteMeta.APIKey != tok {
		t.Fatalf("route = %+v, want the server gateway with the turn token", got.req.RouteMeta)
	}
	if k := envHasValue(harness.BuildRouteEnv(protocol.HarnessClaudeCode, got.req), "127.0.0.1"); k != "" {
		t.Fatalf("%s still points at loopback", k)
	}
	if len(got.asked) != 1 || got.asked[0] != "ws|u-alice|box" {
		t.Fatalf("locator asked %v, want alice on the box", got.asked)
	}
	got.issuer.mu.Lock()
	defer got.issuer.mu.Unlock()
	if len(got.issuer.users) == 0 || got.issuer.users[0] != "u-alice" {
		t.Fatalf("token bound to %v, want u-alice", got.issuer.users)
	}
	got.issuer.recordingIssuer.mu.Lock()
	defer got.issuer.recordingIssuer.mu.Unlock()
	if !strings.Contains(strings.Join(got.issuer.revoked, " "), tok) {
		t.Fatalf("revoked %v, want the turn token after the turn", got.issuer.revoked)
	}
}

func TestMagpieTurnUsesTheDevicesOwnMagpie(t *testing.T) {
	// Found on this very device: nothing to ask, nothing changes.
	got := runMagpieTurn(t, "https://ton618.example.com", "box", "u-alice", true, locatorOf("", false))
	if !got.started || got.req.RouteMeta.BaseURL != magpieLoopback || len(got.asked) != 0 {
		t.Fatalf("same device: started=%v route=%+v asked=%v", got.started, got.req.RouteMeta, got.asked)
	}
	// Found on another device, but this one runs its own (on another port): use this one's.
	got = runMagpieTurn(t, "https://ton618.example.com", "mac", "u-alice", true, locatorOf("http://127.0.0.1:4000", true))
	if !got.started || got.req.RouteMeta.BaseURL != "http://127.0.0.1:4000" {
		t.Fatalf("own Magpie: started=%v route=%+v", got.started, got.req.RouteMeta)
	}
}

// With no way to a Magpie the turn stops before the agent starts and says the computer can't be
// reached; the agent never gets the other computer's loopback address.
func TestMagpieTurnOnASecondDeviceFailsClearly(t *testing.T) {
	for _, tc := range []struct {
		name, serverURL string
		tokens          bool
		locate          turn.MagpieLocator
	}{
		{"the other computer is offline", "https://ton618.example.com", true, locatorOf("", false)},
		{"the server only listens on its own loopback", "http://127.0.0.1:8654", true, locatorOf("", true)},
		{"no turn token", "https://ton618.example.com", false, locatorOf("", true)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := runMagpieTurn(t, tc.serverURL, "mac", "u-alice", tc.tokens, tc.locate)
			if got.started {
				t.Fatalf("agent started with %+v", got.req.RouteMeta)
			}
			if got.failed.Code != turn.ErrorCodeMagpieUnavailable || !strings.Contains(got.failed.Message, "Check that the computer is online") {
				t.Fatalf("turn_failed = (%q, %q)", got.failed.Code, got.failed.Message)
			}
		})
	}
}

// auxOnBox builds an out-of-turn request on device "box" with the Magpie found on "mac".
func auxOnBox(t *testing.T, issuer turn.TurnTokenIssuer, locate turn.MagpieLocator) (*turn.Coordinator, protocol.Thread) {
	t.Helper()
	coord, _, th := auxOnBoxTarget(t, &stubTarget{}, issuer, locate)
	return coord, th
}

func auxOnBoxTarget(t *testing.T, tgt target.ExecutionTarget, issuer turn.TurnTokenIssuer, locate turn.MagpieLocator) (*turn.Coordinator, *memStore, protocol.Thread) {
	t.Helper()
	store := newMemStore()
	store.targets["tgt-box"] = protocol.ExecutionTarget{ID: "tgt-box", WorkspaceID: "ws", NodeID: "box", Name: "Box",
		Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline, DefaultCwd: "/tmp"}
	th := aliceThread("magpie")
	th.TargetID, th.ModelKey, th.HarnessSessionID = "tgt-box", magpieModel, "sess"
	store.threads[th.ID] = th
	coord := turn.NewCoordinator(store, idNodes{rt: map[string]node.NodeRuntime{"box": &stubNodeRuntime{tgt: tgt}}}, harness.NewRegistry(nil), nil, nil)
	coord.SetCaptainConfig("https://ton618.example.com", nil)
	coord.SetUserRouteResolver(func(context.Context, string, string, string, string) turn.RouteInfo {
		return turn.RouteInfo{RouteKind: protocol.RouteKindMagpie, MagpieNodeID: "mac",
			Meta: harness.RouteMeta{RouteID: "magpie", BaseURL: magpieLoopback, ProviderModelID: magpieModel}}
	})
	if issuer != nil {
		coord.SetTurnTokenIssuer(issuer)
	}
	coord.SetMagpieLocator(locate)
	return coord, store, th
}

// Out-of-turn work on the second device: through the server with a token that ends with the call.
func TestMagpieOutOfTurnCallsOnASecondDevice(t *testing.T) {
	issuer := &userIssuer{}
	coord, th := auxOnBox(t, issuer, locatorOf("", true))
	ctx, cancel := context.WithCancel(context.Background())
	tgt, _, req := coord.BuildAuxTurnRequest(ctx, th)
	if tgt == nil || turn.LacksMagpie(req) || req.RouteMeta.BaseURL != "https://ton618.example.com/gateway/r/magpie" || !strings.HasPrefix(req.RouteMeta.APIKey, "ton_tt_") {
		t.Fatalf("target=%v route=%+v", tgt, req.RouteMeta)
	}
	cancel()
	revoked := func() int {
		issuer.recordingIssuer.mu.Lock()
		defer issuer.recordingIssuer.mu.Unlock()
		return len(issuer.revoked)
	}
	for i := 0; i < 200 && revoked() == 0; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	if revoked() != 1 {
		t.Fatalf("revoked %d tokens after the call, want 1", revoked())
	}
}

// With no way to a Magpie the device is still there for a rewind, which needs no model; a side
// question says why it can't answer, and nothing points at another computer's loopback address.
func TestMagpieOutOfTurnCallsWithoutAWayToMagpie(t *testing.T) {
	for _, tc := range []struct {
		name   string
		issuer turn.TurnTokenIssuer
		locate turn.MagpieLocator
	}{
		{"the other computer is offline", &userIssuer{}, locatorOf("", false)},
		{"no turn token", nil, locatorOf("", true)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			coord, th := auxOnBox(t, tc.issuer, tc.locate)
			tgt, _, req := coord.BuildAuxTurnRequest(context.Background(), th)
			if tgt == nil {
				t.Fatal("no target: a rewind would skip restoring files and drop a Codex session")
			}
			if !turn.LacksMagpie(req) || req.RouteMeta.APIKey != "" {
				t.Fatalf("route = %+v, want no address and no key", req.RouteMeta)
			}
			_, err := coord.AskBtw(context.Background(), th.ID, "what model?", nil)
			var rerr *turn.RouteError
			if !errors.As(err, &rerr) || rerr.Code != turn.ErrorCodeMagpieUnavailable {
				t.Fatalf("AskBtw err = %v, want magpie_unavailable", err)
			}
		})
	}
}

// checkpointTarget acknowledges Claude's rewind_files control request and counts the calls.
type checkpointTarget struct {
	stubTarget
	calls atomic.Int32
}

func (c *checkpointTarget) ExecStream(_ context.Context, req target.ExecRequest) (*target.StreamProcess, error) {
	if v := envHasValue(req.Env, "127.0.0.1"); v != "" {
		return nil, errors.New(v + " points at another computer's loopback")
	}
	c.calls.Add(1)
	in, stdin := io.Pipe()
	stdout, out := io.Pipe()
	go func() {
		defer in.Close()
		defer out.Close()
		for dec := json.NewDecoder(in); ; {
			var ctrl struct {
				RequestID string `json:"request_id"`
				Request   struct {
					Subtype string `json:"subtype"`
				} `json:"request"`
			}
			if dec.Decode(&ctrl) != nil {
				return
			}
			if ctrl.Request.Subtype == "rewind_files" {
				fmt.Fprintf(out, `{"type":"control_response","response":{"request_id":%q,"response":{"canRewind":true}}}`+"\n", ctrl.RequestID)
			}
		}
	}()
	return target.NewStreamProcess(stdout, io.NopCloser(strings.NewReader("")), stdin, nil, stdout.Close), nil
}

// Restoring files on a rewind is local to the device: it still happens while the computer Magpie
// runs on is offline, so a rewind never drops a turn and silently leaves its files.
func TestRewindRestoresFilesWithoutAWayToMagpie(t *testing.T) {
	for _, tc := range []struct {
		name   string
		issuer turn.TurnTokenIssuer
		locate turn.MagpieLocator
	}{
		{"the other computer is online", &userIssuer{}, locatorOf("", true)},
		{"the other computer is offline", &userIssuer{}, locatorOf("", false)},
		{"no turn token", nil, locatorOf("", true)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tgt := &checkpointTarget{}
			coord, store, th := auxOnBoxTarget(t, tgt, tc.issuer, tc.locate)
			store.turns["one"] = protocol.TurnRecord{ID: "one", ThreadID: th.ID, TurnIndex: 1, HarnessUserMessageID: "u1", UserMessage: "first"}
			store.turns["two"] = protocol.TurnRecord{ID: "two", ThreadID: th.ID, TurnIndex: 2, HarnessUserMessageID: "u2", UserMessage: "second"}
			res, err := coord.RewindTurn(turn.WithSender(context.Background(), "u-alice"), th.ID, "two", true)
			if err != nil || !res.FilesRestored || tgt.calls.Load() != 1 {
				t.Fatalf("restored=%v calls=%d err=%v, want one restore", res.FilesRestored, tgt.calls.Load(), err)
			}
		})
	}
}
