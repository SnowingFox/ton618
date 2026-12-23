package node

import (
	"os"
	"syscall"
)

// closableTerminal returns the same terminal in a form whose Close ends a Read that waits. The one from creack/pty is in
// blocking mode: its Close leaves such a Read, and the terminal, open for as long as any program holds the other end.
func closableTerminal(ptmx *os.File) *os.File {
	conn, err := ptmx.SyscallConn()
	if err != nil {
		return ptmx
	}
	fd := -1
	if err := conn.Control(func(old uintptr) {
		syscall.ForkLock.RLock()
		defer syscall.ForkLock.RUnlock()
		if n, derr := syscall.Dup(int(old)); derr == nil {
			syscall.CloseOnExec(n)
			fd = n
		}
	}); err != nil || fd < 0 {
		return ptmx
	}
	if syscall.SetNonblock(fd, true) != nil {
		_ = syscall.Close(fd)
		return ptmx
	}
	f := os.NewFile(uintptr(fd), ptmx.Name())
	_ = ptmx.Close()
	return f
}
