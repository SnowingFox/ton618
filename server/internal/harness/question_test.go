package harness_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Real captured frames from:
//   - Claude Code 2.1.340 (`control_request` subtype=`can_use_tool` tool_name=`AskUserQuestion`)
//   - Codex CLI 0.175.0 (`codex app-server` JSON-RPC `item/tool/requestUserInput`)
//   - OpenCode v2.5.0 (`opencode acp` JSON-RPC `elicitation/create` mode=`form`)

const claudeCapturedMultiAndPreviewInput = `{
	"questions": [
		{
			"question": "Which color do you like?",
			"header": "Color",
			"options": [
				{"label": "Red", "description": "The color red"},
				{"label": "Green", "description": "The color green"}
			],
			"multiSelect": false
		},
		{
			"question": "Which fruits do you like?",
			"header": "Fruits",
			"options": [
				{"label": "Apple", "description": "Apple"},
				{"label": "Banana", "description": "Banana"},
				{"label": "Cherry", "description": "Cherry"}
			],
			"multiSelect": true
		},
		{
			"question": "Which layout do you prefer?",
			"header": "Layout",
			"options": [
				{"label": "Compact", "description": "Tight spacing, minimal padding.", "preview": "### Compact\n+--------+"},
				{"label": "Expanded", "description": "Generous spacing and padding.", "preview": "### Expanded\n+----------------+"}
			],
			"multiSelect": false
		}
	]
}`

const codexCapturedRequestUserInputParams = `{
	"threadId": "01a25c6a-bbd8-7952-be4b-05adc5efdd60",
	"turnId": "01a25c6a-bc49-7b82-a1ca-3adb2c5ae019",
	"itemId": "toolu_bdrk_01Xrb7rfA5KcPhK6PnGYDBkp",
	"questions": [
		{
			"id": "color",
			"header": "Color",
			"question": "Which color do you like?",
			"isOther": true,
			"isSecret": false,
			"options": [
				{"label": "Red", "description": "Select Red as your answer."},
				{"label": "Green", "description": "Select Green as your answer."}
			]
		},
		{
			"id": "db",
			"header": "Database",
			"question": "Which database?",
			"isOther": false,
			"isSecret": false,
			"options": [
				{"label": "Postgres", "description": "Select Postgres as your answer."},
				{"label": "SQLite", "description": "Select SQLite as your answer."}
			]
		},
		{
			"id": "api_token",
			"header": "API Token",
			"question": "Enter your API token",
			"isOther": false,
			"isSecret": true,
			"options": null
		}
	],
	"isBlocking": true,
	"autoResolutionMs": null
}`

const openCodeCapturedElicitationParams = `{
	"mode": "form",
	"sessionId": "ses_da39e36e0ffei9FSA2JzD8Woeb",
	"toolCallId": "call_d15ad5b910f74a12b27d5c9ba2d389b7__rk16__vPyOZnTU2--OAW7U",
	"message": "Questions",
	"requestedSchema": {
		"type": "object",
		"properties": {
			"q0": {
				"type": "string",
				"title": "Color",
				"description": "Which color do you like?",
				"oneOf": [
					{"const": "Red", "title": "Red", "description": "Choose Red"},
					{"const": "Green", "title": "Green", "description": "Choose Green"}
				]
			},
			"q0_custom": {
				"type": "string",
				"title": "Color (other)",
				"description": "Type your own answer"
			},
			"q1": {
				"type": "array",
				"title": "Fruits",
				"description": "Which fruits do you like?",
				"items": {
					"anyOf": [
						{"const": "Apple", "title": "Apple", "description": "Choose Apple"},
						{"const": "Banana", "title": "Banana", "description": "Choose Banana"},
						{"const": "Cherry", "title": "Cherry", "description": "Choose Cherry"}
					]
				}
			},
			"q1_custom": {
				"type": "string",
				"title": "Fruits (other)",
				"description": "Add your own answer"
			}
		},
		"required": []
	}
}`

func TestNormalizeQuestionItemsCapturedFrames(t *testing.T) {
	t.Run("claude-2.1.340-multi-preview", func(t *testing.T) {
		items := harness.NormalizeQuestionItems(json.RawMessage(claudeCapturedMultiAndPreviewInput))
		if len(items) != 3 {
			t.Fatalf("expected 3 items, got %d: %+v", len(items), items)
		}
		if items[0].ID != "Color" || items[0].Header != "Color" || items[0].Prompt != "Which color do you like?" || items[0].MultiSelect || !items[0].AllowOther {
			t.Fatalf("unexpected item[0]: %+v", items[0])
		}
		if items[1].ID != "Fruits" || !items[1].MultiSelect || len(items[1].Options) != 3 {
			t.Fatalf("unexpected item[1]: %+v", items[1])
		}
		if items[2].Options[0].Preview != "### Compact\n+--------+" || items[2].Options[1].Preview != "### Expanded\n+----------------+" {
			t.Fatalf("expected option previews preserved, got %+v", items[2].Options)
		}
	})

	t.Run("claude-duplicate-headers-get-unique-ids", func(t *testing.T) {
		raw := json.RawMessage(`{"questions":[
			{"header":"Config","question":"Question one?","options":[{"label":"A"},{"label":"B"}]},
			{"header":"Config","question":"Question two?","options":[{"label":"C"},{"label":"D"}]}
		]}`)
		items := harness.NormalizeQuestionItems(raw)
		if len(items) != 2 {
			t.Fatalf("expected 2 items, got %d", len(items))
		}
		if items[0].ID == items[1].ID {
			t.Fatalf("expected unique IDs for duplicate headers, got %q and %q", items[0].ID, items[1].ID)
		}
	})

	t.Run("codex-0.175.0-requestUserInput-isOther-isSecret-freeText", func(t *testing.T) {
		items := harness.NormalizeQuestionItems(json.RawMessage(codexCapturedRequestUserInputParams))
		if len(items) != 3 {
			t.Fatalf("expected 3 items, got %d: %+v", len(items), items)
		}
		if items[0].ID != "color" || !items[0].AllowOther || items[0].Secret {
			t.Fatalf("unexpected codex item[0]: %+v", items[0])
		}
		if items[1].ID != "db" || items[1].AllowOther || items[1].Secret {
			t.Fatalf("expected explicit isOther=false preserved on item[1], got %+v", items[1])
		}
		if items[2].ID != "api_token" || !items[2].Secret || !items[2].AllowOther || len(items[2].Options) != 0 {
			t.Fatalf("expected secret free-text question on item[2], got %+v", items[2])
		}
		// Verify AllowOther:false serializes explicitly on wire JSON (not omitempty).
		wire, err := json.Marshal(items[1])
		if err != nil {
			t.Fatalf("marshal item[1]: %v", err)
		}
		if !strings.Contains(string(wire), `"allowOther":false`) {
			t.Fatalf("expected explicit allowOther:false in JSON wire output, got %s", string(wire))
		}
	})

	t.Run("opencode-2.5.0-elicitation-form", func(t *testing.T) {
		form, items, ok := harness.ParseACPElicitationForm(json.RawMessage(openCodeCapturedElicitationParams))
		if !ok {
			t.Fatalf("expected ParseACPElicitationForm to succeed")
		}
		if len(items) != 2 || len(form.Fields) != 2 {
			t.Fatalf("expected 2 logical questions (with _custom folded), got items=%+v fields=%+v", items, form.Fields)
		}
		if items[0].ID != "q0" || items[0].Header != "Color" || items[0].Prompt != "Which color do you like?" || items[0].MultiSelect || !items[0].AllowOther {
			t.Fatalf("unexpected opencode item[0]: %+v", items[0])
		}
		if len(items[0].Options) != 2 || items[0].Options[0].Label != "Red" || items[0].Options[1].Description != "Choose Green" {
			t.Fatalf("unexpected opencode item[0].Options: %+v", items[0].Options)
		}
		if items[1].ID != "q1" || items[1].Header != "Fruits" || items[1].Prompt != "Which fruits do you like?" || !items[1].MultiSelect || !items[1].AllowOther {
			t.Fatalf("unexpected opencode item[1]: %+v", items[1])
		}
		if len(items[1].Options) != 3 || items[1].Options[2].Label != "Cherry" {
			t.Fatalf("unexpected opencode item[1].Options: %+v", items[1].Options)
		}
		if form.Fields[0].CustomKey != "q0_custom" || form.Fields[1].CustomKey != "q1_custom" {
			t.Fatalf("expected paired _custom keys, got %+v", form.Fields)
		}

		// Also verify NormalizeQuestionItems delegates requestedSchema payloads transparently.
		viaNorm := harness.NormalizeQuestionItems(json.RawMessage(openCodeCapturedElicitationParams))
		if !reflect.DeepEqual(viaNorm, items) {
			t.Fatalf("NormalizeQuestionItems mismatch:\ngot:  %+v\nwant: %+v", viaNorm, items)
		}
	})
}

func TestBuildAnswersNativeProtocolMappers(t *testing.T) {
	t.Run("claude-multi-select-and-other", func(t *testing.T) {
		var orig map[string]any
		if err := json.Unmarshal([]byte(claudeCapturedMultiAndPreviewInput), &orig); err != nil {
			t.Fatal(err)
		}
		items := harness.NormalizeQuestionItems(orig)
		updated := harness.BuildClaudeAskUserUpdatedInput(orig, items, map[string][]string{
			"Color":  {"Purple (custom)"},
			"Fruits": {"Apple", "Cherry"},
			"Layout": {"Compact"},
		})
		ans, ok := updated["answers"].(map[string]string)
		if !ok {
			t.Fatalf("expected map[string]string answers, got %T", updated["answers"])
		}
		if ans["Which color do you like?"] != "Purple (custom)" {
			t.Fatalf("expected custom answer keyed by question prompt, got %+v", ans)
		}
		if ans["Which fruits do you like?"] != "Apple, Cherry" {
			t.Fatalf("expected multiSelect joined with ', ', got %+v", ans)
		}
		if ans["Which layout do you prefer?"] != "Compact" {
			t.Fatalf("expected layout answer keyed by prompt, got %+v", ans)
		}
		if _, hasQuestions := updated["questions"]; !hasQuestions {
			t.Fatalf("expected original questions preserved in updatedInput")
		}
	})

	t.Run("codex-answers-and-skip", func(t *testing.T) {
		items := harness.NormalizeQuestionItems(json.RawMessage(codexCapturedRequestUserInputParams))
		resp := harness.BuildCodexUserInputResponse(items, map[string][]string{
			"color":     {"Green"},
			"db":        {"DuckDB"},
			"api_token": {"sk-secret-123"},
		}, false)
		ansMap := resp["answers"].(map[string]any)
		if !reflect.DeepEqual(ansMap["color"], map[string]any{"answers": []string{"Green"}}) {
			t.Fatalf("unexpected codex color answer: %+v", ansMap["color"])
		}
		if !reflect.DeepEqual(ansMap["db"], map[string]any{"answers": []string{"DuckDB"}}) {
			t.Fatalf("unexpected codex db answer: %+v", ansMap["db"])
		}
		if !reflect.DeepEqual(ansMap["api_token"], map[string]any{"answers": []string{"sk-secret-123"}}) {
			t.Fatalf("unexpected codex secret answer: %+v", ansMap["api_token"])
		}

		skipResp := harness.BuildCodexUserInputResponse(items, map[string][]string{"color": {"Green"}}, true)
		if len(skipResp["answers"].(map[string]any)) != 0 {
			t.Fatalf("expected empty answers map on skip, got %+v", skipResp)
		}
	})

	t.Run("opencode-elicitation-accept-other-multi-skip-cancel", func(t *testing.T) {
		form, _, ok := harness.ParseACPElicitationForm(json.RawMessage(openCodeCapturedElicitationParams))
		if !ok {
			t.Fatal("ParseACPElicitationForm failed")
		}

		cases := []struct {
			name      string
			answers   map[string][]string
			skipped   bool
			cancelled bool
			want      map[string]any
		}{
			{
				name:    "known-single-and-known-multi",
				answers: map[string][]string{"q0": {"Green"}, "q1": {"Apple", "Cherry"}},
				want: map[string]any{
					"action": "accept",
					"content": map[string]any{
						"q0": "Green",
						"q1": []string{"Apple", "Cherry"},
					},
				},
			},
			{
				name:    "custom-other-single-and-combo-multi",
				answers: map[string][]string{"q0": {"Indigo"}, "q1": {"Apple", "Mango"}},
				want: map[string]any{
					"action": "accept",
					"content": map[string]any{
						"q0_custom": "Indigo",
						"q1":        []string{"Apple"},
						"q1_custom": "Mango",
					},
				},
			},
			{
				name:    "user-skip-optional-form-allows-turn-to-continue",
				skipped: true,
				want: map[string]any{
					"action":  "accept",
					"content": map[string]any{},
				},
			},
			{
				name:      "turn-cancelled-sends-cancel-action",
				skipped:   true,
				cancelled: true,
				want: map[string]any{
					"action": "cancel",
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got := harness.BuildACPElicitationResponse(form, tc.answers, tc.skipped, tc.cancelled)
				if !reflect.DeepEqual(got, tc.want) {
					t.Fatalf("BuildACPElicitationResponse mismatch:\ngot:  %#v\nwant: %#v", got, tc.want)
				}
			})
		}
	})
}

func TestClaudeAskUserQuestionFullRoundTripCases(t *testing.T) {
	cases := []struct {
		name           string
		answers        map[string][]string
		skipped        bool
		wantBehavior   string
		wantColorAns   string
		wantFruitsAns  string
		wantDenySubstr string
	}{
		{
			name:          "multi-question-with-multiSelect-and-other",
			answers:       map[string][]string{"Color": {"Purple (custom)"}, "Fruits": {"Apple", "Cherry"}, "Layout": {"Compact"}},
			wantBehavior:  "allow",
			wantColorAns:  "Purple (custom)",
			wantFruitsAns: "Apple, Cherry",
		},
		{
			name:           "user-skip-sends-deny",
			skipped:        true,
			wantBehavior:   "deny",
			wantDenySubstr: "User skipped",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotControlResp map[string]any
			mock := &mockExecTarget{
				handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
					sc := bufio.NewScanner(stdin)
					// Read initialize + initial user prompt.
					if !sc.Scan() || !sc.Scan() {
						return errors.New("expected init + user frames")
					}
					var inp map[string]any
					_ = json.Unmarshal([]byte(claudeCapturedMultiAndPreviewInput), &inp)
					writeJSON(stdout, map[string]any{
						"type":       "control_request",
						"request_id": "e16467d8-3470-443d-82af-184e2b871b31",
						"request": map[string]any{
							"subtype":                   "can_use_tool",
							"tool_name":                 "AskUserQuestion",
							"display_name":              "AskUserQuestion",
							"input":                     inp,
							"tool_use_id":               "toolu_01WK84xBDFcg5nkaBJ4CTZpK",
							"requires_user_interaction": true,
						},
					})
					if !sc.Scan() {
						return errors.New("expected control_response for AskUserQuestion")
					}
					_ = json.Unmarshal(sc.Bytes(), &gotControlResp)
					writeJSON(stdout, map[string]any{"type": "result", "subtype": "success", "is_error": false})
					return nil
				},
			}

			runner := harness.NewClaudeRunner(nil)
			var seenItems []protocol.QuestionItem
			active, err := runner.StartTurn(context.Background(), mock, harness.TurnRequest{
				TurnID: "turn-claude-q-" + tc.name,
				Prompt: "Ask me",
			}, harness.Callbacks{
				OnQuestion: func(_ context.Context, req harness.QuestionRequest) (map[string][]string, bool, error) {
					seenItems = req.Questions
					return tc.answers, tc.skipped, nil
				},
			})
			if err != nil {
				t.Fatalf("StartTurn failed: %v", err)
			}
			out, err := active.Wait()
			if err != nil || out.ErrorMessage != "" {
				t.Fatalf("Wait failed: out=%+v err=%v", out, err)
			}

			if len(seenItems) != 3 || seenItems[2].Options[0].Preview == "" {
				t.Fatalf("expected 3 normalized items with preview, got %+v", seenItems)
			}
			inner := gotControlResp["response"].(map[string]any)["response"].(map[string]any)
			if inner["behavior"] != tc.wantBehavior {
				t.Fatalf("expected behavior=%q, got %+v", tc.wantBehavior, inner)
			}
			if tc.wantBehavior == "allow" {
				ans := inner["updatedInput"].(map[string]any)["answers"].(map[string]any)
				if ans["Which color do you like?"] != tc.wantColorAns || ans["Which fruits do you like?"] != tc.wantFruitsAns {
					t.Fatalf("unexpected answers in updatedInput: %+v", ans)
				}
			} else if !strings.Contains(inner["message"].(string), tc.wantDenySubstr) {
				t.Fatalf("expected deny message containing %q, got %+v", tc.wantDenySubstr, inner)
			}
		})
	}
}

func TestCodexAppServerRequestUserInputAndModes(t *testing.T) {
	cases := []struct {
		name              string
		mode              string
		answers           map[string][]string
		skipped           bool
		wantCollabMode    string
		wantAnswersCount  int
		wantColorAnswer   string
		wantDBAnswer      string
	}{
		{
			name:             "plan-mode-multi-and-other",
			mode:             "plan",
			answers:          map[string][]string{"color": {"Green"}, "db": {"DuckDB"}, "api_token": {"tok-1"}},
			wantCollabMode:   "plan",
			wantAnswersCount: 3,
			wantColorAnswer:  "Green",
			wantDBAnswer:     "DuckDB",
		},
		{
			name:             "default-mode-answer",
			mode:             "normal",
			answers:          map[string][]string{"color": {"Red"}},
			wantCollabMode:   "default",
			wantAnswersCount: 1,
			wantColorAnswer:  "Red",
		},
		{
			name:             "default-mode-skip-sends-empty-answers",
			mode:             "normal",
			skipped:          true,
			wantCollabMode:   "default",
			wantAnswersCount: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var initCaps map[string]any
			var turnStartParams map[string]any
			var gotReply map[string]any
			var gotArgs []string

			mock := &mockExecTarget{
				handler: func(_ context.Context, req target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
					mu.Lock()
					gotArgs = append([]string(nil), req.Args...)
					mu.Unlock()

					sc := bufio.NewScanner(stdin)
					for sc.Scan() {
						var msg struct {
							ID     json.RawMessage `json:"id"`
							Method string          `json:"method"`
							Params json.RawMessage `json:"params"`
						}
						if json.Unmarshal(sc.Bytes(), &msg) != nil {
							continue
						}
						switch msg.Method {
						case "initialize":
							var p struct {
								Capabilities map[string]any `json:"capabilities"`
							}
							_ = json.Unmarshal(msg.Params, &p)
							mu.Lock()
							initCaps = p.Capabilities
							mu.Unlock()
							writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"userAgent": "codex/0.175.0"}})

						case "thread/start":
							writeJSON(stdout, map[string]any{
								"jsonrpc": "2.0",
								"id":      msg.ID,
								"result": map[string]any{
									"thread": map[string]any{"id": "codex-thr-q"},
									"model":  "gpt-6.1-sol",
								},
							})

						case "turn/start":
							var tp map[string]any
							_ = json.Unmarshal(msg.Params, &tp)
							mu.Lock()
							turnStartParams = tp
							mu.Unlock()
							writeJSON(stdout, map[string]any{
								"jsonrpc": "2.0",
								"id":      msg.ID,
								"result":  map[string]any{"turn": map[string]any{"id": "codex-turn-q"}},
							})

							var reqParams map[string]any
							_ = json.Unmarshal([]byte(codexCapturedRequestUserInputParams), &reqParams)
							writeJSON(stdout, map[string]any{
								"jsonrpc": "2.0",
								"id":      0,
								"method":  "item/tool/requestUserInput",
								"params":  reqParams,
							})

							if !sc.Scan() {
								return errors.New("expected item/tool/requestUserInput response")
							}
							var replyEnv struct {
								Result map[string]any `json:"result"`
							}
							_ = json.Unmarshal(sc.Bytes(), &replyEnv)
							mu.Lock()
							gotReply = replyEnv.Result
							mu.Unlock()

							writeJSON(stdout, map[string]any{
								"jsonrpc": "2.0",
								"method":  "turn/completed",
								"params":  map[string]any{"turn": map[string]any{"id": "codex-turn-q", "status": "completed"}},
							})
							return nil
						}
					}
					return nil
				},
			}

			runner := harness.NewCodexRunner(nil)
			var seenItems []protocol.QuestionItem
			active, err := runner.StartTurn(context.Background(), mock, harness.TurnRequest{
				TurnID: "turn-codex-q-" + tc.name,
				Prompt: "Ask me",
				Mode:   tc.mode,
				Cwd:    "/tmp",
			}, harness.Callbacks{
				OnQuestion: func(_ context.Context, req harness.QuestionRequest) (map[string][]string, bool, error) {
					seenItems = req.Questions
					return tc.answers, tc.skipped, nil
				},
			})
			if err != nil {
				t.Fatalf("StartTurn failed: %v", err)
			}
			out, err := active.Wait()
			if err != nil || out.ErrorMessage != "" {
				t.Fatalf("Wait failed: out=%+v err=%v", out, err)
			}

			joinedArgs := strings.Join(gotArgs, " ")
			if !strings.Contains(joinedArgs, "--enable default_mode_request_user_input") {
				t.Fatalf("expected --enable default_mode_request_user_input in codex args, got %q", joinedArgs)
			}
			if initCaps["experimentalApi"] != true {
				t.Fatalf("expected capabilities.experimentalApi=true, got %+v", initCaps)
			}
			collab, ok := turnStartParams["collaborationMode"].(map[string]any)
			if !ok || collab["mode"] != tc.wantCollabMode {
				t.Fatalf("expected collaborationMode.mode=%q, got %+v", tc.wantCollabMode, turnStartParams["collaborationMode"])
			}
			collabSettings := collab["settings"].(map[string]any)
			if collabSettings["model"] != "gpt-6.1-sol" {
				t.Fatalf("expected collaborationMode.settings.model resolved from thread/start, got %+v", collabSettings)
			}

			if len(seenItems) != 3 || !seenItems[2].Secret {
				t.Fatalf("expected 3 normalized codex items with secret flag, got %+v", seenItems)
			}
			ansMap := gotReply["answers"].(map[string]any)
			if len(ansMap) != tc.wantAnswersCount {
				t.Fatalf("expected %d answers, got %+v", tc.wantAnswersCount, ansMap)
			}
			if tc.wantColorAnswer != "" {
				colorAns := ansMap["color"].(map[string]any)["answers"].([]any)
				if len(colorAns) != 1 || colorAns[0] != tc.wantColorAnswer {
					t.Fatalf("unexpected color answer: %+v", colorAns)
				}
			}
			if tc.wantDBAnswer != "" {
				dbAns := ansMap["db"].(map[string]any)["answers"].([]any)
				if len(dbAns) != 1 || dbAns[0] != tc.wantDBAnswer {
					t.Fatalf("unexpected db answer: %+v", dbAns)
				}
			}
		})
	}
}

func TestOpenCodeACPElicitationQuestionRoundTrip(t *testing.T) {
	cases := []struct {
		name       string
		answers    map[string][]string
		skipped    bool
		cancelTurn bool
		wantAction string
		wantQ0     any
		wantQ0Cust any
		wantQ1     []any
		wantQ1Cust any
	}{
		{
			name:       "single-and-multi-with-custom-other",
			answers:    map[string][]string{"q0": {"Indigo"}, "q1": {"Apple", "Mango"}},
			wantAction: "accept",
			wantQ0Cust: "Indigo",
			wantQ1:     []any{"Apple"},
			wantQ1Cust: "Mango",
		},
		{
			name:       "standard-option-selection",
			answers:    map[string][]string{"q0": {"Green"}, "q1": {"Apple", "Cherry"}},
			wantAction: "accept",
			wantQ0:     "Green",
			wantQ1:     []any{"Apple", "Cherry"},
		},
		{
			name:       "user-skip-returns-accept-empty-content",
			skipped:    true,
			wantAction: "accept",
		},
		{
			name:       "turn-cancelled-returns-cancel-action",
			cancelTurn: true,
			wantAction: "cancel",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var initClientCaps map[string]any
			var elicitReply map[string]any
			questionStarted := make(chan struct{})

			replyReceived := make(chan struct{})

			mock := &mockExecTarget{
				handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
					sc := bufio.NewScanner(stdin)
					for sc.Scan() {
						var msg struct {
							ID     json.RawMessage `json:"id"`
							Method string          `json:"method"`
							Params json.RawMessage `json:"params"`
						}
						if json.Unmarshal(sc.Bytes(), &msg) != nil {
							continue
						}
						switch msg.Method {
						case "initialize":
							var p struct {
								ClientCapabilities map[string]any `json:"clientCapabilities"`
							}
							_ = json.Unmarshal(msg.Params, &p)
							mu.Lock()
							initClientCaps = p.ClientCapabilities
							mu.Unlock()
							writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"protocolVersion": 1}})

						case "session/new":
							writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"sessionId": "ses_test_elicit"}})

						case "session/set_config_option":
							writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"ok": true}})

						case "session/prompt":
							var reqParams map[string]any
							_ = json.Unmarshal([]byte(openCodeCapturedElicitationParams), &reqParams)
							writeJSON(stdout, map[string]any{
								"jsonrpc": "2.0",
								"id":      0,
								"method":  "elicitation/create",
								"params":  reqParams,
							})

							// Read client messages until we get the JSON-RPC response for id=0.
							for sc.Scan() {
								var resp struct {
									ID     json.RawMessage `json:"id"`
									Method string          `json:"method"`
									Result map[string]any  `json:"result"`
								}
								if json.Unmarshal(sc.Bytes(), &resp) != nil {
									continue
								}
								if resp.Method == "" && strings.TrimSpace(string(resp.ID)) == "0" {
									mu.Lock()
									elicitReply = resp.Result
									mu.Unlock()
									close(replyReceived)
									break
								}
							}

							stopReason := "end_turn"
							if tc.cancelTurn {
								stopReason = "cancelled"
							}
							writeJSON(stdout, map[string]any{
								"jsonrpc": "2.0",
								"id":      msg.ID,
								"result":  map[string]any{"stopReason": stopReason},
							})
							return nil
						}
					}
					return nil
				},
			}

			runner := harness.NewOpenCodeRunner(nil)
			var seenItems []protocol.QuestionItem
			active, err := runner.StartTurn(context.Background(), mock, harness.TurnRequest{
				TurnID: "turn-oc-q-" + tc.name,
				Prompt: "Ask me",
				Cwd:    "/tmp",
			}, harness.Callbacks{
				OnQuestion: func(ctx context.Context, req harness.QuestionRequest) (map[string][]string, bool, error) {
					seenItems = req.Questions
					close(questionStarted)
					if tc.cancelTurn {
						return nil, true, context.Canceled
					}
					return tc.answers, tc.skipped, nil
				},
			})
			if err != nil {
				t.Fatalf("StartTurn failed: %v", err)
			}

			out, err := active.Wait()
			if err != nil {
				t.Fatalf("Wait failed: %v", err)
			}
			if !tc.cancelTurn && out.ErrorMessage != "" {
				t.Fatalf("unexpected error outcome: %+v", out)
			}
			select {
			case <-replyReceived:
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for elicitation/create reply")
			}

			// Verify initialize advertised clientCapabilities.elicitation.form.
			mu.Lock()
			caps := initClientCaps
			reply := elicitReply
			mu.Unlock()
			elicitCap, ok := caps["elicitation"].(map[string]any)
			if !ok || elicitCap["form"] == nil {
				t.Fatalf("expected clientCapabilities.elicitation.form in initialize, got %+v", caps)
			}

			if len(seenItems) != 2 || seenItems[0].Header != "Color" || !seenItems[1].MultiSelect {
				t.Fatalf("unexpected normalized opencode items: %+v", seenItems)
			}
			if reply["action"] != tc.wantAction {
				t.Fatalf("expected elicitation action=%q, got %+v", tc.wantAction, reply)
			}
			if tc.wantAction == "accept" {
				content, _ := reply["content"].(map[string]any)
				if tc.wantQ0 != nil && content["q0"] != tc.wantQ0 {
					t.Fatalf("expected q0=%v, got %+v", tc.wantQ0, content)
				}
				if tc.wantQ0Cust != nil && content["q0_custom"] != tc.wantQ0Cust {
					t.Fatalf("expected q0_custom=%v, got %+v", tc.wantQ0Cust, content)
				}
				if tc.wantQ1 != nil && !reflect.DeepEqual(content["q1"], tc.wantQ1) {
					t.Fatalf("expected q1=%v, got %+v", tc.wantQ1, content)
				}
				if tc.wantQ1Cust != nil && content["q1_custom"] != tc.wantQ1Cust {
					t.Fatalf("expected q1_custom=%v, got %+v", tc.wantQ1Cust, content)
				}
				if tc.skipped && len(content) != 0 {
					t.Fatalf("expected empty content on skip, got %+v", content)
				}
			}
		})
	}
}

// TestLiveAskUserQuestionAllHarnesses executes real Claude Code, Codex app-server, and OpenCode ACP
// turns end-to-end when GALAXIA_LIVE_QUESTION_TESTS=1 is set in the environment.
func TestLiveAskUserQuestionAllHarnesses(t *testing.T) {
	if os.Getenv("GALAXIA_LIVE_QUESTION_TESTS") != "1" {
		t.Skip("set GALAXIA_LIVE_QUESTION_TESTS=1 to run live CLI round-trip tests")
	}

	scratch := t.TempDir()
	localTarget := target.NewLocalTarget("local-live", scratch, nil)

	var gw struct {
		Addr string `json:"addr"`
	}
	if rawGW, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".config", "magpie", "gateway.json")); err == nil {
		_ = json.Unmarshal(rawGW, &gw)
	}
	magpieURL := strings.TrimRight(gw.Addr, "/")
	if magpieURL != "" && !strings.HasPrefix(magpieURL, "http") {
		magpieURL = "http://" + magpieURL
	}

	t.Run("claude-code-live", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		asked := false
		active, err := harness.NewClaudeRunner(nil).StartTurn(ctx, localTarget, harness.TurnRequest{
			TurnID:         "live-claude-q",
			Cwd:            scratch,
			Model:          "claude-haiku-5-5",
			PermissionMode: "bypassPermissions",
			Prompt:         "Use AskUserQuestion with 2 questions: 1) header 'Color', single-select options Red and Green; 2) header 'Fruits', multiSelect: true options Apple, Banana, Cherry. After I answer, repeat back my exact answers.",
		}, harness.Callbacks{
			OnQuestion: func(_ context.Context, req harness.QuestionRequest) (map[string][]string, bool, error) {
				asked = true
				ans := make(map[string][]string, len(req.Questions))
				for _, q := range req.Questions {
					if q.MultiSelect {
						ans[q.ID] = []string{"Apple", "Cherry"}
					} else {
						ans[q.ID] = []string{"Purple"}
					}
				}
				return ans, false, nil
			},
		})
		if err != nil {
			t.Fatalf("Claude StartTurn: %v", err)
		}
		out, err := active.Wait()
		if err != nil || out.ErrorMessage != "" || !asked {
			t.Fatalf("Claude live round-trip failed: asked=%v out=%+v err=%v", asked, out, err)
		}
		if !strings.Contains(out.FinalText, "Purple") || !strings.Contains(out.FinalText, "Apple") || !strings.Contains(out.FinalText, "Cherry") {
			t.Fatalf("Claude did not receive exact answers: %q", out.FinalText)
		}
		t.Logf("Claude live finalText: %s", strings.TrimSpace(out.FinalText))
	})

	liveModel := strings.TrimSpace(os.Getenv("GALAXIA_LIVE_MODEL"))
	if liveModel == "" {
		liveModel = "claude-haiku-5-5"
	}

	t.Run("codex-app-server-default-live", func(t *testing.T) {
		if magpieURL == "" {
			t.Skip("no local Magpie gateway configured")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		asked := false
		active, err := harness.NewCodexRunner(nil).StartTurn(ctx, localTarget, harness.TurnRequest{
			TurnID:         "live-codex-q",
			Cwd:            scratch,
			Mode:           "normal",
			Model:          liveModel,
			RouteKind:      protocol.RouteKindMagpie,
			RouteMeta:      harness.RouteMeta{BaseURL: magpieURL, ProviderModelID: liveModel},
			Effort:         protocol.EffortLow,
			PermissionMode: "bypassPermissions",
			Prompt:         "Invoke request_user_input right now with 1 question: id='color', header='Color', question='Which color?', options Red and Green. After I answer, state my chosen color.",
		}, harness.Callbacks{
			OnQuestion: func(_ context.Context, req harness.QuestionRequest) (map[string][]string, bool, error) {
				asked = true
				return map[string][]string{req.Questions[0].ID: {"Green"}}, false, nil
			},
		})
		if err != nil {
			t.Fatalf("Codex StartTurn: %v", err)
		}
		out, err := active.Wait()
		if err != nil || out.ErrorMessage != "" || !asked {
			t.Fatalf("Codex live round-trip failed: asked=%v out=%+v err=%v", asked, out, err)
		}
		if !strings.Contains(out.FinalText, "Green") {
			t.Fatalf("Codex did not receive exact answer: %q", out.FinalText)
		}
		t.Logf("Codex live finalText: %s", strings.TrimSpace(out.FinalText))
	})

	t.Run("opencode-acp-live", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		asked := false
		opencodeModel := strings.TrimSpace(os.Getenv("GALAXIA_LIVE_OPENCODE_MODEL"))
		if opencodeModel == "" {
			opencodeModel = "magpie/" + liveModel
		}
		active, err := harness.NewOpenCodeRunner(nil).StartTurn(ctx, localTarget, harness.TurnRequest{
			TurnID:         "live-opencode-q",
			Cwd:            scratch,
			Model:          opencodeModel,
			PermissionMode: "bypassPermissions",
			Prompt:         "Call the question tool with 2 questions: 1) header='Color', question='Pick color', options Red and Green (multiple: false); 2) header='Tags', question='Pick tags', options Fast and Safe (multiple: true). After I answer, repeat back my exact answers.",
		}, harness.Callbacks{
			OnQuestion: func(_ context.Context, req harness.QuestionRequest) (map[string][]string, bool, error) {
				asked = true
				ans := make(map[string][]string, len(req.Questions))
				for _, q := range req.Questions {
					if q.MultiSelect {
						ans[q.ID] = []string{"Fast", "Portable"}
					} else {
						ans[q.ID] = []string{"Indigo"}
					}
				}
				return ans, false, nil
			},
		})
		if err != nil {
			t.Fatalf("OpenCode StartTurn: %v", err)
		}
		out, err := active.Wait()
		if err != nil || out.ErrorMessage != "" || !asked {
			t.Fatalf("OpenCode live round-trip failed: asked=%v out=%+v err=%v", asked, out, err)
		}
		if !strings.Contains(out.FinalText, "Indigo") || !strings.Contains(out.FinalText, "Fast") || !strings.Contains(out.FinalText, "Portable") {
			t.Fatalf("OpenCode did not receive exact answers: %q", out.FinalText)
		}
		t.Logf("OpenCode live finalText: %s", strings.TrimSpace(out.FinalText))
	})
}
