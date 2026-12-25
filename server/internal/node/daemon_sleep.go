package node

import (
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

// A sandbox that is paused with its memory stops the daemon in the middle of whatever it does. The connection usually dies
// meanwhile, and nobody can tell the daemon: it would believe in it until serverSilence is over. So it looks at the clock
// itself, and asks the server when it finds that it didn't run for a while (TON-488).

const (
	sleepLook  = time.Second     // how often it looks
	sleepProbe = 2 * time.Second // how long the server has to answer after a sleep
)

// errSlept ends a session whose server didn't answer after a sleep. The next one starts at once.
var errSlept = errors.New("the connection didn't survive a sleep")

// sleptFor is how long nothing ran here between two looks. Some systems let the monotonic clock stand still during a sleep,
// others move it on with the wall clock. The larger one counts.
func sleptFor(last, now time.Time) time.Duration {
	return max(now.Sub(last), now.Round(0).Sub(last.Round(0)))
}

// watchSleep closes the connection when the daemon didn't run for longer than gap and the server doesn't answer after that.
// A busy machine can look like a sleep. The connection answers then, and stays.
func (s *daemonSession) watchSleep(gap time.Duration) {
	tick := time.NewTicker(sleepLook)
	defer tick.Stop()
	for last := time.Now(); ; last = time.Now() {
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
		}
		if away := sleptFor(last, time.Now()); away > gap && !s.answers(sleepProbe) {
			s.lost(fmt.Errorf("%w of %s", errSlept, away.Round(time.Second)))
			return
		}
	}
}

// answers asks the server for a sign of life. Only the answer to this very question counts: a message from before the sleep
// may still wait to be read.
func (s *daemonSession) answers(within time.Duration) bool {
	question := uuid.NewString()
	timeout := time.NewTimer(within)
	defer timeout.Stop()
	if s.conn.WriteControl(websocket.PingMessage, []byte(question), time.Now().Add(within)) != nil {
		return false
	}
	for {
		select {
		case answer := <-s.pongs:
			if answer == question {
				return true
			}
		case <-timeout.C:
			return false
		case <-s.ctx.Done():
			return false
		}
	}
}

// heardPong runs in the session's read loop and never waits.
func (s *daemonSession) heardPong(answer string) error {
	select {
	case s.pongs <- answer:
	default:
	}
	return nil
}
