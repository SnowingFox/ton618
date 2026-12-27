package api

import (
	"context"
	"net/http"
	"regexp"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// What counts as input in an open terminal or desktop (TON-583). Whoever may only read gets neither.

// askedFor reports whether somebody clicked for this connection. A page that is loaded again, or connects again after a break,
// doesn't say it: it wakes nothing and is no input.
func askedFor(r *http.Request) bool { return r.URL.Query().Get("asked") == "1" }

// terminalReplies is what a terminal answers by itself: where the cursor is, what it can do, its colors, that it has the focus.
var terminalReplies = regexp.MustCompile(`^(?:\x1b(?:\[[IO]|\[\d+;\d+R|\[[?>=][\d;]*[cuRn]|\[\d*n|\[\??[\d;]*\$y|\][^\x07\x1b]*(?:\x07|\x1b\\)|P[^\x1b]*\x1b\\))+$`)

func isTyped(data []byte) bool { return len(data) > 0 && !terminalReplies.Match(data) }

// Messages of a desktop's viewer (RFB). It sends each in a frame of its own. Everything else it also sends by itself.
const (
	rfbKey          = 4
	rfbPointer      = 5
	rfbSetSize      = 251
	rfbKeyWithPlace = 255
)

func isDesktopInput(kind byte) bool {
	return kind == rfbKey || kind == rfbPointer || kind == rfbKeyWithPlace
}

// asleepMsg is the last frame to a page whose sandbox sleeps.
var asleepMsg = shellControlMsg{Type: "error", Code: "sandbox_sleeping", Message: "Machine is sleeping"}

// sandboxSleeps reports whether a shell ended only because its sandbox went to sleep.
func (s *Server) sandboxSleeps(id string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	row, err := s.db.GetCloudSandbox(ctx, id)
	return err == nil && (row.ShownState() == protocol.CloudSandboxPaused || row.State == protocol.CloudSandboxPausing)
}

// sleepNews is the frame for what a screen's people have to know. gone: the connection has no purpose any more.
func sleepNews(n sandbox.ScreenNews) (msg shellControlMsg, gone bool) {
	if n.Asleep {
		return asleepMsg, true
	}
	return shellControlMsg{Type: "sleeps", SleepsIn: int((n.SleepsIn + time.Second - 1) / time.Second), Final: n.Final, Ends: n.Ends}, false
}
