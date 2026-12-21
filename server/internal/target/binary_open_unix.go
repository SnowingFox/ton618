//go:build !windows

package target

import (
	"os"
	"syscall"
)

// openRegularExecutableNonBlock opens path without blocking on FIFOs/named pipes and verifies via
// fstat on the open file descriptor that it is an executable regular file (M9).
func openRegularExecutableNonBlock(path string) (*os.File, os.FileInfo, error) {
	// Pre-check with os.Stat first so non-regular files (directories, FIFOs, sockets, devices)
	// are rejected before even calling open().
	st, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if !st.Mode().IsRegular() || (st.Mode()&0o111) == 0 {
		return nil, nil, os.ErrPermission
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		// Unreadable executable (e.g. mode 0111): stat already proved regular + executable.
		if os.IsPermission(err) {
			return nil, st, nil
		}
		return nil, nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() || (fi.Mode()&0o111) == 0 {
		_ = f.Close()
		return nil, nil, os.ErrPermission
	}
	return f, fi, nil
}
