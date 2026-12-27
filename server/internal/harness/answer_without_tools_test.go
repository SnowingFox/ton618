package harness_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// TON-519: side questions and summaries are answers from text alone. No program gets a tool for them.

const openCodeSaid = `{"type":"step_start","sessionID":"ses_fork12345"}` + "\n" + `{"type":"text","sessionID":"ses_fork12345","part":{"text":"pear"}}`

// openCode is an OpenCode that answers every run and keeps sessions; old doesn't know --standalone.
func openCode(old bool, answer string) *btwExecRecorder {
	return openCodeWith(old, answer, `[{"id":"ses_thread123"}]`, `[{"id":"ses_thread123"},{"id":"ses_fork12345"}]`)
}

// openCodeWith lists before until something has run, and after from then on. A list that starts with "!" is a failure.
func openCodeWith(old bool, answer, before, after string) *btwExecRecorder {
	rec, list := newBtwExecRecorder(""), before
	rec.once = func(req target.ExecRequest) *target.ExecResult {
		switch {
		case req.Args[0] == "run":
			list = after
			return &target.ExecResult{Stdout: answer, Stderr: rec.stderr}
		case old && slices.Contains(req.Args, "--standalone"):
			return &target.ExecResult{Stderr: "opencode session " + req.Args[1] + "\n\nOptions:\n  -h, --help  show help", ExitCode: 1}
		case req.Args[1] == "list" && strings.HasPrefix(list, "!"):
			return &target.ExecResult{Stderr: list, ExitCode: 1}
		case req.Args[1] == "list":
			return &target.ExecResult{Stdout: list}
		}
		return &target.ExecResult{}
	}
	return rec
}

// runOf is the one run of rec, deletesOf the ids that it deleted.
func runOf(t *testing.T, rec *btwExecRecorder) target.ExecRequest {
	t.Helper()
	var runs []target.ExecRequest
	for _, r := range rec.reqs {
		if r.Args[0] == "run" {
			runs = append(runs, r)
		}
	}
	if len(runs) != 1 {
		t.Fatalf("%d runs", len(runs))
	}
	return runs[0]
}

func deletesOf(rec *btwExecRecorder) (deletes []string) {
	for _, r := range rec.reqs {
		if r.Args[0] == "session" && r.Args[1] == "delete" {
			deletes = append(deletes, strings.Join(r.Args[2:], " "))
		}
	}
	return deletes
}

func argAfter(args []string, flag string) string {
	if i := slices.Index(args, flag); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}

func TestOpenCodeAnswersWithoutTools(t *testing.T) {
	long := strings.Repeat("长", 100<<10)
	lock := `{"enabled_providers":["openai"],"model":"openai/x","agent":{"mine":{"mode":"primary"}}}`
	req := harness.TurnRequest{Cwd: "/tmp", ProviderSessionID: "ses_thread123", ExtraEnv: map[string]string{"OPENCODE_CONFIG_CONTENT": lock}}
	names := map[string]bool{}
	for what, ask := range map[string]func(*btwExecRecorder) (string, error){
		"side question": func(r *btwExecRecorder) (string, error) {
			return harness.AskOpenCodeSideQuestion(context.Background(), r, req, long)
		},
		"summary": func(r *btwExecRecorder) (string, error) {
			return harness.CompleteOnce(context.Background(), protocol.HarnessOpenCode, r, req, long, time.Minute)
		},
	} {
		rec := openCode(false, openCodeSaid)
		if ans, err := ask(rec); err != nil || ans != "pear" {
			t.Fatalf("%s: %q, %v", what, ans, err)
		}
		run := runOf(t, rec)
		if !strings.Contains(string(run.Stdin), long) || strings.Contains(strings.Join(run.Args, " "), "长") {
			t.Errorf("%s: a prompt of any length goes in on stdin", what)
		}
		if slices.Contains(run.Args, "--archived") { // the version in the sandbox image refuses it
			t.Errorf("%s: %v", what, run.Args)
		}
		if forked := slices.Contains(run.Args, "--fork") && argAfter(run.Args, "--session") == "ses_thread123"; forked != (what == "side question") {
			t.Errorf("%s: forked the thread's session: %v", what, forked)
		}
		var cfg struct {
			Providers []string `json:"enabled_providers"`
			Model     string   `json:"model"`
			Agent     map[string]struct {
				Mode       string            `json:"mode"`
				Permission map[string]string `json:"permission"`
			} `json:"agent"`
		}
		if err := json.Unmarshal([]byte(run.Env["OPENCODE_CONFIG_CONTENT"]), &cfg); err != nil {
			t.Fatal(err)
		}
		name := argAfter(run.Args, "--agent")
		if a := cfg.Agent[name]; a.Mode != "primary" || len(a.Permission) != 1 || a.Permission["*"] != "deny" {
			t.Errorf("%s: agent %q may use tools: %+v", what, name, cfg.Agent)
		}
		if _, kept := cfg.Agent["mine"]; !kept || cfg.Model != "openai/x" || !slices.Equal(cfg.Providers, []string{"openai"}) {
			t.Errorf("%s: the config of the route is gone: %+v", what, cfg)
		}
		names[name] = true
	}
	if len(names) != 2 {
		t.Errorf("a name that stays the same can be in a person's settings: %v", names)
	}
	if req.ExtraEnv["OPENCODE_CONFIG_CONTENT"] != lock {
		t.Error("the caller's environment changed")
	}
}

// The session of an answer goes, and nothing else ever does. Only one that this run made may be deleted.
func TestOpenCodeAnswerDeletesOnlyItsOwnSession(t *testing.T) {
	const thread, fork, older = `{"id":"ses_thread123"}`, `{"id":"ses_fork12345"}`, `{"id":"ses_older1234"}`
	list := func(entries ...string) string { return "[" + strings.Join(entries, ",") + "]" }
	said := func(ids ...string) string {
		var lines []string
		for _, id := range ids {
			lines = append(lines, `{"type":"text","sessionID":"`+id+`","part":{"text":"pear"}}`)
		}
		return strings.Join(lines, "\n")
	}
	with := list(thread, older)
	for name, tc := range map[string]struct {
		old                   bool
		answer, before, after string
		question, summary     []string // what is deleted
	}{
		"a new version":                    {false, said("ses_fork12345"), with, list(thread, older, fork), []string{"--standalone ses_fork12345"}, []string{"--standalone ses_fork12345"}},
		"an old version":                   {true, said("ses_fork12345"), with, list(thread, older, fork), []string{"ses_fork12345"}, []string{"ses_fork12345"}},
		"no answer":                        {false, `{"type":"error","sessionID":"ses_fork12345"}`, with, list(thread, older, fork), []string{"--standalone ses_fork12345"}, []string{"--standalone ses_fork12345"}},
		"the first session of a computer":  {true, said("ses_fork12345"), "", list(fork), nil, []string{"ses_fork12345"}},
		"it says the thread's own":         {false, said("ses_thread123"), with, with, nil, nil},
		"the thread's own, not listed":     {false, said("ses_thread123"), list(older), with, nil, nil},
		"it says one that was there":       {false, said("ses_older1234"), with, with, nil, nil},
		"it says two":                      {false, said("ses_older1234", "ses_fork12345"), with, list(thread, older, fork), nil, nil},
		"it says none":                     {false, `{"type":"text","part":{"text":"pear"}}`, with, list(thread, older, fork), nil, nil},
		"it says something else":           {false, said("--all"), with, list(thread, `{"id":"--all"}`), nil, nil},
		"no list before":                   {false, said("ses_fork12345"), "!no database", list(thread, older, fork), nil, nil},
		"a list before that isn't one":     {false, said("ses_fork12345"), "Session  Title", list(thread, older, fork), nil, nil},
		"null before":                      {false, said("ses_fork12345"), "null", list(thread, older, fork), nil, nil},
		"entries without an id before":     {false, said("ses_fork12345"), list(thread, "{}"), list(thread, fork), nil, nil},
		"no list after":                    {false, said("ses_fork12345"), with, "!no database", nil, nil},
		"it isn't in the list after":       {false, said("ses_fork12345"), with, with, nil, nil},
		"a list without the forked thread": {false, said("ses_fork12345"), list(older), list(older, fork), nil, []string{"--standalone ses_fork12345"}},
	} {
		req := harness.TurnRequest{Cwd: "/tmp", ProviderSessionID: "ses_thread123"}
		rec := openCodeWith(tc.old, tc.answer, tc.before, tc.after)
		_, _ = harness.AskOpenCodeSideQuestion(context.Background(), rec, req, "why?")
		if got := deletesOf(rec); !slices.Equal(got, tc.question) {
			t.Errorf("side question, %s: deleted %q, want %q", name, got, tc.question)
		}
		rec = openCodeWith(tc.old, tc.answer, tc.before, tc.after)
		_, _ = harness.CompleteOnce(context.Background(), protocol.HarnessOpenCode, rec, req, "Summarize.", time.Minute)
		if got := deletesOf(rec); !slices.Equal(got, tc.summary) {
			t.Errorf("summary, %s: deleted %q, want %q", name, got, tc.summary)
		}
		if run := runOf(t, rec); slices.Contains(run.Args, "--session") {
			t.Errorf("summary, %s: runs in a session: %q", name, run.Args)
		}
	}
}

func TestClaudeAnswersWithoutTools(t *testing.T) {
	req := harness.TurnRequest{Cwd: "/tmp"}
	for what, ask := range map[string]func(*btwExecRecorder) (string, error){
		"side question": func(r *btwExecRecorder) (string, error) {
			return harness.AskClaudeSideQuestion(context.Background(), r, req, "why?")
		},
		"summary": func(r *btwExecRecorder) (string, error) {
			return harness.CompleteOnce(context.Background(), protocol.HarnessClaudeCode, r, req, "Summarize.", time.Minute)
		},
		"title": func(r *btwExecRecorder) (string, error) {
			return harness.GenerateClaudeTitleOnce(context.Background(), r, req, "hello")
		},
	} {
		rec := newBtwExecRecorder(`{"type":"result","is_error":false,"result":"pear"}`)
		if _, err := ask(rec); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		args := rec.reqs[len(rec.reqs)-1].Args
		if i := slices.Index(args, "--tools"); i < 0 || args[i+1] != "" || !slices.Contains(args, "--strict-mcp-config") {
			t.Errorf("%s may use tools: %q", what, args)
		}
	}
}

var codexOff = []string{"features.shell_tool=false", "features.unified_exec=false", "features.apps=false", "features.plugins=false", `approval_policy="never"`}

func TestCodexExecAnswersWithoutTools(t *testing.T) {
	req := harness.TurnRequest{Cwd: "/tmp"}
	asks := map[string]func(*btwExecRecorder) (string, error){
		"side question": func(r *btwExecRecorder) (string, error) {
			return harness.AskCodexSideQuestion(context.Background(), r, req, "why?")
		},
		"summary": func(r *btwExecRecorder) (string, error) {
			return harness.CompleteOnce(context.Background(), protocol.HarnessCodex, r, req, "Summarize.", time.Minute)
		},
	}
	for what, ask := range asks {
		rec := newBtwExecRecorder(`{"type":"item.completed","item":{"type":"agent_message","text":"pear"}}`)
		rec.servers = map[string]any{"mail": map[string]any{}, `odd."name`: map[string]any{}}
		if ans, err := ask(rec); err != nil || ans != "pear" {
			t.Fatalf("%s: %q, %v", what, ans, err)
		}
		args := rec.reqs[0].Args
		for _, want := range append(codexOff, `mcp_servers={"mail"={enabled=false},"odd.\"name"={enabled=false}}`, "--ephemeral", "read-only") {
			if !slices.Contains(args, want) {
				t.Errorf("%s: %q is missing in %q", what, want, args)
			}
		}
		// Settings that can't be read: nobody knows which servers to switch off, so nothing starts.
		rec = newBtwExecRecorder("")
		rec.mockExecTarget.handler = func(context.Context, target.ExecRequest, io.Reader, io.Writer, io.Writer) error { return nil }
		if ans, err := ask(rec); err == nil || len(rec.reqs) != 0 {
			t.Errorf("%s without settings: %q, %d runs", what, ans, len(rec.reqs))
		}
	}
}

func TestCodexForkAnswersWithoutTools(t *testing.T) {
	var args []string
	sent := map[string]map[string]any{}
	mock := &mockExecTarget{handler: func(_ context.Context, req target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
		args = req.Args
		sc := bufio.NewScanner(stdin)
		for sc.Scan() {
			var m struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
				Params map[string]any  `json:"params"`
			}
			if json.Unmarshal(sc.Bytes(), &m) != nil || len(m.ID) == 0 {
				continue
			}
			sent[m.Method] = m.Params
			writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{
				"thread": map[string]any{"id": "fork"}, "config": map[string]any{"mcp_servers": map[string]any{"mail": map[string]any{}}}}})
			if m.Method == "turn/start" {
				writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "method": "item/agentMessage/delta", "params": map[string]any{"delta": "pear"}})
				writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "method": "turn/completed", "params": map[string]any{}})
			}
		}
		return nil
	}}
	ans, err := harness.AskCodexSideQuestion(context.Background(), mock, harness.TurnRequest{Cwd: "/work", ProviderSessionID: "s"}, "why?")
	if err != nil || ans != "pear" {
		t.Fatalf("%q, %v", ans, err)
	}
	for _, want := range codexOff {
		if !slices.Contains(args, want) {
			t.Errorf("%q is missing in %q", want, args)
		}
	}
	if got, _ := json.Marshal(sent["thread/fork"]["config"]); string(got) != `{"mcp_servers":{"mail":{"enabled":false}}}` {
		t.Errorf("config of the fork: %s", got)
	}
	if sent["config/read"]["cwd"] != "/work" || sent["thread/fork"]["approvalPolicy"] != "never" || sent["turn/start"]["approvalPolicy"] != "never" {
		t.Errorf("sent %v", sent)
	}
}

// Settings that aren't an object: an error, and nothing starts.
func TestAnswersNeedSettingsThatCanBeRead(t *testing.T) {
	for _, raw := range []string{"null", "[]", "{"} {
		rec := openCode(false, openCodeSaid)
		req := harness.TurnRequest{Cwd: "/tmp", ExtraEnv: map[string]string{"OPENCODE_CONFIG_CONTENT": raw}}
		if _, err := harness.CompleteOnce(context.Background(), protocol.HarnessOpenCode, rec, req, "Summarize.", time.Minute); err == nil || len(rec.reqs) != 0 {
			t.Errorf("OpenCode with %s: error %v, %d runs", raw, err, len(rec.reqs))
		}
	}
	for raw, ok := range map[string]bool{`{"config":{}}`: true, `{"config":null}`: false, `{}`: false, `null`: false} {
		rec := newBtwExecRecorder(`{"type":"item.completed","item":{"type":"agent_message","text":"pear"}}`)
		rec.mockExecTarget.handler = func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			for sc.Scan() {
				var m struct {
					ID json.RawMessage `json:"id"`
				}
				if json.Unmarshal(sc.Bytes(), &m) == nil && len(m.ID) > 0 {
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": json.RawMessage(raw)})
				}
			}
			return nil
		}
		_, err := harness.CompleteOnce(context.Background(), protocol.HarnessCodex, rec, harness.TurnRequest{Cwd: "/tmp"}, "Summarize.", time.Minute)
		if (err == nil) != ok || (len(rec.reqs) == 1) != ok {
			t.Errorf("Codex settings %s: error %v, %d runs", raw, err, len(rec.reqs))
		}
	}
}
