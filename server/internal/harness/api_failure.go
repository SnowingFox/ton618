package harness

import (
	"encoding/json"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// APIFailure is a failed model call as the agent program reports it: fields, not text. All empty when
// the program is older or the failure was none of the provider's.
type APIFailure struct {
	// Status is the HTTP status of the provider or gateway.
	Status int
	// Types are error types, the provider's own first.
	Types []string
	// ResetsAt is when the used-up limit ends (RFC 3339).
	ResetsAt string
}

// claudeAPIError is what a Claude Code turn knows about its failed model call.
type claudeAPIError struct {
	// syntheticAPIErrorCode and syntheticAPIErrorText are from the message that stands for the failed answer.
	syntheticAPIErrorCode string
	syntheticAPIErrorText string
	failure               APIFailure
	// limitResetsAt is when the last reported used-up limit ends.
	limitResetsAt string
}

// fieldString and fieldInt read a field of an agent program that is of another type in some version.
func fieldString(v any) string { s, _ := v.(string); return s }

func fieldInt(v any) int { n, _ := v.(float64); return int(n) }

// codexErrorInfo reads codexErrorInfo of Codex: a name, or one name with a status under it.
func codexErrorInfo(raw json.RawMessage) APIFailure {
	var name string
	if json.Unmarshal(raw, &name) == nil && name != "" {
		return APIFailure{Types: []string{name}}
	}
	var info map[string]struct {
		HTTPStatusCode int `json:"httpStatusCode"`
	}
	if json.Unmarshal(raw, &info) != nil {
		return APIFailure{}
	}
	var out APIFailure
	for name, v := range info {
		out.Types, out.Status = append(out.Types, name), v.HTTPStatusCode
	}
	return out
}

// usedUpUntil is when the last of the used-up windows opens again.
func usedUpUntil(windows []protocol.QuotaWindow) string {
	latest := ""
	for _, w := range windows {
		// Several windows can share one "rejected": then only the full ones count.
		usedUp := w.UsedPercent >= 100 || len(windows) == 1 && w.Status == "rejected"
		if usedUp && w.ResetsAt > latest { // RFC 3339 in UTC sorts by time
			latest = w.ResetsAt
		}
	}
	return latest
}
