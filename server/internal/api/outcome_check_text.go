package api

import (
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// rewordCheck puts a metric and a measuring method into the text of a scheduled check. What isn't given stays as the check says it,
// and not as the outcome does: there somebody else may have changed it since (TON-565). Without a given method, a text that isn't
// one of ours stays as it is.
func rewordCheck(code string, metric, proof *string) func(string, string) (string, string, bool) {
	return func(was, text string) (string, string, bool) {
		next := protocol.Outcome{Code: code, Metric: was}
		if proof != nil {
			next.Proof = strings.TrimSpace(*proof)
		} else if said, ok := proofInCheck(code, was, text); ok {
			next.Proof = said
		} else {
			return "", "", false
		}
		if metric != nil {
			next.Metric = strings.TrimSpace(*metric)
		}
		return next.Metric, OutcomeCheckPrompt(next), true
	}
}

// proofInCheck reads the measuring method out of a text that OutcomeCheckPrompt has written, "" when there is none in it.
func proofInCheck(code, metric, text string) (proof string, ok bool) {
	o := protocol.Outcome{Code: code, Metric: metric}
	if text == OutcomeCheckPrompt(o) {
		return "", true
	}
	const mark = "\x00" // no stored text has one
	o.Proof = mark
	before, after, _ := strings.Cut(OutcomeCheckPrompt(o), mark)
	proof, starts := strings.CutPrefix(text, before)
	proof, ends := strings.CutSuffix(proof, after)
	return proof, starts && ends
}
