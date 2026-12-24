package keepawake

import (
	"context"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type fakeMac struct {
	wanted, charger, held atomic.Bool
	holds                 atomic.Int32
	kill                  chan struct{}
}

func startFake(t *testing.T) (*fakeMac, context.CancelFunc) {
	t.Helper()
	m := &fakeMac{kill: make(chan struct{})}
	m.charger.Store(true)
	k := New(m.wanted.Load, t.Logf)
	k.onAC, k.every = m.charger.Load, time.Millisecond
	k.hold = func() (<-chan struct{}, func(), error) {
		if m.held.Swap(true) {
			t.Error("held twice")
		}
		m.holds.Add(1)
		gone := make(chan struct{})
		stop := make(chan struct{})
		go func() {
			select {
			case <-m.kill:
			case <-stop:
			}
			m.held.Store(false)
			close(gone)
		}()
		return gone, func() { close(stop); <-gone }, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { k.Run(ctx); close(done) }()
	end := func() { cancel(); <-done }
	t.Cleanup(end)
	return m, end
}

func (m *fakeMac) expect(t *testing.T, held bool, when string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); m.held.Load() != held; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%s: held = %v, want %v", when, !held, held)
		}
	}
	time.Sleep(10 * time.Millisecond) // several checks later it is still so
	if m.held.Load() != held {
		t.Fatalf("%s: held did not stay %v", when, held)
	}
}

func TestHeldOnlyWhileWantedAndOnTheCharger(t *testing.T) {
	m, end := startFake(t)
	m.expect(t, false, "nothing runs")
	m.wanted.Store(true)
	m.expect(t, true, "an agent works")
	m.charger.Store(false)
	m.expect(t, false, "the charger was pulled")
	m.charger.Store(true)
	m.expect(t, true, "the charger is back")
	m.wanted.Store(false)
	m.expect(t, false, "the last turn ended")
	m.wanted.Store(true)
	m.expect(t, true, "the next turn")
	end()
	m.expect(t, false, "the process stops")
}

func TestTakenAgainWhenSomebodyElseEndsIt(t *testing.T) {
	m, _ := startFake(t)
	m.wanted.Store(true)
	m.expect(t, true, "an agent works")
	m.kill <- struct{}{}
	m.expect(t, true, "after caffeinate was killed")
	if n := m.holds.Load(); n != 2 {
		t.Fatalf("holds = %d, want 2", n)
	}
}

// The real program, for a moment.
func TestCaffeinateHoldsAndLetsGo(t *testing.T) {
	if !Supported() {
		t.Skip("not a Mac")
	}
	gone, release, err := startCaffeinate()
	if err != nil {
		t.Fatal(err)
	}
	assertions, err := exec.Command("/usr/bin/pmset", "-g", "assertions").Output()
	for end := time.Now().Add(3 * time.Second); err == nil && !strings.Contains(string(assertions), "PreventSystemSleep named: \"caffeinate"); {
		if time.Now().After(end) {
			release()
			t.Fatal("caffeinate holds nothing")
		}
		time.Sleep(20 * time.Millisecond)
		assertions, err = exec.Command("/usr/bin/pmset", "-g", "assertions").Output()
	}
	release()
	select {
	case <-gone:
	default:
		t.Fatal("caffeinate still runs after release")
	}
}
