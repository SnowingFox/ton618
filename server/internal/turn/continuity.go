package turn

// Conversation carry-over (TON-141).
//
// A thread normally continues in its harness's own session (claude --resume, codex
// thread/resume, opencode session/load): the harness holds the full conversation, tool results
// included, and compacts it itself. When there is no session to resume (the thread moved to
// another machine whose disk doesn't have the session file, switched agent, or the file is
// gone) the next turn starts a fresh native session, and ton618 carries the conversation over
// from its own transcript:
//
//   - every earlier turn: the user's message (with attachment references), the assistant's
//     replies, its tool calls with a compact result, plans, questions and answers, errors;
//   - newest first, up to a token budget taken from the model's context window;
//   - when the whole transcript doesn't fit, the oldest turns are summarized once (with the
//     thread's model, through its own harness) and the summary is stored and reused, extended
//     only when more turns need summarizing;
//   - delivered as a clearly delimited prior-conversation section of the harness's
//     instructions, never cut mid-character.
//
// The turn shows one quiet status line ("Carried over 42 earlier turns").

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"log"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

const (
	// carryoverDefaultWindow is the context window assumed when the catalog doesn't know the
	// model (BYOK routes without a context length, older catalog rows).
	carryoverDefaultWindow = 200_000
	// carryoverBudgetShare is the share of the context window the carried conversation may
	// use; the rest stays for the system prompt, tools, the new message and the work ahead.
	carryoverBudgetShare = 0.30
	// carryoverMinBudget / carryoverMaxBudget clamp the transcript budget (tokens). The cap
	// keeps a 1M-token model from receiving a 300k-token preamble on every fresh session:
	// beyond it, a summary of the oldest turns reads better than raw replay.
	carryoverMinBudget = 8_000
	carryoverMaxBudget = 160_000
	// carryoverSummaryShare: the summary's slice of the budget when compaction is needed.
	carryoverSummaryShare = 0.20

	// Per-item caps (in runes, never bytes) inside the transcript. They keep one huge tool
	// output or pasted log from crowding out the rest of the conversation; the agent can
	// re-read files or re-run commands for the details.
	carryoverUserRunes       = 12_000
	carryoverReplyRunes      = 12_000
	carryoverToolInputRunes  = 400
	carryoverToolOutputRunes = 600
	carryoverPlanRunes       = 6_000
	carryoverErrorRunes      = 600

	// carryoverSummaryInputRunes bounds what one summarization call reads (oldest turns first;
	// anything beyond it is summarized by the next call, folding in the previous summary).
	carryoverSummaryInputRunes = 400_000
	carryoverSummaryTimeout    = 150 * time.Second
)

// carryoverBudget returns the token budget for a carried-over conversation on a model with the
// given context window (0 = unknown).
func carryoverBudget(contextWindow int) int {
	if contextWindow <= 0 {
		contextWindow = carryoverDefaultWindow
	}
	b := int(float64(contextWindow) * carryoverBudgetShare)
	if b < carryoverMinBudget {
		b = carryoverMinBudget
	}
	if b > carryoverMaxBudget {
		b = carryoverMaxBudget
	}
	return b
}

// estimateTokens is a conservative token estimate for mixed-language text: CJK characters cost
// about one token each, other text about four bytes per token. It errs high so the carried
// conversation never overflows the window it was budgeted for.
func estimateTokens(s string) int {
	if s == "" {
		return 0
	}
	wide, other := 0, 0
	for _, r := range s {
		if r >= 0x2E80 && (unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) ||
			unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r) || (r >= 0x3000 && r <= 0x303F) || (r >= 0xFF00 && r <= 0xFFEF)) {
			wide++
			continue
		}
		other += utf8.RuneLen(r)
	}
	return wide + (other+3)/4
}

// truncateRunes shortens s to at most max runes, cutting only at a rune boundary, and says how
// much was left out. It never splits a multi-byte character (the old recap cut at 800 bytes).
func truncateRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	head := max * 2 / 3
	tail := max - head
	runes := []rune(s)
	omitted := len(runes) - head - tail
	return strings.TrimRightFunc(string(runes[:head]), unicode.IsSpace) +
		fmt.Sprintf("\n[… %d characters omitted …]\n", omitted) +
		strings.TrimLeftFunc(string(runes[len(runes)-tail:]), unicode.IsSpace)
}

// carryTurn is one earlier turn rendered for carry-over.
type carryTurn struct {
	index  int
	id     string
	text   string
	tokens int
}

// renderCarryTurns renders every finished turn of the thread except skipTurnID (the turn being
// started), oldest first.
func renderCarryTurns(turns []protocol.TurnRecord, blocks []protocol.ChatBlock, skipTurnID string) []carryTurn {
	byTurn := make(map[string][]protocol.ChatBlock, len(turns))
	for _, b := range blocks {
		byTurn[b.TurnID] = append(byTurn[b.TurnID], hideInBlock(b))
	}
	for id := range byTurn {
		bs := byTurn[id]
		sort.SliceStable(bs, func(i, j int) bool { return bs[i].Seq < bs[j].Seq })
	}
	sorted := append([]protocol.TurnRecord(nil), turns...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].TurnIndex < sorted[j].TurnIndex })

	out := make([]carryTurn, 0, len(sorted))
	n := 0
	for _, tr := range sorted {
		if tr.ID == skipTurnID {
			continue
		}
		if tr.Status == protocol.TurnStatusQueued || tr.Status == protocol.TurnStatusRunning {
			// A turn still in flight elsewhere (or a stale row) has no settled content.
			if len(byTurn[tr.ID]) == 0 {
				continue
			}
		}
		n++
		text := renderCarryTurn(n, tr, byTurn[tr.ID])
		out = append(out, carryTurn{index: tr.TurnIndex, id: tr.ID, text: text, tokens: estimateTokens(text)})
	}
	return out
}

func renderCarryTurn(n int, tr protocol.TurnRecord, blocks []protocol.ChatBlock) string {
	var sb strings.Builder
	header := fmt.Sprintf("### Turn %d", n)
	var meta []string
	if t := strings.TrimSpace(tr.StartedAt); t != "" {
		if ts, err := time.Parse(time.RFC3339Nano, t); err == nil {
			meta = append(meta, ts.UTC().Format("2006-01-02 15:04 UTC"))
		}
	}
	if tr.Harness != "" || tr.ModelKey != "" {
		meta = append(meta, strings.Trim(string(tr.Harness)+" · "+tr.ModelKey, " ·"))
	}
	if tr.PlanMode {
		meta = append(meta, "plan mode")
	}
	switch tr.Status {
	case protocol.TurnStatusFailed:
		meta = append(meta, "failed")
	case protocol.TurnStatusCancelled:
		meta = append(meta, "stopped by the user")
	}
	if len(meta) > 0 {
		header += " (" + strings.Join(meta, ", ") + ")"
	}
	sb.WriteString(header)
	sb.WriteString("\n\n")

	who := "User"
	if src := tr.Source; src != nil {
		who = describeSource(src)
	}
	sb.WriteString("**" + who + ":**\n")
	if msg := strings.TrimSpace(tr.UserMessage); msg != "" {
		if agentWrote(tr.Source) {
			msg = hiddentoken.Hide(msg)
		}
		sb.WriteString(truncateRunes(msg, carryoverUserRunes))
		sb.WriteString("\n")
	}
	if refs := attachmentRefs(tr.Attachments); refs != "" {
		sb.WriteString(refs)
	}

	wroteAssistant := false
	assistant := func() {
		if !wroteAssistant {
			sb.WriteString("\n**Assistant:**\n")
			wroteAssistant = true
		}
	}
	for _, b := range blocks {
		switch b.Kind {
		case protocol.BlockKindText:
			if t := strings.TrimSpace(b.Content); t != "" {
				assistant()
				sb.WriteString(truncateRunes(t, carryoverReplyRunes))
				sb.WriteString("\n")
			}
		case protocol.BlockKindToolCall:
			if line := renderToolCall(b); line != "" {
				assistant()
				sb.WriteString(line)
			}
		case protocol.BlockKindTask:
			if line := renderTask(b); line != "" {
				assistant()
				sb.WriteString(line)
			}
		case protocol.BlockKindPlan:
			md := strings.TrimSpace(b.Markdown)
			if md == "" {
				md = strings.TrimSpace(b.Overview)
			}
			if md != "" {
				assistant()
				status := strings.TrimSpace(b.Status)
				if status == "" {
					status = "proposed"
				}
				sb.WriteString("[plan, " + status + "]\n" + truncateRunes(md, carryoverPlanRunes) + "\n")
				if fb := strings.TrimSpace(b.Feedback); fb != "" {
					sb.WriteString("[user feedback on the plan] " + truncateRunes(fb, carryoverUserRunes) + "\n")
				}
			}
		case protocol.BlockKindQuestion:
			if line := renderQuestion(b); line != "" {
				assistant()
				sb.WriteString(line)
			}
		case protocol.BlockKindSteer:
			text := strings.TrimSpace(b.SteerText)
			if text == "" {
				text = strings.TrimSpace(b.Text)
			}
			if text != "" || len(b.Attachments) > 0 {
				label := "User (mid-turn)"
				if b.Source != nil {
					label = describeSource(b.Source) + " (mid-turn)"
				}
				sb.WriteString("\n**" + label + ":**\n")
				if text != "" {
					sb.WriteString(truncateRunes(text, carryoverUserRunes) + "\n")
				}
				sb.WriteString(attachmentRefs(b.Attachments))
				wroteAssistant = false
			}
		case protocol.BlockKindError:
			msg := strings.TrimSpace(b.Message)
			if msg == "" {
				msg = strings.TrimSpace(b.Code)
			}
			if msg != "" {
				assistant()
				sb.WriteString("[error] " + truncateRunes(msg, carryoverErrorRunes) + "\n")
			}
		}
	}
	if !wroteAssistant && tr.Status == protocol.TurnStatusFailed {
		if msg := strings.TrimSpace(tr.ErrorMessage); msg != "" {
			sb.WriteString("\n[turn failed] " + truncateRunes(msg, carryoverErrorRunes) + "\n")
		}
	}
	return strings.TrimRight(sb.String(), "\n") + "\n"
}

func describeSource(src *protocol.MessageSource) string {
	switch src.Kind {
	case protocol.MessageSourceThread:
		if c := strings.TrimSpace(src.ThreadCode); c != "" {
			return "Message from thread " + c
		}
		return "Message from another thread"
	case protocol.MessageSourceCrewUpdate:
		return "Crew update"
	case protocol.MessageSourceIssueComment:
		if c := strings.TrimSpace(src.IssueCode); c != "" {
			return "Comment on issue " + c
		}
		return "Issue comment"
	case protocol.MessageSourceConnector:
		if a := strings.TrimSpace(src.Author); a != "" {
			return "Message from " + a
		}
		return "Inbound message"
	case protocol.MessageSourceAutomation:
		if n := strings.TrimSpace(src.AutomationName); n != "" {
			return "Scheduled automation " + n
		}
		return "Scheduled automation"
	case protocol.MessageSourceTimer:
		return "Reminder the agent set"
	case protocol.MessageSourceRestart:
		return "Continued after a server restart"
	case protocol.MessageSourcePullRequest:
		return "News about pull request " + strings.TrimSpace(src.Title)
	case protocol.MessageSourceFlow:
		if c := strings.TrimSpace(src.Title); c != "" {
			return "Idle flow steps " + c
		}
		return "Idle flow steps"
	case protocol.MessageSourceOutcome:
		lead := "Outcome · "
		if src.AutomationID != "" || src.WakeupID != "" {
			lead = "Outcome check "
		}
		if m := strings.TrimSpace(src.Metric); m != "" {
			return lead + m
		}
		return strings.TrimSpace(strings.TrimSuffix(lead, " · "))
	}
	return "User"
}

// attachmentRefs lists a message's attachments by reference (name, path, kind); bytes are
// never carried. Images can be re-attached by the user if the agent needs to see them again.
func attachmentRefs(atts []protocol.TurnAttachment) string {
	var sb strings.Builder
	if shared := harness.SharedRefsText(atts); shared != "" {
		sb.WriteString(shared + "\n")
	}
	for _, a := range atts {
		kind := strings.ToLower(strings.TrimSpace(a.Kind))
		if harness.IsSharedRef(kind) {
			continue
		}
		if kind == "" {
			kind = "file"
		}
		label := strings.TrimSpace(a.Name)
		if p := strings.TrimSpace(a.Path); p != "" {
			if label == "" {
				label = p
			} else if label != p {
				label += " (" + p + ")"
			}
		}
		if r := strings.TrimSpace(a.Ref); r != "" && !strings.Contains(label, r) {
			if label == "" {
				label = r
			} else {
				label += " " + r
			}
		}
		if label == "" {
			label = strings.TrimSpace(a.MimeType)
		}
		if label == "" {
			continue
		}
		note := ""
		if kind == "image" {
			note = " — image not carried over; ask the user to attach it again if you need to see it"
		}
		sb.WriteString("[attached " + kind + ": " + label + note + "]\n")
	}
	return sb.String()
}

// renderToolCall is one compact line per tool call: what it did and a short result.
func renderToolCall(b protocol.ChatBlock) string {
	name := strings.TrimSpace(b.ToolName)
	if name == "" || name == protocol.CarryoverToolName || name == protocol.RuntimeCLIToolName {
		return ""
	}
	info := protocol.DescribeTool(name)
	switch info.Kind {
	case protocol.ToolKindToolSearch, protocol.ToolKindPlanExit, protocol.ToolKindQuestion, protocol.ToolKindCrewReply, protocol.ToolKindForOwner:
		// Plumbing, a call whose plan/question block is rendered on its own, or a crew reply
		// record (the captain's own `ton threads tell` call already says it).
		return ""
	}
	input := toolInputSummary(info.Kind, b.Input)
	status := strings.TrimSpace(b.Status)
	var sb strings.Builder
	sb.WriteString("- [tool " + name)
	if input != "" {
		sb.WriteString(": " + input)
	}
	sb.WriteString("]")
	switch status {
	case string(protocol.ToolCallError), "denied", string(protocol.ToolCallCancelled):
		sb.WriteString(" (" + status + ")")
	}
	result := strings.TrimSpace(b.Error)
	if result == "" {
		result = toolOutputText(b.Output)
	}
	if info.Kind == protocol.ToolKindRead && result != "" && b.Error == "" {
		// File contents can be re-read; their size is enough.
		result = fmt.Sprintf("(%d lines read)", strings.Count(result, "\n")+1)
	}
	if info.Kind == protocol.ToolKindTodo {
		result = ""
	}
	if result != "" {
		result = truncateRunes(result, carryoverToolOutputRunes)
		if strings.Contains(result, "\n") {
			sb.WriteString(" →\n" + indentLines(result, "    "))
		} else {
			sb.WriteString(" → " + result)
		}
	}
	sb.WriteString("\n")
	return sb.String()
}

func renderTask(b protocol.ChatBlock) string {
	t := b.Task
	if t == nil {
		return ""
	}
	title := strings.TrimSpace(t.Title)
	if title == "" {
		title = strings.TrimSpace(t.Command)
	}
	line := "- [" + string(t.Kind) + " " + truncateRunesHead(title, carryoverToolInputRunes) + "] (" + string(t.Status) + ")"
	result := strings.TrimSpace(t.Summary)
	if result == "" {
		result = strings.TrimSpace(t.Output)
	}
	if result == "" {
		result = strings.TrimSpace(t.Error)
	}
	if result != "" {
		result = truncateRunes(result, carryoverToolOutputRunes*2)
		line += " →\n" + indentLines(result, "    ")
	}
	return line + "\n"
}

func renderQuestion(b protocol.ChatBlock) string {
	if len(b.Questions) == 0 {
		return ""
	}
	var sb strings.Builder
	for _, q := range b.Questions {
		prompt := strings.TrimSpace(q.Prompt)
		if prompt == "" {
			continue
		}
		sb.WriteString("[asked the user] " + truncateRunesHead(prompt, 600))
		if ans, ok := b.Answers[q.ID]; ok {
			sb.WriteString(" → answer: " + truncateRunesHead(answerText(ans), 600))
		} else if b.Status == string(protocol.QuestionSkipped) {
			sb.WriteString(" → skipped")
		}
		sb.WriteString("\n")
	}
	return sb.String()
}

func answerText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		parts := make([]string, 0, len(x))
		for _, p := range x {
			parts = append(parts, fmt.Sprint(p))
		}
		return strings.Join(parts, ", ")
	case []string:
		return strings.Join(x, ", ")
	}
	return fmt.Sprint(v)
}

// toolInputSummary picks the meaningful argument of a tool call (command, path, pattern, URL…).
func toolInputSummary(kind protocol.ToolKind, input map[string]any) string {
	if len(input) == 0 {
		return ""
	}
	pick := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := input[k]; ok {
				if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
					return strings.TrimSpace(s)
				}
			}
		}
		return ""
	}
	var s string
	switch kind {
	case protocol.ToolKindShell:
		s = pick("command", "cmd", "script")
	case protocol.ToolKindRead, protocol.ToolKindEdit, protocol.ToolKindList, protocol.ToolKindImageView:
		s = pick("file_path", "path", "filePath", "notebook_path")
		if s == "" {
			if changes, ok := input["changes"].([]any); ok {
				var paths []string
				for _, ch := range changes {
					if m, ok := ch.(map[string]any); ok {
						if p, ok := m["path"].(string); ok {
							paths = append(paths, p)
						}
					}
				}
				s = strings.Join(paths, ", ")
			}
		}
	case protocol.ToolKindSearch:
		s = pick("pattern", "query", "glob")
		if p := pick("path"); p != "" && s != "" {
			s += " in " + p
		}
	case protocol.ToolKindWebFetch:
		s = pick("url")
	case protocol.ToolKindWebSearch:
		s = pick("query")
	case protocol.ToolKindSubagent:
		s = pick("description", "prompt")
	case protocol.ToolKindPeerMessage:
		s = pick("to", "recipient")
		if m := pick("message", "content"); m != "" {
			s = strings.TrimSpace(s + " " + m)
		}
	case protocol.ToolKindSkill:
		s = pick("skill", "name")
	}
	if s == "" {
		// Unknown tool: its arguments as compact JSON, without the streaming scratch field.
		clean := make(map[string]any, len(input))
		for k, v := range input {
			if strings.HasPrefix(k, "_") {
				continue
			}
			clean[k] = v
		}
		if len(clean) == 0 {
			return ""
		}
		raw, err := json.Marshal(clean)
		if err != nil {
			return ""
		}
		s = string(raw)
	}
	return truncateRunesHead(strings.Join(strings.Fields(s), " "), carryoverToolInputRunes)
}

// toolOutputText flattens a tool result (string, MCP/Claude content blocks, JSON) to text.
func toolOutputText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case []any:
		var parts []string
		for _, item := range x {
			if m, ok := item.(map[string]any); ok {
				if t, ok := m["text"].(string); ok {
					parts = append(parts, t)
					continue
				}
				if typ, _ := m["type"].(string); typ == "image" {
					parts = append(parts, "[image]")
					continue
				}
			}
			if s := toolOutputText(item); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.TrimSpace(strings.Join(parts, "\n"))
	case map[string]any:
		for _, k := range []string{"output", "stdout", "content", "text", "result", "aggregatedOutput", "formatted_output"} {
			if s := toolOutputText(x[k]); s != "" {
				if k == "stdout" {
					if se := toolOutputText(x["stderr"]); se != "" {
						s += "\n" + se
					}
				}
				return s
			}
		}
		raw, err := json.Marshal(x)
		if err != nil {
			return ""
		}
		return string(raw)
	default:
		raw, err := json.Marshal(x)
		if err != nil {
			return fmt.Sprint(x)
		}
		return strings.TrimSpace(string(raw))
	}
}

func indentLines(s, prefix string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = prefix + l
	}
	return strings.Join(lines, "\n") + "\n"
}

// carryPlan is what a carry-over will send, before any summarization.
type carryPlan struct {
	turns []carryTurn
	// keepFrom: turns[keepFrom:] go verbatim; turns[:keepFrom] need the summary.
	keepFrom int
	budget   int
	// totalTokens of every rendered turn.
	totalTokens int
}

// planCarry decides which turns fit verbatim under budget (newest first). When everything fits,
// keepFrom is 0. Otherwise the verbatim slice gets budget minus the summary's share, and at
// least the newest turn is always kept (truncated if it alone is too large).
func planCarry(turns []carryTurn, budget int) carryPlan {
	p := carryPlan{turns: turns, budget: budget}
	for _, t := range turns {
		p.totalTokens += t.tokens
	}
	if p.totalTokens <= budget {
		return p
	}
	verbatimBudget := budget - int(float64(budget)*carryoverSummaryShare)
	used := 0
	keep := len(turns)
	for i := len(turns) - 1; i >= 0; i-- {
		if used+turns[i].tokens > verbatimBudget && keep < len(turns) {
			break
		}
		used += turns[i].tokens
		keep = i
	}
	p.keepFrom = keep
	return p
}

// fitNewestTurn shrinks a single turn that alone exceeds the verbatim budget (a huge pasted
// log in the latest message): its text is cut in the middle at a rune boundary.
func fitNewestTurn(t carryTurn, tokens int) carryTurn {
	if t.tokens <= tokens || tokens <= 0 {
		return t
	}
	// Tokens to runes: estimateTokens counts CJK as 1 and ASCII as 1/4, so scale by the
	// turn's own ratio to stay language-neutral.
	runes := utf8.RuneCountInString(t.text)
	keep := int(float64(runes) * float64(tokens) / float64(t.tokens))
	if keep < 200 {
		keep = 200
	}
	t.text = truncateRunes(t.text, keep)
	t.tokens = estimateTokens(t.text)
	return t
}

// carryoverResult is the prepared prior-conversation section and what the status line says.
type carryoverResult struct {
	Section string
	// Mode is protocol.CarryoverMode*.
	Mode       string
	TurnCount  int
	Summarized int
	Omitted    int
	Tokens     int
	Reason     string
}

// carryoverReason says, in the user's terms, why the native session couldn't continue.
const (
	carryoverReasonNewSession = "new_session"
	carryoverReasonRuntime    = "runtime"
	carryoverReasonHarness    = "harness"
	carryoverReasonLost       = "session_lost"
	carryoverReasonSideChat   = "side_chat"
	carryoverReasonSideThread = "side_thread"
)

// assembleCarryover writes the section from the plan and an optional summary of turns[:keepFrom].
func assembleCarryover(p carryPlan, summary string, reason string) carryoverResult {
	res := carryoverResult{TurnCount: len(p.turns), Reason: reason}
	if len(p.turns) == 0 {
		return res
	}
	verbatim := p.turns[p.keepFrom:]
	if p.keepFrom > 0 && len(verbatim) == 1 {
		verbatimBudget := p.budget - int(float64(p.budget)*carryoverSummaryShare)
		verbatim = []carryTurn{fitNewestTurn(verbatim[0], verbatimBudget)}
	} else if p.keepFrom == 0 && len(verbatim) == 1 && verbatim[0].tokens > p.budget {
		verbatim = []carryTurn{fitNewestTurn(verbatim[0], p.budget)}
	}

	var sb strings.Builder
	sb.WriteString("## Prior conversation (carried over)\n\n")
	sb.WriteString("This thread continues an earlier conversation with the user that ran in another session")
	switch reason {
	case carryoverReasonRuntime:
		sb.WriteString(" on another machine")
	case carryoverReasonHarness:
		sb.WriteString(" with another agent or model")
	case carryoverReasonSideChat:
		sb.WriteString("; you are answering a side question about it")
	case carryoverReasonSideThread:
		sb.WriteString(" (the main thread); this side thread was opened beside it to ask about it or explore without derailing it")
	}
	sb.WriteString(". It is reproduced below, oldest first, so you can pick up where it left off. ")
	sb.WriteString("Tool results are abbreviated and attachments are listed by name: re-read files or re-run commands when you need the details, ")
	sb.WriteString("and trust the current state of the workspace over this record when they differ. ")
	sb.WriteString("Do not repeat work the record shows as done unless the user asks.\n\n")
	sb.WriteString("<prior_conversation>\n")
	summary = strings.TrimSpace(summary)
	switch {
	case p.keepFrom > 0 && summary != "":
		res.Mode = protocol.CarryoverModeCompacted
		res.Summarized = p.keepFrom
		sb.WriteString(fmt.Sprintf("<summary of turns 1–%d>\n", p.keepFrom))
		sb.WriteString(summary)
		sb.WriteString(fmt.Sprintf("\n</summary of turns 1–%d>\n\n", p.keepFrom))
	case p.keepFrom > 0:
		res.Mode = protocol.CarryoverModeTrimmed
		res.Omitted = p.keepFrom
		sb.WriteString(fmt.Sprintf("[The %d oldest turns are not included: they did not fit and could not be summarized.]\n\n", p.keepFrom))
	default:
		res.Mode = protocol.CarryoverModeTranscript
	}
	for i, t := range verbatim {
		if i > 0 {
			sb.WriteString("\n")
		}
		sb.WriteString(t.text)
	}
	sb.WriteString("</prior_conversation>\n")
	sb.WriteString("\nThe user's new message follows.")
	res.Section = sb.String()
	res.Tokens = estimateTokens(res.Section)
	return res
}

// ContextSummaryStore is an optional Store extension (implemented by *db.DB) that keeps the
// stored compaction summary of a thread's oldest turns.
type ContextSummaryStore interface {
	GetThreadContextSummary(ctx context.Context, threadID string) (*protocol.ThreadContextSummary, error)
	PutThreadContextSummary(ctx context.Context, s protocol.ThreadContextSummary) error
}

// ContextSummarizer writes a handoff summary of a conversation. The default runs a one-shot,
// tool-less call on the thread's own harness and model.
type ContextSummarizer func(ctx context.Context, thread protocol.Thread, prompt string) (string, error)

// SetContextSummarizer overrides how carry-over summaries are written (tests).
func (c *Coordinator) SetContextSummarizer(fn ContextSummarizer) {
	c.cfgMu.Lock()
	c.contextSummarizer = fn
	c.cfgMu.Unlock()
}

// buildCarryover prepares the prior-conversation section for a turn that starts a fresh native
// session. contextWindow is the routed model's window (0 = unknown). summarize may be nil (no
// summarization possible: the oldest turns are then left out, and the section says so).
func (c *Coordinator) buildCarryover(ctx context.Context, thread protocol.Thread, skipTurnID string, contextWindow int, reason string, summarize ContextSummarizer) carryoverResult {
	turns, err := c.store.ListTurns(ctx, thread.ID)
	if err != nil || len(turns) == 0 {
		return carryoverResult{}
	}
	blocks, _ := c.store.ListBlocks(ctx, thread.ID)
	rendered := renderCarryTurns(readTurns(turns, reason), blocks, skipTurnID)
	if len(rendered) == 0 {
		return carryoverResult{}
	}
	plan := planCarry(rendered, carryoverBudget(contextWindow))
	summary := ""
	if plan.keepFrom > 0 {
		summary, plan.keepFrom = c.carryoverSummary(ctx, thread, plan, summarize)
	}
	return assembleCarryover(plan, summary, reason)
}

// carryoverSummary returns a summary of plan.turns[:keepFrom] and the index of the first turn
// to send verbatim: the stored summary when it covers those turns (when it covers more, the
// verbatim part starts after it, so no turn is sent twice), else a new one (extending the
// stored summary when it covers a prefix). An empty summary means none could be made.
func (c *Coordinator) carryoverSummary(ctx context.Context, thread protocol.Thread, plan carryPlan, summarize ContextSummarizer) (string, int) {
	need := plan.turns[:plan.keepFrom]
	last := need[len(need)-1]
	store, _ := c.store.(ContextSummaryStore)

	var prev *protocol.ThreadContextSummary
	if store != nil {
		if s, err := store.GetThreadContextSummary(ctx, thread.ID); err == nil && s != nil && strings.TrimSpace(s.Summary) != "" {
			prev = s
		}
	}
	// The stored summary is usable when the turn it ends on is still in the thread at the
	// same position (no rewind or edit removed it).
	coveredUpTo := -1
	if prev != nil {
		for i, t := range plan.turns {
			if t.id == prev.ThroughTurnID {
				coveredUpTo = i
				break
			}
		}
	}
	if coveredUpTo >= plan.keepFrom-1 && coveredUpTo < len(plan.turns)-1 {
		// It covers at least what must be summarized (a later carry-over with more room
		// may get a summary that reaches further): verbatim starts right after it. The
		// newest turn always stays verbatim.
		return hiddentoken.Hide(prev.Summary), coveredUpTo + 1
	}
	if summarize == nil {
		return "", plan.keepFrom
	}

	prior := ""
	start := 0
	if coveredUpTo >= 0 {
		prior = prev.Summary
		start = coveredUpTo + 1
	}
	summary := prior
	for start < plan.keepFrom {
		var chunk strings.Builder
		end, runes := start, 0
		for end < plan.keepFrom {
			n := utf8.RuneCountInString(plan.turns[end].text)
			if chunk.Len() > 0 && runes+n > carryoverSummaryInputRunes {
				break
			}
			chunk.WriteString(plan.turns[end].text)
			chunk.WriteString("\n")
			runes += n + 1
			end++
		}
		sctx, cancel := context.WithTimeout(ctx, carryoverSummaryTimeout)
		out, err := summarize(sctx, thread, summaryPrompt(summary, chunk.String(), start+1, end))
		cancel()
		out = hiddentoken.Hide(strings.TrimSpace(out))
		if err != nil || out == "" || LooksLikeJSONOutput(out) {
			log.Printf("carryover: summary for thread %s failed: %s", thread.ID, errkind.Of(err))
			return "", plan.keepFrom
		}
		summary = out
		start = end
	}
	if store != nil && summary != "" {
		srcTokens := 0
		for _, t := range need {
			srcTokens += t.tokens
		}
		if err := store.PutThreadContextSummary(ctx, protocol.ThreadContextSummary{
			ThreadID:         thread.ID,
			ThroughTurnIndex: last.index,
			ThroughTurnID:    last.id,
			Summary:          summary,
			Model:            thread.ModelKey,
			SourceTokens:     srcTokens,
		}); err != nil {
			log.Printf("carryover: store summary for thread %s: %s", thread.ID, errkind.Of(err))
		}
	}
	return summary, plan.keepFrom
}

// summaryPrompt asks for a handoff summary of turns from..to, folding in an earlier summary.
func summaryPrompt(prior, transcript string, from, to int) string {
	var sb strings.Builder
	sb.WriteString("You are writing a handoff summary of the earlier part of a conversation between a user and a coding agent, ")
	sb.WriteString("so that another agent can continue the work without the full transcript. ")
	sb.WriteString("Write in the same language the user writes in. Be specific and complete; prefer facts over narrative. Cover:\n")
	sb.WriteString("- the user's goals, requests and preferences, and any constraints or decisions they stated (quote exact wording when it matters);\n")
	sb.WriteString("- what was done: files created or changed (paths), commands run and their outcomes, PRs/branches/issues, deployments;\n")
	sb.WriteString("- important findings, errors and how they were resolved;\n")
	sb.WriteString("- what is still open or was promised next.\n")
	sb.WriteString("Do not invent anything. Do not address the user. Output only the summary as Markdown, at most about 1500 words.\n\n")
	if strings.TrimSpace(prior) != "" {
		sb.WriteString("<summary_so_far>\n" + strings.TrimSpace(prior) + "\n</summary_so_far>\n\n")
		sb.WriteString("Extend the summary above with the following turns, and return one combined summary.\n\n")
	}
	sb.WriteString("<transcript turns=\"" + strconv.Itoa(from) + "-" + strconv.Itoa(to) + "\">\n")
	sb.WriteString(transcript)
	sb.WriteString("</transcript>\n")
	return sb.String()
}

// carryoverStatusInput is the tool_call input of the carry-over status line.
func carryoverStatusInput(r carryoverResult, model string) map[string]any {
	in := map[string]any{
		"mode":   r.Mode,
		"turns":  r.TurnCount,
		"tokens": r.Tokens,
		"reason": r.Reason,
	}
	if r.Summarized > 0 {
		in["summarized"] = r.Summarized
	}
	if r.Omitted > 0 {
		in["omitted"] = r.Omitted
	}
	if model != "" {
		in["model"] = model
	}
	return in
}

// emitCarryoverStatus records the quiet "Carried over N earlier turns" line on the turn.
func emitCarryoverStatus(ctx context.Context, norm *Normalizer, turnID string, input map[string]any) {
	if norm == nil {
		return
	}
	callID := "carryover-" + turnID
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, _ = norm.Emit(ctx, protocol.StreamEvent{
		Type: "tool_call_started", TurnID: turnID, CallID: callID,
		ToolName: protocol.CarryoverToolName, Input: input, StartedAt: now,
	})
	_, _ = norm.Emit(ctx, protocol.StreamEvent{
		Type: "tool_call_completed", TurnID: turnID, CallID: callID,
		ToolName: protocol.CarryoverToolName, Status: string(protocol.ToolCallCompleted), CompletedAt: now,
	})
}

// EmitActionCard adds a decision card (protocol.ActionCardToolName) to the thread's live turn,
// so it renders inline in the transcript. False when the thread has no live turn here (the card
// then shows through the pending request in the panel and the next wake turn).
func (c *Coordinator) EmitActionCard(ctx context.Context, threadID string, input map[string]any) bool {
	norm, turnID := c.activeTurnNormalizer(threadID)
	if norm == nil {
		return false
	}
	reqID, _ := input["requestId"].(string)
	callID := "action-card-" + reqID
	if reqID == "" {
		callID = "action-card-" + uuid.NewString()
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := norm.Emit(ctx, protocol.StreamEvent{
		Type: "tool_call_started", TurnID: turnID, CallID: callID,
		ToolName: protocol.ActionCardToolName, Input: input, StartedAt: now,
	}); err != nil {
		return false
	}
	_, _ = norm.Emit(ctx, protocol.StreamEvent{
		Type: "tool_call_completed", TurnID: turnID, CallID: callID,
		ToolName: protocol.ActionCardToolName, Status: string(protocol.ToolCallCompleted), CompletedAt: now,
	})
	return true
}

// carryoverReasonFor says why thread has no native session to resume. prevHarness is the
// harness of the thread's last finished turn (empty when unknown).
func carryoverReasonFor(thread protocol.Thread, prev *protocol.TurnRecord) string {
	if prev == nil {
		return carryoverReasonNewSession
	}
	if prev.Harness != "" && thread.Harness != "" && prev.Harness != thread.Harness {
		return carryoverReasonHarness
	}
	return carryoverReasonRuntime
}

// SessionOriginStore is an optional Store extension (implemented by *db.DB) that remembers
// where each thread's native session file lives, so a runtime switch can move it.
type SessionOriginStore interface {
	GetThreadSessionOrigin(ctx context.Context, threadID string) (*protocol.SessionOrigin, error)
	PutThreadSessionOrigin(ctx context.Context, threadID string, o protocol.SessionOrigin) error
}

// harnessConfigDir is the config dir a harness process runs with (from its env).
func harnessConfigDir(h protocol.HarnessID, env map[string]string) string {
	switch h {
	case protocol.HarnessCodex:
		return strings.TrimSpace(env["CODEX_HOME"])
	case protocol.HarnessClaudeCode:
		return strings.TrimSpace(env["CLAUDE_CONFIG_DIR"])
	}
	return ""
}

// recordSessionOrigin remembers where the turn's native session lives.
func (c *Coordinator) recordSessionOrigin(ctx context.Context, thread protocol.Thread, req harness.TurnRequest, sessionID, turnID string) {
	st, ok := c.store.(SessionOriginStore)
	if !ok || strings.TrimSpace(sessionID) == "" || strings.TrimSpace(thread.TargetID) == "" {
		return
	}
	if err := st.PutThreadSessionOrigin(ctx, thread.ID, protocol.SessionOrigin{
		Harness:    thread.Harness,
		SessionID:  strings.TrimSpace(sessionID),
		TargetID:   thread.TargetID,
		Cwd:        req.Cwd,
		ConfigDir:  harnessConfigDir(thread.Harness, req.ExtraEnv),
		LastTurnID: turnID,
	}); err != nil {
		log.Printf("carryover: record session origin for thread %s: %s", thread.ID, errkind.Of(err))
	}
}

// carryState is what prepareCarryover decided for a turn.
type carryState struct {
	// prefix goes before the user's message (the prior-conversation section), or "".
	prefix string
	// fallback renders the section lazily for a harness whose resume fails silently.
	fallback func() string
	// carried: the prompt already holds the prior conversation (prefix non-empty).
	carried bool
}

// prepareCarryover decides how the conversation continues for a turn about to start:
//
//  1. the thread has a native session: resume it (fallback renders the transcript only if the
//     harness finds the session gone);
//  2. it has none, but its last session ran on another machine with the same harness, and no
//     turn ran since: move that session file here and resume it natively;
//  3. otherwise carry the transcript into the new session.
//
// It may set thread.HarnessSessionID / req.ProviderSessionID (case 2).
func (c *Coordinator) prepareCarryover(ctx context.Context, thread *protocol.Thread, execTarget target.ExecutionTarget, req *harness.TurnRequest, turnRecord protocol.TurnRecord, m *managedTurn, norm *Normalizer) carryState {
	if thread == nil || thread.MessageCount <= 1 && !c.hasEarlierTurns(ctx, thread.ID, turnRecord.ID) {
		return carryState{}
	}
	window := req.RouteMeta.ContextWindow
	if strings.TrimSpace(thread.HarnessSessionID) != "" {
		th := *thread
		turnID := turnRecord.ID
		return carryState{fallback: func() string {
			return c.carryoverPrefix(m.onBehalfOf(context.Background(), turnRecord), th, turnID, window, carryoverReasonLost, norm)
		}}
	}
	if sid := c.moveSessionHere(ctx, *thread, execTarget, *req, turnRecord.ID, turnRecord.UserID, norm); sid != "" {
		thread.HarnessSessionID = sid
		req.ProviderSessionID = sid
		th := *thread
		turnID := turnRecord.ID
		return carryState{fallback: func() string {
			return c.carryoverPrefix(m.onBehalfOf(context.Background(), turnRecord), th, turnID, window, carryoverReasonLost, norm)
		}}
	}
	prev := c.lastFinishedTurn(ctx, thread.ID, turnRecord.ID)
	prefix := c.carryoverPrefix(m.onBehalfOf(ctx, turnRecord), *thread, turnRecord.ID, window, carryoverReasonFor(*thread, prev), norm)
	return carryState{prefix: prefix, carried: prefix != ""}
}

// carryoverPrefix builds the prior-conversation section (summarizing with the thread's own
// harness and model when needed), records the quiet status line, and returns the section
// followed by a blank line, or "" when there is nothing to carry.
func (c *Coordinator) carryoverPrefix(ctx context.Context, thread protocol.Thread, turnID string, window int, reason string, norm *Normalizer) string {
	res := c.buildCarryover(ctx, thread, turnID, window, reason, c.summarizerFor(thread))
	if strings.TrimSpace(res.Section) == "" {
		return ""
	}
	emitCarryoverStatus(ctx, norm, turnID, carryoverStatusInput(res, thread.ModelKey))
	return res.Section + "\n\n"
}

func (c *Coordinator) hasEarlierTurns(ctx context.Context, threadID, turnID string) bool {
	return c.lastFinishedTurn(ctx, threadID, turnID) != nil
}

// lastFinishedTurn is the thread's newest turn other than turnID, or nil.
func (c *Coordinator) lastFinishedTurn(ctx context.Context, threadID, turnID string) *protocol.TurnRecord {
	if s, ok := c.store.(longThreadStore); ok {
		last, _ := s.LastTurnBefore(ctx, threadID, turnID)
		return last
	}
	turns, err := c.store.ListTurns(ctx, threadID)
	if err != nil {
		return nil
	}
	var last *protocol.TurnRecord
	for i := range turns {
		if turns[i].ID == turnID {
			continue
		}
		if last == nil || turns[i].TurnIndex > last.TurnIndex {
			last = &turns[i]
		}
	}
	return last
}

// summarizerFor returns the summarizer for thread: the injected one, or a one-shot call on the
// thread's own harness and model, on its own machine.
func (c *Coordinator) summarizerFor(thread protocol.Thread) ContextSummarizer {
	c.cfgMu.RLock()
	fn := c.contextSummarizer
	c.cfgMu.RUnlock()
	if fn != nil {
		return fn
	}
	return c.completeOutOfTurn
}

// moveSessionHere moves the thread's last native session file from the machine it ran on to
// execTarget, when that is safe: same harness, a harness that keeps one file per session, the
// session holds the thread's newest turn, and both machines are reachable. It returns the
// session id to resume, or "" (the caller carries the transcript instead).
func (c *Coordinator) moveSessionHere(ctx context.Context, thread protocol.Thread, execTarget target.ExecutionTarget, req harness.TurnRequest, turnID, sender string, norm *Normalizer) string {
	st, ok := c.store.(SessionOriginStore)
	if !ok || execTarget == nil || !harness.SessionMoveSupported(thread.Harness) {
		return ""
	}
	origin, err := st.GetThreadSessionOrigin(ctx, thread.ID)
	if err != nil || origin == nil || origin.Harness != thread.Harness || strings.TrimSpace(origin.SessionID) == "" {
		return ""
	}
	if origin.TargetID == thread.TargetID {
		// Same machine: the session id was cleared on purpose (edit of the first turn,
		// harness switch back and forth). Nothing to move.
		return ""
	}
	if last := c.lastFinishedTurn(ctx, thread.ID, turnID); last == nil || last.ID != origin.LastTurnID {
		// Turns ran elsewhere since (another harness, a carried-over session): the file is
		// behind the thread. The transcript is the faithful record.
		return ""
	}
	srcCfg, err := c.store.GetTarget(ctx, origin.TargetID)
	if err != nil || (srcCfg.WorkspaceID != "" && thread.WorkspaceID != "" && srcCfg.WorkspaceID != thread.WorkspaceID) {
		return ""
	}
	// The old machine must be one the turn's sender may use (someone else's personal device
	// is never read, TON-120); the node check below enforces workspace tenancy.
	if check := c.senderDeviceCheckFn(); check != nil {
		onOld := thread
		onOld.TargetID = origin.TargetID
		if !check(ctx, onOld, sender) {
			return ""
		}
	}
	rt, err := c.resolveThreadNode(ctx, thread, srcCfg.NodeID)
	if err != nil {
		return ""
	}
	src, err := rt.Target(srcCfg)
	if err != nil || src == nil {
		return ""
	}
	mctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	file, err := harness.ReadSessionFile(mctx, src, thread.Harness, origin.SessionID, origin.ConfigDir)
	if err != nil {
		log.Printf("carryover: thread %s: read session %s on %s: %s", thread.ID, origin.SessionID, origin.TargetID, errkind.Of(err))
		return ""
	}
	if err := harness.WriteSessionFile(mctx, execTarget, file, req.Cwd, harnessConfigDir(thread.Harness, req.ExtraEnv)); err != nil {
		log.Printf("carryover: thread %s: write session %s on %s: %s", thread.ID, origin.SessionID, thread.TargetID, errkind.Of(err))
		return ""
	}
	_ = c.store.UpdateThreadSessionID(ctx, thread.ID, origin.SessionID, true)
	in := map[string]any{"mode": protocol.CarryoverModeSessionMoved, "reason": carryoverReasonRuntime}
	if name := strings.TrimSpace(srcCfg.Name); name != "" {
		in["from"] = name
	}
	emitCarryoverStatus(ctx, norm, turnID, in)
	return origin.SessionID
}
