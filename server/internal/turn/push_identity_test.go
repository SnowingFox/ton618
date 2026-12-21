package turn

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestAppPushEnvDeviceModeAddsNothing(t *testing.T) {
	if env := appPushEnv(PushIdentity{Repo: "acme/api"}, ""); len(env) != 0 {
		t.Fatalf("device identity must not touch git: %v", env)
	}
	if env := appPushEnv(PushIdentity{UseApp: true}, ""); len(env) != 0 {
		t.Fatalf("no repository, no env: %v", env)
	}
	if PushIdentityNote(PushIdentity{Repo: "acme/api"}) != "" {
		t.Fatal("device identity gets no note")
	}
}

func TestAppPushEnvIdentityAndModes(t *testing.T) {
	id := PushIdentity{Repo: "acme/api", UseApp: true, BotName: "app[bot]", BotEmail: "1+app[bot]@users.noreply.github.com",
		CoAuthor: "alice <7+alice@users.noreply.github.com>"}
	env := appPushEnv(id, "'core.autocrlf=false'")
	for k, want := range map[string]string{
		"GIT_AUTHOR_NAME": "app[bot]", "GIT_COMMITTER_NAME": "app[bot]",
		"GIT_AUTHOR_EMAIL": "1+app[bot]@users.noreply.github.com", "GIT_COMMITTER_EMAIL": "1+app[bot]@users.noreply.github.com",
		GitIdentityEnv: GitIdentityApp, "GIT_TERMINAL_PROMPT": "0",
	} {
		if env[k] != want {
			t.Errorf("%s = %q, want %q", k, env[k], want)
		}
	}
	if !strings.HasPrefix(env["GIT_CONFIG_PARAMETERS"], "'core.autocrlf=false' ") {
		t.Fatalf("existing GIT_CONFIG_PARAMETERS must be kept: %q", env["GIT_CONFIG_PARAMETERS"])
	}
	for k, v := range env {
		if strings.Contains(v, "ghs_") || strings.Contains(v, "x-access-token") {
			t.Fatalf("no token material in the environment: %s=%s", k, v)
		}
	}
	id.HostFallback = true
	if appPushEnv(id, "")[GitIdentityEnv] != GitIdentityAppOrHost {
		t.Fatal("host fallback mode")
	}
	note := PushIdentityNote(id)
	for _, want := range []string{"`acme/api`", "`app[bot]`", "ton prs create", "gh auth login", "Co-authored-by: alice <7+alice@users.noreply.github.com>"} {
		if !strings.Contains(note, want) {
			t.Errorf("note missing %q:\n%s", want, note)
		}
	}
}

func TestUnattendedSource(t *testing.T) {
	for _, k := range []protocol.MessageSourceKind{protocol.MessageSourceAutomation, protocol.MessageSourceTimer, protocol.MessageSourceFlow,
		protocol.MessageSourceCrewUpdate, protocol.MessageSourceOutcome, protocol.MessageSourceThread} {
		if !unattendedSource(&protocol.MessageSource{Kind: k}) {
			t.Errorf("%s must count as unattended", k)
		}
	}
	if unattendedSource(nil) || unattendedSource(&protocol.MessageSource{Kind: protocol.MessageSourceConnector}) ||
		unattendedSource(&protocol.MessageSource{Kind: protocol.MessageSourceIssueComment}) {
		t.Fatal("a person's message (owner, connector sender, issue commenter) is attended")
	}
}

// TestAppPushEnvRoutesOnlyTheRepoThroughTheHelper runs the real git: with the turn's env, the
// project repository's credentials come from our helper (host helpers reset), any other repo or
// host still reaches the host's own helper, and an SSH origin pushes over https.
func TestAppPushEnvRoutesOnlyTheRepoThroughTheHelper(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// A stand-in `ton` on PATH: `ton git-credential get` echoes which repo git asked for.
	ton := "#!/bin/sh\nin=$(cat)\necho \"ours:$2:$(echo \"$in\" | sed -n 's/^path=//p')\" >&2\nexit 0\n"
	host := "#!/bin/sh\ncat >/dev/null\necho \"host:$1\" >&2\nexit 0\n"
	for name, body := range map[string]string{"ton": ton, "host-helper": host} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	home := filepath.Join(dir, "home")
	_ = os.MkdirAll(home, 0o755)
	base := []string{"HOME=" + home, "PATH=" + strings.Join([]string{bin, filepath.Dir(gitBin), "/usr/bin", "/bin"}, string(os.PathListSeparator)), "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0"}
	if out, err := exec.Command(gitBin, "config", "--file", filepath.Join(home, ".gitconfig"), "credential.helper", filepath.Join(bin, "host-helper")).CombinedOutput(); err != nil {
		t.Fatalf("git config: %v %s", err, out)
	}
	env := append([]string{}, base...)
	for k, v := range appPushEnv(PushIdentity{Repo: "Acme/Api", UseApp: true}, "") {
		env = append(env, k+"="+v)
	}
	fill := func(url string) string {
		cmd := exec.Command(gitBin, "credential", "fill")
		cmd.Env, cmd.Dir = env, dir
		cmd.Stdin = strings.NewReader("url=" + url + "\n\n")
		out, _ := cmd.CombinedOutput()
		return string(out)
	}
	for url, want := range map[string]string{
		"https://github.com/Acme/Api.git":    "ours:get:Acme/Api.git",
		"https://github.com/Acme/Api":        "ours:get:Acme/Api",
		"https://github.com/Acme/Other.git":  "host:get",
		"https://github.com/Acme/Api2.git":   "host:get",
		"https://gitlab.com/Acme/Api.git":    "host:get",
		"http://github.com/Acme/Api.git":     "host:get",
		"https://github.com/Acme/Api.io.git": "host:get",
	} {
		got := fill(url)
		if !strings.Contains(got, want) || (strings.HasPrefix(want, "ours") && strings.Contains(got, "host:")) {
			t.Errorf("%s: want %q, got %q", url, want, got)
		}
	}
	repo := filepath.Join(dir, "repo")
	for _, args := range [][]string{{"init", "-q", repo}, {"-C", repo, "remote", "add", "origin", "git@github.com:Acme/Api.git"}, {"-C", repo, "remote", "add", "other", "git@github.com:Acme/Other.git"}} {
		cmd := exec.Command(gitBin, args...)
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	cmd := exec.Command(gitBin, "-C", repo, "remote", "-v")
	cmd.Env = env
	out, _ := cmd.CombinedOutput()
	if !strings.Contains(string(out), "origin\thttps://github.com/Acme/Api.git (push)") ||
		!strings.Contains(string(out), "origin\tgit@github.com:Acme/Api.git (fetch)") ||
		!strings.Contains(string(out), "other\tgit@github.com:Acme/Other.git (push)") {
		t.Fatalf("pushInsteadOf: %s", out)
	}
}
