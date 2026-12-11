package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// BypassPermissionsErrorCode is emitted when dangerous skip-permissions mode
// (`bypassPermissions` / `--dangerously-skip-permissions` / Codex `danger-full-access`)
// is blocked or rejected on the target machine.
const BypassPermissionsErrorCode = "bypass_permissions_disabled"

// IsBypassPermissionsFailure reports whether an error message or stderr output from
// Claude Code or Codex indicates that dangerous skip-permissions mode was rejected or disabled.
func IsBypassPermissionsFailure(msg string) bool {
	low := strings.ToLower(strings.TrimSpace(msg))
	if low == "" {
		return false
	}
	if strings.Contains(low, "bypasspermissions mode is disabled") ||
		strings.Contains(low, "disablebypasspermissionsmode") ||
		strings.Contains(low, "skipdangerousmodepermissionprompt") ||
		strings.Contains(low, "background-bypass-unconsented") ||
		strings.Contains(low, "cannot be used with root/sudo") {
		return true
	}
	if strings.Contains(low, "dangerously-skip-permissions") &&
		(strings.Contains(low, "cannot be used") ||
			strings.Contains(low, "disabled") ||
			strings.Contains(low, "not allowed") ||
			strings.Contains(low, "denied") ||
			strings.Contains(low, "refused") ||
			strings.Contains(low, "prompt")) {
		return true
	}
	if (strings.Contains(low, "danger-full-access") || strings.Contains(low, "dangerously-bypass-approvals-and-sandbox")) &&
		(strings.Contains(low, "disabled") ||
			strings.Contains(low, "not allowed") ||
			strings.Contains(low, "disallowed") ||
			strings.Contains(low, "denied") ||
			strings.Contains(low, "policy") ||
			strings.Contains(low, "requirements")) {
		return true
	}
	return false
}

// resolveLocalClaudeConfigDir returns the Claude Code configuration directory on the local host.
func resolveLocalClaudeConfigDir(env map[string]string) string {
	if env != nil {
		if dir := strings.TrimSpace(env["CLAUDE_CONFIG_DIR"]); dir != "" {
			return dir
		}
	}
	if dir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".claude")
}

// managedClaudeSettingsPaths returns platform-standard paths where enterprise managed
// Claude Code settings may live.
func managedClaudeSettingsPaths() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"/Library/Application Support/ClaudeCode/managed-settings.json"}
	case "linux":
		return []string{"/etc/claude-code/managed-settings.json"}
	default:
		return nil
	}
}

func settingsDisablesBypass(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		return false
	}
	perms, ok := root["permissions"].(map[string]any)
	if !ok || perms == nil {
		return false
	}
	val, exists := perms["disableBypassPermissionsMode"]
	if !exists || val == nil {
		return false
	}
	switch v := val.(type) {
	case string:
		low := strings.ToLower(strings.TrimSpace(v))
		return low == "disable" || low == "true" || low == "1"
	case bool:
		return v
	default:
		return false
	}
}

// detectExternalBypassBlock checks project `.claude/settings*.json` and system managed settings
// for `permissions.disableBypassPermissionsMode` that user settings cannot override.
func detectExternalBypassBlock(cwd string, managedPaths []string) (scope, path string) {
	for _, mp := range managedPaths {
		if raw, err := os.ReadFile(mp); err == nil && settingsDisablesBypass(raw) {
			return "managed", mp
		}
	}
	if cwd = strings.TrimSpace(cwd); cwd != "" {
		for _, rel := range []string{".claude/settings.local.json", ".claude/settings.json"} {
			p := filepath.Join(cwd, rel)
			if raw, err := os.ReadFile(p); err == nil && settingsDisablesBypass(raw) {
				return "project", p
			}
		}
	}
	return "", ""
}

// EnsureClaudeBypassConfig updates `<configDir>/settings.json` so Claude Code allows
// dangerous skip-permissions mode non-interactively.
//
//   - When forceClearDisable is false (proactive check before a local turn): sets
//     `"skipDangerousModePermissionPrompt": true` when absent, without removing an explicit
//     user-configured `permissions.disableBypassPermissionsMode`.
//   - When forceClearDisable is true (explicit user request from the UI): sets
//     `"skipDangerousModePermissionPrompt": true` AND removes
//     `permissions.disableBypassPermissionsMode`.
func EnsureClaudeBypassConfig(configDir, cwd string, forceClearDisable bool) (protocol.EnableBypassPermissionsResult, error) {
	return ensureClaudeBypassConfigWithManaged(configDir, cwd, forceClearDisable, managedClaudeSettingsPaths())
}

func ensureClaudeBypassConfigWithManaged(
	configDir, cwd string,
	forceClearDisable bool,
	managedPaths []string,
) (protocol.EnableBypassPermissionsResult, error) {
	configDir = strings.TrimSpace(configDir)
	if configDir == "" {
		return protocol.EnableBypassPermissionsResult{}, fmt.Errorf("cannot determine Claude config directory")
	}
	settingsPath := filepath.Join(configDir, "settings.json")
	res := protocol.EnableBypassPermissionsResult{
		ConfigPath: settingsPath,
	}

	var root map[string]any
	raw, readErr := os.ReadFile(settingsPath)
	switch {
	case readErr == nil && len(strings.TrimSpace(string(raw))) > 0:
		if err := json.Unmarshal(raw, &root); err != nil {
			return res, fmt.Errorf("parse %s: %w", settingsPath, err)
		}
	case readErr == nil || os.IsNotExist(readErr):
		root = make(map[string]any)
	default:
		return res, fmt.Errorf("read %s: %w", settingsPath, readErr)
	}
	if root == nil {
		root = make(map[string]any)
	}

	userDisabled := settingsDisablesBypass(raw)
	dirty := false

	if forceClearDisable && userDisabled {
		if perms, ok := root["permissions"].(map[string]any); ok {
			delete(perms, "disableBypassPermissionsMode")
			if len(perms) == 0 {
				delete(root, "permissions")
			}
			dirty = true
			userDisabled = false
		}
	}

	if v, ok := root["skipDangerousModePermissionPrompt"].(bool); !ok || !v {
		if forceClearDisable || !userDisabled {
			root["skipDangerousModePermissionPrompt"] = true
			dirty = true
		}
	}

	if dirty {
		if err := os.MkdirAll(configDir, 0o700); err != nil {
			return res, fmt.Errorf("create %s: %w", configDir, err)
		}
		encoded, err := json.MarshalIndent(root, "", "  ")
		if err != nil {
			return res, fmt.Errorf("marshal settings: %w", err)
		}
		encoded = append(encoded, '\n')
		tmpFile, err := os.CreateTemp(configDir, "settings.json.tmp.*")
		if err != nil {
			return res, fmt.Errorf("create temp settings file: %w", err)
		}
		tmpPath := tmpFile.Name()
		if _, err := tmpFile.Write(encoded); err != nil {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
			return res, fmt.Errorf("write temp settings file: %w", err)
		}
		_ = tmpFile.Chmod(0o600)
		if err := tmpFile.Close(); err != nil {
			_ = os.Remove(tmpPath)
			return res, fmt.Errorf("close temp settings file: %w", err)
		}
		if err := os.Rename(tmpPath, settingsPath); err != nil {
			_ = os.Remove(tmpPath)
			return res, fmt.Errorf("replace %s: %w", settingsPath, err)
		}
		res.Updated = true
	}

	if userDisabled {
		res.Enabled = false
		res.StillBlockedBy = "user"
		res.BlockedPath = settingsPath
		return res, nil
	}

	if scope, blockedPath := detectExternalBypassBlock(cwd, managedPaths); scope != "" {
		res.Enabled = false
		res.StillBlockedBy = scope
		res.BlockedPath = blockedPath
		return res, nil
	}

	res.Enabled = true
	return res, nil
}

// ensureLocalClaudeBypassIfTargetLocal proactively enables skipDangerousModePermissionPrompt
// on a local host target before spawning Claude Code in bypassPermissions mode. Test mocks
// and remote targets are skipped (cloud containers pre-seed their own settings in entrypoint.sh).
func ensureLocalClaudeBypassIfTargetLocal(execTarget target.ExecutionTarget, cwd string, env map[string]string) {
	if _, isLocal := execTarget.(*target.LocalTarget); !isLocal {
		return
	}
	configDir := resolveLocalClaudeConfigDir(env)
	if configDir == "" {
		return
	}
	_, _ = EnsureClaudeBypassConfig(configDir, cwd, false)
}

// EnableBypassPermissionsOnTarget explicitly enables dangerous skip-permissions in Claude Code's
// settings on execTarget (removing user-level disableBypassPermissionsMode and setting
// skipDangerousModePermissionPrompt=true).
func EnableBypassPermissionsOnTarget(
	ctx context.Context,
	execTarget target.ExecutionTarget,
	cwd string,
) (protocol.EnableBypassPermissionsResult, error) {
	if execTarget == nil {
		return protocol.EnableBypassPermissionsResult{}, fmt.Errorf("execution target is required")
	}
	if _, isLocal := execTarget.(*target.LocalTarget); isLocal {
		return EnsureClaudeBypassConfig(resolveLocalClaudeConfigDir(nil), cwd, true)
	}

	// Remote target (SSH / Docker / daemon node): update ${CLAUDE_CONFIG_DIR:-$HOME/.claude}/settings.json via python3.
	script := `python3 -I - <<'PY'
import json, os, pathlib, tempfile
cfg_dir = os.environ.get("CLAUDE_CONFIG_DIR") or os.path.join(os.path.expanduser("~"), ".claude")
os.makedirs(cfg_dir, mode=0o700, exist_ok=True)
path = os.path.join(cfg_dir, "settings.json")
data = {}
if os.path.exists(path):
    txt = open(path, "r", encoding="utf-8").read().strip()
    if txt:
        data = json.loads(txt)
perms = data.get("permissions")
if isinstance(perms, dict):
    perms.pop("disableBypassPermissionsMode", None)
    if not perms:
        data.pop("permissions", None)
data["skipDangerousModePermissionPrompt"] = True
fd, tmp = tempfile.mkstemp(prefix="settings.json.tmp.", dir=cfg_dir)
try:
    with os.fdopen(fd, "w", encoding="utf-8") as f:
        json.dump(data, f, indent=2)
        f.write("\n")
    os.chmod(tmp, 0o600)
    os.replace(tmp, path)
except Exception:
    try: os.unlink(tmp)
    except OSError: pass
    raise
print(json.dumps({"enabled": True, "updated": True, "configPath": path}))
PY`
	execCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := execTarget.ExecOnce(execCtx, target.ExecRequest{
		Command: script,
		Shell:   true,
		Cwd:     cwd,
		Timeout: 10 * time.Second,
	})
	if err != nil {
		return protocol.EnableBypassPermissionsResult{}, fmt.Errorf("enable bypass permissions on target: %w", err)
	}
	if out.ExitCode != 0 {
		msg := strings.TrimSpace(firstNonEmpty(out.Stderr, out.Stdout))
		if msg == "" {
			msg = fmt.Sprintf("command exited with status %d", out.ExitCode)
		}
		return protocol.EnableBypassPermissionsResult{}, fmt.Errorf("enable bypass permissions on target: %s", msg)
	}
	var res protocol.EnableBypassPermissionsResult
	if err := json.Unmarshal([]byte(strings.TrimSpace(out.Stdout)), &res); err != nil {
		return protocol.EnableBypassPermissionsResult{Enabled: true, Updated: true}, nil
	}
	return res, nil
}
