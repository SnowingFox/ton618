package subscriptions

import (
	"context"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/target"
)

type fakeOpenCode struct {
	target.ExecutionTarget
	loggedIn, removed bool
	multiple          bool
	t                 *testing.T
}

func (f *fakeOpenCode) ExecOnce(_ context.Context, r target.ExecRequest) (*target.ExecResult, error) {
	if r.Command != "opencode" || r.Shell {
		f.t.Fatal("unexpected executable")
	}
	switch strings.Join(r.Args, " ") {
	case "auth list --format json":
		if !f.loggedIn {
			return &target.ExecResult{Stdout: "[]"}, nil
		}
		if f.multiple {
			return &target.ExecResult{Stdout: `[{"id":"xai","connections":[{"type":"credential","id":"new-account"},{"type":"credential","id":"someone-else"}]}]`}, nil
		}
		return &target.ExecResult{Stdout: `[{"id":"xai","connections":[{"type":"credential","id":"new-account"},{"type":"environment","name":"XAI_API_KEY"}]}]`}, nil
	case "models xai":
		return &target.ExecResult{Stdout: "other/grok-no\nxai/grok-test\nxai/grok-test\nxai/other\n"}, nil
	case "auth logout xai --credential new-account":
		f.removed = true
		return &target.ExecResult{}, nil
	default:
		f.t.Fatal("unexpected auth command")
	}
	return nil, nil
}

type discardStdin struct{ io.Writer }

func (discardStdin) Close() error { return nil }
func (f *fakeOpenCode) ExecStream(_ context.Context, r target.ExecRequest) (*target.StreamProcess, error) {
	if r.Command != "opencode" || r.Shell || !reflect.DeepEqual(r.Args, []string{"auth", "login", "xai", "--method", "device"}) {
		f.t.Fatal("unexpected login")
	}
	f.loggedIn = true
	stdout := io.NopCloser(strings.NewReader("private diagnostic\n"))
	stderr := io.NopCloser(strings.NewReader("│ \x1b[32mOpen https://accounts.x.ai/device on any device and enter code: EXAM-PLE1\x1b[0m\nhttps://accounts.x.ai/device?private=ignored\n"))
	return target.NewStreamProcess(stdout, stderr, discardStdin{io.Discard}, func() error { return nil }, func() error { return nil }), nil
}
func TestComputerGrokDeviceSignIn(t *testing.T) {
	cli := &fakeOpenCode{t: t}
	c := ComputerCLI{Target: cli}
	id, models, err := c.SignInGrok(t.Context(), func(link, code string) {
		if link != "https://accounts.x.ai/device" || code != "EXAM-PLE1" {
			t.Error("unrelated CLI output reached UI")
		}
	})
	if err != nil || id != "new-account" || !reflect.DeepEqual(models, []string{"xai/grok-test"}) {
		t.Fatalf("incorrect xAI binding %q %v %v", id, models, err)
	}
	if c.CheckGrok(t.Context(), "different") == nil || c.CheckGrok(t.Context(), id) != nil {
		t.Fatal("incorrect active account")
	}
	if _, _, err := c.SignInGrok(t.Context(), func(string, string) {}); err == nil || cli.removed {
		t.Fatal("replaced an existing OpenCode account")
	}
	cli.multiple = true
	if c.CheckGrok(t.Context(), id) == nil {
		t.Fatal("ambiguous credentials accepted")
	}
	if err := c.DisconnectGrok(t.Context(), "unrelated"); err != nil || cli.removed {
		t.Fatal("touched another credential")
	}
	if err := c.DisconnectGrok(t.Context(), id); err != nil || !cli.removed {
		t.Fatal("didn't use OpenCode logout")
	}
	for _, link := range []string{"http://accounts.x.ai", "https://auth.x.ai@bad.test", "https://auth.x.ai.evil.test", "https://auth.x.ai?access_token=hidden"} {
		if l, code := parseGrokPrompt("Open " + link + " on any device and enter code: EXAM-PLE1"); l != "" || code != "" {
			t.Error("untrusted verification link")
		}
	}
}
