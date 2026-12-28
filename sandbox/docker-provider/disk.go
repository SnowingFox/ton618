package main

import (
	"math"
	"syscall"
)

// freePercent is how much of the disk under path is free, as it counts for a program without special rights. false: it can't be
// read, and then ton618 hears nothing about it.
func freePercent(path string) (float64, bool) {
	var fs syscall.Statfs_t
	if path == "" || syscall.Statfs(path, &fs) != nil || fs.Blocks == 0 {
		return 0, false
	}
	return math.Round(float64(fs.Bavail)/float64(fs.Blocks)*1000) / 10, true
}
