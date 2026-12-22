package turn

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func sharedIdentity() PushIdentity {
	return PushIdentity{Computer: GitSharedComputer, RepoURL: "https://github.com/Acme/Api.git", SSHURLs: []string{"git@github.com:Acme/Api.git"},
		AuthorName: "ada-gh", AuthorEmail: "201+ada-gh@users.noreply.github.com", Account: "@ada-gh on github.com", HelperToken: "ton_tt_x"}
}

// On the person's own computer ton618 leaves git alone: no author, helper or login changes.
func TestOwnComputerGitStaysUntouched(t *testing.T) {
	id := PushIdentity{Computer: GitOwnComputer, AuthorName: "x", AuthorEmail: "x@example.com", RepoURL: "https://github.com/acme/api.git", HelperToken: "ton_tt_x"}
	if env := gitEnv(id, "'a.b=c'"); len(env) != 0 {
		t.Errorf("env = %v, want nothing", env)
	}
	if note := PushIdentityNote(id); !strings.Contains(note, "own computer") || !strings.Contains(note, "Never change them") {
		t.Errorf("note = %q", note)
	}
}

func TestGitIdentityPerComputer(t *testing.T) {
	env := gitEnv(sharedIdentity(), "'a.b=c'")
	for k, want := range map[string]string{
		"GIT_AUTHOR_NAME": "ada-gh", "GIT_AUTHOR_EMAIL": "201+ada-gh@users.noreply.github.com",
		"GIT_COMMITTER_NAME": "ada-gh", "GIT_COMMITTER_EMAIL": "201+ada-gh@users.noreply.github.com",
		GitIdentityEnv: GitIdentityApp, GitCredentialTokenEnv: "ton_tt_x", "GH_TOKEN": "",
	} {
		if got, ok := env[k]; !ok || got != want {
			t.Errorf("%s = %q (set %v), want %q", k, got, ok, want)
		}
	}
	if !strings.HasPrefix(env["GIT_CONFIG_PARAMETERS"], "'a.b=c' ") {
		t.Errorf("existing parameters were dropped: %s", env["GIT_CONFIG_PARAMETERS"])
	}
	cloud := sharedIdentity()
	cloud.Computer = GitCloudComputer
	env = gitEnv(cloud, "")
	if env["GIT_AUTHOR_NAME"] != "ada-gh" || env[GitIdentityEnv] != GitIdentityApp || env["GIT_CONFIG_PARAMETERS"] != "" || env["GIT_SSH_COMMAND"] != "" {
		t.Errorf("the sandbox has its own credential helper; env = %v", env)
	}
	note := PushIdentityNote(sharedIdentity())
	for _, want := range []string{"ada-gh <201+ada-gh@users.noreply.github.com>", "@ada-gh on github.com", ".github/workflows", "Before your first commit"} {
		if !strings.Contains(note, want) {
			t.Errorf("note does not say %q: %s", want, note)
		}
	}
}

// Real git with a shared computer's turn environment: the project's repository asks our helper,
// also when its origin is ssh; every other repository, and the computer's own helper, ssh key and
// signing, get nothing.
func TestSharedComputerRoutesOnlyTheProjectRepository(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	bin, home := filepath.Join(dir, "bin"), filepath.Join(dir, "home")
	for _, d := range []string{bin, filepath.Join(home, ".ssh")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// `ton git-credential get` answers with what git asked for; the computer's helper says so too.
	for name, body := range map[string]string{
		"ton":  "#!/bin/sh\nin=$(cat)\n[ \"$2\" = get ] && printf 'username=x\\npassword=ours:%s\\n' \"$(echo \"$in\" | sed -n 's/^path=//p')\"\nexit 0\n",
		"host": "#!/bin/sh\ncat >/dev/null\n[ \"$1\" = get ] && printf 'username=x\\npassword=host\\n'\nexit 0\n",
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	config := "[credential]\n\thelper = " + filepath.Join(bin, "host") + "\n[commit]\n\tgpgsign = true\n[user]\n\tname = Owner\n\temail = owner@example.com\n"
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=" + home, "PATH=" + strings.Join([]string{bin, filepath.Dir(gitBin), "/usr/bin", "/bin"}, ":"), "GIT_CONFIG_NOSYSTEM=1"}
	for k, v := range gitEnv(sharedIdentity(), "") {
		env = append(env, k+"="+v)
	}
	run := func(stdin string, args ...string) string {
		cmd := exec.Command(gitBin, args...)
		cmd.Env, cmd.Dir, cmd.Stdin = env, dir, strings.NewReader(stdin)
		out, _ := cmd.CombinedOutput()
		return string(out)
	}
	for url, want := range map[string]string{
		"https://github.com/Acme/Api.git":    "ours:Acme/Api.git",
		"https://github.com/Acme/Api":        "ours:Acme/Api",
		"https://github.com/Acme/Other.git":  "",
		"https://github.com/Acme/Api2.git":   "",
		"https://gitlab.com/Acme/Api.git":    "",
		"http://github.com/Acme/Api.git":     "",
		"https://github.com/Acme/Api.io.git": "",
	} {
		got := run("url="+url+"\n\n", "credential", "fill")
		if strings.Contains(got, "password=host") || (want != "") != strings.Contains(got, "password=") || !strings.Contains(got, want) {
			t.Errorf("%s: %q, want %q", url, got, want)
		}
	}
	repo := filepath.Join(dir, "repo")
	run("", "init", "-q", repo)
	run("", "-C", repo, "remote", "add", "origin", "git@github.com:Acme/Api.git")
	if out := run("", "-C", repo, "remote", "-v"); strings.Count(out, "https://github.com/Acme/Api.git") != 2 {
		t.Errorf("an ssh origin must use the person's account for fetch and push: %s", out)
	}
	run("", "-C", repo, "commit", "-q", "--allow-empty", "-m", "x")
	if got := run("", "-C", repo, "log", "-1", "--format=%an <%ae>|%cn"); strings.TrimSpace(got) != "ada-gh <201+ada-gh@users.noreply.github.com>|ada-gh" {
		t.Errorf("commit is by %q (a signing key of the computer must not be needed)", got)
	}
}
