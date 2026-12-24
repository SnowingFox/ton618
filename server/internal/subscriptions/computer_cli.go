package subscriptions

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/target"
)

type ComputerCLI struct{ Target target.ExecutionTarget }

var (
	errOpenCode = errors.New("Install or update OpenCode with `opencode upgrade` for xAI device sign-in.")
	errGrok     = errors.New("OpenCode couldn’t confirm the active xAI account. Sign in again with OpenCode.")
)

func (c ComputerCLI) run(ctx context.Context, command string, args ...string) (*target.ExecResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return c.Target.ExecOnce(ctx, target.ExecRequest{Command: command, Args: args, Env: cliEnv(command), Timeout: 15 * time.Second})
}
func cliEnv(command string) map[string]string {
	env := map[string]string{"NO_COLOR": "1"}
	if command == "opencode" {
		env["XAI_API_KEY"] = ""
		env["OPENCODE_DISABLE_AUTOUPDATE"] = "1"
	}
	return env
}

// Ask OpenCode for connection metadata only, never for the underlying auth file.
func (c ComputerCLI) grokAccounts(ctx context.Context) ([]string, error) {
	r, err := c.run(ctx, "opencode", "auth", "list", "--format", "json")
	var info []struct {
		ID          string
		Connections []struct{ ID, Type string }
	}
	if err != nil || r == nil || r.ExitCode != 0 || json.Unmarshal([]byte(r.Stdout), &info) != nil {
		return nil, errOpenCode
	}
	var ids []string
	for _, p := range info {
		if p.ID == "xai" {
			for _, entry := range p.Connections {
				if entry.Type == "credential" && entry.ID != "" {
					ids = append(ids, entry.ID)
				}
			}
		}
	}
	return ids, nil
}

var (
	ansi       = regexp.MustCompile("\x1b" + `\[[0-9;?]*[a-zA-Z]`)
	grokPrompt = regexp.MustCompile(`(?i)Open\s+(https://[^\s]+)\s+on any device and enter code:\s*([A-Z0-9-]{5,24})(?:\s|$)`)
	grokModel  = regexp.MustCompile(`^xai/grok[-a-zA-Z0-9._]+$`)
)

func parseGrokPrompt(line string) (string, string) {
	match := grokPrompt.FindStringSubmatch(ansi.ReplaceAllString(line, ""))
	if len(match) != 3 {
		return "", ""
	}
	u, err := url.Parse(match[1])
	if err != nil || u.User != nil || u.Scheme != "https" || (u.Host != "accounts.x.ai" && u.Host != "auth.x.ai" && u.Host != "grok.com") || u.RawQuery != "" || u.Fragment != "" {
		return "", ""
	}
	return u.String(), match[2]
}

func (c ComputerCLI) SignInGrok(ctx context.Context, show func(string, string)) (string, []string, error) {
	before, err := c.grokAccounts(ctx)
	if err != nil {
		return "", nil, err
	}
	if len(before) > 0 {
		return "", nil, errors.New("OpenCode already has an xAI login. To replace it, sign out of xAI in OpenCode first.")
	}
	proc, err := c.Target.ExecStream(ctx, target.ExecRequest{Command: "opencode", Args: []string{"auth", "login", "xai", "--method", "device"}, Env: cliEnv("opencode")})
	if err != nil {
		return "", nil, errOpenCode
	}
	defer proc.Cancel()
	_ = proc.Stdin.Close()
	var once sync.Once
	var readers sync.WaitGroup
	var shown bool
	for _, stream := range []io.Reader{proc.Stdout, proc.Stderr} {
		readers.Add(1)
		go func(r io.Reader) {
			defer readers.Done()
			s := bufio.NewScanner(r)
			for s.Scan() {
				if link, code := parseGrokPrompt(s.Text()); link != "" {
					once.Do(func() { shown = true; show(link, code) })
				}
			}
			_, _ = io.Copy(io.Discard, r)
		}(stream)
	}
	readers.Wait()
	if err := proc.Wait(); err != nil || !shown {
		return "", nil, errGrok
	}
	after, err := c.grokAccounts(ctx)
	// The list is not an account selector. Never infer the active identity
	// from the order of multiple stored credentials.
	if err != nil || len(after) != 1 {
		return "", nil, errGrok
	}
	r, err := c.run(ctx, "opencode", "models", "xai")
	if err != nil || r == nil || r.ExitCode != 0 {
		return "", nil, errGrok
	}
	var models []string
	for _, id := range strings.Fields(r.Stdout) {
		if grokModel.MatchString(id) && !slices.Contains(models, id) {
			models = append(models, id)
		}
	}
	if len(models) == 0 {
		return "", nil, errors.New("OpenCode didn’t list any Grok models for this account.")
	}
	return after[0], models, nil
}
func (c ComputerCLI) CheckGrok(ctx context.Context, id string) error {
	ids, err := c.grokAccounts(ctx)
	if err != nil || len(ids) != 1 || ids[0] != id {
		return errGrok
	}
	return nil
}
func (c ComputerCLI) DisconnectGrok(ctx context.Context, id string) error {
	ids, err := c.grokAccounts(ctx)
	if err != nil {
		return err
	}
	if !slices.Contains(ids, id) {
		return nil
	}
	r, err := c.run(ctx, "opencode", "auth", "logout", "xai", "--credential", id)
	if err != nil || r == nil || r.ExitCode != 0 {
		return errors.New("OpenCode couldn’t sign out of xAI. Try again on the computer.")
	}
	return nil
}
