package turn

import (
	"strings"

	"github.com/SnowingFox/ton618/server/internal/bothome"
)

// BotFilesChangedMarker starts the prompt prefix that carries edited bot workspace file text.
const BotFilesChangedMarker = "[ton618: your SOUL.md/MEMORY.md changed]"

// BotFilesChangedPrefix tells a resumed session that SOUL.md and/or MEMORY.md changed since its
// last turn (system instructions only reach some harnesses on a session's first turn).
func BotFilesChangedPrefix(soulChanged, memoryChanged bool, soul, memory string) string {
	return botFilesChangedPrefixAll(botFileChanges{soul: soulChanged, memory: memoryChanged}, soul, memory, "", "")
}

func botFilesChangedPrefixAll(ch botFileChanges, soul, memory, crewRules, notes string) string {
	return botFilesChangedPrefixAllMode(ch, soul, memory, crewRules, notes, false)
}

func botFilesChangedPrefixAllMode(ch botFileChanges, soul, memory, crewRules, notes string, structuredMemory bool) string {
	var names []string
	if ch.soul {
		names = append(names, bothome.SoulFile)
	}
	if ch.memory {
		if structuredMemory {
			names = append(names, "Memory")
		} else {
			names = append(names, bothome.MemoryFile)
		}
	}
	if ch.crewRules {
		names = append(names, bothome.CrewRulesFile)
	}
	if ch.notes {
		names = append(names, bothome.NotesFile)
	}
	if len(names) == 0 {
		return ""
	}
	var which string
	switch len(names) {
	case 1:
		which = names[0]
	case 2:
		which = names[0] + " and " + names[1]
	default:
		which = strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
	}
	var sb strings.Builder
	sb.WriteString(BotFilesChangedMarker + " Your " + which + " changed since your last turn; this copy replaces the one you started with.\n")
	if ch.soul {
		s := strings.TrimSpace(soul)
		if s == "" {
			s = "(empty)"
		}
		sb.WriteString("\n## SOUL.md\n\n" + s + "\n")
	}
	if ch.memory {
		if structuredMemory {
			sb.WriteString("\n## Memory\n\n" + QuotedStructuredMemory(memory) + "\n")
		} else {
			sb.WriteString("\n## MEMORY.md\n\n" + QuotedBotMemory(memory) + "\n")
		}
	}
	if ch.crewRules {
		cr := strings.TrimSpace(crewRules)
		if cr == "" {
			cr = "(empty)"
		}
		sb.WriteString("\n## CREW.md\n\n" + cr + "\n")
	}
	if ch.notes {
		nt := strings.TrimSpace(notes)
		if nt == "" {
			nt = "(empty)"
		}
		sb.WriteString("\n## NOTES.md\n\n" + nt + "\n")
	}
	sb.WriteString("\n---\n\n")
	return sb.String()
}
