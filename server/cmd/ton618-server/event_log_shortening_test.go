package main

import "testing"

// Whatever somebody writes there by mistake, nothing goes (TON-562).
func TestEventLogStaysUnlessTheDaysAreClear(t *testing.T) {
	for raw, want := range map[string]int{"3": 3, " 30 ": 30, "": 0, "off": 0, "OFF": 0, "0": 0, "-3": 0, "3d": 0, "3.5": 0, "true": 0, "on": 0, "99999999999999999999": 0} {
		days, err := eventLogDays(raw)
		if known := raw == "" || raw == "0" || raw == "off" || raw == "OFF" || want > 0; days != want || (err == nil) != known {
			t.Errorf("%q: %d days, %v, want %d", raw, days, err, want)
		}
	}
}
