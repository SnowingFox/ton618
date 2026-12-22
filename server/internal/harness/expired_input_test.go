package harness

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/target"
)

// A message whose sender gave up (TON-374 review, M5): not sent at all if its turn to be written
// had not come, and "unknown" instead of a timeout if it had.

// gatedInput holds the write that contains hold until release, and reports every other one.
type gatedInput struct {
	hold    string
	first   chan struct{}
	release chan struct{}
	later   chan string
}

func newGatedInput(hold string) *gatedInput {
	return &gatedInput{hold: hold, first: make(chan struct{}), release: make(chan struct{}), later: make(chan string, 8)}
}

func (in *gatedInput) Write(b []byte) (int, error) {
	if strings.Contains(string(b), in.hold) {
		close(in.first)
		<-in.release
	} else {
		in.later <- string(b)
	}
	return len(b), nil
}

func (in *gatedInput) Close() error { return nil }

func (in *gatedInput) neverGets(t *testing.T, text string) {
	t.Helper()
	timeout := time.After(300 * time.Millisecond)
	for {
		select {
		case msg := <-in.later:
			if strings.Contains(msg, text) {
				t.Fatalf("%s was first sent after its sender had been told that it failed", text)
			}
		case <-timeout:
			return
		}
	}
}

func codexTurnOn(t *testing.T, in *gatedInput) *codexAppServerTurn {
	t.Helper()
	r, w := io.Pipe()
	t.Cleanup(func() { _ = w.Close() })
	conn := newJSONRPCConn(target.NewStreamProcess(r, nil, in, nil, nil))
	return &codexAppServerTurn{conn: conn, sessionID: "session", codexTurnID: "turn"}
}

func claudeTurnOn(in io.WriteCloser) *claudeActiveTurn {
	return &claudeActiveTurn{
		proc: target.NewStreamProcess(nil, nil, in, nil, nil), doneCh: make(chan struct{}),
		pendingCtrl: map[string]chan claudeCtrlReply{}, pendingSteers: map[string]*claudePendingSteer{}, steerAlias: map[string]string{},
	}
}

// expiring runs send with a short deadline while the input is held, and returns its error.
func expiring(t *testing.T, in *gatedInput, send func(context.Context) error) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- send(ctx) }()
	select {
	case err := <-done:
		return err
	case <-time.After(2 * time.Second):
		close(in.release)
		t.Fatal("the sender is still blocked")
		return nil
	}
}

func TestAnExpiredQueuedMessageIsNeverSent(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		codex      bool
		send       func(context.Context, *codexAppServerTurn, *claudeActiveTurn) error
	}{
		{"codex steer", "turn/steer", true, func(ctx context.Context, x *codexAppServerTurn, _ *claudeActiveTurn) error {
			_, err := x.SteerWithOptions(ctx, SteerInput{Text: "example instruction", SteerID: "s1"})
			return err
		}},
		{"claude side question", "side_question", false, func(ctx context.Context, _ *codexAppServerTurn, c *claudeActiveTurn) error {
			_, err := c.AskSideQuestion(ctx, "example question")
			return err
		}},
		{"claude steer", "example instruction", false, func(ctx context.Context, _ *codexAppServerTurn, c *claudeActiveTurn) error {
			_, err := c.SteerWithOptions(ctx, SteerInput{Text: "example instruction", SteerID: "s1"})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := newGatedInput("earlier")
			var x *codexAppServerTurn
			c := claudeTurnOn(in)
			if tc.codex {
				x = codexTurnOn(t, in)
				go func() { _ = x.conn.Notify("earlier", nil) }()
			} else {
				go func() { _ = c.writeJSONLine(map[string]string{"text": "earlier"}) }()
			}
			<-in.first
			err := expiring(t, in, func(ctx context.Context) error { return tc.send(ctx, x, c) })
			if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrInputUnknown) {
				t.Fatalf("err = %v, want the sender's own deadline", err)
			}
			close(in.release)
			in.neverGets(t, tc.text)
			if len(c.pendingSteers) != 0 {
				t.Fatal("the steer still counts as pending")
			}
		})
	}
}

func TestAMessageOnItsWayIsReportedAsUnknown(t *testing.T) {
	t.Run("codex steer", func(t *testing.T) {
		in := newGatedInput("turn/steer")
		x := codexTurnOn(t, in)
		cleaned := false
		x.tempCleanups = []func(){func() { cleaned = true }}
		err := expiring(t, in, func(ctx context.Context) error {
			_, err := x.SteerWithOptions(ctx, SteerInput{Text: "example instruction", SteerID: "s1"})
			return err
		})
		close(in.release)
		if !errors.Is(err, ErrInputUnknown) || cleaned {
			t.Fatalf("err = %v, its files removed: %v", err, cleaned)
		}
	})
	t.Run("claude steer", func(t *testing.T) {
		in := newGatedInput("example instruction")
		c := claudeTurnOn(in)
		err := expiring(t, in, func(ctx context.Context) error {
			_, err := c.SteerWithOptions(ctx, SteerInput{Text: "example instruction", SteerID: "s1"})
			return err
		})
		close(in.release)
		if !errors.Is(err, ErrInputUnknown) || c.pendingSteers["s1"] == nil {
			t.Fatalf("err = %v, pending steers %v", err, c.pendingSteers)
		}
	})
	t.Run("sent, no answer", func(t *testing.T) {
		in := newGatedInput("nothing is held")
		c := claudeTurnOn(in)
		err := expiring(t, in, func(ctx context.Context) error { _, err := c.AskSideQuestion(ctx, "example question"); return err })
		if !errors.Is(err, ErrInputUnknown) {
			t.Fatalf("err = %v", err)
		}
	})
}

// givesSteerBack answers cancel_async_message with "cancelled"; the sender gives up right after
// the answer was taken.
type givesSteerBack struct {
	turn   *claudeActiveTurn
	giveUp context.CancelFunc
	got    chan string
}

func (g *givesSteerBack) Close() error { return nil }
func (g *givesSteerBack) Write(b []byte) (int, error) {
	if strings.Contains(string(b), "cancel_async_message") {
		var req struct {
			ID string `json:"request_id"`
		}
		_ = json.Unmarshal(b, &req)
		g.turn.ctrlMu.Lock()
		ch := g.turn.pendingCtrl[req.ID]
		g.turn.ctrlMu.Unlock()
		g.turn.stateMu.Lock() // the sender stops here once it has the answer
		ch <- claudeCtrlReply{subtype: "success", payload: json.RawMessage(`{"cancelled":true}`)}
		go func() {
			for len(ch) > 0 {
				time.Sleep(time.Millisecond)
			}
			g.giveUp()
			g.turn.stateMu.Unlock()
		}()
		return len(b), nil
	}
	g.got <- string(b)
	return len(b), nil
}

// Claude already gave the earlier steer back for the combined one: that one goes out even though
// the second sender gave up meanwhile, or the first message would be lost.
func TestACombinedSteerIsNotTakenBack(t *testing.T) {
	g := &givesSteerBack{got: make(chan string, 4)}
	g.turn = claudeTurnOn(g)
	if _, err := g.turn.SteerWithOptions(context.Background(), SteerInput{Text: "first message", SteerID: "s1"}); err != nil {
		t.Fatal(err)
	}
	<-g.got
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g.giveUp = cancel
	if _, err := g.turn.SteerWithOptions(ctx, SteerInput{Text: "second message", SteerID: "s2"}); err != nil {
		t.Fatalf("the combined steer = %v", err)
	}
	if msg := <-g.got; !strings.Contains(msg, "first message") || !strings.Contains(msg, "second message") {
		t.Fatalf("combined steer = %s", msg)
	}
}
