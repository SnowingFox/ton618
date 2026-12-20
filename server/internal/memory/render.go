package memory

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	// DefaultPreambleMaxChars bounds the structured memory block injected into a captain's
	// preamble (~3,000 tokens at ~4 chars/token).
	DefaultPreambleMaxChars = 12000
	// DefaultPreambleMaxEntries bounds the number of memory entries injected upfront.
	DefaultPreambleMaxEntries = 60
)

// PreambleBudget controls how much memory is injected into a captain's preamble.
type PreambleBudget struct {
	MaxChars   int
	MaxEntries int
}

// DefaultBudget returns the production preamble memory budget.
func DefaultBudget() PreambleBudget {
	return PreambleBudget{
		MaxChars:   DefaultPreambleMaxChars,
		MaxEntries: DefaultPreambleMaxEntries,
	}
}

// FormatPreamble selects active entries (pinned first, then newest updated_at) within the budget
// and formats them as a concise markdown list for injection into the captain preamble.
func FormatPreamble(entries []protocol.CaptainMemory, budget PreambleBudget) (string, int, int) {
	return FormatPreambleWithTotal(entries, 0, budget)
}

// FormatPreambleWithTotal is FormatPreamble when the caller knows the exact total active entry
// count (e.g. when entries is a top-N database slice), so the omission footer stays exact.
func FormatPreambleWithTotal(entries []protocol.CaptainMemory, totalActive int, budget PreambleBudget) (string, int, int) {
	if budget.MaxChars <= 0 {
		budget.MaxChars = DefaultPreambleMaxChars
	}
	if budget.MaxEntries <= 0 {
		budget.MaxEntries = DefaultPreambleMaxEntries
	}

	active := make([]protocol.CaptainMemory, 0, len(entries))
	for _, e := range entries {
		if e.Archived {
			continue
		}
		if strings.TrimSpace(e.Text) == "" {
			continue
		}
		active = append(active, e)
	}
	if len(active) == 0 {
		return "", 0, 0
	}

	// Deterministic priority: pinned first, then most recently updated, then newest created, then ID.
	sort.SliceStable(active, func(i, j int) bool {
		if active[i].Pinned != active[j].Pinned {
			return active[i].Pinned
		}
		if active[i].UpdatedAt != active[j].UpdatedAt {
			return active[i].UpdatedAt > active[j].UpdatedAt
		}
		if active[i].CreatedAt != active[j].CreatedAt {
			return active[i].CreatedAt > active[j].CreatedAt
		}
		return active[i].ID < active[j].ID
	})

	// Reserve space for the optional omission footer line.
	const footerReserve = 120
	charLimit := budget.MaxChars
	if charLimit > footerReserve {
		charLimit -= footerReserve
	}

	var (
		lines    []string
		used     int
		included int
	)

	for _, e := range active {
		if included >= budget.MaxEntries {
			break
		}
		line := formatPreambleLine(e)
		needed := utf8.RuneCountInString(line)
		if included > 0 {
			needed++ // newline
		}
		if used+needed > charLimit {
			// If even the very first entry exceeds a tight budget, include a truncated line so we
			// never silently drop a pinned entry into an empty block.
			if included == 0 && charLimit > 32 {
				cut := truncateRunes(line, charLimit-3) + "..."
				lines = append(lines, cut)
				used += utf8.RuneCountInString(cut)
				included++
			}
			break
		}
		lines = append(lines, line)
		used += needed
		included++
	}

	effectiveTotal := len(active)
	if totalActive > effectiveTotal {
		effectiveTotal = totalActive
	}
	omitted := effectiveTotal - included
	if omitted > 0 {
		word := "entries"
		if omitted == 1 {
			word = "entry"
		}
		lines = append(lines, fmt.Sprintf("(%d more memory %s not loaded — run `ton memory ls` to browse or search)", omitted, word))
	}
	return strings.Join(lines, "\n"), included, omitted
}

func formatPreambleLine(e protocol.CaptainMemory) string {
	var parts []string
	if e.Pinned {
		parts = append(parts, "[pinned]")
	}
	kind := e.Kind
	if kind == "" {
		kind = protocol.MemoryKindFact
	}
	parts = append(parts, "["+string(kind)+"]")
	if date := shortDate(e.UpdatedAt, e.CreatedAt); date != "" {
		parts = append(parts, date)
	}
	prefix := strings.Join(parts, " ")
	line := "- " + prefix + " " + strings.TrimSpace(e.Text)
	if strings.TrimSpace(e.Detail) != "" {
		shortID := e.ID
		if len(shortID) > 8 {
			shortID = shortID[:8]
		}
		line += fmt.Sprintf(" [detail: `ton memory show %s`]", shortID)
	}
	return line
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}
