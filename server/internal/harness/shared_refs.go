package harness

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A message can hand over another message or a Drive file (TON-428). It holds only where that is, never a text, a
// name or bytes: whoever reads the message reads the source, with their own rights on it at that moment.
const (
	KindQuote     = "quote" // Ref: "<thread id>:<message ref>"
	KindDriveFile = "drive" // Ref: "<captain id>:<entry id>:<version>"
)

var (
	quoteRefRE = regexp.MustCompile(`^([A-Za-z0-9-]+):([A-Za-z0-9-]+(?:/[A-Za-z0-9_.-]+)?)$`)
	driveRefRE = regexp.MustCompile(`^([A-Za-z0-9-]+):([A-Za-z0-9-]+):([0-9]+)$`)
)

// IsSharedRef reports whether an attachment only says where something is.
func IsSharedRef(kind string) bool { return kind == KindQuote || kind == KindDriveFile }

// QuoteRef is the attachment for one message of a thread.
func QuoteRef(threadID, messageRef string) protocol.TurnAttachment {
	return protocol.TurnAttachment{ID: "quote:" + messageRef, Kind: KindQuote, Name: "Quoted message", Ref: threadID + ":" + messageRef}
}

// DriveRef is the attachment for one version of a file in a captain's Drive.
func DriveRef(captainID, entryID string, version int) protocol.TurnAttachment {
	return protocol.TurnAttachment{ID: fmt.Sprintf("drive:%s:%d", entryID, version), Kind: KindDriveFile, Name: "Drive file", Ref: fmt.Sprintf("%s:%s:%d", captainID, entryID, version)}
}

// sharedRefHint tells the agent how to read it with its own token. Empty for a ref that is none.
func sharedRefHint(att protocol.TurnAttachment) string {
	switch att.Kind {
	case KindQuote:
		if m := quoteRefRE.FindStringSubmatch(att.Ref); m != nil {
			return fmt.Sprintf("- a message: `ton threads chat %s --ref %s` (with `-o <dir>` also its images and files)", m[1], m[2])
		}
	case KindDriveFile:
		if m := driveRefRE.FindStringSubmatch(att.Ref); m != nil {
			return fmt.Sprintf("- a Drive file: `ton drive get --captain %s --entry %s --rev %s -o \"$(mktemp -d)/\"`", m[1], m[2], m[3])
		}
	}
	return ""
}

// SharedRefsText lists what a message hands over, "" when nothing.
func SharedRefsText(atts []protocol.TurnAttachment) string {
	var lines []string
	for _, a := range atts {
		if hint := sharedRefHint(a); hint != "" {
			lines = append(lines, hint)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "Handed over with this message (read each one before you start):\n" + strings.Join(lines, "\n")
}
