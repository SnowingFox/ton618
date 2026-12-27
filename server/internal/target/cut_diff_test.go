package target

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"
)

// A long diff is cut between two characters (TON-566).
func TestLongDiffKeepsCharactersWhole(t *testing.T) {
	for shift := range 3 {
		diff := "diff --git a/a.md b/a.md\n--- a/a.md\n+++ b/a.md\n@@ -0,0 +1 @@\n+" + strings.Repeat("a", shift) + strings.Repeat("字", 100_000)
		st, err := GitStatusAndDiffViaExec(context.Background(), func(_ context.Context, req ExecRequest) (*ExecResult, error) {
			switch {
			case strings.Contains(req.Command, " diff ") && !strings.Contains(req.Command, "numstat"):
				return &ExecResult{Stdout: diff}, nil
			case strings.Contains(req.Command, "status"):
				return &ExecResult{Stdout: "## main\x00 M a.md\x00"}, nil
			case strings.Contains(req.Command, "rev-parse"):
				return &ExecResult{Stdout: "/repo\n"}, nil
			}
			return &ExecResult{}, nil
		}, "/repo")
		if err != nil || len(st.Diffs) != 1 || !strings.Contains(st.Diffs[0].Patch, "[diff truncated") || !utf8.ValidString(st.Diffs[0].Patch) {
			t.Errorf("shifted by %d: %d diffs, %v", shift, len(st.Diffs), err)
		}
	}
}
