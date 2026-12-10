package bothome

import (
	"regexp"
	"strconv"
	"strings"
)

// CountMemoryLines counts MEMORY.md lines the way a session loads them (trailing blank lines aside).
func CountMemoryLines(text string) int {
	trimmed := strings.TrimRight(text, " \t\r\n")
	if trimmed == "" {
		return 0
	}
	return len(strings.Split(trimmed, "\n"))
}

// CapMemory keeps the first MemoryLineCap lines of MEMORY.md and notes how many it left out.
func CapMemory(text string) (string, int) {
	trimmed := strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), " \t\n")
	if trimmed == "" {
		return "", 0
	}
	lines := strings.Split(trimmed, "\n")
	if len(lines) <= MemoryLineCap {
		return trimmed, 0
	}
	omitted := len(lines) - MemoryLineCap
	word := "lines"
	if omitted == 1 {
		word = "line"
	}
	kept := strings.Join(lines[:MemoryLineCap], "\n")
	return kept + "\n(" + strconv.Itoa(omitted) + " more " + word + " in MEMORY.md not loaded)", omitted
}

// FenceQuoted wraps text between markers it cannot close: the closing marker is one longer
// than the text's longest run of '>' (at least three).
func FenceQuoted(text string) string {
	longest, run := 0, 0
	for i := 0; i < len(text); i++ {
		if text[i] == '>' {
			run++
			if run > longest {
				longest = run
			}
		} else {
			run = 0
		}
	}
	n := longest + 1
	if n < 3 {
		n = 3
	}
	return strings.Repeat("<", n) + "\n" + text + "\n" + strings.Repeat(">", n)
}

var (
	factLine   = regexp.MustCompile(`^\s*[-*]\s+(.*)$`)
	datedText  = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}(?:\s*[:\x{2013}\x{2014}-]\s*|\s+)(.*)$`)
	fenceLine  = regexp.MustCompile("^\\s*(```|~~~)")
	notAFact   = regexp.MustCompile(`^(?:#{1,6}(?:\s|$)|\||<!--|[\s*_=:-]+$)`)
	spaceRunRe = regexp.MustCompile(`\s+`)
)

// AddMemoryFact adds `- <date> <fact>` to MEMORY.md, newest first: above the first list line,
// else at the end (or above a code fence left open to the end). Returns the text unchanged and
// false when the fact is blank or already stated.
func AddMemoryFact(text, fact, date string) (string, bool) {
	fact = strings.TrimSpace(fact)
	if m := factLine.FindStringSubmatch(fact); m != nil {
		fact = m[1]
	}
	fact = spaceRunRe.ReplaceAllString(strings.TrimSpace(fact), " ")
	if fact == "" {
		return text, false
	}
	eol := "\n"
	if strings.Contains(text, "\r\n") {
		eol = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	key := strings.ToLower(fact)

	inFence := false
	firstFact, openFence := -1, -1
	for i, raw := range lines {
		if fenceLine.MatchString(raw) {
			if inFence {
				inFence, openFence = false, -1
			} else {
				inFence, openFence = true, i
			}
			continue
		}
		if inFence {
			continue
		}
		body := strings.TrimSpace(raw)
		if body == "" || body == MemorySeedIntro || notAFact.MatchString(body) {
			continue
		}
		listed := factLine.FindStringSubmatch(raw)
		if listed != nil {
			body = strings.TrimSpace(listed[1])
			if firstFact == -1 {
				firstFact = i
			}
		}
		if m := datedText.FindStringSubmatch(body); m != nil {
			body = m[1]
		}
		if strings.ToLower(spaceRunRe.ReplaceAllString(strings.TrimSpace(body), " ")) == key {
			return text, false
		}
	}

	line := "- " + date + " " + fact
	if strings.TrimSpace(date) == "" {
		line = "- " + fact
	}
	at := firstFact
	if at == -1 && inFence {
		at = openFence
	}
	if at != -1 {
		out := append([]string{}, lines[:at]...)
		out = append(out, line)
		out = append(out, lines[at:]...)
		return strings.Join(out, eol), true
	}
	body := strings.TrimRight(text, " \t\r\n")
	if body == "" {
		return line + eol, true
	}
	return body + eol + eol + line + eol, true
}
