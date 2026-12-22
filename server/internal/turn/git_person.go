package turn

import (
	"context"
	"errors"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// threadReader is the part of Store that GitPerson reads.
type threadReader interface {
	GetThread(ctx context.Context, id string) (protocol.Thread, error)
}

// GitPerson is the ton618 user whose own GitHub or GitLab access a turn uses to check, clone,
// fetch, push and open pull requests (TON-371). "" means nobody: the turn then gets no account,
// never someone else's.
//
//   - an automation's runs, and a thread one started: the person the automation runs as, never
//     whoever triggered it;
//   - a captain, the integration threads that speak for it and its crew: the captain's owner,
//     whoever sends the message;
//   - a workstream (a captain its members share): the person who sent the message. Its crew keep
//     the person whose message started them, and a turn their report starts is that person's too.
//     A turn nobody's message started is the creator's;
//   - any other thread: the sender, else the thread's owner;
//   - a side thread: as in its parent, except that its own creator stands in when nobody sent it.
//
// Only Git follows this rule. Model routes, personal MCP servers and the ton CLI keep acting as
// TurnActingUser.
func GitPerson(ctx context.Context, threads threadReader, thread protocol.Thread, senderUserID string, source *protocol.MessageSource) string {
	if parentID := strings.TrimSpace(thread.ParentThreadID); parentID != "" {
		parent, err := threads.GetThread(ctx, parentID)
		if err != nil || parent.WorkspaceID != thread.WorkspaceID || strings.TrimSpace(parent.ParentThreadID) != "" {
			return ""
		}
		return GitPerson(ctx, threads, parent, TurnActingUser(thread, senderUserID), nil)
	}
	owner := strings.TrimSpace(thread.CreatedByUserID)
	if strings.TrimSpace(thread.AutomationID) != "" {
		return owner
	}
	if source != nil && source.Kind == protocol.MessageSourceAutomation && strings.TrimSpace(senderUserID) != "" {
		return strings.TrimSpace(senderUserID)
	}
	if protocol.IsWorkstream(thread) {
		if sender := strings.TrimSpace(senderUserID); sender != "" {
			return sender
		}
		if p := crewReportPerson(ctx, threads, thread, source); p != "" {
			return p
		}
		return owner
	}
	if thread.IsCaptain {
		return owner
	}
	for _, id := range []string{thread.IntegrationBotID, thread.CaptainID} {
		if id = strings.TrimSpace(id); id == "" {
			continue
		}
		captain, err := threads.GetThread(ctx, id)
		if errors.Is(err, db.ErrNotFound) {
			continue // the captain was deleted: an ordinary thread now
		}
		if err != nil {
			// Whose access applies can't be told: use nobody's.
			return ""
		}
		if captain.WorkspaceID != thread.WorkspaceID || !captain.IsCaptain {
			continue // a thread started by an ordinary thread is not crew
		}
		if protocol.IsWorkstream(captain) {
			return owner
		}
		return strings.TrimSpace(captain.CreatedByUserID)
	}
	return TurnActingUser(thread, senderUserID)
}

// crewReportPerson is the one person whose crew a crew report is about ("" when it isn't a crew
// report, or is about several people's crew).
func crewReportPerson(ctx context.Context, threads threadReader, workstream protocol.Thread, source *protocol.MessageSource) string {
	if source == nil || source.Kind != protocol.MessageSourceCrewUpdate {
		return ""
	}
	person := ""
	for _, item := range source.Items {
		crew, err := threads.GetThread(ctx, item.ThreadID)
		if err != nil || crew.WorkspaceID != workstream.WorkspaceID {
			return ""
		}
		p := strings.TrimSpace(crew.CreatedByUserID)
		if p == "" || (person != "" && p != person) {
			return ""
		}
		person = p
	}
	return person
}
