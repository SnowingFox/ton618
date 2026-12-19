//go:build unix

package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// processAlive reports whether pid is a running process (EPERM: it exists but is not ours).
func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// instanceLock is held for the life of a daemon run from a saved pairing, so one pairing never
// has two daemons connected at once (they would keep replacing each other on the server).
type instanceLock struct{ f *os.File }

// tryLock takes the lock at path without blocking. ok is false when another process holds it.
func tryLock(path string) (lock *instanceLock, ok bool, err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, false, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return &instanceLock{f: f}, true, nil
}

func (l *instanceLock) release() {
	if l != nil && l.f != nil {
		_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
		_ = l.f.Close()
	}
}
