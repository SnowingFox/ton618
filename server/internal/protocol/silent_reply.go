package protocol

import (
	"regexp"
	"strings"
)

// silentBlanks are the blanks of JavaScript that \s leaves out here, for a class in a regular expression.
const silentBlanks = `\v\x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}`

const silentBlank = `[\s` + silentBlanks + `]`

var (
	silentEnd   = regexp.MustCompile("(?i)(?:^|\n)" + silentBlank + "*(?:`?\\[" + silentBlank + `*no[-_\s` + silentBlanks + `]?reply` + silentBlank + "*\\]`?" + silentBlank + "*)+$")
	silentEdges = regexp.MustCompile(`^` + silentBlank + `+|` + silentBlank + `+$`)
)

// SilentReply reports whether an agent's text is not meant to be read: it is blank, or its last line is only the
// agreed marker `[no-reply]` (TON-317, TON-484). note is what stands above the marker. The page has the same rule
// (packages/views/thread/chat-silent-turn-model.ts); both are tested with testdata/silent_replies.json.
func SilentReply(text string) (note string, silent bool) {
	text = silentEdges.ReplaceAllString(text, "")
	if text == "" {
		return "", true
	}
	at := silentEnd.FindStringIndex(text)
	if at == nil {
		return "", false
	}
	return strings.TrimSpace(text[:at[0]]), true
}

// TurnText is a text of a turn, at its place among the turn's blocks.
type TurnText struct {
	Seq  int64
	Text string
}

// NobodyAsked is the place of the last question in a turn that has none.
const NobodyAsked int64 = -1

// AnswerOf is what a turn says to its reader, from the texts its parts end on, oldest first; a new part begins with
// every message that comes in. It is the last one. When that is silent, only somebody who is owed an answer gets
// one: a person who wrote in the turn, or the owner when the captain marked the turn for them, at asked. They get the
// last text after it that is meant to be read, else the first note after it, without the marker: later ones answer
// whoever wrote later.
func AnswerOf(ends []TurnText, asked int64) (TurnText, bool) {
	var note TurnText
	for i := len(ends) - 1; i >= 0; i-- {
		above, silent := SilentReply(ends[i].Text)
		if i < len(ends)-1 && ends[i].Seq < asked {
			break
		}
		if !silent {
			return TurnText{ends[i].Seq, strings.TrimSpace(ends[i].Text)}, true
		}
		if asked == NobodyAsked || ends[i].Seq < asked {
			break
		}
		if above != "" {
			note = TurnText{ends[i].Seq, above}
		}
	}
	return note, note.Text != ""
}
