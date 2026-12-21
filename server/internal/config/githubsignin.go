package config

// GitHub sign-in modes (TON618_GITHUB_SIGNIN).
const (
	GitHubSignInOn   = "on"
	GitHubSignInOff  = "off"
	GitHubSignInAuto = "auto"
)

// normalizeGitHubSignIn maps TON618_GITHUB_SIGNIN to on | off | auto, with the same spellings
// as TON618_EMAIL_SIGNIN (unknown values: auto).
func normalizeGitHubSignIn(v string) string { return normalizeEmailSignIn(v) }

// GitHubSignInEnabled resolves TON618_GITHUB_SIGNIN into whether people may sign in (or sign
// up) with GitHub.
//
//   - auto (default) and on: yes, whenever a GitHub App (TON618_GITHUB_APP_* or one registered
//     from the app) or a standalone OAuth app (TON618_GITHUB_CLIENT_*) is configured.
//   - off: never. The GitHub App keeps every other feature (install, repositories, clone
//     tokens, pull requests, issues, sync, and connecting a signed-in person's GitHub account
//     in Settings → Integrations), so an SSO-only server can still have one.
func (c Config) GitHubSignInEnabled() bool {
	return normalizeGitHubSignIn(c.GitHubSignIn) != GitHubSignInOff
}
