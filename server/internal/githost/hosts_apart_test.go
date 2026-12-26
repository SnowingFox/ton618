package githost

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Nobody but this package tells Git hosts apart (TON-505): a host is asked through its entry in the Registry, so one that a
// server adds gets every question, and none falls through to the way of another host.
func TestOnlyTheRegistryTellsHostsApart(t *testing.T) {
	apart := regexp.MustCompile(`\bHostKind\)?\s*(==|!=)|(==|!=)\s*(string\()?(githost\.)?Host(GitHub|GitLab|Generic)\b|case\s+(githost\.)?Host(GitHub|GitLab|Generic)\b|DetectHostKind\(`)
	root := filepath.Join("..", "..")
	seen := 0
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || strings.Contains(filepath.ToSlash(p), "/internal/githost/") {
				return err
			}
			raw, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			seen++
			for i, line := range strings.Split(string(raw), "\n") {
				if apart.MatchString(line) {
					t.Errorf("%s:%d tells hosts apart by itself: %s", p, i+1, strings.TrimSpace(line))
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if seen < 200 {
		t.Fatalf("only %d files were read", seen)
	}
}
