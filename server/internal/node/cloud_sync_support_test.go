package node

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type versionedNode struct {
	NodeRuntime
	version string
	answer  func(ctx context.Context) error
	asked   int
}

func (n *versionedNode) Info() protocol.NodeInfo { return protocol.NodeInfo{Version: n.version} }
func (n *versionedNode) CloudSync(ctx context.Context, q cloudsync.Request) (cloudsync.Response, error) {
	if n.asked++; q.Action != "close" || q.ID != "" {
		return cloudsync.Response{}, errors.New("not the harmless question")
	}
	return cloudsync.Response{}, n.answer(ctx)
}

func TestCloudSyncProblem(t *testing.T) {
	before := cloudSyncAnswerTime
	cloudSyncAnswerTime = 50 * time.Millisecond
	t.Cleanup(func() { cloudSyncAnswerTime = before })
	silent := func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	yes := func(context.Context) error { return nil }
	for _, c := range []struct {
		version string
		answer  func(context.Context) error
		want    string
		asked   int
	}{
		{"v0.2.1", silent, "too old for this (v0.2.1)", 0},
		{"0.1.9", silent, "too old", 0},
		{"v0.2.8", yes, "", 1},
		{"v0.2.1-3-gabc1234", yes, "", 1}, // somebody's own build after it
		{"v0.2.1-3-gabc1234", silent, "doesn't answer", 1},
		{"dev", silent, "doesn't answer", 1},
		{"", yes, "", 1},
		{"v0.2.8", func(context.Context) error { return errors.New("the connection is gone") }, "", 1},
	} {
		n := &versionedNode{version: c.version, answer: c.answer}
		if got := CloudSyncProblem(t.Context(), n); (c.want == "") != (got == "") || !strings.Contains(got, c.want) || n.asked != c.asked {
			t.Errorf("%q: %q after %d questions, want %q after %d", c.version, got, n.asked, c.want, c.asked)
		}
	}
}

// The real endpoint of a device answers that question and changes nothing.
func TestTheHarmlessQuestionIsAnswered(t *testing.T) {
	ep := &cloudsync.Endpoint{}
	if out, err := ep.Handle(t.Context(), cloudsync.Request{Action: "close"}, false); err != nil || out.ID != "" {
		t.Errorf("%+v, %v", out, err)
	}
}
