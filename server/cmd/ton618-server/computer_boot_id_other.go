//go:build !darwin && !linux

package main

// computerBootID: not known here, so nothing goes on by itself after a crash.
func computerBootID() string { return "" }
