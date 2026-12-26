package target

import (
	"errors"
	"os/exec"
)

// exitWitness is part of a StreamProcess.
type exitWitness struct {
	// Exited waits for the process and reports whether whoever started it saw it exit by itself, also
	// after being asked to stop. Not when a signal ended it: then what it had started may still run.
	// nil: nobody can say (a container, an SSH host).
	Exited func() bool

	// Lost reports whether the process counts as ended only because its computer or the connection to it was lost.
	// It doesn't wait. nil: there is no connection to lose.
	Lost func() bool

	waitErr error // how it ended, set by Wait
}

// ConnectionLost is Lost for any process.
func (w *exitWitness) ConnectionLost() bool { return w.Lost != nil && w.Lost() }

// exitedItself is Exited for a process this program started.
func (p *StreamProcess) exitedItself() bool {
	var exit *exec.ExitError
	err := p.Wait()
	return err == nil || errors.As(err, &exit) && exit.Exited()
}
