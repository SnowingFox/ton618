package hotreload

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// causeTaker keeps the cause of the last steer.
type causeTaker struct {
	*fakeTurnController
	got protocol.Cause
}

func (c *causeTaker) SteerTurnWithAttachments(ctx context.Context, threadID, text string, atts []protocol.TurnAttachment) (protocol.SteerReceipt, error) {
	c.got = auth.CauseOf(ctx)
	return c.fakeTurnController.SteerTurnWithAttachments(ctx, threadID, text, atts)
}

// olderServer sends what a server from before TON-528 sends.
type olderServer struct{ http.RoundTripper }

func (o olderServer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Del(PeerCauseHowHeader)
	return o.RoundTripper.RoundTrip(r)
}

// A message for a turn on the draining server says there how its person was signed in. An older server doesn't say it.
func TestASteerKeepsItsCauseOnTheWayToTheOldServer(t *testing.T) {
	dir, err := os.MkdirTemp("", "t618hr-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ctrl := &causeTaker{fakeTurnController: &fakeTurnController{activeTurns: map[string]string{"thread-1": "turn-1"}}}
	sock := filepath.Join(dir, "p-7528.sock")
	drain, err := StartDrainServer(sock, ctrl)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { drain.Close() })
	hub := NewPeerHub(PeerHubConfig{Dir: dir})
	t.Cleanup(func() { hub.Close() })
	hub.DiscoverAndAttach(context.Background())
	steer := func(c protocol.Cause) protocol.Cause {
		t.Helper()
		if _, err := hub.SteerTurn(auth.WithCauseOf(context.Background(), c), "thread-1", "more", nil); err != nil {
			t.Fatal(err)
		}
		return ctrl.got
	}
	for _, c := range []protocol.Cause{
		{By: "alice", Via: protocol.SignInWeb, Directly: true},
		{By: "alice", Via: protocol.SignInCLI},
		{By: "alice", Directly: true},
		{By: "alice"},
		{},
	} {
		if got := steer(c); got != c {
			t.Errorf("%+v arrives as %+v", c, got)
		}
	}
	hub.mu.RLock()
	client := hub.peers[sock].client
	hub.mu.RUnlock()
	client.Transport = olderServer{client.Transport}
	if got := steer(protocol.Cause{By: "alice", Via: protocol.SignInWeb, Directly: true}); got != (protocol.Cause{By: "alice"}) {
		t.Errorf("from an older server: %+v", got)
	}
}
