package main

import (
	"strings"
	"syscall"
)

// computerBootID names this start of the computer: it changes with every restart, not with sleep. "" = not known.
func computerBootID() string {
	id, err := syscall.Sysctl("kern.bootsessionuuid")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(id)
}
