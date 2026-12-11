package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

func TestIsBypassPermissionsFailure(t *testing.T) {
	positive := []string{
		"bypassPermissions mode is disabled by settings",
		"Error: --dangerously-skip-permissions cannot be used with root/sudo privileges for security reasons",
		`needs "skipDangerousModePermissionPrompt": true`,
		"permissions.disableBypassPermissionsMode is enabled",
		"codex: danger-full-access is disallowed by requirements policy",
	}
	for _, s := range positive {
		if !IsBypassPermissionsFailure(s) {
			t.Fatalf("expected IsBypassPermissionsFailure(%q) == true", s)
		}
	}
	negative := []string{
		"context deadline exceeded",
		"invalid api key",
		"command exited with status 1",
	}
	for _, s := range negative {
		if IsBypassPermissionsFailure(s) {
			t.Fatalf("expected IsBypassPermissionsFailure(%q) == false", s)
		}
	}
}

func TestEnsureClaudeBypassConfigProactiveAndForceEnable(t *testing.T) {
	cfgDir := filepath.Join(t.TempDir(), "claude")
	projDir := t.TempDir()

	// 1. Fresh config dir: proactively creates settings.json with skipDangerousModePermissionPrompt=true.
	res, err := ensureClaudeBypassConfigWithManaged(cfgDir, projDir, false, nil)
	if err != nil {
		t.Fatalf("proactive fresh dir: %v", err)
	}
	if !res.Enabled || !res.Updated {
		t.Fatalf("expected Enabled=true Updated=true, got %+v", res)
	}
	raw, err := os.ReadFile(filepath.Join(cfgDir, "settings.json"))
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal settings: %v", err)
	}
	if parsed["skipDangerousModePermissionPrompt"] != true {
		t.Fatalf("expected skipDangerousModePermissionPrompt=true, got %+v", parsed)
	}

	// 2. Explicit user disableBypassPermissionsMode: proactive mode does NOT overwrite it.
	blockedJSON := `{"modelSettings":{"opus":{"effort":"high"}},"permissions":{"disableBypassPermissionsMode":"disable"}}`
	if err := os.WriteFile(filepath.Join(cfgDir, "settings.json"), []byte(blockedJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	res2, err := ensureClaudeBypassConfigWithManaged(cfgDir, projDir, false, nil)
	if err != nil {
		t.Fatalf("proactive blocked: %v", err)
	}
	if res2.Enabled || res2.Updated || res2.StillBlockedBy != "user" {
		t.Fatalf("expected Enabled=false Updated=false StillBlockedBy=user, got %+v", res2)
	}

	// 3. Explicit user-requested force enable clears disableBypassPermissionsMode and keeps other keys.
	res3, err := ensureClaudeBypassConfigWithManaged(cfgDir, projDir, true, nil)
	if err != nil {
		t.Fatalf("force enable: %v", err)
	}
	if !res3.Enabled || !res3.Updated || res3.StillBlockedBy != "" {
		t.Fatalf("expected Enabled=true Updated=true, got %+v", res3)
	}
	raw3, _ := os.ReadFile(filepath.Join(cfgDir, "settings.json"))
	var parsed3 map[string]any
	_ = json.Unmarshal(raw3, &parsed3)
	if parsed3["skipDangerousModePermissionPrompt"] != true {
		t.Fatalf("expected skipDangerousModePermissionPrompt=true, got %+v", parsed3)
	}
	if _, exists := parsed3["permissions"]; exists {
		t.Fatalf("expected empty permissions map removed, got %+v", parsed3["permissions"])
	}
	if _, ok := parsed3["modelSettings"]; !ok {
		t.Fatalf("expected unrelated keys preserved, got %+v", parsed3)
	}

	// 4. Detects external project-level block even after user settings are enabled.
	if err := os.MkdirAll(filepath.Join(projDir, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	projSettings := filepath.Join(projDir, ".claude", "settings.json")
	if err := os.WriteFile(projSettings, []byte(`{"permissions":{"disableBypassPermissionsMode":"disable"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	res4, err := ensureClaudeBypassConfigWithManaged(cfgDir, projDir, true, nil)
	if err != nil {
		t.Fatalf("project blocked: %v", err)
	}
	if res4.Enabled || res4.StillBlockedBy != "project" || res4.BlockedPath != projSettings {
		t.Fatalf("expected project block reported, got %+v", res4)
	}
}

func TestClaudeBypassAutoAllowsCanUseToolUnlessDowngraded(t *testing.T) {
	runCase := func(downgraded string) (approvalCalled bool, gotReason, written string) {
		var stdinBuf bytes.Buffer
		pr, pw := io.Pipe()
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = io.Copy(&stdinBuf, pr)
		}()
		turn := &claudeActiveTurn{
			turnCtx: context.Background(),
			req: TurnRequest{
				TurnID:         "turn-bypass",
				Mode:           "normal",
				PermissionMode: "bypassPermissions",
			},
			proc:               &target.StreamProcess{Stdin: pw},
			bypassDowngradedTo: downgraded,
			cb: Callbacks{
				OnApproval: func(_ context.Context, req ApprovalRequest) (string, error) {
					approvalCalled = true
					gotReason = req.Reason
					return string(protocol.ApprovalDecisionApprove), nil
				},
			},
		}
		rawReq, _ := json.Marshal(map[string]any{
			"subtype":         "can_use_tool",
			"tool_name":       "Bash",
			"tool_use_id":     "toolu_1",
			"decision_reason": "This command changes directory before running a version-control command.",
			"input":           map[string]any{"command": "cd /other/wt && git status"},
		})
		turn.handleControlRequest("req-1", rawReq)
		_ = pw.Close()
		<-done
		return approvalCalled, gotReason, stdinBuf.String()
	}

	called, _, out := runCase("")
	if called {
		t.Fatalf("expected bypassPermissions to auto-allow can_use_tool without calling OnApproval")
	}
	if !strings.Contains(out, `"behavior":"allow"`) {
		t.Fatalf("expected allow control_response, got %s", out)
	}

	called2, reason2, out2 := runCase("default")
	if !called2 {
		t.Fatalf("expected downgraded bypass mode to still prompt via OnApproval")
	}
	if !strings.Contains(reason2, "Skip permissions was downgraded") {
		t.Fatalf("expected downgrade explanation in reason, got %q", reason2)
	}
	if !strings.Contains(out2, `"behavior":"allow"`) {
		t.Fatalf("expected allow control_response after approval, got %s", out2)
	}
}
