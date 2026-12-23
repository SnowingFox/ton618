package db

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"syscall"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestAwayIsOnlyADatabaseThatCannotBeReached(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"nothing wrong":           {nil, false},
		"refused":                 {&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, true},
		"cut in the middle":       {fmt.Errorf("commit: %w", io.ErrUnexpectedEOF), true},
		"it is stopping":          {&pgconn.PgError{Code: "57P01"}, true},
		"it is starting":          {&pgconn.PgError{Code: "57P03"}, true},
		"too many connections":    {&pgconn.PgError{Code: "53300"}, true},
		"it refuses the value":    {&pgconn.PgError{Code: "23514"}, false},
		"a lock took too long":    {&pgconn.PgError{Code: "55P03"}, false},
		"no such row":             {ErrNotFound, false},
		"the caller gave up":      {context.Canceled, false},
		"the caller's time is up": {context.DeadlineExceeded, false},
		"anything else":           {errors.New("boom"), false},
	} {
		if got := Away(tc.err); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}
