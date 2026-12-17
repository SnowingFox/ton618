package config

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestLegacyEnvAliases(t *testing.T) {
	aliases, legacy := LegacyEnvAliases([]string{
		"TON618_ADDR=127.0.0.1:9000",
		"TON618_TOKEN=old-token",
		"GALAXIA_TOKEN=new-token", // the new name wins when both are set
		"TON618_=",                // not a real variable
		"PATH=/usr/bin",
		"DATABASE_URL=postgres://x",
	})
	if len(aliases) != 1 || aliases["GALAXIA_ADDR"] != "127.0.0.1:9000" {
		t.Fatalf("aliases = %v", aliases)
	}
	if _, ok := aliases["GALAXIA_TOKEN"]; ok {
		t.Fatal("GALAXIA_TOKEN must not be overwritten by TON618_TOKEN")
	}
	if len(legacy) != 1 || legacy[0] != "TON618_ADDR" {
		t.Fatalf("legacy = %v", legacy)
	}
}

func TestNormalizeLegacyEnvSetsNewNamesAndLogsOneLine(t *testing.T) {
	// The test process may itself run inside a galaxia turn (TON618_* injected): clear every
	// legacy/new variable first and restore them afterwards.
	for _, kv := range os.Environ() {
		name := kv[:strings.IndexByte(kv, '=')]
		if strings.HasPrefix(name, "TON618_") || strings.HasPrefix(name, "GALAXIA_") {
			old := os.Getenv(name)
			_ = os.Unsetenv(name)
			t.Cleanup(func() { _ = os.Setenv(name, old) })
		}
	}
	t.Setenv("TON618_ADDR", "127.0.0.1:9123")
	t.Setenv("TON618_TOKEN", "legacy-secret")
	t.Cleanup(func() { _ = os.Unsetenv("GALAXIA_ADDR"); _ = os.Unsetenv("GALAXIA_TOKEN") })

	var lines []string
	legacy := NormalizeLegacyEnv(func(format string, args ...any) {
		lines = append(lines, fmt.Sprintf(format, args...))
	})
	if os.Getenv("GALAXIA_ADDR") != "127.0.0.1:9123" || os.Getenv("GALAXIA_TOKEN") != "legacy-secret" {
		t.Fatalf("fallback not applied: GALAXIA_ADDR=%q GALAXIA_TOKEN=%q", os.Getenv("GALAXIA_ADDR"), os.Getenv("GALAXIA_TOKEN"))
	}
	if len(legacy) != 2 || legacy[0] != "TON618_ADDR" || legacy[1] != "TON618_TOKEN" {
		t.Fatalf("legacy = %v", legacy)
	}
	if len(lines) != 1 || !strings.Contains(lines[0], "deprecated") || !strings.Contains(lines[0], "TON618_ADDR") || !strings.Contains(lines[0], "GALAXIA_") {
		t.Fatalf("deprecation lines = %q", lines)
	}

	// A second call finds the new names already set: nothing to map, no log line.
	lines = nil
	if legacy := NormalizeLegacyEnv(func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }); len(legacy) != 0 || len(lines) != 0 {
		t.Fatalf("second call: legacy=%v lines=%v", legacy, lines)
	}
}
