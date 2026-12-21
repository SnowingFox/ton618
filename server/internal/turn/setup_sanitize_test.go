package turn

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestSanitizeSetupDetailScrubsSecretsAndPathsM10(t *testing.T) {
	const envCanary = "super-secret-env-value-98765"
	const tokCanary = "ghp_secretCanaryToken1234567890"

	// 1. Secret env value, bearer header, URL creds, known token prefix, and local home path.
	raw := "curl https://alice:mypass@git.example.org -H 'Authorization: Bearer " + envCanary + "' failed in /Users/alice/dev/secret-repo with " + tokCanary + "\nline2"
	got := sanitizeSetupDetail(raw, envCanary)
	for _, forbidden := range []string{envCanary, tokCanary, "mypass", "/Users/alice", "\n"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("M10 regression: sanitized detail still contains %q: %q", forbidden, got)
		}
	}
	if !strings.Contains(got, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] marker in %q", got)
	}

	// 2. Setup command head scrubs unquoted, single-quoted, double-quoted env assignments & flag secrets (M10).
	cmd := sanitizeSetupCommand(`API_TOKEN="quoted secret 1" DB_PASS='single secret 2' curl -H "X-Api-Key: hdr-secret-3" --password flag-secret-4 -u alice:basic-secret-5`)
	for _, leaked := range []string{"quoted secret 1", "single secret 2", "hdr-secret-3", "flag-secret-4", "basic-secret-5"} {
		if strings.Contains(cmd, leaked) {
			t.Fatalf("M10 regression: sanitized command leaked %q in %q", leaked, cmd)
		}
	}

	// 3. Raw sync error maps to safe public message without raw path/secret detail.
	syncMsg := safeSyncStepError("Couldn't unpack folder in sandbox", errors.New("tar: /Users/alice/secret/file: ghp_secretCanaryToken1234567890 permission denied"))
	if strings.Contains(syncMsg, "/Users/alice") || strings.Contains(syncMsg, "ghp_") {
		t.Fatalf("M10 regression: sync error leaked raw path/token: %q", syncMsg)
	}
	if !strings.Contains(syncMsg, "permission denied") {
		t.Fatalf("expected safe category in %q", syncMsg)
	}
}

func TestCloudStepClearsStalePercentOnRetryAndPhaseTransitionL3(t *testing.T) {
	rep := &checkoutReporter{
		c:           &Coordinator{},
		stepStarted: make(map[string]time.Time),
	}
	rep.cloudStep(protocol.CheckoutStepFolderSync, "Upload folder", protocol.CheckoutStepRunning, "Packing", "", "Uploading folder")
	cloudStepPercentReporter(rep, protocol.CheckoutStepFolderSync)(100)

	rep.mu.Lock()
	if rep.cur == nil || len(rep.cur.Steps) != 1 || rep.cur.Steps[0].Percent == nil || *rep.cur.Steps[0].Percent != 100 {
		rep.mu.Unlock()
		t.Fatalf("expected 100%% during upload, got %+v", rep.cur)
	}
	rep.mu.Unlock()

	// Transition same running step from upload (100%) to unpack -> Percent MUST reset to nil!
	rep.cloudStep(protocol.CheckoutStepFolderSync, "Upload folder", protocol.CheckoutStepRunning, "Unpacking into repo", "", "Unpacking repo")

	rep.mu.Lock()
	defer rep.mu.Unlock()
	if rep.cur.Steps[0].Percent != nil {
		t.Fatalf("L3 regression: stale percent %d lingered into unpack phase", *rep.cur.Steps[0].Percent)
	}
}
