package turn

import (
	"reflect"
	"testing"
)

// TON-187: agent turns get GALAXIA_* plus the deprecated TON618_* names for one release, so
// agents still running the previous `ton` CLI keep working.
func TestWithLegacyEnvAliases(t *testing.T) {
	env := map[string]string{
		"GALAXIA_TOKEN":     "tok",
		"GALAXIA_THREAD_ID": "th-1",
		"GALAXIA_API_URL":   "http://127.0.0.1:8618",
		"TON618_TOKEN":      "explicit-wins",
		"PATH":              "/usr/bin",
	}
	out := WithLegacyEnvAliases(env)
	want := map[string]string{
		"GALAXIA_TOKEN":     "tok",
		"GALAXIA_THREAD_ID": "th-1",
		"GALAXIA_API_URL":   "http://127.0.0.1:8618",
		"TON618_TOKEN":      "explicit-wins", // an existing TON618_* entry is never overwritten
		"TON618_THREAD_ID":  "th-1",
		"TON618_API_URL":    "http://127.0.0.1:8618",
		"PATH":              "/usr/bin",
	}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("WithLegacyEnvAliases = %v, want %v", out, want)
	}
	if _, mutated := env["TON618_THREAD_ID"]; mutated {
		t.Fatal("input map must not be mutated")
	}
	if LegacyEnvPrefix != "TON618_" {
		t.Fatalf("LegacyEnvPrefix = %q", LegacyEnvPrefix)
	}
}

func TestIsReservedEnvKey(t *testing.T) {
	for k, want := range map[string]bool{
		"GALAXIA_TOKEN":  true,
		"galaxia_branch": true,
		"TON618_TOKEN":   true,
		"ton618_x":       true,
		"MY_VAR":         false,
		"TON":            false,
		"":               false,
	} {
		if got := IsReservedEnvKey(k); got != want {
			t.Errorf("IsReservedEnvKey(%q) = %v, want %v", k, got, want)
		}
	}
}
