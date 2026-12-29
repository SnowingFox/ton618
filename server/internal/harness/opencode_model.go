package harness

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// UnknownModelError: the agent program can't run the chosen model. The turn ends instead of running on another
// one (TON-531).
type UnknownModelError struct{ Program, Model string }

func (e *UnknownModelError) Error() string {
	return e.Program + " doesn't know the model " + e.Model
}

// OpenCodeProviderID is the provider entry that turns on a key, Magpie or Official use in OpenCode. OpenCode knows only the
// models of its own list, under its own names, and stays on its default model when it is asked for another. Our entry names
// the one model of the turn.
const OpenCodeProviderID = "ton618"

const openCodeDefaultContext, openCodeMaxOutput = 200_000, 32_000

// openCodeOwnEntry reports whether the route has an address, so OpenCode can use it through our entry.
func openCodeOwnEntry(req TurnRequest) bool {
	switch req.RouteKind {
	case protocol.RouteKindMagpie, protocol.RouteKindBYOK, protocol.RouteKindOfficial:
		return strings.TrimSpace(req.RouteMeta.BaseURL) != "" && EffectiveModelID(req) != ""
	}
	return false
}

// openCodeModel is the turn's model as OpenCode names it: "<provider>/<model>".
func openCodeModel(req TurnRequest) string {
	model := EffectiveModelID(req)
	if openCodeOwnEntry(req) {
		return OpenCodeProviderID + "/" + model
	}
	if model == "" || strings.Contains(model, "/") {
		return model
	}
	provider := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(req.RouteMeta.RouteID), "subscription:"))
	if provider != "claude" && provider != "codex" {
		provider = strings.ToLower(strings.TrimSpace(req.RouteMeta.Provider))
	}
	switch provider {
	case "claude", "anthropic":
		return "anthropic/" + model
	case "codex", "openai":
		return "openai/" + model
	}
	return model
}

// withOpenCodeEntry adds our provider entry with the turn's model to an OpenCode config ("" = none). A config that can't be
// read stays: OpenCode refuses the model then.
func withOpenCodeEntry(config string, req TurnRequest) string {
	cfg := map[string]any{}
	if strings.TrimSpace(config) != "" && (json.Unmarshal([]byte(config), &cfg) != nil || cfg == nil) {
		return config
	}
	pkg := openCodePackage(req)
	options := map[string]any{"baseURL": openCodeBaseURL(req, pkg)}
	inputs := []string{"text", "image"}
	if pkg != "@ai-sdk/openai-compatible" {
		inputs = append(inputs, "pdf")
	}
	if pkg == "@ai-sdk/openai" {
		options["setCacheKey"] = true
	}
	window := req.RouteMeta.ContextWindow
	if window <= 0 {
		window = openCodeDefaultContext
	}
	model := EffectiveModelID(req)
	providers, _ := cfg["provider"].(map[string]any)
	if providers == nil {
		providers = map[string]any{}
	}
	providers[OpenCodeProviderID] = map[string]any{
		"name":    OpenCodeProviderID,
		"npm":     pkg,
		"env":     []string{"OPENAI_API_KEY"}, // BuildRouteEnv puts the route's key there; it never goes into the config
		"options": options,
		"models": map[string]any{model: map[string]any{
			"name":       model,
			"attachment": true,
			"reasoning":  req.Effort != "",
			"modalities": map[string]any{"input": inputs, "output": []string{"text"}},
			"limit":      map[string]any{"context": window, "output": openCodeMaxOutput},
		}},
	}
	cfg["provider"] = providers
	// The small one writes titles: without it OpenCode takes a model of its own list.
	cfg["model"], cfg["small_model"] = openCodeModel(req), openCodeModel(req)
	out, err := json.Marshal(cfg)
	if err != nil {
		return config
	}
	return string(out)
}

// openCodePackage is OpenCode's client for the API format of the route. All three come with OpenCode.
func openCodePackage(req TurnRequest) string {
	provider, wire := strings.ToLower(strings.TrimSpace(req.RouteMeta.Provider)), strings.TrimSpace(req.RouteMeta.WireAPI)
	switch {
	case provider == "anthropic" || wire == "anthropic_messages":
		return "@ai-sdk/anthropic"
	case req.RouteKind != protocol.RouteKindBYOK || wire == "responses" || provider == "openai" && wire == "":
		return "@ai-sdk/openai"
	}
	return "@ai-sdk/openai-compatible"
}

var versionedPath = regexp.MustCompile(`/v\d+$`)

// openCodeBaseURL is the address the client adds "/messages", "/responses" or "/chat/completions" to.
func openCodeBaseURL(req TurnRequest, pkg string) string {
	base := strings.TrimRight(strings.TrimSpace(req.RouteMeta.BaseURL), "/")
	if versionedPath.MatchString(base) {
		return base
	}
	if req.RouteKind == protocol.RouteKindBYOK && pkg != "@ai-sdk/anthropic" {
		if u, err := url.Parse(base); err != nil || u.Path != "" {
			return base // an API under a path of its own, like ".../v1beta/openai"
		}
	}
	return base + "/v1"
}

// openCodeModelSet checks OpenCode's answer to the choice of the model. nil = it runs that model.
func openCodeModelSet(req TurnRequest, model string, raw json.RawMessage, err error) error {
	var refused *rpcError
	switch {
	case errors.As(err, &refused) && refused.Code != -32601: // -32601: a version that can't be asked; the fallback names the model
		return &UnknownModelError{Program: "OpenCode", Model: EffectiveModelID(req)}
	case err != nil:
		return fmt.Errorf("opencode acp model: %w", err)
	}
	var set struct {
		Options []struct {
			ID    string `json:"id"`
			Value any    `json:"currentValue"`
		} `json:"configOptions"`
	}
	_ = json.Unmarshal(raw, &set)
	for _, o := range set.Options {
		if o.ID == "model" && o.Value != model {
			return &UnknownModelError{Program: "OpenCode", Model: EffectiveModelID(req)}
		}
	}
	return nil
}

// openCodeError is the error of an event of `opencode run`: 2.x has the message at the top, 1.x under data.
type openCodeError struct {
	Message string `json:"message"`
	Type    any    `json:"type"`   // 2.x: "provider.rate-limit"
	Status  any    `json:"status"` // 2.x
	Data    struct {
		Message    string `json:"message"`
		StatusCode any    `json:"statusCode"`
	} `json:"data"`
}

func (e *openCodeError) failure() APIFailure {
	if e == nil {
		return APIFailure{}
	}
	return APIFailure{Status: max(fieldInt(e.Status), fieldInt(e.Data.StatusCode)), Types: []string{fieldString(e.Type)}}
}

func (e *openCodeError) text() string {
	if e == nil {
		return ""
	}
	return strings.TrimSpace(firstNonEmpty(e.Message, e.Data.Message))
}

var (
	openCodeLogError  = regexp.MustCompile(` error=("(?:[^"\\]|\\.)*")`)
	openCodeErrorName = regexp.MustCompile(`^[A-Za-z]+Error: `)
)

// openCodeReason is why a run gave no answer. 1.x writes the real reason only to its log, which stands in stderr between
// whatever else the program prints there.
func openCodeReason(event *openCodeError, stderr string) string {
	reason, logged, printed := event.text(), "", []string{}
	for _, line := range strings.Split(stderr, "\n") {
		if !strings.HasPrefix(line, "timestamp=") {
			printed = append(printed, line)
			continue
		}
		if m := openCodeLogError.FindStringSubmatch(line); m != nil && logged == "" && strings.Contains(line, " level=ERROR ") {
			_ = json.Unmarshal([]byte(m[1]), &logged)
		}
	}
	if logged = strings.TrimSpace(logged); logged != "" && (reason == "" || strings.HasPrefix(reason, "Unexpected server error")) {
		reason = openCodeErrorName.ReplaceAllString(logged, "")
	}
	if reason == "" {
		reason = strings.TrimSpace(strings.Join(printed, "\n"))
	}
	return truncateString(reason, 400)
}
