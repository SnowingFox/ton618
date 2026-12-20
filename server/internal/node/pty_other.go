//go:build !unix

package node

import "context"

func ptySupportedOnOS() bool { return false }

// StartLocalPTY returns ErrPTYUnsupported on non-Unix platforms.
func StartLocalPTY(_ context.Context, _ PTYSpec) (PTYSession, error) {
	return nil, ErrPTYUnsupported
}
