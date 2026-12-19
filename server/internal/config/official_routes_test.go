package config

import "testing"

// TON-200: GALAXIA_OFFICIAL_ROUTES=off hides Official; unset or anything else keeps it.
func TestOfficialRoutesOff(t *testing.T) {
	for raw, want := range map[string]bool{
		"": false, "on": false, "true": false, "1": false, "garbage": false,
		"off": true, "OFF": true, " false ": true, "0": true, "no": true, "disabled": true,
	} {
		if got := OfficialRoutesOff(raw); got != want {
			t.Errorf("OfficialRoutesOff(%q) = %v, want %v", raw, got, want)
		}
	}
	t.Setenv("GALAXIA_OFFICIAL_ROUTES", "")
	if Load().OfficialRoutesOff {
		t.Fatal("default must keep Official on")
	}
	t.Setenv("GALAXIA_OFFICIAL_ROUTES", "off")
	if !Load().OfficialRoutesOff {
		t.Fatal("GALAXIA_OFFICIAL_ROUTES=off was not read")
	}
}
