package config

import (
	"sort"
	"strconv"
	"strings"
)

// GitHubAppConfig is the platform GitHub App owned by this deployment, read from the
// environment. Secrets stay in memory; nothing here is ever logged or returned by the API.
type GitHubAppConfig struct {
	AppID         int64  // TON618_GITHUB_APP_ID
	Slug          string // TON618_GITHUB_APP_SLUG (github.com/apps/<slug>)
	ClientID      string // TON618_GITHUB_APP_CLIENT_ID
	ClientSecret  string // TON618_GITHUB_APP_CLIENT_SECRET
	PrivateKey    string // TON618_GITHUB_APP_PRIVATE_KEY (PEM; literal \n allowed) or the contents of TON618_GITHUB_APP_PRIVATE_KEY_FILE
	WebhookSecret string // TON618_GITHUB_APP_WEBHOOK_SECRET (optional: enables POST /api/webhooks/github)
	// Problem says why a partially set app can't be used (missing variables, unreadable key
	// file). Never contains a secret.
	Problem string
}

// Configured reports whether every required TON618_GITHUB_APP_* variable is set.
func (g GitHubAppConfig) Configured() bool {
	return g.AppID > 0 && g.Slug != "" && g.ClientID != "" && g.ClientSecret != "" && g.PrivateKey != ""
}

// LoadGitHubAppConfig reads TON618_GITHUB_APP_* through getenv and readFile (os.Getenv and
// os.ReadFile in Load; tests pass their own).
func LoadGitHubAppConfig(getenv func(string) string, readFile func(string) ([]byte, error)) GitHubAppConfig {
	get := func(k string) string { return strings.TrimSpace(getenv(k)) }
	g := GitHubAppConfig{
		Slug:          get("TON618_GITHUB_APP_SLUG"),
		ClientID:      get("TON618_GITHUB_APP_CLIENT_ID"),
		ClientSecret:  get("TON618_GITHUB_APP_CLIENT_SECRET"),
		WebhookSecret: get("TON618_GITHUB_APP_WEBHOOK_SECRET"),
	}
	rawID := get("TON618_GITHUB_APP_ID")
	if rawID != "" {
		if id, err := strconv.ParseInt(rawID, 10, 64); err == nil && id > 0 {
			g.AppID = id
		} else {
			g.Problem = "TON618_GITHUB_APP_ID must be a number"
		}
	}
	if key := get("TON618_GITHUB_APP_PRIVATE_KEY"); key != "" {
		g.PrivateKey = strings.ReplaceAll(key, `\n`, "\n")
	} else if file := get("TON618_GITHUB_APP_PRIVATE_KEY_FILE"); file != "" {
		if raw, err := readFile(ExpandHome(file)); err == nil {
			g.PrivateKey = strings.TrimSpace(string(raw))
		} else {
			g.Problem = "TON618_GITHUB_APP_PRIVATE_KEY_FILE can't be read"
		}
	}
	if g.PrivateKey != "" && !strings.HasSuffix(g.PrivateKey, "\n") {
		g.PrivateKey += "\n"
	}
	anySet := rawID != "" || g.Slug != "" || g.ClientID != "" || g.ClientSecret != "" || g.PrivateKey != ""
	if anySet && !g.Configured() && g.Problem == "" {
		missing := []string{}
		for name, v := range map[string]bool{
			"TON618_GITHUB_APP_ID": g.AppID > 0, "TON618_GITHUB_APP_SLUG": g.Slug != "",
			"TON618_GITHUB_APP_CLIENT_ID": g.ClientID != "", "TON618_GITHUB_APP_CLIENT_SECRET": g.ClientSecret != "",
			"TON618_GITHUB_APP_PRIVATE_KEY": g.PrivateKey != "",
		} {
			if !v {
				missing = append(missing, name)
			}
		}
		sort.Strings(missing)
		g.Problem = "the GitHub App is partly configured; missing " + strings.Join(missing, ", ")
	}
	return g
}
