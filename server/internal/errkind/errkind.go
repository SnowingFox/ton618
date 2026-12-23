// Package errkind describes an error for the server log without its text (TON-406).
//
// The text of an error can hold what a person or an agent wrote: the stderr of a program, an RPC message,
// the name of a file, a value the database refused. The person sees it in their thread. The log gets the
// kind and the size. Nothing is copied out of a text, not even a number: codes come from the fields of an
// error's type, and of the words only the server's own list is logged.
package errkind

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Of returns what the log may say about err, such as "*target.GitError, ExitCode 128, authentication failed, 212 bytes of text".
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
	for _, code := range codes(err) {
		add(code)
	}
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
		t := reflect.TypeOf(value)
		if t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if t.PkgPath() == "runtime" {
			return err.Error() // Go's own words, such as an index that is out of range
		}
	}
	return fmt.Sprintf("%T", value)
}

// Code returns an error code of an agent program if the server knows it, else its size: the program makes it up.
func Code(code string) string {
	if code == "" {
		return "none"
	}
	if slices.Contains(agentCodes, code) {
		return code
	}
	return fmt.Sprintf("unknown, %d bytes", len(code))
}

// agentCodes are the codes that internal/harness gives, and those of the agent programs that it passes on.
var agentCodes = []string{
	"authentication_error", "authentication_failed", "billing_error", "bypass_permissions_disabled", "claude_error", "codex_disconnected",
	"codex_error", "codex_exec_error", "codex_exec_failed", "codex_turn_failed", "content_policy_violation", "context_length_exceeded",
	"error_during_execution", "error_max_budget_usd", "error_max_structured_output_retries", "error_max_turns", "gateway_auth_error",
	"llm_error", "opencode_acp_error", "opencode_error", "opencode_run_error", "out_of_credits", "process_exit_error",
	"process_exited_unexpectedly", "prompt_too_long", "provider_billing_error", "provider_error", "rate_limited", "server_restarted",
	"stream_read_error", "success", "turn_failed", "unauthorized", "wait_error",
}

// Args returns the arguments of a log call with every error replaced by what Of says about it.
func Args(args []any) []any {
	out := slices.Clone(args)
	for i, arg := range out {
		if err, ok := arg.(error); ok {
			out[i] = Of(err)
		}
	}
	return out
}

// Logger prints errors by their kind only.
type Logger struct{ To *log.Logger }

func (l Logger) Printf(format string, args ...any) { l.To.Printf(format, Args(args)...) }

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

// codes are the numbers that the error types in the chain hold as such: the exit code of a program, the
// status of a host, the code of an RPC answer.
func codes(err error) (out []string) {
	for ; err != nil; err = errors.Unwrap(err) {
		if exit, ok := err.(interface{ ExitCode() int }); ok {
			out = append(out, fmt.Sprintf("ExitCode %d", exit.ExitCode()))
		}
		v := reflect.Indirect(reflect.ValueOf(err))
		if v.Kind() != reflect.Struct {
			continue
		}
		for _, name := range []string{"ExitCode", "StatusCode", "HTTPStatus", "Status", "Code"} {
			// Only a field of its own: one behind an embedded nil pointer can't be read.
			at, ok := v.Type().FieldByName(name)
			if ok && len(at.Index) == 1 && v.Field(at.Index[0]).CanInt() && v.Field(at.Index[0]).Int() != 0 {
				out = append(out, fmt.Sprintf("%s %d", name, v.Field(at.Index[0]).Int()))
			}
		}
	}
	return out
}

// reasons are what programs often say. Only the words of this list reach the log, whoever wrote them.
var reasons = []string{
	"authentication failed", "permission denied", "access denied", "could not read username", "repository not found", "not a git repository",
	"already exists", "no space left on device", "disk quota exceeded", "could not resolve host", "connection refused", "connection reset",
	"network is unreachable", "timed out", "deadline exceeded", "unexpected eof", "early eof", "hung up", "command not found", "not connected",
	"rate limit", "overloaded", "invalid api key", "unauthorized", "context length",
}
