package realtime

import (
	"context"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type modelStore struct {
	EventStore
	lookups int
}

func (s *modelStore) PersonalRouteOwners(_ context.Context, ids []string) protocol.PersonalRoutes {
	s.lookups++
	out := protocol.PersonalRoutes{}
	for _, id := range ids {
		if id == "private-id" {
			out[id] = "ada"
		}
	}
	return out
}

func TestPersonalRouteLiveReplayAndWorkspaceSnapshots(t *testing.T) {
	store := &modelStore{}
	hub := NewHub(store)
	owner, peer := newWSClient(nil), newWSClient(nil)
	owner.userID, peer.userID = "ada", "max"
	for _, client := range []*wsClient{owner, peer} {
		hub.registerThreadClient("th", client)
	}
	hub.workspaceConns["ws"] = map[*wsClient]struct{}{owner: {}, peer: {}}
	check := func(client *wsClient, visible bool) {
		t.Helper()
		select {
		case frame := <-client.send:
			if strings.Contains(string(frame), "private-id") != visible || strings.Contains(string(frame), "private-model") != visible {
				t.Fatalf("frame for %s: %s", client.userID, frame)
			}
		default:
			t.Fatal("no frame")
		}
	}
	rec := protocol.ThreadEventRecord{ThreadID: "th", Seq: 1, Event: protocol.StreamEvent{Type: "turn_started", RouteID: "private-id", ModelKey: "private-model"}}
	hub.BroadcastThreadEvent(rec)
	check(owner, true)
	check(peer, false)
	th := protocol.Thread{ID: "th", WorkspaceID: "ws", RouteID: "private-id", ModelKey: "private-model", BotConfig: &protocol.BotConfig{CrewRouteID: "private-id", CrewModelKey: "private-model"}}
	hub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{Type: "thread.updated", Thread: &th})
	check(peer, false)
	check(owner, true)
	if th.BotConfig.CrewRouteID != "private-id" {
		t.Error("redaction mutated the original")
	}
	events := []protocol.ThreadEventRecord{rec, {Event: protocol.StreamEvent{RouteID: "shared", ModelKey: "team"}}}
	hub.replayRoutes(context.Background(), events, peer.userID)
	if events[0].Event.ModelKey != "" || events[0].Event.RouteID != "" || events[1].Event.ModelKey != "team" {
		t.Error("incorrect replay redaction")
	}
	hub.BroadcastThreadEvent(protocol.ThreadEventRecord{ThreadID: "th", Seq: 2, Event: protocol.StreamEvent{Type: "text_delta", Delta: "text"}})
	if store.lookups != 3 {
		t.Errorf("got %d route lookups, want one per snapshot, turn start and replay, none for deltas", store.lookups)
	}
}

func TestPersonalRouteQuotaUsesPrivateChannel(t *testing.T) {
	ev := protocol.StreamEvent{Type: "rate_limit_updated", Provider: "codex", Quota: &protocol.QuotaStatus{AccountLabel: "personal"}, Message: "retry shortly"}
	public := threadEventForViewers(ev)
	if public.Quota != nil || public.Provider != "" || public.Message != ev.Message || ev.Quota == nil {
		t.Fatal("the transcript should carry only the retry notice")
	}
}
