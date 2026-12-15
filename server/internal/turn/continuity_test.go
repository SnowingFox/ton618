package turn

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestTruncateRunesNeverSplitsACharacter is the regression test for the old recap, which cut
// every assistant reply at 800 BYTES and could split a multi-byte character in half.
func TestTruncateRunesNeverSplitsACharacter(t *testing.T) {
	// 1000 three-byte characters: byte 800 falls inside a character (800 % 3 != 0).
	reply := strings.Repeat("继", 1000)
	if utf8.ValidString(reply[:800]) {
		t.Fatal("test precondition: a byte cut at 800 must be invalid UTF-8")
	}
	for _, max := range []int{1, 2, 3, 100, 266, 267, 799, 800, 999} {
		got := truncateRunes(reply, max)
		if !utf8.ValidString(got) {
			t.Fatalf("truncateRunes(max=%d) produced invalid UTF-8", max)
		}
		if !strings.Contains(got, "characters omitted") {
			t.Fatalf("truncateRunes(max=%d) should say what was left out: %q", max, got)
		}
	}
	if got := truncateRunes(reply, 1000); got != reply {
		t.Fatal("a reply within the limit must be kept as is")
	}
	// Emoji and mixed scripts (4-byte runes) as well.
	mixed := strings.Repeat("部署🚀done ", 300)
	if got := truncateRunes(mixed, 333); !utf8.ValidString(got) {
		t.Fatal("mixed-script truncation produced invalid UTF-8")
	}
	if got := truncateRunesHead(mixed, 7); !utf8.ValidString(got) || !strings.HasPrefix(got, "部署🚀done") {
		t.Fatalf("truncateRunesHead = %q", got)
	}
}

func TestEstimateTokensCountsCJKAsOneEach(t *testing.T) {
	if got := estimateTokens(strings.Repeat("中", 1000)); got != 1000 {
		t.Fatalf("1000 Han characters = %d tokens, want 1000", got)
	}
	if got := estimateTokens(strings.Repeat("abcd", 1000)); got != 1000 {
		t.Fatalf("4000 ASCII bytes = %d tokens, want 1000", got)
	}
	if estimateTokens("") != 0 {
		t.Fatal("empty text has no tokens")
	}
}

func TestCarryoverBudgetFollowsTheModelWindow(t *testing.T) {
	if got := carryoverBudget(0); got != int(float64(carryoverDefaultWindow)*carryoverBudgetShare) {
		t.Fatalf("unknown window budget = %d", got)
	}
	if got := carryoverBudget(1_000_000); got != carryoverMaxBudget {
		t.Fatalf("1M window budget = %d, want the cap %d", got, carryoverMaxBudget)
	}
	if got := carryoverBudget(128_000); got != 38_400 {
		t.Fatalf("128k window budget = %d, want 38400", got)
	}
	if got := carryoverBudget(8_000); got != carryoverMinBudget {
		t.Fatalf("tiny window budget = %d, want the floor %d", got, carryoverMinBudget)
	}
}

// chineseThread builds a long thread: n turns of Chinese messages, long Chinese replies, and
// many tool calls per turn (shell with big output, reads, edits, a failed command, an MCP call),
// plus a plan, a question, an image attachment and a steer.
func chineseThread(n int) ([]protocol.TurnRecord, []protocol.ChatBlock) {
	var turns []protocol.TurnRecord
	var blocks []protocol.ChatBlock
	seq := int64(0)
	next := func() int64 { seq++; return seq }
	for i := 1; i <= n; i++ {
		id := fmt.Sprintf("turn-%03d", i)
		tr := protocol.TurnRecord{
			ID: id, ThreadID: "th", TurnIndex: i, Status: protocol.TurnStatusCompleted,
			Harness: protocol.HarnessClaudeCode, ModelKey: "claude-opus-5-5",
			StartedAt:   "2026-12-15T08:00:00Z",
			UserMessage: fmt.Sprintf("第%d步：请检查部署脚本并修复会话注入的问题，保证不会丢失上下文。", i) + strings.Repeat("补充说明。", 40),
		}
		if i == 2 {
			tr.Attachments = []protocol.TurnAttachment{
				{ID: "a1", Kind: "image", Name: "截图.png", MimeType: "image/png", DataURL: "data:image/png;base64," + strings.Repeat("A", 5000)},
				{ID: "a2", Kind: "file", Name: "deploy.sh", Path: "/repo/deploy/deploy.sh"},
			}
		}
		turns = append(turns, tr)
		blocks = append(blocks,
			protocol.ChatBlock{ID: id + "-think", TurnID: id, Seq: next(), Kind: protocol.BlockKindThinking, Content: "内部思考不应被带过去"},
			protocol.ChatBlock{ID: id + "-sh", TurnID: id, Seq: next(), Kind: protocol.BlockKindToolCall, ToolName: "Bash", Status: "completed",
				Input:  map[string]any{"command": fmt.Sprintf("go test ./internal/turn/... -run Step%d", i)},
				Output: strings.Repeat("ok  \tgithub.com/x/y\t0.5s 测试通过\n", 400)},
			protocol.ChatBlock{ID: id + "-rd", TurnID: id, Seq: next(), Kind: protocol.BlockKindToolCall, ToolName: "Read", Status: "completed",
				Input: map[string]any{"file_path": "/repo/server/internal/turn/coordinator.go"}, Output: strings.Repeat("package turn\n", 3000)},
			protocol.ChatBlock{ID: id + "-ed", TurnID: id, Seq: next(), Kind: protocol.BlockKindToolCall, ToolName: "Edit", Status: "completed",
				Input: map[string]any{"file_path": "/repo/server/internal/turn/continuity.go", "old_string": "x", "new_string": "y"}, Output: "The file has been updated."},
			protocol.ChatBlock{ID: id + "-fail", TurnID: id, Seq: next(), Kind: protocol.BlockKindToolCall, ToolName: "Bash", Status: "error",
				Input: map[string]any{"command": "make deploy"}, Error: "exit status 2: 部署失败，缺少环境变量"},
			protocol.ChatBlock{ID: id + "-mcp", TurnID: id, Seq: next(), Kind: protocol.BlockKindToolCall, ToolName: "mcp__lark__send", Status: "completed",
				Input: map[string]any{"chat": "ops", "text": "已部署"}, Output: []any{map[string]any{"type": "text", "text": "sent"}}},
			protocol.ChatBlock{ID: id + "-ts", TurnID: id, Seq: next(), Kind: protocol.BlockKindToolCall, ToolName: "ToolSearch", Status: "completed",
				Input: map[string]any{"query": "select:Foo"}, Output: "plumbing"},
			protocol.ChatBlock{ID: id + "-txt", TurnID: id, Seq: next(), Kind: protocol.BlockKindText,
				Content: fmt.Sprintf("第%d步完成。", i) + strings.Repeat("我检查了部署脚本，修复了上下文注入并补充了测试。", 60)},
		)
		if i == 3 {
			blocks = append(blocks,
				protocol.ChatBlock{ID: id + "-plan", TurnID: id, Seq: next(), Kind: protocol.BlockKindPlan, Status: "approved",
					Markdown: "## 计划\n1. 渲染完整记录\n2. 按预算截断\n3. 压缩并存储摘要", Feedback: "可以，开始吧"},
				protocol.ChatBlock{ID: id + "-q", TurnID: id, Seq: next(), Kind: protocol.BlockKindQuestion, Status: "answered",
					Questions: []protocol.QuestionItem{{ID: "q1", Prompt: "用哪个模型压缩？"}},
					Answers:   protocol.QuestionAnswers{"q1": "线程自己的模型"}},
				protocol.ChatBlock{ID: id + "-steer", TurnID: id, Seq: next(), Kind: protocol.BlockKindSteer, SteerText: "顺便把 800 字节的截断也修了"},
			)
		}
	}
	return turns, blocks
}

func TestRenderCarryTurnsKeepsTheWholeConversation(t *testing.T) {
	turns, blocks := chineseThread(4)
	// The turn being started must not be carried.
	turns = append(turns, protocol.TurnRecord{ID: "turn-new", ThreadID: "th", TurnIndex: 5, Status: protocol.TurnStatusRunning, UserMessage: "现在的新消息"})
	rendered := renderCarryTurns(turns, blocks, "turn-new")
	if len(rendered) != 4 {
		t.Fatalf("rendered %d turns, want 4 (the new turn excluded)", len(rendered))
	}
	all := ""
	for _, r := range rendered {
		if !utf8.ValidString(r.text) {
			t.Fatalf("turn %d is not valid UTF-8", r.index)
		}
		all += r.text
	}
	for _, want := range []string{
		"第1步：请检查部署脚本",                                         // user message
		"第4步完成。",                                              // assistant reply, every turn
		"[tool Bash: go test ./internal/turn/... -run Step2]", // tool call with its command
		"测试通过",                                                // compact tool result
		"(error) →",                                           // failed tool call with error
		"部署失败，缺少环境变量",
		"[tool Read: /repo/server/internal/turn/coordinator.go] → (3000 lines read)",
		"[tool Edit: /repo/server/internal/turn/continuity.go]",
		"[tool mcp__lark__send:",
		"[attached image: 截图.png — image not carried over",
		"[attached file: deploy.sh (/repo/deploy/deploy.sh)]",
		"[plan, approved]", "压缩并存储摘要", "[user feedback on the plan] 可以，开始吧",
		"[asked the user] 用哪个模型压缩？ → answer: 线程自己的模型",
		"**User (mid-turn):**\n顺便把 800 字节的截断也修了",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("carried transcript is missing %q", want)
		}
	}
	for _, unwanted := range []string{"内部思考不应被带过去", "现在的新消息", "plumbing", strings.Repeat("A", 100)} {
		if strings.Contains(all, unwanted) {
			t.Errorf("carried transcript must not contain %q", unwanted)
		}
	}
	// The 400-line shell output is cut to a compact excerpt, at a rune boundary.
	if strings.Count(all, "测试通过") > 4*40 {
		t.Errorf("tool output was not abbreviated (%d copies)", strings.Count(all, "测试通过"))
	}
}

func TestPlanCarryNewestFirstUnderBudget(t *testing.T) {
	turns, blocks := chineseThread(60)
	rendered := renderCarryTurns(turns, blocks, "")
	total := 0
	for _, r := range rendered {
		total += r.tokens
	}
	// Everything fits a generous budget: the full transcript goes, no summary.
	if p := planCarry(rendered, total+1); p.keepFrom != 0 {
		t.Fatalf("keepFrom = %d with room for everything", p.keepFrom)
	}
	budget := total / 4
	p := planCarry(rendered, budget)
	if p.keepFrom <= 0 || p.keepFrom >= len(rendered) {
		t.Fatalf("keepFrom = %d, want a split", p.keepFrom)
	}
	kept := 0
	for _, r := range rendered[p.keepFrom:] {
		kept += r.tokens
	}
	verbatimBudget := budget - int(float64(budget)*carryoverSummaryShare)
	if kept > verbatimBudget {
		t.Fatalf("verbatim turns use %d tokens, over the %d budget", kept, verbatimBudget)
	}
	if kept+rendered[p.keepFrom-1].tokens <= verbatimBudget {
		t.Fatal("the newest turns should fill the budget (newest first)")
	}
	// Without a summary the section says the oldest turns were left out, and still ends
	// with the newest turn.
	res := assembleCarryover(p, "", carryoverReasonRuntime)
	if res.Mode != protocol.CarryoverModeTrimmed || res.Omitted != p.keepFrom {
		t.Fatalf("mode=%s omitted=%d", res.Mode, res.Omitted)
	}
	if !strings.Contains(res.Section, "oldest turns are not included") || !strings.Contains(res.Section, "第60步完成。") {
		t.Fatal("trimmed section must say so and keep the newest turn")
	}
	if res.Tokens > budget+estimateTokens(res.Section)-kept {
		t.Fatalf("section tokens %d exceed the budget", res.Tokens)
	}
	// With a summary.
	res = assembleCarryover(p, "## 摘要\n之前完成了部署脚本的修复。", carryoverReasonHarness)
	if res.Mode != protocol.CarryoverModeCompacted || res.Summarized != p.keepFrom {
		t.Fatalf("mode=%s summarized=%d", res.Mode, res.Summarized)
	}
	if !strings.Contains(res.Section, "之前完成了部署脚本的修复") || !strings.Contains(res.Section, "<prior_conversation>") ||
		!strings.Contains(res.Section, "with another agent or model") {
		t.Fatal("compacted section must hold the summary inside the delimited prior conversation")
	}
}

func TestOneHugeNewestTurnIsCutInTheMiddle(t *testing.T) {
	huge := strings.Repeat("日志行：错误码 500，重试中。\n", 20000) // ~300k CJK characters
	turns := []protocol.TurnRecord{
		{ID: "t1", TurnIndex: 1, Status: protocol.TurnStatusCompleted, UserMessage: "开始"},
		{ID: "t2", TurnIndex: 2, Status: protocol.TurnStatusCompleted, UserMessage: "看看这个日志"},
	}
	blocks := []protocol.ChatBlock{{ID: "b", TurnID: "t2", Seq: 1, Kind: protocol.BlockKindText, Content: huge}}
	rendered := renderCarryTurns(turns, blocks, "")
	// The reply itself is capped per item first.
	if rendered[1].tokens > carryoverReplyRunes+1000 {
		t.Fatalf("one reply carried %d tokens, over the per-item cap", rendered[1].tokens)
	}
	budget := 2000
	p := planCarry(rendered, budget)
	res := assembleCarryover(p, "", carryoverReasonRuntime)
	if !utf8.ValidString(res.Section) {
		t.Fatal("section is not valid UTF-8")
	}
	if !strings.Contains(res.Section, "看看这个日志") {
		t.Fatal("the newest turn is always carried (cut, not dropped)")
	}
	if est := estimateTokens(res.Section); est > budget*2 {
		t.Fatalf("section is %d tokens for a %d budget", est, budget)
	}
}

func TestRenderedTurnsSurviveManyToolCalls(t *testing.T) {
	tr := protocol.TurnRecord{ID: "t", TurnIndex: 1, Status: protocol.TurnStatusCompleted, UserMessage: "跑一遍所有检查"}
	var blocks []protocol.ChatBlock
	for i := 0; i < 500; i++ {
		blocks = append(blocks, protocol.ChatBlock{
			ID: fmt.Sprintf("b%d", i), TurnID: "t", Seq: int64(i), Kind: protocol.BlockKindToolCall, ToolName: "Bash", Status: "completed",
			Input: map[string]any{"command": fmt.Sprintf("检查 %d", i)}, Output: strings.Repeat("输出", 2000),
		})
	}
	rendered := renderCarryTurns([]protocol.TurnRecord{tr}, blocks, "")
	if got := strings.Count(rendered[0].text, "[tool Bash: 检查 "); got != 500 {
		t.Fatalf("carried %d of 500 tool calls", got)
	}
	if !utf8.ValidString(rendered[0].text) {
		t.Fatal("invalid UTF-8")
	}
	// Each output is abbreviated: 500 × 4000 runes of output must not be carried verbatim.
	if n := utf8.RuneCountInString(rendered[0].text); n > 500*(carryoverToolOutputRunes+120) {
		t.Fatalf("tool outputs not abbreviated: %d runes", n)
	}
}

type fakeSummaryStore struct {
	*fakeTurnStore
	stored *protocol.ThreadContextSummary
	puts   int
}

func (f *fakeSummaryStore) GetThreadContextSummary(context.Context, string) (*protocol.ThreadContextSummary, error) {
	if f.stored == nil {
		return nil, nil
	}
	cp := *f.stored
	return &cp, nil
}

func (f *fakeSummaryStore) PutThreadContextSummary(_ context.Context, s protocol.ThreadContextSummary) error {
	f.puts++
	cp := s
	f.stored = &cp
	return nil
}

func TestCarryoverSummaryIsStoredAndReused(t *testing.T) {
	turns, blocks := chineseThread(80)
	store := &fakeSummaryStore{fakeTurnStore: &fakeTurnStore{turns: turns, blocks: blocks}}
	c := &Coordinator{store: store}
	thread := protocol.Thread{ID: "th", Harness: protocol.HarnessClaudeCode, ModelKey: "claude-opus-5-5"}

	calls := 0
	var prompts []string
	summarize := func(_ context.Context, _ protocol.Thread, prompt string) (string, error) {
		calls++
		prompts = append(prompts, prompt)
		return fmt.Sprintf("摘要 v%d：修复了会话注入。", calls), nil
	}
	window := 60_000 // budget 18k tokens: far below the ~80-turn transcript
	res := c.buildCarryover(context.Background(), thread, "", window, carryoverReasonRuntime, summarize)
	if res.Mode != protocol.CarryoverModeCompacted || calls != 1 || store.puts != 1 {
		t.Fatalf("first carry-over: mode=%s calls=%d puts=%d", res.Mode, calls, store.puts)
	}
	if !strings.Contains(prompts[0], "handoff summary") || !strings.Contains(prompts[0], "第1步：请检查部署脚本") {
		t.Fatal("summary prompt must hold the oldest turns")
	}
	if store.stored.ThroughTurnIndex != res.Summarized {
		t.Fatalf("stored summary covers %d turns, carry-over summarized %d", store.stored.ThroughTurnIndex, res.Summarized)
	}

	// Same thread again: the stored summary is reused, no new model call.
	res2 := c.buildCarryover(context.Background(), thread, "", window, carryoverReasonRuntime, summarize)
	if calls != 1 || res2.Mode != protocol.CarryoverModeCompacted || !strings.Contains(res2.Section, "摘要 v1") {
		t.Fatalf("second carry-over should reuse the stored summary (calls=%d)", calls)
	}

	// Twenty more turns: the summary is extended from where it ended, folding in v1.
	more, moreBlocks := chineseThread(100)
	store.turns, store.blocks = more, moreBlocks
	res3 := c.buildCarryover(context.Background(), thread, "", window, carryoverReasonRuntime, summarize)
	if calls != 2 || !strings.Contains(res3.Section, "摘要 v2") {
		t.Fatalf("third carry-over should extend the summary (calls=%d)", calls)
	}
	if !strings.Contains(prompts[1], "<summary_so_far>") || !strings.Contains(prompts[1], "摘要 v1") ||
		strings.Contains(prompts[1], "第1步：请检查部署脚本") {
		t.Fatal("extension must fold in the previous summary and only send the new turns")
	}

	// A rewind removed the turn the summary ended on: it is not reused.
	store.turns, store.blocks = chineseThread(10)
	store.stored.ThroughTurnID = "turn-gone"
	small := c.buildCarryover(context.Background(), thread, "", 1_000_000, carryoverReasonRuntime, summarize)
	if small.Mode != protocol.CarryoverModeTranscript || strings.Contains(small.Section, "摘要 v") || strings.Contains(small.Section, "<summary of") {
		t.Fatalf("a short thread carries its full transcript (mode=%s)", small.Mode)
	}
}

func TestCarryoverSummaryFailureFallsBackToTrimmed(t *testing.T) {
	turns, blocks := chineseThread(80)
	store := &fakeSummaryStore{fakeTurnStore: &fakeTurnStore{turns: turns, blocks: blocks}}
	c := &Coordinator{store: store}
	thread := protocol.Thread{ID: "th", Harness: protocol.HarnessCodex}
	failing := func(context.Context, protocol.Thread, string) (string, error) {
		return "", fmt.Errorf("model unavailable")
	}
	res := c.buildCarryover(context.Background(), thread, "", 60_000, carryoverReasonHarness, failing)
	if res.Mode != protocol.CarryoverModeTrimmed || store.puts != 0 {
		t.Fatalf("mode=%s puts=%d", res.Mode, store.puts)
	}
	if !strings.Contains(res.Section, "第80步完成。") {
		t.Fatal("the newest turns still come along")
	}
}

func TestCarryoverStatusInput(t *testing.T) {
	in := carryoverStatusInput(carryoverResult{Mode: protocol.CarryoverModeCompacted, TurnCount: 42, Summarized: 30, Tokens: 9000, Reason: carryoverReasonHarness}, "gpt-6.3-astra")
	if in["mode"] != "compacted" || in["turns"] != 42 || in["summarized"] != 30 || in["model"] != "gpt-6.3-astra" {
		t.Fatalf("status input = %+v", in)
	}
	if _, ok := in["omitted"]; ok {
		t.Fatal("omitted is only set when turns were left out")
	}
}

// fakeTurnStore is the minimal Store the carry-over builder reads (turns and blocks).
type fakeTurnStore struct {
	Store
	turns  []protocol.TurnRecord
	blocks []protocol.ChatBlock
}

func (f *fakeTurnStore) ListTurns(context.Context, string) ([]protocol.TurnRecord, error) {
	return f.turns, nil
}

func (f *fakeTurnStore) ListBlocks(context.Context, string) ([]protocol.ChatBlock, error) {
	return f.blocks, nil
}
