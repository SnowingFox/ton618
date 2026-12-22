package githubapp_test

import (
	"encoding/json"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/githubapp"
)

// GitHub checks a manifest's webhook address, so one it can't reach (a server on this computer or
// in a private network) is left out. A public server keeps the inactive hook it can turn on later.
func TestManifestNamesOnlyAWebhookGitHubCanReach(t *testing.T) {
	for base, want := range map[string]string{
		"https://ton618.example.com":   "https://ton618.example.com/api/webhooks/github",
		"https://8.8.8.8":              "https://8.8.8.8/api/webhooks/github",
		"http://localhost:5178":        "",
		"http://127.0.0.1:8080":        "",
		"http://[::1]:8080":            "",
		"http://192.168.1.20:8080":     "",
		"http://10.1.2.3":              "",
		"http://devbox:8080":           "",
		"http://studio.local:8080":     "",
		"http://ton.localhost":         "",
		"https://ton618.corp.internal": "",
	} {
		form, err := githubapp.BuildManifest(githubapp.ManifestInput{BaseURL: base}, "https://github.com", "x")
		if err != nil {
			t.Fatalf("%s: %v", base, err)
		}
		var m struct {
			Hook *struct {
				URL    string `json:"url"`
				Active bool   `json:"active"`
			} `json:"hook_attributes"`
		}
		if err := json.Unmarshal([]byte(form.Manifest), &m); err != nil {
			t.Fatal(err)
		}
		got := ""
		if m.Hook != nil {
			got = m.Hook.URL
			if m.Hook.Active {
				t.Errorf("%s: the hook must start inactive", base)
			}
		}
		if got != want {
			t.Errorf("%s: webhook %q, want %q", base, got, want)
		}
	}
}
