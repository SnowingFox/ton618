package node

import (
	"testing"
	"time"
)

func TestSleptForCountsWhicheverClockMoved(t *testing.T) {
	now := time.Now()
	wallOnly := func(d time.Duration) time.Time { return now.Round(0).Add(d) }
	for name, tc := range map[string]struct {
		last, now time.Time
		want      time.Duration
	}{
		"both clocks":       {now, now.Add(40 * time.Second), 40 * time.Second},
		"the wall clock":    {now, wallOnly(40 * time.Second), 40 * time.Second},
		"the clock is back": {now, now.Add(time.Second), time.Second},
	} {
		if got := sleptFor(tc.last, tc.now); got.Round(time.Millisecond) != tc.want {
			t.Errorf("%s: %s, want %s", name, got, tc.want)
		}
	}
	if got := sleptFor(now, wallOnly(-time.Hour)); got > time.Second {
		t.Errorf("a clock that was set back is no sleep: %s", got)
	}
}
