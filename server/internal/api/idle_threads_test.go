package api

import "testing"

func TestIdleThreadDays(t *testing.T) {
	for raw, want := range map[string]int{"": 0, " ": 0, " 45 ": 45, "1": 1, "off": 0, "OFF": 0, "0": 0} {
		if days, err := idleThreadDays(raw); err != nil || days != want {
			t.Errorf("%q: %d, %v, want %d", raw, days, err, want)
		}
	}
	for _, raw := range []string{"-1", "30d", "soon", "99999"} {
		if days, err := idleThreadDays(raw); err == nil || days != 0 {
			t.Errorf("%q: %d, %v: an unreadable setting must delete nothing", raw, days, err)
		}
	}
}
