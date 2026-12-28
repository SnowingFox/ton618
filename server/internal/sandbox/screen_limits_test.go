package sandbox_test

import (
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

func TestWhenScreensLetGo(t *testing.T) {
	cfg, err := sandbox.LoadConfig(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) time.Time { return start.Add(d) }
	const h, m = time.Hour, time.Minute
	for name, tc := range map[string]struct {
		use   sandbox.ScreenUse
		end   time.Duration
		final bool
	}{
		"only open":                                 {sandbox.ScreenUse{Input: at(0), Alone: at(0)}, 30 * m, false},
		"output or a running program counts":        {sandbox.ScreenUse{Input: at(0), Active: at(20 * m), Alone: at(0)}, 50 * m, false},
		"input after the output":                    {sandbox.ScreenUse{Input: at(40 * m), Active: at(20 * m), Alone: at(0)}, 70 * m, false},
		"at most 4 hours after the last input":      {sandbox.ScreenUse{Input: at(h), Active: at(4*h + 59*m), Alone: at(0)}, 5 * h, false},
		"12 hours, whatever is typed":               {sandbox.ScreenUse{Input: at(11*h + 50*m), Active: at(11*h + 50*m), Alone: at(0)}, 12 * h, true},
		"a turn in between starts the 12 hours new": {sandbox.ScreenUse{Input: at(11*h + 50*m), Alone: at(9 * h)}, 12*h + 20*m, false},
	} {
		if got := cfg.Screens.End(tc.use); !got.At.Equal(at(tc.end)) || got.Final != tc.final {
			t.Errorf("%s: lets go after %s (final %v), want %s (final %v)", name, got.At.Sub(start), got.Final, tc.end, tc.final)
		}
	}
}

func TestEachScreenLimitIsASettingOfItsOwn(t *testing.T) {
	want := sandbox.ScreenLimits{Idle: 30 * time.Minute, Unattended: 4 * time.Hour, MaxRun: 12 * time.Hour}
	for key, set := range map[string]func(*sandbox.ScreenLimits){
		"":                                 func(*sandbox.ScreenLimits) {},
		"TON618_CLOUD_TERMINAL_IDLE":       func(l *sandbox.ScreenLimits) { l.Idle = 45 * time.Minute },
		"TON618_CLOUD_TERMINAL_UNATTENDED": func(l *sandbox.ScreenLimits) { l.Unattended = 45 * time.Minute },
		"TON618_CLOUD_TERMINAL_MAX_RUN":    func(l *sandbox.ScreenLimits) { l.MaxRun = 45 * time.Minute },
	} {
		l := want
		set(&l)
		cfg, err := sandbox.LoadConfig(func(k string) string {
			if k == key {
				return "45m"
			}
			return ""
		})
		if err != nil || cfg.Screens != l {
			t.Errorf("%q: %+v %v, want %+v", key, cfg.Screens, err, l)
		}
	}
}
