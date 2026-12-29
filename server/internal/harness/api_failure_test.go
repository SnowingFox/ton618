package harness

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestCodexErrorInfo(t *testing.T) {
	for raw, want := range map[string]APIFailure{
		`"usageLimitExceeded"`: {Types: []string{"usageLimitExceeded"}},
		`{"responseTooManyFailedAttempts":{"httpStatusCode":429}}`: {Status: 429, Types: []string{"responseTooManyFailedAttempts"}},
		`{"httpConnectionFailed":{"httpStatusCode":null}}`:         {Types: []string{"httpConnectionFailed"}},
		`{"activeTurnNotSteerable":{"turnKind":"review"}}`:         {Types: []string{"activeTurnNotSteerable"}},
		`null`: {}, ``: {}, `7`: {},
	} {
		if got := codexErrorInfo(json.RawMessage(raw)); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v, want %+v", raw, got, want)
		}
	}
}

func TestUsedUpUntil(t *testing.T) {
	const five, week = "2026-12-29T15:00:00Z", "2027-01-02T00:00:00Z"
	for name, tc := range map[string]struct {
		windows []protocol.QuotaWindow
		want    string
	}{
		"only the full one":           {[]protocol.QuotaWindow{{UsedPercent: 100, ResetsAt: five}, {UsedPercent: 40, ResetsAt: week}}, five},
		"both full: the later":        {[]protocol.QuotaWindow{{UsedPercent: 100, ResetsAt: five}, {UsedPercent: 100, ResetsAt: week}}, week},
		"rejected without a number":   {[]protocol.QuotaWindow{{Status: "rejected", ResetsAt: five}}, five},
		"one status for both windows": {[]protocol.QuotaWindow{{Status: "rejected", UsedPercent: 100, ResetsAt: five}, {Status: "rejected", UsedPercent: 3, ResetsAt: week}}, five},
		"nothing used up":             {[]protocol.QuotaWindow{{Status: "allowed", UsedPercent: 90, ResetsAt: five}}, ""},
	} {
		if got := usedUpUntil(tc.windows); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

func TestOpenCodeFailure(t *testing.T) {
	for raw, want := range map[string]APIFailure{
		`{"type":"provider.rate-limit","message":"please wait","status":429}`:       {Status: 429, Types: []string{"provider.rate-limit"}},
		`{"name":"APIError","data":{"message":"nope","statusCode":401}}`:            {Status: 401, Types: []string{""}},
		`{"name":"UnknownError","type":7,"status":"no","data":{"message":"hello"}}`: {Types: []string{""}},
	} {
		var e openCodeError
		if err := json.Unmarshal([]byte(raw), &e); err != nil || e.text() == "" {
			t.Fatalf("%s: %v, text %q", raw, err, e.text())
		}
		if got := e.failure(); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v, want %+v", raw, got, want)
		}
	}
}
