// Package turnerror says what kind of failure stopped a turn, so the page can name it and offer what
// helps (TON-618). What the provider reports as fields comes first: its HTTP status and error type.
// Text counts only without them, and what nothing shows stays Unknown: a wrong cause sends people the
// wrong way.
package turnerror

import (
	"regexp"
	"strconv"
	"strings"
)

// Kind is what stopped the turn. The web maps it to a title and actions (turn-error-model.ts).
type Kind string

const (
	Unknown Kind = "unknown"
	// UsageLimit: what the plan or key may use is used up. RateLimit: too many requests at once.
	UsageLimit Kind = "usage_limit"
	RateLimit  Kind = "rate_limit"
	// ProviderCredits: the person's own account with the provider has no money left.
	ProviderCredits Kind = "provider_credits"
	// ProviderUnavailable: busy, broken or not reachable.
	ProviderUnavailable Kind = "provider_unavailable"
	// ModelAccess: the account may not use this model. AccessDenied: a 403 for another reason, or none given.
	ModelAccess  Kind = "model_access"
	AccessDenied Kind = "access_denied"
	// ModelUnavailable: the provider doesn't serve this model.
	ModelUnavailable Kind = "model_unavailable"
	// Auth: the sign-in or key was rejected.
	Auth           Kind = "auth"
	ContextTooLong Kind = "context_too_long"
	// Declined: the provider's rules on content.
	Declined Kind = "declined"
)

// Evidence is what is known about a failure.
type Evidence struct {
	// Status is the HTTP status of the provider or gateway, 0 = not reported.
	Status int
	// Types are the error types and codes that the agent program or the provider gave, the most exact first.
	Types []string
	// Text is the provider's message.
	Text string
}

// exact types name one cause, whatever the status: gateways answer 400 for a model they don't have.
var exact = map[string]Kind{
	"usage_limit_reached": UsageLimit, "usagelimitexceeded": UsageLimit, "apikeyspendlimitexceeded": UsageLimit,
	"projectspendlimitexceeded": UsageLimit, "organizationspendlimitexceeded": UsageLimit, "insufficient_quota": UsageLimit,
	"quota_exceeded": UsageLimit, "quota_exhausted": UsageLimit, "provider.quota": UsageLimit, "provider.chatgpt-limit": UsageLimit,
	"provider.chatgpt-workspace-limit": UsageLimit, "provider.free-limit": UsageLimit,
	"billing_error": ProviderCredits, "provider_billing_error": ProviderCredits,
	"model_not_found": ModelUnavailable, "modelnotfound": ModelUnavailable,
	"context_length_exceeded": ContextTooLong, "prompt_too_long": ContextTooLong, "contextwindowexceeded": ContextTooLong,
	"request_too_large":        ContextTooLong,
	"content_policy_violation": Declined, "cyberpolicy": Declined, "biopolicy": Declined, "misalignmentpolicyviolation": Declined,
	"provider.content-filter": Declined,
}

// general types are read after the status: Claude Code says authentication_failed for a 403 too.
var general = map[string]Kind{
	"rate_limit": RateLimit, "rate_limit_error": RateLimit, "rate_limited": RateLimit, "ratelimitexceeded": RateLimit,
	"too_many_requests": RateLimit, "provider.rate-limit": RateLimit,
	"overloaded": ProviderUnavailable, "overloaded_error": ProviderUnavailable, "api_error": ProviderUnavailable,
	"server_error": ProviderUnavailable, "serveroverloaded": ProviderUnavailable, "internalservererror": ProviderUnavailable,
	"connection_failed": ProviderUnavailable, "httpconnectionfailed": ProviderUnavailable, "responsestreamconnectionfailed": ProviderUnavailable,
	"responsestreamdisconnected": ProviderUnavailable, "provider.internal": ProviderUnavailable,
	"upstream_error": ProviderUnavailable, "upstream_unavailable": ProviderUnavailable,
	"authentication_error": Auth, "authentication_failed": Auth, "unauthorized": Auth, "invalid_api_key": Auth, "provider.auth": Auth,
	"permission_error": AccessDenied,
}

// Of names the kind of a failed model call.
func Of(e Evidence) Kind {
	low := strings.ToLower(strings.TrimSpace(e.Text))
	// Claude Code reports its own computer going to sleep as a server error.
	if strings.Contains(low, "computer went to sleep") {
		return Unknown
	}
	status := e.Status
	if status == 0 {
		status = statusIn(low)
	}
	for _, t := range e.Types {
		if k, ok := exact[strings.ToLower(strings.TrimSpace(t))]; ok {
			return k
		}
	}
	if k := byStatus(status, low); k != "" {
		return k
	}
	for _, t := range e.Types {
		if k, ok := general[strings.ToLower(strings.TrimSpace(t))]; ok {
			return refine(k, low)
		}
	}
	if k := specificText(low); k != "" {
		return k
	}
	if status == 0 {
		return generalText(low)
	}
	return Unknown
}

// byStatus is "" when the status alone, with what the text adds to it, doesn't say why.
func byStatus(status int, low string) Kind {
	switch {
	case status == 429:
		return refine(RateLimit, low)
	case status == 402:
		return ProviderCredits
	case status == 413:
		return ContextTooLong
	case status == 401:
		return Auth
	case status == 403:
		return refine(AccessDenied, low)
	case status == 404 && strings.Contains(low, "model"):
		return ModelUnavailable
	case status == 408, status >= 500 && status < 600:
		return ProviderUnavailable
	}
	return ""
}

// refine tells apart what shares a status: a used-up plan from a burst, a model from the account.
func refine(k Kind, low string) Kind {
	switch k {
	case RateLimit:
		if hasAny(low, "usage limit", "usage_limit", "quota", "hit your limit", "hit your session limit", "hit your weekly limit", "spend limit", "spending limit") {
			return UsageLimit
		}
	case AccessDenied:
		switch {
		case modelRefused.MatchString(low):
			return ModelAccess
		case credentialRefused.MatchString(low):
			return Auth
		}
	}
	return k
}

var (
	modelRefused = regexp.MustCompile(`\bmodels?\b[^.\n]{0,80}\b(?:not allowed|not available|not enabled|not permitted|not have access|no access|not authorized|forbidden|denied)|(?:access to|access|use|allowed)\s+(?:to\s+)?(?:this|the|that)\s+model\b`)
	// A token is also what a model counts: "token quota is not enough" is no reason to sign in again.
	credentialRefused = regexp.MustCompile(`\b(?:oauth|bearer|x-api-key|(?:access|refresh) token|sign in|log in)\b|/login\b` +
		`|\b(?:invalid|expired|revoked|missing|incorrect|unknown)\s+(?:auth(?:entication|orization)?\s+)?(?:token|api[ _-]?key|credentials?)\b` +
		`|\b(?:token|api[ _-]?key|credentials?)\s+(?:(?:is|was|has|have|are)\s+)?(?:been\s+)?(?:invalid|not valid|expired|revoked|missing|incorrect|disabled)\b`)
	statusText = regexp.MustCompile(`(?:api error:|\bstatus(?: code)?:?|\bhttp(?: status)?|\bcode)\s+\(?([45]\d\d)\b|request rejected \(([45]\d\d)\)`)
)

// statusIn is the first status that the text names as one.
func statusIn(low string) int {
	m := statusText.FindStringSubmatch(low)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1] + m[2])
	return n
}

// specificText is wording that means one thing, also under a status that says nothing (400).
func specificText(low string) Kind {
	switch {
	case hasAny(low, "context_length_exceeded", "context length exceeded", "maximum context length", "prompt is too long", "input is too long",
		"too many tokens", "request_too_large", "request too large", "payload too large"):
		return ContextTooLong
	case hasAny(low, "content_policy", "content policy", "safety filter", "output blocked by content filtering", "safeguards flagged this message", "refused to serve this request based on the content"):
		return Declined
	case hasAny(low, "model_not_found", "requested model is not available", "there's an issue with the selected model", "is not available on the official gateway"):
		return ModelUnavailable
	case hasAny(low, "credit balance is too low", "billing_error", "payment required"):
		return ProviderCredits
	case hasAny(low, "insufficient_quota", "exceeded your current quota", "quota_exhausted", "usage limit has been reached", "you've hit your limit", "you’ve hit your usage limit", "you've hit your usage limit"):
		return UsageLimit
	}
	return ""
}

// generalText reads a message that came without any status.
func generalText(low string) Kind {
	switch {
	case hasAny(low, "rate_limit", "rate limit", "too many requests"):
		return refine(RateLimit, low)
	case hasAny(low, "permission_error", "403 forbidden"):
		return refine(AccessDenied, low)
	case hasAny(low, "invalid api key", "invalid_api_key", "invalid x-api-key", "missing api key", "authentication_error", "authentication failed",
		"failed to authenticate", "invalid token", "expired token", "token expired", "oauth token", "please run /login", "401 unauthorized"):
		return Auth
	case hasAny(low, "overloaded", "bad gateway", "service unavailable", "gateway timeout", "internal server error", "upstream_unavailable", "upstream_error",
		"connection error", "connection refused", "connection lost", "server error mid-response", "econnrefused", "econnreset", "etimedout", "enotfound",
		"ehostunreach", "enetunreach", "could not connect", "unable to connect", "failed to connect", "fetch failed", "network error", "socket hang up",
		"tls handshake", "dial tcp", "no such host", "request timed out", "stream timed out", "i/o timeout"):
		return ProviderUnavailable
	}
	return Unknown
}

func hasAny(s string, parts ...string) bool {
	for _, p := range parts {
		if strings.Contains(s, p) {
			return true
		}
	}
	return false
}
