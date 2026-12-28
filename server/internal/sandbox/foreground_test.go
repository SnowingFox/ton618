package sandbox

import "testing"

func TestWhatRunsInFront(t *testing.T) {
	const pts = " 34816 " // 136:0
	for name, tc := range map[string]struct {
		stats       string
		busy, found bool
	}{
		"a shell waits":                    {"1 (init) S 0 1 1 0 -1 4194560\n40 (zsh) S 1 40 40" + pts + "40 4194560\nend\n", false, true},
		"a login shell waits":              {"40 (-bash) S 1 40 40" + pts + "40 0\nend\n", false, true},
		"a build in front":                 {"40 (zsh) S 1 40 40" + pts + "77 0\n77 (npm run (dev)) S 40 77 40" + pts + "77 0\nend\n", true, true},
		"a script in front":                {"40 (zsh) S 1 40 40" + pts + "77 0\n77 (sh) S 40 77 40" + pts + "77 0\nend\n", true, true},
		"a program in the background":      {"40 (zsh) S 1 40 40" + pts + "40 0\n77 (node) S 40 77 40" + pts + "40 0\nend\n", false, true},
		"a program instead of its shell":   {"40 (vim) S 1 40 40" + pts + "40 0\nend\n", true, true},
		"one of two terminals":             {"40 (zsh) S 1 40 40" + pts + "40 0\n50 (zsh) S 1 50 50 34817 60 0\n60 (make) R 50 60 50 34817 60 0\nend\n", true, true},
		"gVisor names no terminal":         {"40 (bash) S 1 40 40 0 77 0\n77 (go) S 40 77 40 0 77 0\nend\n", true, true},
		"gVisor, and the shell waits":      {"40 (bash) S 1 40 40 0 40 0\nend\n", false, true},
		"it has ended, and nobody took it": {"40 (zsh) S 1 40 40" + pts + "40 0\n77 (make) Z 40 77 40" + pts + "77 0\nend\n", false, true},
		"the one in front is missing":      {"40 (zsh) S 1 40 40" + pts + "77 0\nend\n", true, true},
		"no terminal":                      {"1 (init) S 0 1 1 0 -1 0\nend\n", false, false},
		"the answer is cut":                {"40 (zsh) S 1 40 40" + pts + "40 0\n", true, false},
		"no answer":                        {"", true, false},
	} {
		if busy, found := inFront(tc.stats); busy != tc.busy || found != tc.found {
			t.Errorf("%s: busy %v, found %v", name, busy, found)
		}
	}
}
