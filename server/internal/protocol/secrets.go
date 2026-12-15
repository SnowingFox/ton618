package protocol

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
)

// SecretMaskPrefix starts every masked secret value in API responses ("••••wxyz"). Real
// header and environment values never start with it (it is not valid in an HTTP header).
const SecretMaskPrefix = "••••"

// secretMaskTailMin is the shortest value whose last four characters are shown; shorter
// values are masked completely so the tail is never a large share of the secret.
const secretMaskTailMin = 12

// MaskSecret returns the client-facing form of a stored secret: the mask prefix plus the
// last four characters for long values, the bare prefix for short ones, "" for "". A value
// that is already masked is returned unchanged, so masking twice is harmless.
func MaskSecret(v string) string {
	if v == "" || IsMaskedSecret(v) {
		return v
	}
	r := []rune(v)
	if len(r) < secretMaskTailMin {
		return SecretMaskPrefix
	}
	return SecretMaskPrefix + string(r[len(r)-4:])
}

// IsMaskedSecret reports whether v is a masked value from MaskSecret.
func IsMaskedSecret(v string) bool { return strings.HasPrefix(v, SecretMaskPrefix) }

// MaskSecretMap masks every value of m (names stay readable). Nil stays nil.
func MaskSecretMap(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = MaskSecret(v)
	}
	return out
}

// HasMaskedSecret reports whether any value of m is a masked value.
func HasMaskedSecret(m map[string]string) bool {
	for _, v := range m {
		if IsMaskedSecret(v) {
			return true
		}
	}
	return false
}

// SecretMapError is returned by MergeSecretMap when an edited map carries a masked value
// that does not stand for the stored value of the same name.
type SecretMapError struct{ Name string }

func (e *SecretMapError) Error() string {
	return fmt.Sprintf("%q has a hidden value that doesn't match the saved one; type the value again", e.Name)
}

// MergeSecretMap applies an edited map of write-only values to the stored one. Clients only
// ever see masked values, so an entry whose value equals the mask of the stored value under
// the same name keeps the stored value ("unchanged"); any other value replaces it, and names
// left out are removed. A masked value that does not match the stored one is an error.
func MergeSecretMap(stored, edited map[string]string) (map[string]string, error) {
	if edited == nil {
		return nil, nil
	}
	out := make(map[string]string, len(edited))
	names := make([]string, 0, len(edited))
	for k := range edited {
		names = append(names, k)
	}
	sort.Strings(names) // deterministic error for the same input
	for _, k := range names {
		v := edited[k]
		if !IsMaskedSecret(v) {
			out[k] = v
			continue
		}
		prev, ok := stored[k]
		if !ok || prev == "" || MaskSecret(prev) != v {
			return nil, &SecretMapError{Name: k}
		}
		out[k] = prev
	}
	return out, nil
}

// SameOrigin reports whether two URLs share scheme, host and port (default ports included).
// Stored credentials are only ever sent to the origin they were saved for.
func SameOrigin(a, b string) bool {
	ua, errA := url.Parse(strings.TrimSpace(a))
	ub, errB := url.Parse(strings.TrimSpace(b))
	if errA != nil || errB != nil || ua.Host == "" || ub.Host == "" {
		return false
	}
	return strings.EqualFold(ua.Scheme, ub.Scheme) &&
		strings.EqualFold(ua.Hostname(), ub.Hostname()) &&
		originPort(ua) == originPort(ub)
}

func originPort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return "443"
	case "http":
		return "80"
	}
	return ""
}

// MarshalJSON masks custom header values: they often carry the gateway credential
// (Authorization, x-api-key, api-key, cf-aig-authorization) and every member can list
// providers. The raw APIKey is never serialized (json:"-").
func (p ProviderConfig) MarshalJSON() ([]byte, error) {
	type wire ProviderConfig
	out := wire(p)
	out.Headers = MaskSecretMap(p.Headers)
	return json.Marshal(out)
}

// MarshalJSON masks environment and header values: MCP tokens (LINEAR_API_KEY,
// GITHUB_TOKEN, Authorization) live there and shared servers are listed to every member.
func (m MCPServer) MarshalJSON() ([]byte, error) {
	type wire MCPServer
	out := wire(m)
	out.Env = MaskSecretMap(m.Env)
	out.Headers = MaskSecretMap(m.Headers)
	return json.Marshal(out)
}

// MarshalJSON masks environment values, which are returned to every workspace member and
// in realtime events. The daemon wire protocol carries the real values through its own
// method-less type (node.WireTarget).
func (t ExecutionTarget) MarshalJSON() ([]byte, error) {
	type wire ExecutionTarget
	out := wire(t)
	out.Env = MaskSecretMap(t.Env)
	return json.Marshal(out)
}
