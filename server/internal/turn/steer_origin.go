package turn

// Steer origin (TON-332). The harness folds queued steers into one model input only when they
// come from the same sender, so the owner's message never rides inside a crew thread's
// "[message from TH-n]" frame or a wake-up. The origin is derived from the structured source;
// a steer forwarded to a draining older server loses that source, so the agent-facing header
// at the start of the text stands in for it.

import (
	"regexp"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// inboundHeaderRE matches the header line ton618 puts at the start of a message it delivers on
// someone's behalf: `[message from TH-n "title"]`, `[crew update]`, `[wake-up] …`, `[via lark · …]`.
var inboundHeaderRE = regexp.MustCompile(`^\[(message from \S+|crew update|issue comment|issue answer|automation|outcome check|outcome|wake-up|flow stale|via [^\s·\]]+)`)

// steerOrigin names who sent a steer: the person ("person:<userId>") or the agent, integration
// or schedule that delivered it ("thread:<id>", "crew_update", "connector:lark/<conv>/<author>", …).
func steerOrigin(source *protocol.MessageSource, sender, text string) string {
	if source != nil {
		key := firstNonEmptyString(
			source.ThreadID, source.ThreadCode, source.IssueCode, source.AutomationID,
			source.OutcomeID, source.WakeupID,
		)
		if source.Kind == protocol.MessageSourceConnector {
			key = source.Via + "/" + source.ConversationID + "/" + source.Author
		}
		return string(source.Kind) + ":" + key
	}
	if m := inboundHeaderRE.FindStringSubmatch(strings.TrimSpace(text)); m != nil {
		return "header:" + m[1]
	}
	return "person:" + strings.TrimSpace(sender)
}
