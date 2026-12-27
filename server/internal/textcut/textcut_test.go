package textcut

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCutsKeepCharactersWhole(t *testing.T) {
	for _, char := range []string{"é", "字", "🔥"} {
		for shift := range utf8.UTFMax {
			s := strings.Repeat("a", shift) + strings.Repeat(char, 50) + strings.Repeat("b", shift)
			for n := range len(s) + 2 {
				start, end := Start(s, n), End(s, n)
				if !utf8.ValidString(start) || !strings.HasPrefix(s, start) || len(start) > n || len(start) < min(n, len(s))-len(char)+1 {
					t.Fatalf("Start(%s shifted by %d, %d) = %q", char, shift, n, start)
				}
				if !utf8.ValidString(end) || !strings.HasSuffix(s, end) || len(end) > n || len(end) < min(n, len(s))-len(char)+1 {
					t.Fatalf("End(%s shifted by %d, %d) = %q", char, shift, n, end)
				}
			}
		}
	}
	if Start("字", -1) != "" || End("字", -1) != "" {
		t.Fatal("a negative length is not an empty text")
	}
}

// Only an unfinished character goes. Bytes that never were text stay as they are.
func TestWholeLeavesOtherBytes(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "abc": "abc", "字": "字", "a\xe5": "a", "a\xe5\xad": "a", "a\xf0\x9f\x94": "a",
		"\xe5\xad": "", "\xad\xad\xad\xad": "\xad\xad\xad\xad", "a\xff": "a\xff", "\xff\xfe\x00\x01": "\xff\xfe\x00\x01", "\xe5a": "\xe5a",
	} {
		if got := Whole(in); got != want {
			t.Errorf("Whole(%q) = %q, want %q", in, got, want)
		}
		if got := Whole([]byte(in)); string(got) != want {
			t.Errorf("Whole of the bytes %q = %q, want %q", in, got, want)
		}
	}
}
