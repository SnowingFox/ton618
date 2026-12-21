package config_test

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
)

// TON618_GITHUB_SIGNIN (TON-351): auto by default, so a configured GitHub App keeps GitHub
// sign-in unless a server turns it off.
func TestGitHubSignInMode(t *testing.T) {
	for raw, want := range map[string]string{
		"": config.GitHubSignInAuto, "auto": config.GitHubSignInAuto, "bogus": config.GitHubSignInAuto,
		"on": config.GitHubSignInOn, " TRUE ": config.GitHubSignInOn,
		"off": config.GitHubSignInOff, " OFF ": config.GitHubSignInOff, "0": config.GitHubSignInOff, "disabled": config.GitHubSignInOff,
	} {
		t.Setenv("TON618_GITHUB_SIGNIN", raw)
		cfg := config.Load()
		if cfg.GitHubSignIn != want {
			t.Errorf("TON618_GITHUB_SIGNIN=%q → %q, want %q", raw, cfg.GitHubSignIn, want)
		}
		if got := cfg.GitHubSignInEnabled(); got != (want != config.GitHubSignInOff) {
			t.Errorf("TON618_GITHUB_SIGNIN=%q enabled = %v", raw, got)
		}
	}
	// A Config built in code (tests, embedders) without the field behaves like auto.
	if !(config.Config{}).GitHubSignInEnabled() {
		t.Fatal("zero Config must keep GitHub sign-in (auto)")
	}
}
