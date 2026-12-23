package node

import (
	"errors"
	"fmt"
	"strings"
)

// deviceExit is the end of a process as its daemon saw it. Every other error of a stream says only that
// the server lost or gave up the process.
type deviceExit string

func (e deviceExit) Error() string { return string(e) }

func (p StreamExitPayload) err() error {
	switch {
	case p.Error != "":
		return deviceExit(p.Error)
	case p.ExitCode != 0:
		return deviceExit(fmt.Sprintf("exit status %d", p.ExitCode))
	}
	return nil
}

// exitedItself reports whether the daemon saw the process exit, and not a signal end it. Daemons send Go's
// words for it: "exit status 143" or "signal: killed".
func exitedItself(err error) bool {
	var exit deviceExit
	return err == nil || errors.As(err, &exit) && strings.HasPrefix(string(exit), "exit status ")
}
