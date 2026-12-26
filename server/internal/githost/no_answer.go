package githost

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
)

// noAnswerError is a net.Error with a text that holds no login: the host gave no answer, which another try may change.
type noAnswerError struct {
	text    string
	timeout bool
}

var _ net.Error = (*noAnswerError)(nil)

func (e *noAnswerError) Error() string   { return e.text }
func (e *noAnswerError) Timeout() bool   { return e.timeout }
func (e *noAnswerError) Temporary() bool { return true }

// noAnswer is err, which an http.Client or a read of its answer returned, with that text. A certificate that isn't good is
// the same one next time, so it is no missing answer.
func noAnswer(err error, text string) error {
	var untrusted *tls.CertificateVerificationError
	if errors.As(err, &untrusted) {
		return errors.New(text)
	}
	var lost net.Error
	return &noAnswerError{text: text, timeout: errors.As(err, &lost) && lost.Timeout() || errors.Is(err, context.DeadlineExceeded)}
}
