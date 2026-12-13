package ghcli

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/target"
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

type tokenTarget struct {
	target.ExecutionTarget
	exec func(target.ExecRequest) (*target.ExecResult, error)
}

func (t tokenTarget) ExecOnce(_ context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	return t.exec(req)
}

func TestTokenFallbackIdentity(t *testing.T) {
	for _, tc := range []struct {
		name     string
		host     string
		identity string
		probeErr bool
		wantErr  bool
	}{
		{name: "same account", identity: "restricted-bot"},
		{name: "case insensitive", identity: "Restricted-Bot"},
		{name: "different account", identity: "owner", wantErr: true},
		{name: "empty identity", wantErr: true},
		{name: "verification fails", probeErr: true, wantErr: true},
		{name: "enterprise account", host: "ghe.example.com", identity: "restricted-bot"},
		{name: "enterprise mismatch", host: "ghe.example.com", identity: "owner", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := tc.host
			if host == "" {
				host = DefaultHost
			}
			tgt := tokenTarget{exec: func(req target.ExecRequest) (*target.ExecResult, error) {
				switch strings.Join(req.Args, " ") {
				case "auth token --hostname " + host + " --user restricted-bot":
					return &target.ExecResult{ExitCode: 1, Stderr: "unknown flag: --user"}, nil
				case "auth token --hostname " + host:
					return &target.ExecResult{Stdout: "fallback-token\n"}, nil
				case "api user --hostname " + host + " --jq .login":
					if tc.probeErr {
						return nil, errors.New("verification unavailable")
					}
					// Only the returned token identifies this account; the ambient token does not.
					key := "GH_TOKEN"
					if host != DefaultHost {
						key = "GH_ENTERPRISE_TOKEN"
					}
					if req.Env[key] != "fallback-token" {
						return &target.ExecResult{Stdout: "ambient-account"}, nil
					}
					return &target.ExecResult{Stdout: tc.identity + "\n"}, nil
				default:
					t.Fatalf("unexpected command: %v", req.Args)
					return nil, nil
				}
			}}
			got, err := Token(context.Background(), tgt, tc.host, "restricted-bot")
			if tc.wantErr {
				if err == nil || got != "" {
					t.Fatalf("Token returned a credential for an unverified identity: token=%q err=%v", got, err)
				}
				if strings.Contains(err.Error(), "fallback-token") {
					t.Fatal("error exposed the token")
				}
			} else if err != nil || got != "fallback-token" {
				t.Fatalf("Token = %q, %v", got, err)
			}
		})
	}
}
