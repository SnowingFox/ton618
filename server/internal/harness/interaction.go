package harness

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	maxPlanOverviewChars    = 280
	maxApprovalSummaryChars = 200
)

var (
	mdImageRe       = regexp.MustCompile(`!\[([^\]]*)\]\([^)]+\)`)
	mdLinkRe        = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	mdInlineCodeRe  = regexp.MustCompile("`([^`]+)`")
	mdBoldStarRe    = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	mdBoldUnderRe   = regexp.MustCompile(`__([^_]+)__`)
	mdItalicStarRe  = regexp.MustCompile(`\*([^*\n]+)\*`)
	mdListMarkerRe  = regexp.MustCompile(`^(?:[-*+]\s+|\d+[.)]\s+)`)
	mdTaskMarkerRe  = regexp.MustCompile(`^\[[ xX]\]\s+`)
	htmlCommentRe   = regexp.MustCompile(`<!--[\s\S]*?-->`)
	multiSpaceRe    = regexp.MustCompile(`\s+`)
	sentenceSplitRe = regexp.MustCompile(`([.!?]["')\]]*)\s+`)
)

// NormalizePermissionMode canonicalizes a permission mode string across all harnesses.
// Empty defaults to "bypassPermissions" ("Skip permissions").
// Supported modes: "bypassPermissions", "auto", "acceptEdits", "default" (plus "plan").
func NormalizePermissionMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "bypasspermissions", "bypass_permissions", "bypass-permissions", "bypass", "never", "skip", "skip_permissions", "skip-permissions":
		return "bypassPermissions"
	case "auto", "full-auto", "full_auto":
		return "auto"
	case "acceptedits", "accept_edits", "accept-edits":
		return "acceptEdits"
	case "default", "ask", "manual", "on-request":
		return "default"
	case "plan":
		return "plan"
	default:
		return "bypassPermissions"
	}
}

// IsAutoApprovePermissionMode reports whether mode auto-approves tool execution without prompting.
func IsAutoApprovePermissionMode(mode string) bool {
	norm := NormalizePermissionMode(mode)
	return norm == "auto" || norm == "bypassPermissions"
}

// IsAcceptEditsPermissionMode reports whether mode auto-approves file edits while prompting for shell commands.
func IsAcceptEditsPermissionMode(mode string) bool {
	return NormalizePermissionMode(mode) == "acceptEdits"
}

// ExtractPlanOverview extracts a concise 2-3 sentence overview (<= 280 chars) from plan markdown.
// It strips YAML frontmatter, skips leading headings, collapses inline markdown, and falls back
// to the first few list items if the plan has no standalone prose paragraph.
func ExtractPlanOverview(markdown string) string {
	text := strings.ReplaceAll(markdown, "\r\n", "\n")
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}

	// Strip leading YAML frontmatter (`---\n...\n---` or `...`).
	text = stripYAMLFrontmatter(text)
	// Strip HTML comments.
	text = htmlCommentRe.ReplaceAllString(text, "")
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}

	lines := strings.Split(text, "\n")
	var paragraphLines []string
	var listItems []string
	inCodeFence := false

	for _, rawLine := range lines {
		trimmed := strings.TrimSpace(rawLine)

		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			if len(paragraphLines) > 0 {
				break
			}
			inCodeFence = !inCodeFence
			continue
		}
		if inCodeFence {
			continue
		}

		if trimmed == "" {
			if len(paragraphLines) > 0 {
				break
			}
			continue
		}

		// Skip headings and horizontal rules before the first prose paragraph.
		if strings.HasPrefix(trimmed, "#") {
			if len(paragraphLines) > 0 {
				break
			}
			continue
		}
		if isHorizontalRule(trimmed) {
			if len(paragraphLines) > 0 {
				break
			}
			continue
		}
		// Skip markdown tables.
		if strings.HasPrefix(trimmed, "|") && strings.HasSuffix(trimmed, "|") {
			if len(paragraphLines) > 0 {
				break
			}
			continue
		}

		// Strip blockquote prefix `> `.
		if strings.HasPrefix(trimmed, ">") {
			trimmed = strings.TrimSpace(strings.TrimLeft(trimmed, ">"))
			if trimmed == "" {
				continue
			}
		}

		// Track list items as fallback if no prose paragraph precedes them.
		if mdListMarkerRe.MatchString(trimmed) {
			if len(paragraphLines) > 0 {
				break
			}
			if len(listItems) < 3 {
				item := mdListMarkerRe.ReplaceAllString(trimmed, "")
				item = mdTaskMarkerRe.ReplaceAllString(item, "")
				item = cleanInlineMarkdown(item)
				if item != "" {
					listItems = append(listItems, item)
				}
			}
			continue
		}

		// Stop collecting fallback list items once a real prose line starts.
		paragraphLines = append(paragraphLines, trimmed)
	}

	var candidate string
	if len(paragraphLines) > 0 {
		candidate = cleanInlineMarkdown(strings.Join(paragraphLines, " "))
	} else if len(listItems) > 0 {
		candidate = strings.Join(listItems, "; ")
	}
	candidate = strings.TrimSpace(candidate)
	if candidate == "" {
		return ""
	}

	return trimOverviewSummary(candidate, maxPlanOverviewChars)
}

func stripYAMLFrontmatter(s string) string {
	if !strings.HasPrefix(s, "---\n") && s != "---" {
		return s
	}
	rest := strings.TrimPrefix(s, "---\n")
	lines := strings.Split(rest, "\n")
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if t == "---" || t == "..." {
			return strings.TrimSpace(strings.Join(lines[i+1:], "\n"))
		}
	}
	return s
}

func isHorizontalRule(line string) bool {
	if len(line) < 3 {
		return false
	}
	compact := strings.ReplaceAll(line, " ", "")
	if len(compact) < 3 {
		return false
	}
	first := compact[0]
	if first != '-' && first != '*' && first != '_' {
		return false
	}
	for i := 1; i < len(compact); i++ {
		if compact[i] != first {
			return false
		}
	}
	return true
}

func cleanInlineMarkdown(s string) string {
	s = mdImageRe.ReplaceAllString(s, "$1")
	s = mdLinkRe.ReplaceAllString(s, "$1")
	s = mdInlineCodeRe.ReplaceAllString(s, "$1")
	s = mdBoldStarRe.ReplaceAllString(s, "$1")
	s = mdBoldUnderRe.ReplaceAllString(s, "$1")
	s = mdItalicStarRe.ReplaceAllString(s, "$1")
	s = multiSpaceRe.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

func trimOverviewSummary(s string, maxChars int) string {
	if maxChars <= 0 {
		maxChars = maxPlanOverviewChars
	}
	// Limit to at most 3 sentences for crisp tray readability.
	matches := sentenceSplitRe.FindAllStringIndex(s, -1)
	if len(matches) >= 3 {
		// End right after the 3rd sentence punctuation.
		endIdx := matches[2][0] + len(sentenceSplitRe.FindStringSubmatch(s[matches[2][0]:matches[2][1]])[1])
		if endIdx > 0 && endIdx <= len(s) {
			s = strings.TrimSpace(s[:endIdx])
		}
	}
	if utf8.RuneCountInString(s) <= maxChars {
		return s
	}

	// If 2 sentences fit within maxChars, prefer a clean sentence boundary over mid-sentence ellipsis.
	if len(matches) >= 2 {
		sub := sentenceSplitRe.FindStringSubmatch(s[matches[1][0]:matches[1][1]])
		if len(sub) >= 2 {
			endIdx := matches[1][0] + len(sub[1])
			if endIdx > 0 && utf8.RuneCountInString(strings.TrimSpace(s[:endIdx])) <= maxChars {
				return strings.TrimSpace(s[:endIdx])
			}
		}
	}
	if len(matches) >= 1 {
		sub := sentenceSplitRe.FindStringSubmatch(s[matches[0][0]:matches[0][1]])
		if len(sub) >= 2 {
			endIdx := matches[0][0] + len(sub[1])
			candidate := strings.TrimSpace(s[:endIdx])
			if endIdx > 0 && utf8.RuneCountInString(candidate) <= maxChars && utf8.RuneCountInString(candidate) >= maxChars/3 {
				return candidate
			}
		}
	}

	return truncateRunesWordBoundary(s, maxChars)
}

func truncateRunesWordBoundary(s string, maxChars int) string {
	runes := []rune(s)
	if len(runes) <= maxChars {
		return s
	}
	if maxChars <= 3 {
		return string(runes[:maxChars])
	}
	cut := maxChars - 3
	// Back up to last whitespace within the trailing 25% window to avoid slicing words in half.
	minCut := cut - cut/4
	best := cut
	for i := cut; i >= minCut && i > 0; i-- {
		if runes[i] == ' ' || runes[i] == '\t' {
			best = i
			break
		}
	}
	return strings.TrimRight(string(runes[:best]), " ,;:-") + "..."
}

// NormalizeQuestionItems parses interactive question lists from Claude AskUserQuestion,
// Codex item/tool/requestUserInput, and OpenCode ACP elicitation/create (plus legacy
// session/request_user_input / question.asked) into canonical protocol.QuestionItem slices.
func NormalizeQuestionItems(raw any) []protocol.QuestionItem {
	if raw == nil {
		return nil
	}

	// Unwrap outer object when callers pass the entire params/input map.
	if m, ok := raw.(map[string]any); ok {
		if _, hasSchema := m["requestedSchema"]; hasSchema {
			if rawBytes, err := json.Marshal(m); err == nil {
				if _, items, ok := ParseACPElicitationForm(rawBytes); ok {
					return items
				}
			}
		}
		if nested, exists := m["questions"]; exists {
			raw = nested
		} else if nested, exists := m["items"]; exists {
			raw = nested
		} else if _, hasQ := m["question"]; hasQ {
			raw = []any{m}
		} else if _, hasP := m["prompt"]; hasP {
			raw = []any{m}
		}
	}

	var rawBytes []byte
	switch v := raw.(type) {
	case json.RawMessage:
		rawBytes = v
	case []byte:
		rawBytes = v
	default:
		var err error
		rawBytes, err = json.Marshal(v)
		if err != nil {
			return nil
		}
	}

	// If rawBytes is an object with a "requestedSchema" (OpenCode ACP elicitation/create)
	// or a "questions" / "items" array, unwrap it.
	trimmedBytes := strings.TrimSpace(string(rawBytes))
	if strings.HasPrefix(trimmedBytes, "{") {
		var wrapper map[string]json.RawMessage
		if json.Unmarshal(rawBytes, &wrapper) == nil {
			if _, hasSchema := wrapper["requestedSchema"]; hasSchema {
				if _, items, ok := ParseACPElicitationForm(rawBytes); ok {
					return items
				}
			}
			if qRaw, ok := wrapper["questions"]; ok {
				rawBytes = qRaw
			} else if qRaw, ok := wrapper["items"]; ok {
				rawBytes = qRaw
			} else {
				rawBytes = []byte("[" + trimmedBytes + "]")
			}
		}
	}

	var parsed []struct {
		ID             string            `json:"id"`
		Key            string            `json:"key"`
		Name           string            `json:"name"`
		Header         string            `json:"header"`
		Title          string            `json:"title"`
		Label          string            `json:"label"`
		Question       string            `json:"question"`
		Prompt         string            `json:"prompt"`
		Text           string            `json:"text"`
		Message        string            `json:"message"`
		Preview        string            `json:"preview"`
		MultiSelect    bool              `json:"multiSelect"`
		MultiSelectSnk bool              `json:"multi_select"`
		Multiple       bool              `json:"multiple"`
		AllowOther     *bool             `json:"allowOther"`
		AllowOtherSnk  *bool             `json:"allow_other"`
		IsOther        *bool             `json:"isOther"`
		IsOtherSnk     *bool             `json:"is_other"`
		Custom         *bool             `json:"custom"`
		IsSecret       bool              `json:"isSecret"`
		IsSecretSnk    bool              `json:"is_secret"`
		Secret         bool              `json:"secret"`
		Options        []json.RawMessage `json:"options"`
		Choices        []json.RawMessage `json:"choices"`
	}
	if err := json.Unmarshal(rawBytes, &parsed); err != nil {
		return nil
	}

	items := make([]protocol.QuestionItem, 0, len(parsed))
	seenIDs := make(map[string]int, len(parsed))
	for i, q := range parsed {
		header := firstNonEmpty(q.Header, q.Title, q.Label)
		baseID := firstNonEmpty(q.ID, q.Key, q.Name, header, fmt.Sprintf("q%d", i+1))
		id := dedupeQuestionID(baseID, seenIDs)
		prompt := firstNonEmpty(q.Question, q.Prompt, q.Text, q.Message, header)
		multiSelect := q.MultiSelect || q.MultiSelectSnk || q.Multiple
		secret := q.IsSecret || q.IsSecretSnk || q.Secret

		allowOther := true
		for _, flag := range []*bool{q.AllowOther, q.AllowOtherSnk, q.IsOther, q.IsOtherSnk, q.Custom} {
			if flag != nil {
				allowOther = *flag
				break
			}
		}

		rawOpts := q.Options
		if len(rawOpts) == 0 {
			rawOpts = q.Choices
		}
		opts := make([]protocol.QuestionOption, 0, len(rawOpts))
		for _, ro := range rawOpts {
			var strOpt string
			if json.Unmarshal(ro, &strOpt) == nil {
				strOpt = strings.TrimSpace(strOpt)
				if strOpt != "" {
					opts = append(opts, protocol.QuestionOption{Label: strOpt})
				}
				continue
			}
			var objOpt struct {
				Label       string `json:"label"`
				Name        string `json:"name"`
				Value       string `json:"value"`
				Text        string `json:"text"`
				Description string `json:"description"`
				Detail      string `json:"detail"`
				Preview     string `json:"preview"`
			}
			if json.Unmarshal(ro, &objOpt) == nil {
				lbl := firstNonEmpty(objOpt.Label, objOpt.Name, objOpt.Text, objOpt.Value)
				if lbl != "" {
					opts = append(opts, protocol.QuestionOption{
						Label:       lbl,
						Description: firstNonEmpty(objOpt.Description, objOpt.Detail),
						Preview:     strings.TrimSpace(objOpt.Preview),
					})
				}
			}
		}

		// Free-text questions (no preset options, e.g. Codex options: null or secret input)
		// must always permit text entry.
		if len(opts) == 0 {
			allowOther = true
		}

		items = append(items, protocol.QuestionItem{
			ID:          id,
			Header:      header,
			Prompt:      prompt,
			MultiSelect: multiSelect,
			AllowOther:  allowOther,
			Secret:      secret,
			Preview:     strings.TrimSpace(q.Preview),
			Options:     opts,
		})
	}
	return items
}

func dedupeQuestionID(base string, seen map[string]int) string {
	seen[base]++
	if seen[base] == 1 {
		return base
	}
	for n := seen[base]; ; n++ {
		cand := fmt.Sprintf("%s_%d", base, n)
		if seen[cand] == 0 {
			seen[cand] = 1
			return cand
		}
	}
}

// cleanAnswerValues drops empty/whitespace-only entries while preserving non-empty user text verbatim.
func cleanAnswerValues(vals []string) []string {
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			out = append(out, v)
		}
	}
	return out
}

// BuildClaudeAskUserUpdatedInput maps canonical QuestionItem answers back to the exact
// `updatedInput` object expected by Claude Code's `AskUserQuestion` `can_use_tool` allow response.
// Claude CLI 2.1.x looks up `updatedInput.answers[question.question]`, joining multi-select answers with ", ".
func BuildClaudeAskUserUpdatedInput(origInput map[string]any, items []protocol.QuestionItem, answers map[string][]string) map[string]any {
	updated := make(map[string]any, len(origInput)+1)
	for k, v := range origInput {
		updated[k] = v
	}

	flatAnswers := make(map[string]string, len(answers)+len(items))
	matchedKeys := make(map[string]bool, len(items))
	for _, item := range items {
		var vals []string
		if v, ok := answers[item.ID]; ok {
			vals = cleanAnswerValues(v)
			matchedKeys[item.ID] = true
		} else if item.Prompt != "" {
			if v, ok := answers[item.Prompt]; ok {
				vals = cleanAnswerValues(v)
				matchedKeys[item.Prompt] = true
			}
		}
		if len(vals) == 0 {
			continue
		}
		joined := strings.Join(vals, ", ")
		if item.Prompt != "" {
			flatAnswers[item.Prompt] = joined
		}
		if item.ID != "" {
			flatAnswers[item.ID] = joined
		}
	}
	for k, rawVals := range answers {
		if matchedKeys[k] {
			continue
		}
		vals := cleanAnswerValues(rawVals)
		if len(vals) == 0 {
			continue
		}
		flatAnswers[k] = strings.Join(vals, ", ")
	}

	updated["answers"] = flatAnswers
	return updated
}

// BuildCodexUserInputResponse maps canonical QuestionItem answers back to Codex app-server's
// `ToolRequestUserInputResponse` shape: `{"answers": {"<id>": {"answers": ["..."]}}}`.
// On skip, Codex expects `{"answers": {}}`.
func BuildCodexUserInputResponse(items []protocol.QuestionItem, answers map[string][]string, skipped bool) map[string]any {
	respAnswers := make(map[string]any)
	if skipped || len(answers) == 0 {
		return map[string]any{"answers": respAnswers}
	}

	matched := make(map[string]bool, len(items))
	for _, item := range items {
		var vals []string
		if v, ok := answers[item.ID]; ok {
			vals = cleanAnswerValues(v)
			matched[item.ID] = true
		} else if item.Prompt != "" {
			if v, ok := answers[item.Prompt]; ok {
				vals = cleanAnswerValues(v)
				matched[item.Prompt] = true
			}
		}
		if len(vals) > 0 {
			respAnswers[item.ID] = map[string]any{"answers": vals}
		}
	}
	for k, rawVals := range answers {
		if matched[k] {
			continue
		}
		if vals := cleanAnswerValues(rawVals); len(vals) > 0 {
			respAnswers[k] = map[string]any{"answers": vals}
		}
	}

	return map[string]any{"answers": respAnswers}
}

// ACPElicitationField describes one logical field in an OpenCode ACP `elicitation/create` form.
type ACPElicitationField struct {
	ID           string            // QuestionItem.ID (matches primary schema property key)
	Key          string            // Primary JSON Schema property key (e.g. "q0")
	CustomKey    string            // Paired custom free-text key (e.g. "q0_custom"), if present
	Kind         string            // "single_choice" | "multi_choice" | "text" | "boolean" | "number" | "integer"
	LabelToConst map[string]string // Maps option label (and lowercased label/const) -> schema const value
}

// ACPElicitationForm captures parsed metadata for an OpenCode ACP `elicitation/create` request.
type ACPElicitationForm struct {
	Mode       string
	SessionID  string
	ToolCallID string
	Message    string
	Required   []string
	Fields     []ACPElicitationField
}

type orderedJSONEntry struct {
	Key string
	Raw json.RawMessage
}

func orderedJSONObjectEntries(raw json.RawMessage) ([]orderedJSONEntry, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, fmt.Errorf("expected JSON object")
	}
	var entries []orderedJSONEntry
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, fmt.Errorf("expected string key")
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return nil, err
		}
		entries = append(entries, orderedJSONEntry{Key: key, Raw: val})
	}
	_, _ = dec.Token()
	return entries, nil
}

type acpSchemaChoice struct {
	Const       string `json:"const"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

type acpSchemaProperty struct {
	Type        string            `json:"type"`
	Title       string            `json:"title"`
	Description string            `json:"description"`
	Format      string            `json:"format"`
	WriteOnly   bool              `json:"writeOnly"`
	OneOf       []acpSchemaChoice `json:"oneOf"`
	Enum        []string          `json:"enum"`
	Items       *struct {
		AnyOf []acpSchemaChoice `json:"anyOf"`
		OneOf []acpSchemaChoice `json:"oneOf"`
		Enum  []string          `json:"enum"`
	} `json:"items"`
}

// ParseACPElicitationForm parses an OpenCode ACP `elicitation/create` params payload into
// canonical QuestionItems plus field metadata needed to encode the `{"action":"accept","content":{...}}` reply.
// It preserves JSON Schema property declaration order and folds OpenCode's `<key>_custom` sibling
// properties into `AllowOther: true` on the primary question.
func ParseACPElicitationForm(raw json.RawMessage) (ACPElicitationForm, []protocol.QuestionItem, bool) {
	var p struct {
		Mode            string `json:"mode"`
		SessionID       string `json:"sessionId"`
		ToolCallID      string `json:"toolCallId"`
		Message         string `json:"message"`
		RequestedSchema *struct {
			Type       string          `json:"type"`
			Properties json.RawMessage `json:"properties"`
			Required   []string        `json:"required"`
		} `json:"requestedSchema"`
	}
	if err := json.Unmarshal(raw, &p); err != nil || p.RequestedSchema == nil {
		return ACPElicitationForm{}, nil, false
	}
	if p.Mode != "" && p.Mode != "form" {
		return ACPElicitationForm{}, nil, false
	}

	entries, err := orderedJSONObjectEntries(p.RequestedSchema.Properties)
	if err != nil || len(entries) == 0 {
		return ACPElicitationForm{}, nil, false
	}

	propsByKey := make(map[string]acpSchemaProperty, len(entries))
	for _, entry := range entries {
		var prop acpSchemaProperty
		if json.Unmarshal(entry.Raw, &prop) == nil {
			propsByKey[entry.Key] = prop
		}
	}

	// Identify paired `<base>_custom` sibling properties emitted by OpenCode for choice questions.
	pairedCustom := make(map[string]bool)
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Key, "_custom") {
			continue
		}
		baseKey := strings.TrimSuffix(entry.Key, "_custom")
		baseProp, exists := propsByKey[baseKey]
		if !exists {
			continue
		}
		if acpPropHasChoices(baseProp) {
			pairedCustom[entry.Key] = true
		}
	}

	form := ACPElicitationForm{
		Mode:       firstNonEmpty(p.Mode, "form"),
		SessionID:  p.SessionID,
		ToolCallID: p.ToolCallID,
		Message:    p.Message,
		Required:   p.RequestedSchema.Required,
	}
	items := make([]protocol.QuestionItem, 0, len(entries))

	for _, entry := range entries {
		if pairedCustom[entry.Key] {
			continue
		}
		prop := propsByKey[entry.Key]
		customKey := ""
		if pairedCustom[entry.Key+"_custom"] {
			customKey = entry.Key + "_custom"
		}

		header := strings.TrimSpace(prop.Title)
		prompt := firstNonEmpty(prop.Description, prop.Title, p.Message, entry.Key)
		secret := strings.EqualFold(prop.Format, "password") || prop.WriteOnly

		field := ACPElicitationField{
			ID:           entry.Key,
			Key:          entry.Key,
			CustomKey:    customKey,
			LabelToConst: make(map[string]string),
		}
		item := protocol.QuestionItem{
			ID:      entry.Key,
			Header:  header,
			Prompt:  prompt,
			Secret:  secret,
			Options: make([]protocol.QuestionOption, 0),
		}

		switch {
		case prop.Type == "array" && prop.Items != nil && (len(prop.Items.AnyOf) > 0 || len(prop.Items.OneOf) > 0 || len(prop.Items.Enum) > 0):
			field.Kind = "multi_choice"
			item.MultiSelect = true
			item.AllowOther = customKey != ""
			choices := prop.Items.AnyOf
			if len(choices) == 0 {
				choices = prop.Items.OneOf
			}
			item.Options = buildACPChoiceOptions(choices, prop.Items.Enum, field.LabelToConst)

		case len(prop.OneOf) > 0 || len(prop.Enum) > 0:
			field.Kind = "single_choice"
			item.MultiSelect = false
			item.AllowOther = customKey != ""
			item.Options = buildACPChoiceOptions(prop.OneOf, prop.Enum, field.LabelToConst)

		case prop.Type == "boolean":
			field.Kind = "boolean"
			item.AllowOther = false
			item.Options = []protocol.QuestionOption{
				{Label: "Yes"},
				{Label: "No"},
			}

		case prop.Type == "integer":
			field.Kind = "integer"
			item.AllowOther = true

		case prop.Type == "number":
			field.Kind = "number"
			item.AllowOther = true

		default:
			field.Kind = "text"
			item.AllowOther = true
		}

		form.Fields = append(form.Fields, field)
		items = append(items, item)
	}

	if len(items) == 0 {
		return ACPElicitationForm{}, nil, false
	}
	return form, items, true
}

func acpPropHasChoices(prop acpSchemaProperty) bool {
	if len(prop.OneOf) > 0 || len(prop.Enum) > 0 {
		return true
	}
	if prop.Type == "array" && prop.Items != nil && (len(prop.Items.AnyOf) > 0 || len(prop.Items.OneOf) > 0 || len(prop.Items.Enum) > 0) {
		return true
	}
	return false
}

func buildACPChoiceOptions(choices []acpSchemaChoice, enumVals []string, labelToConst map[string]string) []protocol.QuestionOption {
	if len(choices) > 0 {
		opts := make([]protocol.QuestionOption, 0, len(choices))
		for _, ch := range choices {
			lbl := firstNonEmpty(ch.Title, ch.Const)
			val := firstNonEmpty(ch.Const, ch.Title)
			if lbl == "" {
				continue
			}
			opts = append(opts, protocol.QuestionOption{
				Label:       lbl,
				Description: strings.TrimSpace(ch.Description),
			})
			labelToConst[lbl] = val
			labelToConst[strings.ToLower(lbl)] = val
			labelToConst[val] = val
			labelToConst[strings.ToLower(val)] = val
		}
		return opts
	}
	opts := make([]protocol.QuestionOption, 0, len(enumVals))
	for _, ev := range enumVals {
		ev = strings.TrimSpace(ev)
		if ev == "" {
			continue
		}
		opts = append(opts, protocol.QuestionOption{Label: ev})
		labelToConst[ev] = ev
		labelToConst[strings.ToLower(ev)] = ev
	}
	return opts
}

func lookupACPChoiceConst(labelToConst map[string]string, candidate string) (string, bool) {
	if v, ok := labelToConst[candidate]; ok {
		return v, true
	}
	trimmed := strings.TrimSpace(candidate)
	if v, ok := labelToConst[trimmed]; ok {
		return v, true
	}
	if v, ok := labelToConst[strings.ToLower(trimmed)]; ok {
		return v, true
	}
	return "", false
}

// BuildACPElicitationResponse encodes user answers (or skip/cancel) back into the JSON-RPC
// result expected by OpenCode ACP `elicitation/create`.
//
// Important protocol behavior verified against OpenCode v2.5.0:
//   - On turn cancellation (`cancelled == true`), returning `{"action":"cancel"}` cancels the pending form cleanly.
//   - On user skip (`skipped == true`) when `required` is empty (always true for OpenCode's `question` tool),
//     returning `{"action":"accept","content":{}}` reports `"Unanswered"` to the model and lets the turn continue
//     (whereas `"decline"`/`"cancel"` throws `QuestionTool.CancelledError` and aborts the entire turn).
//   - On custom "Other" text for choice questions, the text MUST be placed in `<key>_custom` rather than `<key>`
//     so it satisfies OpenCode's `oneOf`/`anyOf` schema and is merged by `BE()`.
func BuildACPElicitationResponse(form ACPElicitationForm, answers map[string][]string, skipped, cancelled bool) map[string]any {
	if cancelled {
		return map[string]any{"action": "cancel"}
	}
	if skipped {
		if len(form.Required) == 0 {
			return map[string]any{
				"action":  "accept",
				"content": map[string]any{},
			}
		}
		return map[string]any{"action": "decline"}
	}

	content := make(map[string]any, len(form.Fields))
	for _, f := range form.Fields {
		vals := cleanAnswerValues(answers[f.ID])
		if len(vals) == 0 {
			continue
		}

		switch f.Kind {
		case "single_choice":
			// If a custom (non-option) answer was supplied alongside an option, prefer custom when CustomKey exists.
			var matchedConst string
			var customVal string
			for _, v := range vals {
				if c, ok := lookupACPChoiceConst(f.LabelToConst, v); ok {
					if matchedConst == "" {
						matchedConst = c
					}
				} else if customVal == "" {
					customVal = v
				}
			}
			if customVal != "" && f.CustomKey != "" {
				content[f.CustomKey] = customVal
			} else if matchedConst != "" {
				content[f.Key] = matchedConst
			} else if f.CustomKey != "" {
				content[f.CustomKey] = vals[0]
			} else {
				content[f.Key] = vals[0]
			}

		case "multi_choice":
			var known []string
			var custom []string
			seenKnown := make(map[string]bool)
			for _, v := range vals {
				if c, ok := lookupACPChoiceConst(f.LabelToConst, v); ok {
					if !seenKnown[c] {
						seenKnown[c] = true
						known = append(known, c)
					}
				} else {
					custom = append(custom, v)
				}
			}
			if len(known) > 0 {
				content[f.Key] = known
			}
			if len(custom) > 0 {
				if f.CustomKey != "" {
					content[f.CustomKey] = strings.Join(custom, ", ")
				} else {
					content[f.Key] = append(known, custom...)
				}
			}

		case "boolean":
			low := strings.ToLower(strings.TrimSpace(vals[0]))
			content[f.Key] = low == "yes" || low == "true" || low == "1"

		case "integer":
			if n, err := strconv.ParseInt(strings.TrimSpace(vals[0]), 10, 64); err == nil {
				content[f.Key] = n
			} else {
				content[f.Key] = vals[0]
			}

		case "number":
			if n, err := strconv.ParseFloat(strings.TrimSpace(vals[0]), 64); err == nil {
				content[f.Key] = n
			} else {
				content[f.Key] = vals[0]
			}

		default:
			content[f.Key] = strings.Join(vals, ", ")
		}
	}

	return map[string]any{
		"action":  "accept",
		"content": content,
	}
}

// NormalizeApprovalSummary builds a clean, single-line command/path summary for approval prompts
// across Claude Code, Codex, and OpenCode.
func NormalizeApprovalSummary(toolName string, input map[string]any, reason string) string {
	cleanReason := collapseSingleLine(reason)
	targetDesc := extractApprovalTarget(toolName, input)

	if cleanReason != "" && targetDesc != "" {
		lowReason := strings.ToLower(cleanReason)
		lowTarget := strings.ToLower(targetDesc)
		switch {
		case strings.Contains(lowReason, lowTarget):
			return truncateRunesWordBoundary(cleanReason, maxApprovalSummaryChars)
		case strings.Contains(lowTarget, lowReason):
			return truncateRunesWordBoundary(targetDesc, maxApprovalSummaryChars)
		case strings.EqualFold(cleanReason, toolName):
			return truncateRunesWordBoundary(targetDesc, maxApprovalSummaryChars)
		default:
			return truncateRunesWordBoundary(cleanReason+" — "+targetDesc, maxApprovalSummaryChars)
		}
	}
	if targetDesc != "" {
		cat := NormalizeToolCategory(toolName)
		if cat == protocol.ToolCategoryShell || strings.TrimSpace(toolName) == "" {
			return truncateRunesWordBoundary(targetDesc, maxApprovalSummaryChars)
		}
		return truncateRunesWordBoundary(strings.TrimSpace(toolName)+" "+targetDesc, maxApprovalSummaryChars)
	}
	if cleanReason != "" {
		return truncateRunesWordBoundary(cleanReason, maxApprovalSummaryChars)
	}
	if tn := strings.TrimSpace(toolName); tn != "" {
		return "Allow " + tn
	}
	return "Tool execution requires approval"
}

func extractApprovalTarget(toolName string, input map[string]any) string {
	if len(input) == 0 {
		return ""
	}
	// 1. Shell commands (string or argv slice).
	if rawCmd, ok := input["command"]; ok && rawCmd != nil {
		if cmdStr := formatCommandValue(rawCmd); cmdStr != "" {
			return cmdStr
		}
	}
	if rawCmd, ok := input["cmd"]; ok && rawCmd != nil {
		if cmdStr := formatCommandValue(rawCmd); cmdStr != "" {
			return cmdStr
		}
	}

	// 2. Single file path (Read/Edit/Write/NotebookEdit).
	if fp := firstStringField(input, "file_path", "filePath", "path", "notebook_path", "target_file"); fp != "" {
		return collapseSingleLine(fp)
	}

	// 3. Codex fileChange `changes` list.
	if rawChanges, ok := input["changes"]; ok && rawChanges != nil {
		if summary := summarizeChangesField(rawChanges); summary != "" {
			return summary
		}
	}

	// 4. Web / search tools.
	if urlStr := firstStringField(input, "url", "uri"); urlStr != "" {
		return collapseSingleLine(urlStr)
	}
	if query := firstStringField(input, "query", "pattern"); query != "" {
		return collapseSingleLine(query)
	}

	// 5. Fallback description field if present.
	if desc := firstStringField(input, "description"); desc != "" {
		return collapseSingleLine(desc)
	}

	_ = toolName
	return ""
}

func formatCommandValue(raw any) string {
	switch v := raw.(type) {
	case string:
		return collapseSingleLine(v)
	case []string:
		return collapseSingleLine(unwrapShellArgv(v))
	case []any:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				parts = append(parts, s)
			} else if item != nil {
				parts = append(parts, fmt.Sprint(item))
			}
		}
		return collapseSingleLine(unwrapShellArgv(parts))
	default:
		return collapseSingleLine(fmt.Sprint(v))
	}
}

func unwrapShellArgv(argv []string) string {
	if len(argv) == 0 {
		return ""
	}
	// Unwrap common shell wrappers like ["bash", "-lc", "go test ./..."] or ["/bin/sh", "-c", "ls"].
	if len(argv) >= 3 && (argv[1] == "-c" || argv[1] == "-lc" || argv[1] == "-cl") {
		base := argv[0]
		if idx := strings.LastIndex(base, "/"); idx >= 0 {
			base = base[idx+1:]
		}
		switch base {
		case "sh", "bash", "zsh", "dash", "fish":
			return argv[2]
		}
	}
	return strings.Join(argv, " ")
}

func summarizeChangesField(raw any) string {
	b, err := json.Marshal(raw)
	if err != nil {
		return ""
	}
	var list []struct {
		Path string `json:"path"`
	}
	if json.Unmarshal(b, &list) == nil && len(list) > 0 {
		var paths []string
		for _, item := range list {
			if p := strings.TrimSpace(item.Path); p != "" {
				paths = append(paths, p)
			}
		}
		if len(paths) == 1 {
			return paths[0]
		}
		if len(paths) > 1 {
			return fmt.Sprintf("%s (+%d more)", paths[0], len(paths)-1)
		}
	}
	var mapChanges map[string]any
	if json.Unmarshal(b, &mapChanges) == nil && len(mapChanges) > 0 {
		var first string
		for k := range mapChanges {
			if first == "" || k < first {
				first = k
			}
		}
		if len(mapChanges) == 1 {
			return first
		}
		return fmt.Sprintf("%s (+%d more)", first, len(mapChanges)-1)
	}
	return ""
}

func collapseSingleLine(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = multiSpaceRe.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}
