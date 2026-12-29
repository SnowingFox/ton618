// Package hiddentoken replaces tokens in text that is stored or shown: GitHub's, and those that a package adds with Add.
package hiddentoken

import (
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
)

const (
	// Shown stands where a token was. GitHub's have a text of their own.
	Shown       = "[hidden token]"
	ShownGitHub = "[redacted GitHub token]"

	// AlphaNumeric and URLSafe are the characters after a prefix, as the inside of a character class.
	AlphaNumeric = "A-Za-z0-9"
	URLSafe      = "A-Za-z0-9_-"

	// longest is how many characters after a prefix still count.
	longest = 255
	// ShortForm is how many characters after its prefix the lists show of a key ("ton_sk_ab12cd"). They tell nothing.
	ShortForm = 6
	// CutOff is the Min of our own formats: a token can lose its end when a text is shortened or its turn is stopped.
	CutOff = 16
)

// Format is one kind of token: a prefix, and at least Min characters of Chars.
type Format struct {
	Prefix, Chars, Shown string
	Min                  int
}

type list struct {
	formats []Format
	any     *regexp.Regexp // group i+1 is formats[i]
}

var known atomic.Pointer[list]

func init() {
	var github []Format
	for _, kind := range []string{"p", "o", "u", "s", "r"} {
		github = append(github, Format{Prefix: "gh" + kind + "_", Chars: AlphaNumeric, Min: 36, Shown: ShownGitHub})
	}
	Add(append(github, Format{Prefix: "github_pat_", Chars: AlphaNumeric + "_", Min: 60, Shown: ShownGitHub})...)
}

// Add makes further tokens known. Call it while the program starts.
func Add(formats ...Format) {
	var all []Format
	if l := known.Load(); l != nil {
		all = append(all, l.formats...)
	}
	for _, f := range formats {
		if f.Shown == "" {
			f.Shown = Shown
		}
		all = append(all, f)
	}
	parts := make([]string, len(all))
	for i, f := range all {
		parts[i] = "(" + regexp.QuoteMeta(f.Prefix) + "[" + f.Chars + "]{" + strconv.Itoa(f.Min) + "," + strconv.Itoa(longest) + "})"
	}
	known.Store(&list{formats: all, any: regexp.MustCompile(strings.Join(parts, "|"))})
}

// Extended is a POSIX extended regular expression (grep -E) for every token that is known.
func Extended() string {
	l := known.Load()
	parts := make([]string, len(l.formats))
	for i, f := range l.formats {
		parts[i] = f.Prefix + "[" + f.Chars + "]{" + strconv.Itoa(f.Min) + ",}" // a prefix is letters, digits and "_"
	}
	return strings.Join(parts, "|")
}

// Hide returns s without its tokens.
func Hide(s string) string { return HideAfter(s, 0) }

// HideAfter returns s[sent:] without the tokens of s. Of a token that begins before sent, the rest is hidden.
func HideAfter(s string, sent int) string {
	l := known.Load()
	if !l.mayHold(s) {
		return s[sent:]
	}
	var out strings.Builder
	at := sent
	for _, m := range l.any.FindAllStringSubmatchIndex(s, -1) {
		if m[1] <= sent {
			continue
		}
		if m[0] > at {
			out.WriteString(s[at:m[0]])
		}
		out.WriteString(l.formats[l.which(m)].Shown)
		at = m[1]
	}
	out.WriteString(s[at:])
	return out.String()
}

// mayHold is the cheap look before the expression: most text has no prefix at all.
func (l *list) mayHold(s string) bool {
	if !strings.Contains(s, "_") {
		return false
	}
	for _, f := range l.formats {
		if strings.Contains(s, f.Prefix) {
			return true
		}
	}
	return false
}

func (l *list) which(match []int) int {
	for i := range l.formats {
		if match[2*i+2] >= 0 {
			return i
		}
	}
	return 0
}

// OpenEnd is where the end of s begins that can become a token, or a longer one, with the text that follows. It is
// len(s) when there is none. after is how many characters it has after its prefix.
func OpenEnd(s string) (from, after int) {
	l := known.Load()
	for start := 0; ; {
		from, after = l.openFrom(s, start)
		if from == len(s) || !l.mayHold(s[start:]) {
			return from, after
		}
		// A whole token that begins before it and ends inside it wins, as in Hide.
		m := l.any.FindStringIndex(s[start:])
		if m == nil || start+m[0] >= from {
			return from, after
		}
		start += m[1]
	}
}

func (l *list) openFrom(s string, start int) (from, after int) {
	from = len(s)
	for _, f := range l.formats {
		// All characters from j on can belong to a token of this format.
		j := len(s)
		for j > start && len(s)-j < longest-1 && f.has(s[j-1]) {
			j--
		}
		window := max(start, j-len(f.Prefix))
		if i := strings.Index(s[window:], f.Prefix); i >= 0 {
			if window+i < from {
				from, after = window+i, len(s)-window-i-len(f.Prefix)
			}
			continue
		}
		for n := min(len(f.Prefix)-1, len(s)-start); n > 0; n-- {
			if strings.HasSuffix(s, f.Prefix[:n]) {
				if len(s)-n < from {
					from, after = len(s)-n, 0
				}
				break
			}
		}
	}
	return from, after
}

func (f Format) has(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	case c == '_' || c == '-':
		return strings.IndexByte(strings.TrimPrefix(f.Chars, AlphaNumeric), c) >= 0
	}
	return false
}

// HideGrowing is Hide for a text that is sent as a whole each time it grows: a token that is not complete yet is hidden too.
func HideGrowing(s string) string {
	if from, after := OpenEnd(s); after > ShortForm {
		return Hide(s[:from]) + Shown
	}
	return Hide(s)
}
