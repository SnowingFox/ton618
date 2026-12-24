package main

import (
	"errors"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
)

func TestLocalAwakeNeedsATurnHereAndTheSwitch(t *testing.T) {
	busy, on, dbErr := map[string]bool{}, true, error(nil)
	awake := localAwake(func() map[string]bool { return busy }, func() (bool, error) { return on, dbErr })
	check := func(want bool, when string) {
		t.Helper()
		if got := awake(); got != want {
			t.Fatalf("%s: awake = %v, want %v", when, got, want)
		}
	}
	check(false, "no turn")
	busy = map[string]bool{"device-of-somebody": true}
	check(false, "a turn on another computer")
	busy = map[string]bool{db.DefaultLocalNodeID: true}
	check(true, "a turn here")
	on, dbErr = false, errors.New("database away")
	check(true, "the database is away")
	dbErr = nil
	check(false, "switched off")
}
