package harness

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-459: what OpenCode 2.5.0 sent while a provider asked it to wait, shortened. A subagent's wait isn't the turn's, and the
// null at the next try shows nothing by itself.
func TestOpenCodeWaitIsShown(t *testing.T) {
	at := time.Now().Add(10 * time.Minute).UTC().Truncate(time.Millisecond)
	wait := `{"attempt":2,"nextRetryAt":"` + at.Format("2006-01-02T15:04:05.000Z") + `","error":{"type":"provider.rate-limit","message":"please wait","status":429,"response":{"body":"{}"}}}`
	var got []protocol.StreamEvent
	turn := &openCodeACPTurn{sessionID: "ses_1", req: TurnRequest{TurnID: "t1"}, cb: Callbacks{OnEvent: func(ev protocol.StreamEvent) { got = append(got, ev) }}}
	for _, u := range []struct{ session, meta string }{
		{"ses_1", `{"opencode/retry":` + wait + `}`},
		{"ses_sub", `{"opencode/retry":` + wait + `}`},
		{"ses_1", `{"opencode/retry":null}`},
		{"ses_1", `{"opencode/other":1}`},
		{"ses_1", `null`},
		{"ses_1", `{"opencode/retry":"soon"}`},
	} {
		turn.handleNotification("session/update", json.RawMessage(`{"sessionId":"`+u.session+`","update":{"sessionUpdate":"session_info_update","_meta":`+u.meta+`}}`))
	}
	if len(got) != 1 {
		t.Fatalf("events: %+v", got)
	}
	ev := got[0]
	if ev.Type != "turn_retrying" || ev.TurnID != "t1" || *ev.Attempt != 2 || *ev.ErrorStatus != 429 || ev.Message != "Rate limited by the model provider" {
		t.Fatalf("%+v", ev)
	}
	if shown, err := time.Parse(time.RFC3339Nano, ev.RetryAt); err != nil || shown.Sub(at).Abs() > time.Second || *ev.RetryAfterMS < 590_000 {
		t.Fatalf("until %s (%d ms), want %s", ev.RetryAt, *ev.RetryAfterMS, at)
	}
}
