package harness_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// btwExecRecorder answers ExecOnce with a canned claude/codex result and records every request.
type btwExecRecorder struct {
	*mockExecTarget
	reqs     []target.ExecRequest
	imgSeen  []bool
	response string
}

func (r *btwExecRecorder) ExecOnce(_ context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	r.reqs = append(r.reqs, req)
	seen := false
	for i, a := range req.Args {
		if (a == "-i" || a == "-f") && i+1 < len(req.Args) {
			if _, err := os.Stat(req.Args[i+1]); err == nil {
				seen = true
			}
		}
	}
	r.imgSeen = append(r.imgSeen, seen)
	return &target.ExecResult{Stdout: r.response, ExitCode: 0}, nil
}

// 1x1 transparent PNG.
const btwTestPNG = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="

func btwImageAttachment() protocol.TurnAttachment {
	return protocol.TurnAttachment{ID: "att-1", Kind: "image", Name: "shot.png", MimeType: "image/png", DataURL: btwTestPNG}
}

func TestAskClaudeSideQuestionSendsImagesAsStreamJSON(t *testing.T) {
	rec := &btwExecRecorder{mockExecTarget: &mockExecTarget{}, response: `{"type":"system","subtype":"init"}` + "\n" + `{"type":"result","subtype":"success","is_error":false,"result":"A red square."}`}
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
	rec := &btwExecRecorder{mockExecTarget: &mockExecTarget{}, response: `{"type":"result","is_error":false,"result":"ok"}`}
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
	rec := &btwExecRecorder{mockExecTarget: &mockExecTarget{}, response: `{"type":"item.completed","item":{"type":"agent_message","text":"red"}}`}
	req := harness.TurnRequest{Cwd: "/tmp", Attachments: []protocol.TurnAttachment{btwImageAttachment()}}
	ans, err := harness.AskCodexSideQuestion(context.Background(), rec, req, "color?")
	if err != nil || ans != "red" {
		t.Fatalf("ans=%q err=%v", ans, err)
	}
	if len(rec.imgSeen) != 1 || !rec.imgSeen[0] {
		t.Fatalf("codex exec did not get an existing -i image file: %v", rec.reqs[0].Args)
	}
}

func TestAskOpenCodeSideQuestionPassesImageFiles(t *testing.T) {
	rec := &btwExecRecorder{mockExecTarget: &mockExecTarget{}, response: `{"type":"text","part":{"text":"red"}}`}
	req := harness.TurnRequest{Cwd: "/tmp", Attachments: []protocol.TurnAttachment{btwImageAttachment()}}
	_, _ = harness.AskOpenCodeSideQuestion(context.Background(), rec, req, "color?")
	if len(rec.imgSeen) != 1 || !rec.imgSeen[0] {
		t.Fatalf("opencode run did not get an existing -f image file: %v", rec.reqs[0].Args)
	}
}

func TestAskClaudeSideQuestionRejectsBadImage(t *testing.T) {
	rec := &btwExecRecorder{mockExecTarget: &mockExecTarget{}}
	bad := protocol.TurnAttachment{ID: "x", Kind: "image", Name: "x.svg", MimeType: "image/svg+xml", DataURL: "data:image/svg+xml;base64,PHN2Zz4="}
	if _, err := harness.AskClaudeSideQuestion(context.Background(), rec, harness.TurnRequest{Attachments: []protocol.TurnAttachment{bad}}, "q"); err == nil {
		t.Fatal("expected unsupported image error")
	}
	if len(rec.reqs) != 0 {
		t.Fatalf("no harness call expected for a bad image, got %d", len(rec.reqs))
	}
}
