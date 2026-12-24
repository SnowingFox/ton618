package main

import (
	"fmt"
	"os"
	"os/user"
	"strconv"
	"syscall"
)

const prSetDumpable = 4

// hideProcess keeps other programs of the same user out of this one's environment, open files and memory. Programs that it
// starts are not hidden.
func hideProcess() error {
	if _, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, prSetDumpable, 0, 0); errno != 0 {
		return errno
	}
	return nil
}

// becomeUser gives up root for good, in every thread, and stays hidden.
func becomeUser(uid int) error {
	u, err := user.LookupId(strconv.Itoa(uid))
	if err != nil {
		return err
	}
	gid, err := strconv.Atoi(u.Gid)
	if err != nil {
		return err
	}
	names, err := u.GroupIds()
	if err != nil {
		return err
	}
	groups := make([]int, 0, len(names))
	for _, g := range names {
		if n, err := strconv.Atoi(g); err == nil && n != 0 {
			groups = append(groups, n)
		}
	}
	if err := syscall.Setgroups(groups); err != nil {
		return fmt.Errorf("groups: %w", err)
	}
	if err := syscall.Setgid(gid); err != nil {
		return fmt.Errorf("group: %w", err)
	}
	if err := syscall.Setuid(uid); err != nil {
		return fmt.Errorf("user: %w", err)
	}
	if syscall.Setuid(0) == nil {
		return fmt.Errorf("it could become root again")
	}
	for k, v := range map[string]string{"HOME": u.HomeDir, "USER": u.Username, "LOGNAME": u.Username} {
		if err := os.Setenv(k, v); err != nil {
			return err
		}
	}
	return hideProcess() // a change of user can undo it
}
