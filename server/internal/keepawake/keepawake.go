// Package keepawake keeps a Mac from sleeping while agents work on it (TON-473): with
// /usr/bin/caffeinate, on the charger only, never by changing the Mac's power settings.
package keepawake

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	caffeinate = "/usr/bin/caffeinate"
	checkEvery = 5 * time.Second
)

// Supported reports whether this computer can be kept awake: Macs only.
func Supported() bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	_, err := os.Stat(caffeinate)
	return err == nil
}

// Keeper holds the Mac awake while wanted says so and the charger is connected.
type Keeper struct {
	wanted func() bool
	onAC   func() bool
	hold   func() (gone <-chan struct{}, release func(), err error)
	logf   func(format string, args ...any)
	every  time.Duration
}

// New returns a Keeper; Run does the work. wanted: the switch is on and an agent works.
func New(wanted func() bool, logf func(format string, args ...any)) *Keeper {
	return &Keeper{wanted: wanted, onAC: onCharger, hold: startCaffeinate, logf: logf, every: checkEvery}
}

// Run holds and releases until ctx ends, and releases then.
func (k *Keeper) Run(ctx context.Context) {
	tick := time.NewTicker(k.every)
	defer tick.Stop()
	var gone <-chan struct{}
	release := func() {}
	defer func() { release() }()
	failed := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-gone: // somebody else ended it
			gone, release = nil, func() {}
			continue // the next tick takes it again
		case <-tick.C:
		}
		want := k.wanted() && k.onAC()
		switch {
		case want && gone == nil:
			g, r, err := k.hold()
			if err != nil {
				if !failed {
					k.logf("could not keep this Mac awake")
				}
				failed = true
				continue
			}
			gone, release, failed = g, r, false
			k.logf("keeping this Mac awake while agents work")
		case !want && gone != nil:
			release()
			gone, release = nil, func() {}
			k.logf("this Mac may sleep again")
		}
	}
}

// startCaffeinate prevents sleep until release. -w ends it with this process, also after a crash.
func startCaffeinate() (<-chan struct{}, func(), error) {
	cmd := exec.Command(caffeinate, "-i", "-s", "-w", strconv.Itoa(os.Getpid()))
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	gone := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(gone)
	}()
	return gone, func() {
		_ = cmd.Process.Kill()
		<-gone
	}, nil
}

// onCharger: `caffeinate -i` also counts on battery, so the charger is checked here.
func onCharger() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/pmset", "-g", "ps").Output()
	return err == nil && strings.Contains(string(out), "'AC Power'")
}
