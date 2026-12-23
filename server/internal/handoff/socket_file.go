package handoff

import (
	"fmt"
	"net"
	"os"
	"syscall"
)

// socketFile copies the socket of a listener for a child process. ln.File() doesn't do: starting a process
// with such a file switches the socket to blocking mode, for the parent too, which shares it. The parent then
// gets stuck in accept until one more visitor comes, cannot stop listening, and that visitor gets no answer
// (TON-405).
func socketFile(ln net.Listener) (*os.File, error) {
	sc, ok := ln.(syscall.Conn)
	if !ok {
		return nil, fmt.Errorf("listener %T can't be handed to another process", ln)
	}
	raw, err := sc.SyscallConn()
	if err != nil {
		return nil, err
	}
	fd := -1
	var dupErr error
	if err := raw.Control(func(s uintptr) {
		syscall.ForkLock.RLock() // no process started meanwhile may inherit the copy
		defer syscall.ForkLock.RUnlock()
		if fd, dupErr = syscall.Dup(int(s)); dupErr == nil {
			syscall.CloseOnExec(fd)
		}
	}); err != nil {
		return nil, err
	}
	if dupErr != nil {
		return nil, os.NewSyscallError("dup", dupErr)
	}
	return os.NewFile(uintptr(fd), "listener"), nil // the mode of a file made this way stays as it is
}
