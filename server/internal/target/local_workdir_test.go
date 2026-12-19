package target

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TON-209: a stream command whose working directory doesn't exist says so, like ExecOnce, instead
// of Go's "fork/exec <binary>: no such file or directory" (which reads as a missing program).
func TestExecStreamReportsMissingWorkDir(t *testing.T) {
	l := NewLocalTarget("", "", nil)
	_, err := l.ExecStream(context.Background(), ExecRequest{Command: "ls", Cwd: "/no/such/dir/galaxia-test"})
	if err == nil {
		t.Fatal("expected an error")
	}
	if !errors.Is(err, ErrWorkDirMissing) || !strings.Contains(err.Error(), "working directory /no/such/dir/galaxia-test does not exist") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "fork/exec") {
		t.Fatalf("err still blames the binary: %v", err)
	}
	if _, err := l.ExecOnce(context.Background(), ExecRequest{Command: "ls", Cwd: "/no/such/dir/galaxia-test"}); !errors.Is(err, ErrWorkDirMissing) {
		t.Fatalf("ExecOnce err = %v", err)
	}
}
