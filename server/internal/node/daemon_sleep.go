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

// errSilentServer ends a session when no message arrived for ProbeInterval and a ping went unanswered.
var errSilentServer = errors.New("server did not answer heartbeat probe")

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

// watchLiveness probes the server with a WebSocket ping when no frame has arrived for quiet.
// This catches half-open TCP connections (network/VPN change without sleep) well before serverSilence.
func (s *daemonSession) watchLiveness(quiet, probeWait time.Duration) {
	if probeWait <= 0 {
		probeWait = 5 * time.Second
	}
	checkEvery := min(max(quiet/3, 50*time.Millisecond), 5*time.Second)
	tick := time.NewTicker(checkEvery)
	defer tick.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
		}
		last := time.Unix(0, s.lastRead.Load())
		if time.Since(last) < quiet {
			continue
		}
		if s.answers(probeWait) {
			s.lastRead.Store(time.Now().UnixNano())
			continue
		}
		s.lost(fmt.Errorf("%w after %s of silence", errSilentServer, quiet.Round(time.Second)))
		return
	}
}

// answers asks the server for a sign of life. Each caller registers its own waiter keyed by the
// unique ping payload, so concurrent probes (sleep + liveness) never steal or discard each other's pongs.
func (s *daemonSession) answers(within time.Duration) bool {
	question := uuid.NewString()
	ch := make(chan struct{})
	s.pongMu.Lock()
	if s.pongWaiters == nil {
		s.pongWaiters = make(map[string]chan struct{})
	}
	s.pongWaiters[question] = ch
	s.pongMu.Unlock()
	defer func() {
		s.pongMu.Lock()
		delete(s.pongWaiters, question)
		s.pongMu.Unlock()
	}()

	timeout := time.NewTimer(within)
	defer timeout.Stop()
	if s.conn.WriteControl(websocket.PingMessage, []byte(question), time.Now().Add(within)) != nil {
		return false
	}
	select {
	case <-ch:
		return true
	case <-timeout.C:
		return false
	case <-s.ctx.Done():
		return false
	}
}

// heardPong runs in the session's read loop and never waits.
func (s *daemonSession) heardPong(answer string) error {
	s.pongMu.Lock()
	ch, ok := s.pongWaiters[answer]
	if ok {
		delete(s.pongWaiters, answer)
	}
	s.pongMu.Unlock()
	if ok {
		close(ch)
	}
	return nil
}
