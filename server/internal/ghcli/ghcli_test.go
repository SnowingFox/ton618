package ghcli

import (
	"strings"
	"testing"
)

func TestParseAuthStatus(t *testing.T) {
	out := `github.com
  ✓ Logged in to github.com account SnowingFox (keyring)
  - Active account: true
  - Git operations protocol: https
  - Token: gho_************************************
  - Token scopes: 'admin:ssh_signing_key', 'gist', 'read:org', 'repo', 'workflow'

  X Failed to log in to github.com account old-bot (GH_CONFIG_DIR/hosts.yml)
  - Active account: false
  - The token in GH_CONFIG_DIR/hosts.yml is invalid.

ghe.corp.example
  ✓ Logged in to ghe.corp.example as corp-user (oauth_token)
  ✓ Token scopes: repo, read:org
`
	got := ParseAuthStatus(out)
	if len(got) != 3 {
		t.Fatalf("accounts = %+v", got)
	}
	if got[0].Host != "github.com" || got[0].Login != "SnowingFox" || !got[0].OK || !got[0].Active ||
		strings.Join(got[0].Scopes, ",") != "admin:ssh_signing_key,gist,read:org,repo,workflow" {
		t.Fatalf("first account: %+v", got[0])
	}
	if got[1].Login != "old-bot" || got[1].OK || got[1].Active {
		t.Fatalf("failed account: %+v", got[1])
	}
	if got[2].Host != "ghe.corp.example" || got[2].Login != "corp-user" || strings.Join(got[2].Scopes, ",") != "repo,read:org" {
		t.Fatalf("legacy-format account: %+v", got[2])
	}
	if ParseAuthLogin(out) != "SnowingFox" {
		t.Fatalf("ParseAuthLogin = %q", ParseAuthLogin(out))
	}
	if len(ParseAuthStatus("You are not logged into any GitHub hosts.")) != 0 {
		t.Fatal("not-logged-in output yields accounts")
	}
	if s := ParseScopes("none"); len(s) != 0 {
		t.Fatalf("none scopes = %v", s)
	}
	if FirstLine("\n\n  hello \nworld") != "hello" {
		t.Fatal("FirstLine")
	}
}
