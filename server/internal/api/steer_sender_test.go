package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// senderPeer is a draining peer running the live turn; it records who each forwarded steer is
// from (what reaches the harness, the turn_steered event and the steer block on that server).
type senderPeer struct {
	stubCloudPeer
	mu      sync.Mutex
	sources []*protocol.MessageSource
	persons []bool
}

func (p *senderPeer) SteerTurn(ctx context.Context, _ string, _ string, _ []protocol.TurnAttachment) (protocol.SteerReceipt, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sources = append(p.sources, turn.SteerSourceFrom(ctx))
	p.persons = append(p.persons, turn.SteerFromPersonFrom(ctx))
	return protocol.SteerReceipt{SteerID: "s", TurnID: "turn-live", Status: "queued"}, nil
}

// TON-332 M2 (review v2): POST /steer from an agent's `ton` CLI (turn token, or the owner key
// with the acting-thread header) carries the same user identity as the owner but is not the
// owner's message. It must reach the turn with the agent's thread as its structured source, so
// it never folds with the owner's steer and never renders as "mine". The owner's own steer from
// the app is marked as a person's.
func TestDirectSteerSenderIsTheAgentThreadOrThePerson(t *testing.T) {
	f := newSharingFixture(t)
	th := f.thread("workspace", true)
	crew, err := f.store.CreateThread(f.ctx, protocol.Thread{
		WorkspaceID: f.teamWS.ID, TargetID: "tgt-" + f.teamWS.ID, CreatedByUserID: f.creator.ID, CaptainID: th.ID,
		Title: "Build checks", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusRunning,
	})
	if err != nil {
		t.Fatal(err)
	}
	peer := &senderPeer{stubCloudPeer: stubCloudPeer{threadID: th.ID}}
	f.srv.coordinator.SetPeerProxy(peer)
	path := "/api/threads/" + th.ID + "/steer"

	// The owner, from the app (session token, no acting thread).
	if rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodPost, path, map[string]string{"text": "fix the sidebar"}); rec.Code != http.StatusOK {
		t.Fatalf("owner steer: %d %s", rec.Code, rec.Body)
	}
	// The crew agent's CLI on the same person's credentials, acting as its own thread.
	if rec := f.doWith(f.creatorTok, f.teamWS.ID, http.MethodPost, path, map[string]string{"text": "Checking build output"},
		map[string]string{ActingThreadHeader: crew.ID}); rec.Code != http.StatusOK {
		t.Fatalf("agent steer: %d %s", rec.Code, rec.Body)
	}
	// The captain's turn token steering its own crew thread (agents may drive their crew).
	crewPeer := &senderPeer{stubCloudPeer: stubCloudPeer{threadID: crew.ID}}
	f.srv.coordinator.SetPeerProxy(crewPeer)
	tok, err := f.authn.IssueTurnTokenForUser(f.ctx, f.teamWS.ID, f.creator.ID, th.ID, "turn-cap", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if rec := f.do(tok, f.teamWS.ID, http.MethodPost, "/api/threads/"+crew.ID+"/steer", map[string]string{"text": "Rebase onto main"}); rec.Code != http.StatusOK {
		t.Fatalf("captain turn-token steer: %d %s", rec.Code, rec.Body)
	}
	crewPeer.mu.Lock()
	if len(crewPeer.sources) != 1 || crewPeer.persons[0] || crewPeer.sources[0] == nil || crewPeer.sources[0].ThreadID != th.ID {
		t.Fatalf("captain steer forwarded as sources=%+v persons=%v", crewPeer.sources, crewPeer.persons)
	}
	crewPeer.mu.Unlock()

	peer.mu.Lock()
	defer peer.mu.Unlock()
	if len(peer.sources) != 2 {
		t.Fatalf("want 2 forwarded steers on the captain, got %d", len(peer.sources))
	}
	if peer.sources[0] != nil || !peer.persons[0] {
		t.Fatalf("owner steer forwarded as source=%+v person=%v", peer.sources[0], peer.persons[0])
	}
	if src := peer.sources[1]; peer.persons[1] || src == nil || src.Kind != protocol.MessageSourceThread || src.ThreadID != crew.ID || src.Title != "Build checks" {
		t.Fatalf("agent steer (acting-thread header) forwarded as source=%+v person=%v", src, peer.persons[1])
	}
}

// TON-332 L1 (review v3): a turn token already names its thread. If the thread's display data
// can't be read, the steer still comes from that thread: never the person whose identity it uses.
func TestTurnTokenSteerKeepsItsThreadWhenTheLookupFails(t *testing.T) {
	f := newSharingFixture(t)
	r := httptest.NewRequest(http.MethodPost, "/api/threads/x/steer", nil)
	ctx := auth.WithPrincipal(r.Context(), auth.Principal{Kind: auth.PrincipalTurn, WorkspaceID: f.teamWS.ID, UserID: f.creator.ID, ThreadID: "gone-thread", TurnID: "turn-x"})
	got := f.srv.withSteerSenderOf(ctx, r.WithContext(ctx))
	src := turn.SteerSourceFrom(got)
	if turn.SteerFromPersonFrom(got) || src == nil || src.Kind != protocol.MessageSourceThread || src.ThreadID != "gone-thread" {
		t.Fatalf("turn-token steer with no thread row = source %+v person %v", src, turn.SteerFromPersonFrom(got))
	}

	// A caller-supplied acting-thread header still needs a real thread the caller may act as.
	h := httptest.NewRequest(http.MethodPost, "/api/threads/x/steer", nil)
	h.Header.Set(ActingThreadHeader, "gone-thread")
	uctx := auth.WithPrincipal(h.Context(), auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: f.teamWS.ID, UserID: f.creator.ID})
	got = f.srv.withSteerSenderOf(uctx, h.WithContext(uctx))
	if turn.SteerSourceFrom(got) != nil || !turn.SteerFromPersonFrom(got) {
		t.Fatalf("unknown acting-thread header = source %+v person %v", turn.SteerSourceFrom(got), turn.SteerFromPersonFrom(got))
	}
}
