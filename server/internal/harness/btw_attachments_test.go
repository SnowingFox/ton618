package harness_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// btwExecRecorder answers ExecOnce with a canned claude/codex/opencode result and records every
// request. For remote image staging (TON-265), sh -c ExecStream/ExecOnce calls execute against an
// isolated remote directory so tests verify both target-side staging and cleanup.
type btwExecRecorder struct {
	*mockExecTarget
	mu          sync.Mutex
	reqs        []target.ExecRequest
	streamReqs  []target.ExecRequest
	cleanupReqs []target.ExecRequest
	imgSeen     []bool
	stagedPaths []string
	response    string
	stderr      string
	servers     map[string]any                              // the MCP servers of the person's Codex
	once        func(target.ExecRequest) *target.ExecResult // instead of response
}

func newBtwExecRecorder(response string) *btwExecRecorder {
	r := &btwExecRecorder{
		mockExecTarget: &mockExecTarget{},
		response:       response,
	}
	r.mockExecTarget.handler = func(ctx context.Context, req target.ExecRequest, stdin io.Reader, stdout, stderr io.Writer) error {
		r.mu.Lock()
		r.streamReqs = append(r.streamReqs, req)
		r.mu.Unlock()
		if req.Command == "sh" && len(req.Args) == 2 && req.Args[0] == "-c" {
			cmd := exec.CommandContext(ctx, "sh", "-c", req.Args[1])
			cmd.Stdin = stdin
			cmd.Stdout = stdout
			cmd.Stderr = stderr
			return cmd.Run()
		}
		return answerCodexSettings(stdin, stdout, r.servers)
	}
	return r
}

// answerCodexSettings is a Codex app-server that knows its settings and nothing else.
func answerCodexSettings(stdin io.Reader, stdout io.Writer, servers map[string]any) error {
	sc := bufio.NewScanner(stdin)
	for sc.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil || len(m.ID) == 0 {
			continue
		}
		result := map[string]any{}
		if m.Method == "config/read" {
			result["config"] = map[string]any{"mcp_servers": servers}
		}
		line, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result})
		_, _ = stdout.Write(append(line, '\n'))
	}
	return nil
}

func (r *btwExecRecorder) ExecOnce(ctx context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	if req.Shell && strings.Contains(req.Command, "rm -rf -- ") {
		r.mu.Lock()
		r.cleanupReqs = append(r.cleanupReqs, req)
		r.mu.Unlock()
		cmd := exec.CommandContext(ctx, "sh", "-c", req.Command)
		var out, errBuf bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errBuf
		_ = cmd.Run()
		return &target.ExecResult{Stdout: out.String(), Stderr: errBuf.String(), ExitCode: 0}, nil
	}

	r.mu.Lock()
	r.reqs = append(r.reqs, req)
	r.mu.Unlock()

	seen := false
	for i, a := range req.Args {
		if (a == "-i" || a == "-f") && i+1 < len(req.Args) {
			fp := req.Args[i+1]
			if _, err := os.Stat(fp); err == nil {
				seen = true
				r.mu.Lock()
				r.stagedPaths = append(r.stagedPaths, fp)
				r.mu.Unlock()
			}
		}
	}
	r.mu.Lock()
	r.imgSeen = append(r.imgSeen, seen)
	r.mu.Unlock()
	if r.once != nil {
		return r.once(req), nil
	}
	return &target.ExecResult{Stdout: r.response, ExitCode: 0}, nil
}

// 1x1 transparent PNG.
const btwTestPNG = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="

func btwImageAttachment() protocol.TurnAttachment {
	return protocol.TurnAttachment{ID: "att-1", Kind: "image", Name: "shot.png", MimeType: "image/png", DataURL: btwTestPNG}
}

func TestAskClaudeSideQuestionSendsImagesAsStreamJSON(t *testing.T) {
	rec := newBtwExecRecorder(`{"type":"system","subtype":"init"}` + "\n" + `{"type":"result","subtype":"success","is_error":false,"result":"A red square."}`)
	req := harness.TurnRequest{Cwd: "/tmp", ProviderSessionID: "sess-1", Attachments: []protocol.TurnAttachment{btwImageAttachment()}}

	ans, err := harness.AskClaudeSideQuestion(context.Background(), rec, req, "What is in the picture?")
	if err != nil {
		t.Fatalf("AskClaudeSideQuestion: %v", err)
	}
	if ans != "A red square." {
		t.Fatalf("answer = %q", ans)
	}
	// The text-only side_question control request is skipped: exactly one ExecOnce, the forked fallback.
	if len(rec.reqs) != 1 {
		t.Fatalf("expected one claude call, got %d", len(rec.reqs))
	}
	call := rec.reqs[0]
	args := strings.Join(call.Args, " ")
	for _, want := range []string{"--input-format stream-json", "--output-format stream-json", "--resume sess-1", "--fork-session", "--tools "} {
		if !strings.Contains(args, want) {
			t.Fatalf("args missing %q: %v", want, call.Args)
		}
	}
	if strings.Contains(args, "What is in the picture?") {
		t.Fatalf("prompt should travel on stdin, not argv: %v", call.Args)
	}
	var frame struct {
		Type    string `json:"type"`
		Message struct {
			Content []map[string]any `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(call.Stdin, &frame); err != nil {
		t.Fatalf("stdin is not a stream-json frame: %v (%q)", err, call.Stdin)
	}
	if frame.Type != "user" || len(frame.Message.Content) != 2 {
		t.Fatalf("unexpected frame: %+v", frame)
	}
	if frame.Message.Content[0]["type"] != "image" || frame.Message.Content[1]["type"] != "text" {
		t.Fatalf("expected image then text blocks: %+v", frame.Message.Content)
	}
	if !strings.Contains(frame.Message.Content[1]["text"].(string), "What is in the picture?") {
		t.Fatalf("question missing from text block: %+v", frame.Message.Content[1])
	}
}

func TestAskClaudeSideQuestionWithoutImagesKeepsJSONArgv(t *testing.T) {
	rec := newBtwExecRecorder(`{"type":"result","is_error":false,"result":"ok"}`)
	ans, err := harness.AskClaudeSideQuestion(context.Background(), rec, harness.TurnRequest{Cwd: "/tmp"}, "status?")
	if err != nil || ans != "ok" {
		t.Fatalf("ans=%q err=%v", ans, err)
	}
	call := rec.reqs[len(rec.reqs)-1]
	if len(call.Stdin) != 0 || !strings.Contains(strings.Join(call.Args, " "), "--output-format json") {
		t.Fatalf("text-only path changed: args=%v stdin=%q", call.Args, call.Stdin)
	}
}

func TestAskCodexSideQuestionPassesImageFiles(t *testing.T) {
	rec := newBtwExecRecorder(`{"type":"item.completed","item":{"type":"agent_message","text":"red"}}`)
	req := harness.TurnRequest{Cwd: "/tmp", Attachments: []protocol.TurnAttachment{btwImageAttachment()}}
	ans, err := harness.AskCodexSideQuestion(context.Background(), rec, req, "color?")
	if err != nil || ans != "red" {
		t.Fatalf("ans=%q err=%v", ans, err)
	}
	if len(rec.imgSeen) != 1 || !rec.imgSeen[0] {
		t.Fatalf("codex exec did not get an existing -i image file: %v", rec.reqs[0].Args)
	}
	if len(rec.streamReqs) != 2 || rec.streamReqs[0].Command != "sh" || rec.streamReqs[1].Args[0] != "app-server" {
		t.Fatalf("expected the image staged and the settings read, got %+v", rec.streamReqs)
	}
	if len(rec.cleanupReqs) != 1 {
		t.Fatalf("expected remote image cleaned up via ExecOnce, got %d cleanup calls", len(rec.cleanupReqs))
	}
	for _, fp := range rec.stagedPaths {
		if _, err := os.Stat(fp); !os.IsNotExist(err) {
			t.Fatalf("expected staged image %s removed after btw, err=%v", fp, err)
		}
	}
}

func TestAskOpenCodeSideQuestionPassesImageFiles(t *testing.T) {
	rec := newBtwExecRecorder(`{"type":"text","part":{"text":"red"}}`)
	req := harness.TurnRequest{Cwd: "/tmp", Attachments: []protocol.TurnAttachment{btwImageAttachment()}}
	ans, err := harness.AskOpenCodeSideQuestion(context.Background(), rec, req, "color?")
	if err != nil || ans != "red" {
		t.Fatalf("ans=%q err=%v", ans, err)
	}
	if run := slices.IndexFunc(rec.reqs, func(r target.ExecRequest) bool { return r.Args[0] == "run" }); run < 0 || !rec.imgSeen[run] {
		t.Fatalf("opencode run did not get an existing -f image file: %+v", rec.reqs)
	}
	if len(rec.streamReqs) != 1 || len(rec.cleanupReqs) != 1 {
		t.Fatalf("expected remote image staged & cleaned up, stream=%d cleanup=%d", len(rec.streamReqs), len(rec.cleanupReqs))
	}
}

func TestAskClaudeSideQuestionRejectsBadImage(t *testing.T) {
	rec := newBtwExecRecorder("")
	bad := protocol.TurnAttachment{ID: "x", Kind: "image", Name: "x.svg", MimeType: "image/svg+xml", DataURL: "data:image/svg+xml;base64,PHN2Zz4="}
	if _, err := harness.AskClaudeSideQuestion(context.Background(), rec, harness.TurnRequest{Attachments: []protocol.TurnAttachment{bad}}, "q"); err == nil {
		t.Fatal("expected unsupported image error")
	}
	if len(rec.reqs) != 0 {
		t.Fatalf("no harness call expected for a bad image, got %d", len(rec.reqs))
	}
}
