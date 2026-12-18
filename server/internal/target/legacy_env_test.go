package target_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/target"
)

// TON-187: config.NormalizeLegacyEnv copies TON618_* to GALAXIA_* but leaves the old names set, so
// the pre-rename secrets must be filtered from target commands exactly like the new ones.
func TestLocalTargetStripsPreRenameSecrets(t *testing.T) {
	for _, k := range []string{"TON618_SECRET_KEY", "TON618_NODE_TOKEN", "TON618_SETUP_KEY", "TON618_TELEMETRY_DATABASE_URL", "TON618_ADDR", "TON618_TOKEN"} {
		t.Setenv(k, "leak-"+k)
	}
	t.Setenv("TON618_API_URL", "http://keep-legacy")
	lt := target.NewLocalTarget(t.TempDir(), filepath.Join(t.TempDir(), "wt"), nil)
	res, err := lt.ExecOnce(context.Background(), target.ExecRequest{
		Command: `env | grep -E '^TON618_' | sort | tr '\n' ' '`,
		Shell:   true,
		Env:     map[string]string{"TON618_TOKEN": "turn-token"},
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Stdout, "leak-") {
		t.Fatalf("pre-rename server secrets reached the target command: %s", res.Stdout)
	}
	if !strings.Contains(res.Stdout, "TON618_API_URL=http://keep-legacy") || !strings.Contains(res.Stdout, "TON618_TOKEN=turn-token") {
		t.Fatalf("non-secret / explicit legacy env lost: %s", res.Stdout)
	}
}
