package officialgw

import (
	"encoding/json"
	"slices"
	"strings"
)

// What goes to the supply differs from what the caller sent: the model's name there, and for a call that costs us money
// nothing that could cost more than our price for it.

// openRouter is the prefix of targets that take OpenRouter's routing fields.
const openRouter = "openrouter/"

// paidExtras are request fields that choose another model, price or billed extra at the provider.
var paidExtras = []string{"models", "fallbacks", "route", "provider", "plugins", "preset", "service_tier", "speed",
	"web_search_options", "deferred_tools", "mcp_servers", "modalities", "image_config", "n"}

// paidTools are tools the provider runs itself, for a fee of its own.
var paidTools = []string{"openrouter:", "web_search", "web_fetch", "image_generation", "file_search", "code_interpreter", "code_execution", "mcp"}

// upstreamBody is the request for target. Streamed chat completions are asked for their usage, so the call can be metered.
func (c *call) upstreamBody(target string) []byte {
	var obj map[string]json.RawMessage
	if json.Unmarshal(c.body, &obj) != nil {
		return c.body
	}
	set := func(k string, v any) { obj[k], _ = json.Marshal(v) }
	set("model", target)
	if c.endpoint == "/chat/completions" && c.stream {
		set("stream_options", map[string]bool{"include_usage": true})
	}
	if c.billed {
		for _, k := range paidExtras {
			delete(obj, k)
		}
		dropPaidTools(obj)
		if strings.HasPrefix(target, openRouter) {
			// Only providers that cost no more than what we charge.
			in, out := c.model.Input, c.model.Output
			if long := c.model.AboveThreshold; long != nil && c.prompt > int64(c.model.ThresholdTokens) {
				in, out = long.Input, long.Output
			}
			set("provider", map[string]any{"max_price": map[string]float64{"prompt": in, "completion": out}})
		}
		if c.limit > 0 {
			c.limitOutput(obj, set)
		}
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return c.body
	}
	return out
}

// minThinking is the smallest thinking budget the Messages API takes.
const minThinking = 1_024

// limitOutput bounds the answer, and the thinking that has to fit into it.
func (c *call) limitOutput(obj map[string]json.RawMessage, set func(string, any)) {
	switch c.endpoint {
	case "/responses":
		set("max_output_tokens", c.limit)
	case "/chat/completions":
		delete(obj, "max_completion_tokens")
		set("max_tokens", c.limit)
	default:
		set("max_tokens", c.limit)
		var thinking map[string]any
		if json.Unmarshal(obj["thinking"], &thinking) == nil {
			if budget, ok := thinking["budget_tokens"].(float64); ok && int64(budget) >= c.limit {
				if thinking["budget_tokens"] = c.limit / 2; c.limit/2 >= minThinking {
					set("thinking", thinking)
				} else {
					delete(obj, "thinking") // too little for it; the model answers without
				}
			}
		}
	}
}

func dropPaidTools(obj map[string]json.RawMessage) {
	var tools []json.RawMessage
	if json.Unmarshal(obj["tools"], &tools) != nil || len(tools) == 0 {
		return
	}
	kept := slices.DeleteFunc(slices.Clone(tools), func(raw json.RawMessage) bool {
		var t struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal(raw, &t)
		return slices.ContainsFunc(paidTools, func(p string) bool { return strings.HasPrefix(t.Type, p) })
	})
	switch len(kept) {
	case len(tools):
	case 0:
		delete(obj, "tools")
		delete(obj, "tool_choice")
	default:
		obj["tools"], _ = json.Marshal(kept)
	}
}

// imageTokens is what an image counts, whatever its size in bytes.
const imageTokens = 2_000

// promptTokens estimates the input of a request: a token for 3 bytes of text.
func promptTokens(body []byte) int64 {
	var v any
	if json.Unmarshal(body, &v) != nil {
		return int64(len(body)) / 3
	}
	var text, images int64
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case string:
			if strings.HasPrefix(v, "data:image/") {
				images++
				return
			}
			text += int64(len(v))
		case []any:
			for _, x := range v {
				walk(x)
			}
		case map[string]any:
			if kind, _ := v["media_type"].(string); strings.HasPrefix(kind, "image/") {
				images++
				return
			}
			for k, x := range v {
				text += int64(len(k)) + 4
				walk(x)
			}
		default:
			text += 4
		}
	}
	walk(v)
	return text/3 + images*imageTokens
}
