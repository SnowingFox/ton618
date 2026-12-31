package turn

import (
	"errors"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// Everybody who may open the thread reads why its turn failed, so it names no unsaved file (TON-641).
func TestATurnsErrorNamesNoUnsavedFile(t *testing.T) {
	err := &sandbox.GateError{Code: protocol.CloudErrWorkElsewhere, Err: errors.New("not saved: .env"), Open: "its work could not be saved"}
	if got := cloudGateMessage(err); got != "its work could not be saved" {
		t.Errorf("the turn says %q", got)
	}
	if got := openError(err); got.Error() != "its work could not be saved" {
		t.Errorf("the trace says %q", got)
	}
	if err.Open = ""; openError(err) != error(err) || cloudGateMessage(err) != "not saved: .env" {
		t.Errorf("a text without names is gone: %q", cloudGateMessage(err))
	}
}
