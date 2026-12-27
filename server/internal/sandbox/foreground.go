package sandbox

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// foregroundScript prints the state of every process, and at last that it came to its end.
const foregroundScript = `cat /proc/[0-9]*/stat 2>/dev/null; echo end`

var shellNames = []string{"sh", "bash", "dash", "zsh", "ash", "fish", "ksh", "mksh", "csh", "tcsh", "login"}

// runsInFront reports whether a program runs in the foreground of a terminal in r. Without a clear answer it is true.
// terminal: somebody has one open, so there has to be one.
func (s *Service) runsInFront(ctx context.Context, r db.CloudSandboxRow, terminal bool) bool {
	e := s.entry(r.ServiceID)
	if e == nil || e.driver == nil {
		return true
	}
	if e.driver.Capabilities().Isolation == IsolationNone {
		return false // its processes are this computer's own
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := e.driver.Exec(cctx, CallMeta{RequestID: r.RequestID}, s.conn(r), ExecSpec{Cmd: []string{"/bin/sh", "-c", foregroundScript}, User: "root", Cwd: "/", Timeout: 15 * time.Second})
	if err != nil {
		s.logSandbox(r, "does a program run in its terminal: %v", err)
		return true
	}
	busy, found := inFront(out.Stdout)
	return busy || terminal && !found
}

// inFront reads the output of foregroundScript. found: it has a terminal that says what is in front.
func inFront(stats string) (busy, found bool) {
	lines := strings.Split(strings.TrimSpace(stats), "\n")
	if lines[len(lines)-1] != "end" {
		return true, false
	}
	fronts, seen := map[int]bool{}, map[int]bool{}
	for _, line := range lines[:len(lines)-1] {
		open, shut := strings.IndexByte(line, '('), strings.LastIndexByte(line, ')') // a name can hold anything
		if open < 0 || shut < open {
			continue
		}
		name, f := line[open+1:shut], strings.Fields(line[shut+1:]) // state ppid pgrp session tty_nr tpgid
		if len(f) < 6 {
			continue
		}
		var n [4]int // pgrp session tty_nr tpgid
		bad := false
		for i := range n {
			v, err := strconv.Atoi(f[i+2])
			n[i], bad = v, bad || err != nil
		}
		group, session, tty, front := n[0], n[1], n[2], n[3]
		if !bad {
			seen[group] = true
		}
		if major := tty >> 8 & 0xfff; bad || f[0] == "Z" || front <= 0 || tty != 0 && (major < 136 || major > 143) { // gVisor says 0 for every tty
			continue
		}
		found, fronts[front] = true, true
		// In front of its shell, or a program that took the shell's place.
		if group == front && (group != session || !slices.Contains(shellNames, strings.TrimPrefix(name, "-"))) {
			return true, true
		}
	}
	for front := range fronts {
		if !seen[front] { // the list is not complete
			return true, true
		}
	}
	return false, found
}
