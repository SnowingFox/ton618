package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TON-187: a service installed under the pre-rename names (LaunchAgent ai.ton618.daemon,
// systemd user unit ton618-daemon.service) is reported by LegacyStatus (the desktop adopts
// either) and removed by RemoveLegacy before install/start writes the new unit.

func TestServiceNamesAfterRename(t *testing.T) {
	if defaultServiceLabel != "ai.galaxia.daemon" {
		t.Fatalf("defaultServiceLabel = %q", defaultServiceLabel)
	}
	if got := systemdUnitName(defaultServiceLabel); got != "galaxia-daemon.service" {
		t.Fatalf("systemdUnitName(default) = %q", got)
	}
	if legacyServiceLabel != "ai.ton618.daemon" || legacySystemdUnit != "ton618-daemon.service" {
		t.Fatalf("legacy names: %q %q", legacyServiceLabel, legacySystemdUnit)
	}
}

func TestLaunchdLegacyUnitDetectedAndRemoved(t *testing.T) {
	dir := t.TempDir()
	agents := filepath.Join(dir, "LaunchAgents")
	if err := os.MkdirAll(agents, 0o755); err != nil {
		t.Fatal(err)
	}
	legacyPath := filepath.Join(agents, legacyServiceLabel+".plist")
	if err := os.WriteFile(legacyPath, []byte("<plist/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded := true
	var calls []string
	run := func(name string, args ...string) (string, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if name != "launchctl" || len(args) == 0 {
			return "", nil
		}
		switch args[0] {
		case "print":
			if strings.HasSuffix(args[1], "/"+legacyServiceLabel) {
				if !loaded {
					return "", errors.New("not loaded")
				}
				return "state = running\n\tpid = 4242\n\tlast exit code = (never exited)\n", nil
			}
			if strings.HasSuffix(args[1], "/"+defaultServiceLabel) {
				return "", errors.New("not loaded")
			}
			return "gui domain", nil
		case "bootout":
			if strings.HasSuffix(args[1], "/"+legacyServiceLabel) {
				loaded = false
			}
		}
		return "", nil
	}
	m := &launchdManager{label: defaultServiceLabel, agentsDir: agents, uid: 501, domain: "gui/501", run: run, sleep: func(time.Duration) {}}

	// The new unit is not installed; the old one is, running.
	if st, _ := m.Status(); st.Installed {
		t.Fatalf("new unit unexpectedly installed: %+v", st)
	}
	st, ok := m.LegacyStatus()
	if !ok || !st.Installed || !st.Running || !st.Enabled || st.PID != 4242 {
		t.Fatalf("LegacyStatus = %+v ok=%v", st, ok)
	}
	// A custom label (tests/smoke runs) never sees the owner's legacy unit.
	custom := &launchdManager{label: "ai.galaxia.daemon.test", agentsDir: agents, uid: 501, domain: "gui/501", run: run, sleep: func(time.Duration) {}}
	if _, ok := custom.LegacyStatus(); ok {
		t.Fatal("custom label reported the legacy unit")
	}
	if removed, err := custom.RemoveLegacy(); err != nil || removed {
		t.Fatalf("custom label RemoveLegacy = %v %v", removed, err)
	}

	removed, err := m.RemoveLegacy()
	if err != nil || !removed {
		t.Fatalf("RemoveLegacy = %v %v", removed, err)
	}
	if _, err := os.Stat(legacyPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("legacy plist left behind: %v", err)
	}
	if loaded {
		t.Fatal("legacy LaunchAgent still loaded")
	}
	if !strings.Contains(strings.Join(calls, "\n"), "launchctl bootout gui/501/"+legacyServiceLabel) {
		t.Fatalf("calls = %v", calls)
	}
	if removed, err := m.RemoveLegacy(); err != nil || removed {
		t.Fatalf("second RemoveLegacy = %v %v", removed, err)
	}
	if _, ok := m.LegacyStatus(); ok {
		t.Fatal("legacy unit still reported after removal")
	}
}

func TestSystemdLegacyUnitDetectedAndRemoved(t *testing.T) {
	dir := t.TempDir()
	unitDir := filepath.Join(dir, "systemd", "user")
	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	legacyPath := filepath.Join(unitDir, legacySystemdUnit)
	if err := os.WriteFile(legacyPath, []byte("[Unit]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var calls []string
	run := func(name string, args ...string) (string, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if name != "systemctl" {
			return "", nil
		}
		a := args
		if len(a) > 0 && a[0] == "--user" {
			a = a[1:]
		}
		if len(a) > 1 && a[0] == "show" && a[1] == legacySystemdUnit {
			if _, err := os.Stat(legacyPath); err != nil {
				return "LoadState=not-found\nActiveState=inactive\nUnitFileState=\nMainPID=0\n", nil
			}
			return "LoadState=loaded\nActiveState=active\nSubState=running\nMainPID=88\nUnitFileState=enabled\nExecMainStatus=0\n", nil
		}
		if len(a) > 1 && a[0] == "show" && a[1] == "galaxia-daemon.service" {
			return "LoadState=not-found\nActiveState=inactive\nUnitFileState=\nMainPID=0\n", nil
		}
		return "", nil
	}
	m := &systemdManager{label: defaultServiceLabel, unitDir: unitDir, user: "me", run: run}

	if st, _ := m.Status(); st.Installed {
		t.Fatalf("new unit unexpectedly installed: %+v", st)
	}
	st, ok := m.LegacyStatus()
	if !ok || !st.Installed || !st.Running || !st.Enabled || st.PID != 88 {
		t.Fatalf("LegacyStatus = %+v ok=%v", st, ok)
	}
	if removed, err := m.RemoveLegacy(); err != nil || !removed {
		t.Fatalf("RemoveLegacy = %v %v", removed, err)
	}
	if _, err := os.Stat(legacyPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("legacy unit left behind: %v", err)
	}
	joined := strings.Join(calls, "\n")
	for _, want := range []string{"systemctl --user disable --now " + legacySystemdUnit, "systemctl --user daemon-reload", "systemctl --user reset-failed " + legacySystemdUnit} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing call %q in %v", want, calls)
		}
	}
	if removed, err := m.RemoveLegacy(); err != nil || removed {
		t.Fatalf("second RemoveLegacy = %v %v", removed, err)
	}
	if _, ok := m.LegacyStatus(); ok {
		t.Fatal("legacy unit still reported after removal")
	}
}
