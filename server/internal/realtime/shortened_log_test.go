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

// loggedThread has events up to last; those up to through left its log. shortenWhileRead: they go while a page reads it.
type loggedThread struct {
	last, through    int64
	shortenWhileRead bool
	failMark         bool
	failReadFrom     int64 // the read that asks for events after this seq or a later one fails; 0: none
}

func (s *loggedThread) GetThread(context.Context, string) (protocol.Thread, error) {
	return protocol.Thread{ID: "th", LastSeq: s.last}, nil
}

func (s *loggedThread) ListEventsAfterSeq(_ context.Context, _ string, after int64, limit int) (out []protocol.ThreadEventRecord, _ error) {
	if s.failReadFrom > 0 && after >= s.failReadFrom {
		return nil, errors.New("away")
	}
	gone := s.through
	if s.shortenWhileRead {
		s.through = 10
	}
	for seq := max(after, gone) + 1; seq <= s.last && len(out) < limit; seq++ {
		out = append(out, protocol.ThreadEventRecord{ThreadID: "th", Seq: seq, Event: protocol.StreamEvent{Type: "text_delta", Delta: "x"}})
	}
	return out, nil
}

func (s *loggedThread) EventsShortenedThrough(context.Context, string) (int64, error) {
	if s.failMark {
		return 0, errors.New("away")
	}
	return s.through, nil
}

// A page that has seen less than what left the log would miss it without a word, so it is told to load again (TON-562).
func TestAPageBehindAShortenedLogIsToldToLoadAgain(t *testing.T) {
	for name, c := range map[string]struct {
		thread loggedThread
		after  int64
		again  bool
		events int
	}{
		"never shortened":          {loggedThread{last: 12}, 3, false, 9},
		"has seen all that left":   {loggedThread{last: 12, through: 10}, 10, false, 2},
		"has seen less":            {loggedThread{last: 12, through: 10}, 9, true, 0},
		"shortened while it reads": {loggedThread{last: 12, shortenWhileRead: true}, 3, true, 0},
	} {
		client := newWSClient(nil)
		NewHub(&c.thread).subscribeAndReplay(context.Background(), client, "th", c.after)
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

// When the database fails, nobody knows what is missing. The page gets nothing that looks complete, not even a part, and
// comes back. It doesn't load the chat again: nothing says that it has to.
func TestAPageComesBackWhenNobodyKnowsWhatIsMissing(t *testing.T) {
	for name, thread := range map[string]*loggedThread{
		"the mark can't be read":   {last: 12, failMark: true},
		"the events can't be read": {last: 12, failReadFrom: 1},
		"only their second page":   {last: 3 + replayPageLimit + 5, failReadFrom: 3 + replayPageLimit},
	} {
		ts := accessTestServer(t, NewHub(thread), nil)
		conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/ws/threads/th?after_seq=3", http.Header{"X-Test-User": {"ada"}})
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, frame, err := conn.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseTryAgainLater) {
			t.Errorf("%s: the socket got %q, %v", name, frame, err)
		}
		_ = conn.Close()
	}
}
