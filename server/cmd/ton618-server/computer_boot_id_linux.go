package main

import (
	"os"
	"strings"
)

// computerBootID names this start of the computer: it changes with every restart, not with sleep. In a container it is
// that of the host. "" = not known.
func computerBootID() string {
	id, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(id))
}
