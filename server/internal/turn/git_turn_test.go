package turn

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

// What a host hands out holds in the cloud and on a shared computer, after the settings that were there (TON-505).
func TestHostSettingsReachRealGit(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	settings := GitSettings{
		Config: [][2]string{{"url.https://fetch.example.com/api.git.insteadOf", "https://git.example.com/api.git"}, {"credential.https://fetch.example.com.helper", "!say 'it''s'"}},
		Env:    map[string]string{"HOST_TICKET": "secret-ticket", "GIT_TERMINAL_PROMPT": "1"},
	}
	for _, computer := range []GitComputer{GitCloudComputer, GitSharedComputer, GitOwnComputer, GitUnknownComputer} {
		env := gitEnv(PushIdentity{Computer: computer, RepoURL: "https://git.example.com/api.git", Git: settings}, "'user.nickname=kept'")
		if computer == GitOwnComputer || computer == GitUnknownComputer {
			if len(env) != 0 {
				t.Errorf("%q: %v, want nothing", computer, env)
			}
			continue
		}
		if env["HOST_TICKET"] != "secret-ticket" || env["GIT_TERMINAL_PROMPT"] != "0" || strings.Contains(env["GIT_CONFIG_PARAMETERS"], "secret-ticket") {
			t.Errorf("%q: %v", computer, env)
		}
		get := func(key string) string {
			cmd := exec.Command(gitBin, "config", "--get", key)
			cmd.Env = []string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_PARAMETERS=" + env["GIT_CONFIG_PARAMETERS"],
				"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=other.setting", "GIT_CONFIG_VALUE_0=also kept"}
			out, _ := cmd.Output()
			return strings.TrimSpace(string(out))
		}
		for key, want := range map[string]string{"user.nickname": "kept", "other.setting": "also kept",
			settings.Config[0][0]: settings.Config[0][1], settings.Config[1][0]: settings.Config[1][1]} {
			if got := get(key); got != want {
				t.Errorf("%q, %s: %q, want %q", computer, key, got, want)
			}
		}
	}
	if s := fmt.Sprintf("%v %+v %s", settings, PushIdentity{Git: settings}, settings); strings.Contains(s, "secret-ticket") {
		t.Errorf("a printed value: %s", s)
	}
	if env := gitEnv(PushIdentity{Computer: GitCloudComputer}, ""); env["GIT_CONFIG_PARAMETERS"] != "" {
		t.Errorf("without settings: %v", env)
	}
}
