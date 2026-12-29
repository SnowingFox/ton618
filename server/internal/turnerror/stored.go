package turnerror

import (
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/quotareset"
)

// ofCode are the codes of ours that have a kind. All others say more than a kind does, and the page
// has its own words for them.
var ofCode = map[string]Kind{
	"gateway_connection_error": ProviderUnavailable, "rate_limited": RateLimit, "provider_error": ProviderUnavailable,
	"provider_billing_error": ProviderCredits, "upstream_auth_failed": Auth, "gateway_auth_error": Auth,
	"context_length_exceeded": ContextTooLong, "prompt_too_long": ContextTooLong, "content_policy_violation": Declined,
	"model_not_found": ModelUnavailable,
}

// userGateway is turn.ErrorCodeUserGateway: any failure of the person's own route, so the message decides.
const userGateway = "user_gateway_error"

// OfCode is the kind that one of our codes stands for.
func OfCode(code string) Kind {
	if k, ok := ofCode[strings.ToLower(strings.TrimSpace(code))]; ok {
		return k
	}
	return Unknown
}

// FillStored gives an error block that was stored before kinds existed its kind, as far as its code and
// message tell. The times in the message count from when it was written.
func FillStored(b *protocol.ChatBlock) {
	if b.Kind != protocol.BlockKindError || b.ErrorKind != "" {
		return
	}
	kind := OfCode(b.Code)
	if strings.EqualFold(b.Code, userGateway) {
		kind = Of(Evidence{Text: b.Message})
	}
	b.ErrorKind = string(kind)
	if at, err := time.Parse(time.RFC3339Nano, b.CreatedAt); err == nil && b.ResetsAt == "" {
		b.ResetsAt = ResetsAt(kind, "", b.Message, at)
	}
}

// ResetsAt is when a limit ends, RFC 3339: what the provider reported as a field, else what its message
// says beyond doubt, else "".
func ResetsAt(kind Kind, reported, text string, now time.Time) string {
	if kind != UsageLimit && kind != RateLimit {
		return ""
	}
	if at, err := time.Parse(time.RFC3339Nano, reported); err == nil && at.After(now) {
		return at.UTC().Format(time.RFC3339)
	}
	if at, ok := quotareset.Certain(text, now); ok {
		return at.Format(time.RFC3339)
	}
	return ""
}
