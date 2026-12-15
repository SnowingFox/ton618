package provider

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// cliRuntime is a node whose only target answers `command -v`, `--version` and the login status
// command with canned output, like a device with the CLI installed.
type cliRuntime struct {
	node.NodeRuntime
	status target.ExecResult
}

func (r cliRuntime) Info() protocol.NodeInfo { return protocol.NodeInfo{ID: "node-1"} }
func (r cliRuntime) Target(protocol.ExecutionTarget) (target.ExecutionTarget, error) {
	return cliTarget{status: r.status}, nil
}

type cliTarget struct {
	target.ExecutionTarget
	status target.ExecResult
}

func (t cliTarget) ExecOnce(_ context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	switch {
	case strings.HasPrefix(req.Command, "command -v"):
		return &target.ExecResult{Stdout: "/usr/local/bin/cli\n"}, nil
	case len(req.Args) == 1 && req.Args[0] == "--version":
		return &target.ExecResult{Stdout: "1.0.0\n"}, nil
	case len(req.Args) >= 2 && (req.Args[0] == "login" || req.Args[0] == "auth"):
		res := t.status
		return &res, nil
	}
	return nil, errors.New("unexpected command")
}

func TestCLISourcesMarkSignedOutSubscriptions(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name      string
		src       Source
		status    target.ExecResult
		signedOut bool
		auth      protocol.QuotaAuthState
	}{
		{"codex signed out", NewCodexSource(), target.ExecResult{Stderr: "Not logged in\n", ExitCode: 1}, true, protocol.AuthStateSignedOut},
		{"codex chatgpt", NewCodexSource(), target.ExecResult{Stdout: "Logged in using ChatGPT\n"}, false, protocol.AuthStateSubscription},
		{"claude signed out", NewClaudeSource(), target.ExecResult{Stdout: `{"loggedIn":false,"authMethod":"none"}`, ExitCode: 1}, true, protocol.AuthStateSignedOut},
		{"claude oauth", NewClaudeSource(), target.ExecResult{Stdout: `{"loggedIn":true,"authMethod":"oauth_token"}`}, false, protocol.AuthStateSubscription},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := tc.src.Discover(ctx, cliRuntime{status: tc.status}, "tgt-1")
			if err != nil {
				t.Fatal(err)
			}
			if res.Provider.Available == tc.signedOut {
				t.Fatalf("Available = %v for a signed-out=%v CLI", res.Provider.Available, tc.signedOut)
			}
			if got := res.Quotas[0].AuthState; got != tc.auth {
				t.Fatalf("auth state %s, want %s", got, tc.auth)
			}
			if tc.signedOut && res.Quotas[0].PlanTier != "" {
				t.Fatalf("signed-out CLI reports plan %q", res.Quotas[0].PlanTier)
			}
			if len(res.Models) == 0 {
				t.Fatal("no models")
			}
			for _, m := range res.Models {
				if m.SignedOut != tc.signedOut || m.Unavailable != tc.signedOut {
					t.Fatalf("%s: SignedOut=%v Unavailable=%v, want %v", m.Key, m.SignedOut, m.Unavailable, tc.signedOut)
				}
				if tc.signedOut && !strings.Contains(m.UnavailableReason, "signed out") {
					t.Fatalf("%s: reason %q", m.Key, m.UnavailableReason)
				}
			}
		})
	}
}
