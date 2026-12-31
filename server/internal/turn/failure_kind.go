package turn

import (
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turnerror"
)

type turnFailureInput struct {
	Harness           protocol.HarnessID
	RouteKind         protocol.ModelRouteKind
	RouteMeta         harness.RouteMeta
	IsCloudMachine    bool
	UsedPlatformRelay bool
	// TargetName / WebSignIn: where the turn ran and whether it carried a web sign-in.
	TargetName string
	WebSignIn  bool
	Code       string
	Message    string
	Failure    harness.APIFailure
}

type turnFailureResult struct {
	Code      string
	Message   string
	Sanitized bool
	// Kind is what stopped the turn, ResetsAt when its limit ends (RFC 3339, "" = not known).
	Kind     turnerror.Kind
	ResetsAt string
}

// classifyTurnFailure gives a failed turn its code and message (classifyTurnFailureCode) and its kind
// (TON-618), which the page needs for a title and actions. The code stays as it was: old pages, stored
// turns and the retries of automations read it.
func classifyTurnFailure(in turnFailureInput) turnFailureResult {
	res := classifyTurnFailureCode(in)
	if res.Code != ErrorCodeUserGateway {
		// Our own code says enough. What a managed gateway said stays out of the page, its kind too.
		res.Kind = turnerror.OfCode(res.Code)
		return res
	}
	res.Kind = in.kind()
	res.ResetsAt = turnerror.ResetsAt(res.Kind, in.Failure.ResetsAt, in.Message, time.Now())
	return res
}

func (in turnFailureInput) kind() turnerror.Kind {
	return turnerror.Of(turnerror.Evidence{
		Status: in.Failure.Status,
		Types:  append(append([]string{}, in.Failure.Types...), in.Code),
		Text:   stripCLIWarnings(strings.TrimSpace(in.Message)),
	})
}

// reportedByProvider: the agent program says that a model call failed, whatever words it has for that.
func (in turnFailureInput) reportedByProvider() bool {
	return in.Failure.Status >= 400 ||
		turnerror.Of(turnerror.Evidence{Types: in.Failure.Types}) != turnerror.Unknown
}
