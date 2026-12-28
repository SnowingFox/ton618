package turn

import (
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/machines"
)

// Each script has its own time, also when initialize stands in for a missing refresh (TON-611).
func TestSetupScriptAndItsTime(t *testing.T) {
	both := machines.EnvironmentRepo{Scripts: machines.SetupScripts{Initialize: " install ", Refresh: "update"}}
	both.Timeouts.Initialize, both.Timeouts.Refresh = 1800, 60
	one := both
	one.Scripts.Refresh = " "
	for name, tc := range map[string]struct {
		repo         machines.EnvironmentRepo
		fromSnapshot bool
		script       string
		timeout      time.Duration
	}{
		"a fresh clone":               {both, false, "install", 30 * time.Minute},
		"from a snapshot":             {both, true, "update", time.Minute},
		"from a snapshot, no refresh": {one, true, "install", 30 * time.Minute},
		"nothing set":                 {machines.EnvironmentRepo{}, true, "", 15 * time.Minute},
	} {
		if script, timeout := setupScript(&tc.repo, tc.fromSnapshot); script != tc.script || timeout != tc.timeout {
			t.Errorf("%s: %q for %s", name, script, timeout)
		}
	}
}
