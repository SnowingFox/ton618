package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// shortenedStore is a thread whose log lost events up to through. shortenWhileRead: they go while a page reads it.
type shortenedStore struct {
	through          int64
	shortenWhileRead bool
	err              error
}

func (s *shortenedStore) GetThread(context.Context, string) (protocol.Thread, error) {
	return protocol.Thread{ID: "th", LastSeq: 12}, nil
}

func (s *shortenedStore) ListEventsAfterSeq(_ context.Context, _ string, after int64, _ int) (out []protocol.ThreadEventRecord, _ error) {
	if s.shortenWhileRead {
		s.through = 10
	}
	for seq := max(after, 10) + 1; seq <= 12; seq++ {
		out = append(out, protocol.ThreadEventRecord{ThreadID: "th", Seq: seq, Event: protocol.StreamEvent{Type: "text_delta", Delta: "x"}})
	}
	return out, nil
}

func (s *shortenedStore) EventsShortenedThrough(context.Context, string) (int64, error) {
	return s.through, s.err
}

// A page that has seen less than what left the log would miss it without a word, so it is told to load again (TON-562).
func TestAPageBehindAShortenedLogIsToldToLoadAgain(t *testing.T) {
	for name, c := range map[string]struct {
		store  shortenedStore
		after  int64
		again  bool
		events int
	}{
		"never shortened":          {shortenedStore{}, 3, false, 2},
		"has seen all that left":   {shortenedStore{through: 10}, 10, false, 2},
		"has seen less":            {shortenedStore{through: 10}, 9, true, 0},
		"shortened while it reads": {shortenedStore{shortenWhileRead: true}, 3, true, 0},
	} {
		client := newWSClient(nil)
		NewHub(&c.store).subscribeAndReplay(context.Background(), client, "th", c.after)
		again, events := false, 0
		for len(client.send) > 0 {
			var msg protocol.WSServerMessage
			if err := json.Unmarshal(<-client.send, &msg); err != nil {
				t.Fatal(err)
			}
			again = again || msg.Code == "events_shortened"
			if msg.Type == "event" {
				events++
			}
		}
		if again != c.again || events != c.events {
			t.Errorf("%s: told to load again: %t, %d events, want %t, %d", name, again, events, c.again, c.events)
		}
	}
}

// When the database doesn't say whether events are missing, the page gets no first message that looks complete. It comes back.
func TestAPageComesBackWhenNobodyKnowsWhatIsMissing(t *testing.T) {
	ts := accessTestServer(t, NewHub(&shortenedStore{err: errors.New("away")}), nil)
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/ws/threads/th?after_seq=3", http.Header{"X-Test-User": {"ada"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, frame, err := conn.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseTryAgainLater) {
		t.Errorf("the socket got %q, %v", frame, err)
	}
}
