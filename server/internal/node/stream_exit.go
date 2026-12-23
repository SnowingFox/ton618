package node

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
)

// exitStatus is how a daemon words the end of a process that exited by itself and not with 0. Its code is 1
// then. The end by a signal reads "signal: killed", and what the daemon itself stopped has its own reason.
var exitStatus = regexp.MustCompile(`^exit status [0-9]+$`)

// readExit reads a device's message about the end of a process. exited is true only when it says clearly that
// the process exited by itself.
func readExit(payload json.RawMessage) (exited bool, err error) {
	var p struct {
		ExitCode *int   `json:"exitCode"`
		Error    string `json:"error"`
	}
	switch jsonErr := json.Unmarshal(payload, &p); {
	case jsonErr != nil:
		return false, fmt.Errorf("decode the end of the process: %w", jsonErr)
	case p.Error != "":
		return p.ExitCode != nil && *p.ExitCode == 1 && exitStatus.MatchString(p.Error), errors.New(p.Error)
	case p.ExitCode == nil:
		return false, errors.New("the device did not say how the process ended")
	case *p.ExitCode != 0:
		return false, fmt.Errorf("remote command exited with code %d", *p.ExitCode)
	}
	return true, nil
}
