package turn

// Steer sender (TON-332). Every steer records who sent it, so the transcript never has to guess
// from the text: Source for an agent, integration or schedule, FromPerson for a person. The
// sender travels with the steer into the harness (fold only same-sender steers), onto its
// turn_steered event and steer block, and across a hot-reload handoff to a draining peer.

import (
	"context"
	"regexp"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// steerSenderKey carries a forwarded steer's sender into SteerTurnWithAttachments on a draining
// peer (DrainServer.handleSteer), the way WithSteerIntent carries its intent.
type steerSenderKey struct{}

type steerSender struct {
	source *protocol.MessageSource
	person bool
}

// WithSteerSource records who sent a steer: source for an agent or integration, person=true when
// a person typed it (source nil). Read by SteerTurnWithAttachments and the peer handoff.
func WithSteerSource(ctx context.Context, source *protocol.MessageSource, person bool) context.Context {
	return context.WithValue(ctx, steerSenderKey{}, steerSender{source: source, person: person && source == nil})
}

// SteerSourceFrom returns the steer source recorded by WithSteerSource.
func SteerSourceFrom(ctx context.Context) *protocol.MessageSource {
	v, _ := ctx.Value(steerSenderKey{}).(steerSender)
	return v.source
}

// SteerFromPersonFrom reports whether WithSteerSource recorded a person as the sender.
func SteerFromPersonFrom(ctx context.Context) bool {
	v, _ := ctx.Value(steerSenderKey{}).(steerSender)
	return v.person
}

// steerFromPerson reports whether a steer was typed by a person. A source always means an
// agent, integration or schedule sent it. Otherwise the sender recorded by WithSteerSource wins
// (the API marks agent CLI calls; a forwarded steer keeps what the newer server decided); without
// one, a steer is a person's unless it arrives on an agent's turn token.
func steerFromPerson(ctx context.Context, source *protocol.MessageSource) bool {
	if source != nil {
		return false
	}
	if v, ok := ctx.Value(steerSenderKey{}).(steerSender); ok {
		return v.person
	}
	return auth.FromContext(ctx).Kind != auth.PrincipalTurn
}

// withSteerSender records the sender of a send that may become a steer, unless the caller (the
// API, a draining peer) already did. Server-initiated sends (AutoWake) are never a person's.
func withSteerSender(ctx context.Context, input StartTurnInput) context.Context {
	if _, ok := ctx.Value(steerSenderKey{}).(steerSender); ok {
		return ctx
	}
	return WithSteerSource(ctx, input.Source, !input.AutoWake && steerFromPerson(ctx, input.Source))
}

// sendSource is who sent input: its own Source, else the sender the caller recorded on ctx (the
// API records an agent's thread for its CLI calls, which carry the owner's identity).
func sendSource(ctx context.Context, input StartTurnInput) *protocol.MessageSource {
	if input.Source != nil {
		return input.Source
	}
	return SteerSourceFrom(ctx)
}

// rememberSteerPerson / steerPerson track which steer ids a person sent, so the turn_steered the
// harness emits when it consumes the steer carries FromPerson (like steerSources).
func (m *managedTurn) rememberSteerPerson(steerID string, person bool) {
	if m == nil || !person || strings.TrimSpace(steerID) == "" {
		return
	}
	m.steerMu.Lock()
	if m.steerPersons == nil {
		m.steerPersons = make(map[string]bool)
	}
	m.steerPersons[steerID] = true
	m.steerMu.Unlock()
}

func (m *managedTurn) forgetSteerPerson(steerID string) {
	if m == nil {
		return
	}
	m.steerMu.Lock()
	delete(m.steerPersons, steerID)
	m.steerMu.Unlock()
}

func (m *managedTurn) steerPerson(steerID string) bool {
	if m == nil {
		return false
	}
	m.steerMu.Lock()
	defer m.steerMu.Unlock()
	return m.steerPersons[strings.TrimSpace(steerID)]
}

// inboundHeaderRE matches the header line ton618 puts at the start of a message it delivers on
// someone's behalf: `[message from TH-n "title"]`, `[crew update]`, `[wake-up] …`, `[via lark · …]`.
var inboundHeaderRE = regexp.MustCompile(`^\[(message from \S+|crew update|issue comment|issue answer|automation|outcome check|outcome|wake-up|flow stale|server restart|via [^\s·\]]+)`)

// steerOrigin names who sent a steer, for folding: the person ("person:<userId>") or the agent,
// integration or schedule that delivered it ("thread:<id>", "crew_update:", "connector:…").
// Without a source or a person mark (an older peer forwarded it), the header stands in.
func steerOrigin(source *protocol.MessageSource, person bool, sender, text string) string {
	if source != nil {
		key := firstNonEmptyString(
			source.ThreadID, source.ThreadCode, source.IssueCode, source.AutomationID,
			source.OutcomeID, source.WakeupID,
		)
		if source.Kind == protocol.MessageSourceIssueComment && len(source.Items) > 0 {
			// Answers to several issues name no single one: the person and the issues tell them apart.
			key = source.Author
			for _, it := range source.Items {
				key += "/" + it.IssueCode
			}
		}
		if source.Kind == protocol.MessageSourceConnector {
			key = source.Via + "/" + source.ConversationID + "/" + source.Author
		}
		if source.Report != "" {
			key += "/" + string(source.Report) // messages with different marks stay apart (TON-357)
		}
		return string(source.Kind) + ":" + key
	}
	if !person {
		if m := inboundHeaderRE.FindStringSubmatch(strings.TrimSpace(text)); m != nil {
			return "header:" + m[1]
		}
	}
	return "person:" + strings.TrimSpace(sender)
}
