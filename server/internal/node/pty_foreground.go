//go:build unix

package node

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

// runsSomething reports whether a program runs in front of the shell. Unknown is no.
func (s *localPTYSession) runsSomething() bool {
	s.fdMu.Lock()
	defer s.fdMu.Unlock()
	if s.fdClosed || s.pid == 0 {
		return false
	}
	var group int32
	if ioctlTerminal(s.ptmx, syscall.TIOCGPGRP, unsafe.Pointer(&group)) != nil {
		stat, _ := os.ReadFile(fmt.Sprintf("/proc/%d/stat", s.pid)) // gVisor doesn't answer the call, but says it here
		group = foregroundGroup(string(stat))
	}
	return group > 0 && uint32(group) != s.pid
}

// foregroundGroup reads the process group in front of a process's terminal (tpgid) out of its /proc/<pid>/stat (0 = unknown).
func foregroundGroup(stat string) int32 {
	_, rest, ok := strings.Cut(stat[strings.LastIndexByte(stat, ')')+1:], " ") // a name in front of it can hold anything
	if f := strings.Fields(rest); ok && len(f) > 5 {
		if n, err := strconv.ParseInt(f[5], 10, 32); err == nil {
			return int32(n)
		}
	}
	return 0
}

// ioctlTerminal leaves the terminal in the mode that it is in.
func ioctlTerminal(ptmx *os.File, request uintptr, arg unsafe.Pointer) error {
	conn, err := ptmx.SyscallConn()
	if err != nil {
		return err
	}
	var errno syscall.Errno
	if err := conn.Control(func(fd uintptr) { _, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, request, uintptr(arg)) }); err != nil {
		return err
	}
	if errno != 0 {
		return errno
	}
	return nil
}
