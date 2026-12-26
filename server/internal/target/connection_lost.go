package target

import (
	"errors"
	"fmt"
)

// ErrConnectionLost: the connection to the computer ended. What was sent to it may have arrived, so a command
// that failed with this may have run.
var ErrConnectionLost = errors.New("remote daemon disconnected")

// ErrNeverSent is ErrConnectionLost for a command that certainly did not run, because it was not sent.
var ErrNeverSent = fmt.Errorf("%w before the command was sent", ErrConnectionLost)
