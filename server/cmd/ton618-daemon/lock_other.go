//go:build !unix

package main

import "os"

func processAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	return err == nil && p != nil
}

type instanceLock struct{}

func tryLock(string) (*instanceLock, bool, error) { return &instanceLock{}, true, nil }

func (l *instanceLock) release() {}
