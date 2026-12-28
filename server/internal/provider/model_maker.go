package provider

import (
	"regexp"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// makerAliases maps known catalog maker / provider ids and aliases to canonical maker ids.
var makerAliases = map[string]string{
	"anthropic":  "anthropic",
	"claude":     "anthropic",
	"openai":     "openai",
	"google":     "google",
	"gemini":     "google",
	"xai":        "xai",
	"x-ai":       "xai",
	"x.ai":       "xai",
	"grok":       "xai",
	"deepseek":   "deepseek",
	"qwen":       "qwen",
	"alibaba":    "qwen",
	"tongyi":     "qwen",
	"dashscope":  "qwen",
	"kimi":       "kimi",
	"moonshot":   "kimi",
	"moonshotai": "kimi",
	"zai":        "zai",
	"z-ai":       "zai",
	"z.ai":       "zai",
	"zhipu":      "zai",
	"zhipuai":    "zai",
	"glm":        "zai",
	"chatglm":    "zai",
	"bigmodel":   "zai",
	"minimax":    "minimax",
	"mistral":    "mistral",
	"mistralai":  "mistral",
	"cursor":     "cursor",
}

var (
	reAnthropicMaker = regexp.MustCompile(`claude|anthropic|\bopus\b|opus[-\s]?\d|sonnet|haiku|\bfable\b`)
	reOpenAICompat   = regexp.MustCompile(`openai[-_]compat(?:ible)?`)
	reOpenAIMaker    = regexp.MustCompile(`gpt|openai|codex|chatgpt|(?:^|[\s\-_/.@])o[1-9](?:$|[\s\-_/.@])`)
	reGoogleMaker    = regexp.MustCompile(`gemini|gemma|google`)
	reXAIMaker       = regexp.MustCompile(`grok|\bxai\b|x-ai|x\.ai`)
	reQwenMaker      = regexp.MustCompile(`qwen|qwq|tongyi|dashscope`)
	reKimiMaker      = regexp.MustCompile(`kimi|moonshot`)
	reZAIMaker       = regexp.MustCompile(`glm|\bzai\b|z-ai|z\.ai|zhipu`)
	reMistralMaker   = regexp.MustCompile(`mistral|codestral|devstral|magistral`)
	reCursorMaker    = regexp.MustCompile(`\bcomposer\b|\bmuse\b|\bcursor\b`)
)

// NormalizeModelMaker canonicalizes an explicit maker or provider id to one of the known
// model makers, or returns "" if raw is not a recognized maker.
func NormalizeModelMaker(raw string) string {
	key := strings.ToLower(strings.TrimSpace(raw))
	if key == "" {
		return ""
	}
	return makerAliases[key]
}

// InferModelMaker returns the canonical maker id ("anthropic", "openai", "google", "deepseek",
// "xai", "qwen", "kimi", "zai", "minimax", "mistral", "cursor") from a model name or id, even
// when prefixed with an arbitrary route or proxy prefix (e.g. "proxy/gemini-4-neon" -> "google",
// "gateway/deepseek-v4.1-flash" -> "deepseek", "relay/glm-5.3" -> "zai", "relay/kimi-k3" -> "kimi").
// Returns "" when the maker cannot be inferred.
func InferModelMaker(nameOrID string) string {
	m := strings.ToLower(strings.TrimSpace(nameOrID))
	if m == "" {
		return ""
	}
	parts := strings.Split(m, "/")
	tail := strings.TrimSpace(parts[len(parts)-1])
	if maker := inferMakerFromSegment(tail); maker != "" {
		return maker
	}
	// Model segment did not identify a family; check route/vendor prefixes from closest to outermost
	// using exact maker aliases so generic gateway prefixes (e.g. "openai-compatible") do not match.
	for i := len(parts) - 2; i >= 0; i-- {
		if maker := NormalizeModelMaker(parts[i]); maker != "" {
			return maker
		}
	}
	return ""
}

func inferMakerFromSegment(s string) string {
	if s == "" {
		return ""
	}
	cleaned := reOpenAICompat.ReplaceAllString(s, "")
	switch {
	case reAnthropicMaker.MatchString(cleaned):
		return "anthropic"
	case reOpenAIMaker.MatchString(cleaned):
		return "openai"
	case reGoogleMaker.MatchString(cleaned):
		return "google"
	case strings.Contains(cleaned, "deepseek"):
		return "deepseek"
	case reXAIMaker.MatchString(cleaned):
		return "xai"
	case reQwenMaker.MatchString(cleaned):
		return "qwen"
	case reKimiMaker.MatchString(cleaned):
		return "kimi"
	case reZAIMaker.MatchString(cleaned):
		return "zai"
	case strings.Contains(cleaned, "minimax"):
		return "minimax"
	case reMistralMaker.MatchString(cleaned):
		return "mistral"
	case reCursorMaker.MatchString(cleaned):
		return "cursor"
	default:
		return ""
	}
}

// fillModelMaker populates e.Maker when it is empty or not a known maker, leaving existing
// explicit known makers (such as Official catalog's "moonshotai") unchanged.
func fillModelMaker(e *protocol.ModelCatalogEntry) {
	if e == nil {
		return
	}
	if NormalizeModelMaker(e.Maker) != "" {
		return
	}
	for _, candidate := range []string{e.ProviderModelID, e.Key, e.Name} {
		if maker := InferModelMaker(candidate); maker != "" {
			e.Maker = maker
			return
		}
	}
	if maker := NormalizeModelMaker(e.Provider); maker != "" {
		e.Maker = maker
	}
}
