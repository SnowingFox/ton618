// Package errkind describes an error for the server log without its text (TON-406).
//
// The text of an error can hold what a person or an agent wrote: the stderr of a program, an RPC message,
// the name of a file, a value the database refused. The person sees it in their thread. The log gets the
// kind and the size.
package errkind

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Of returns what the log may say about err, such as "exit code 128, authentication failed, 212 bytes of text".
func Of(err error) string {
	if err == nil {
		return "no error"
	}
	var kinds []string
	add := func(kind string) {
		if kind != "" && !slices.Contains(kinds, kind) {
			kinds = append(kinds, kind)
		}
	}
	add(typeName(err))
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		add("SQLSTATE " + pg.Code)
		add(pg.ConstraintName)
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		add(errno.Error())
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		add("host name not found")
	}
	for _, known := range []struct {
		err  error
		kind string
	}{
		{context.DeadlineExceeded, "timeout"}, {context.Canceled, "cancelled"}, {pgx.ErrNoRows, "no rows"},
		{fs.ErrNotExist, "no such file"}, {fs.ErrPermission, "permission denied"}, {io.ErrUnexpectedEOF, "cut off"}, {io.EOF, "end of data"},
	} {
		if errors.Is(err, known.err) {
			add(known.kind)
		}
	}
	text := err.Error()
	for _, m := range numbers.FindAllString(text, 3) {
		add(m)
	}
	low := strings.ToLower(text)
	for _, reason := range reasons {
		if strings.Contains(low, reason) {
			add(reason)
		}
	}
	if len(kinds) == 0 {
		add("unknown kind")
	}
	return fmt.Sprintf("%s, %d bytes of text", strings.Join(kinds, ", "), len(text))
}

// Text is Of for a message that is not an error, such as the reason an agent gave.
func Text(text string) string {
	if text == "" {
		return "no text"
	}
	return Of(errors.New(text))
}

// Panic returns what the log may say about a recovered panic, next to its stack.
func Panic(value any) string {
	if err, ok := value.(runtime.Error); ok {
		return err.Error() // Go's own words, such as an index that is out of range
	}
	return fmt.Sprintf("%T", value)
}

// Code returns an error code that another program gave, or its size when it is no plain code.
func Code(code string) string {
	if plainCode.MatchString(code) {
		return code
	}
	return fmt.Sprintf("%d bytes", len(code))
}

var plainCode = regexp.MustCompile(`^[A-Za-z0-9_.-]{0,48}$`)

// typeName is the first error type in the chain that says something, such as *target.GitError.
func typeName(err error) string {
	for ; err != nil; err = errors.Unwrap(err) {
		switch name := fmt.Sprintf("%T", err); name {
		case "*errors.errorString", "*errors.joinError", "*fmt.wrapError", "*fmt.wrapErrors":
		default:
			return name
		}
	}
	return ""
}

// numbers are codes that programs and hosts give in their text.
var numbers = regexp.MustCompile(`\b(exit (code |status )?|exited |jsonrpc error |HTTP |returned error: )-?\d{1,6}\b`)

// reasons are what programs often say. Only the words of this list reach the log, whoever wrote them.
var reasons = []string{
	"authentication failed", "permission denied", "access denied", "could not read username", "repository not found", "not a git repository",
	"already exists", "no space left on device", "disk quota exceeded", "could not resolve host", "connection refused", "connection reset",
	"network is unreachable", "timed out", "deadline exceeded", "unexpected eof", "early eof", "hung up", "command not found", "not connected",
	"rate limit", "overloaded", "invalid api key", "unauthorized", "context length",
}
