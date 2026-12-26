//go:build unix

package cloudsync

import "syscall"

// writable reports whether files can be made and removed in this folder.
func writable(dir string) error { return syscall.Access(dir, 2|1) } // W_OK, X_OK
