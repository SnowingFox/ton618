package target

import (
	"context"
	"fmt"
	"os"
	"os/exec"
)

// startStreamingCmd starts cmd in its own process group with OS pipes for stdin/stdout/stderr
// so cmd.Wait() can safely reap the process without closing unread reader pipes.
func startStreamingCmd(ctx context.Context, cmd *exec.Cmd) (*StreamProcess, error) {
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("create stdout pipe: %w", err)
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		return nil, fmt.Errorf("create stderr pipe: %w", err)
	}
	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		_ = stderrR.Close()
		_ = stderrW.Close()
		return nil, fmt.Errorf("create stdin pipe: %w", err)
	}

	cmd.Stdout = stdoutW
	cmd.Stderr = stderrW
	cmd.Stdin = stdinR
	ConfigureProcessGroup(cmd)

	if err := cmd.Start(); err != nil {
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		_ = stderrR.Close()
		_ = stderrW.Close()
		_ = stdinR.Close()
		_ = stdinW.Close()
		return nil, fmt.Errorf("start stream command %q: %w", cmd.Path, err)
	}

	// Close parent copies of child-side ends so EOF propagates immediately on child exit.
	_ = stdoutW.Close()
	_ = stderrW.Close()
	_ = stdinR.Close()

	done := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(done)
	}()

	stopWatch := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = GracefulKillCmd(cmd, done, DefaultGracePeriod)
		case <-done:
		case <-stopWatch:
		}
	}()

	waitFn := func() error {
		<-done
		close(stopWatch)
		return waitErr
	}
	cancelFn := func() error {
		_ = stdinW.Close()
		return GracefulKillCmd(cmd, done, DefaultGracePeriod)
	}

	return NewStreamProcess(stdoutR, stderrR, stdinW, waitFn, cancelFn), nil
}

// StartStreamingCmdForTest exposes startStreamingCmd to other packages' tests (fake targets).
func StartStreamingCmdForTest(ctx context.Context, cmd *exec.Cmd) (*StreamProcess, error) {
	return startStreamingCmd(ctx, cmd)
}
