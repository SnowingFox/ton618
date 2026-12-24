//go:build unix && !linux

package node

import "os"

func closableTerminal(ptmx *os.File) *os.File { return ptmx }
