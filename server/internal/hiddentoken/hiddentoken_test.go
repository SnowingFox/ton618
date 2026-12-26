package hiddentoken

import (
	"encoding/json"
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

const own = "own_ab_"

func init() { Add(Format{Prefix: own, Chars: AlphaNumeric, Min: 43}) }

var token = own + strings.Repeat("aB3", 14) + "z" // 43 after the prefix

func TestHide(t *testing.T) {
	gh, pat := "ghs_"+strings.Repeat("A1b2", 9), "github_pat_"+strings.Repeat("Ab_1", 20)
	for in, want := range map[string]string{
		"key=" + token + "\n":              "key=" + Shown + "\n",
		token + "," + token:                Shown + "," + Shown,
		"https://x:" + gh + "@github.com/": "https://x:" + ShownGitHub + "@github.com/",
		pat:                                ShownGitHub,
		// Look-alikes, prose and the short form that lists show.
		token[:len(token)-1]:           token[:len(token)-1],
		own + "ab12cd":                 own + "ab12cd",
		"use " + own + " tokens, ghs_": "use " + own + " tokens, ghs_",
		"ghs_inst_42 github_pat_short": "ghs_inst_42 github_pat_short",
		"":                             "",
	} {
		if got := Hide(in); got != want {
			t.Errorf("Hide(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOpenEnd(t *testing.T) {
	for in, want := range map[string]struct{ from, after int }{
		"plain text.":            {11, 0},
		"an o":                   {3, 0},
		"see own_a":              {4, 0},
		"see " + own:             {4, 0},
		"see " + own + "xyz":     {4, 3},
		"see " + own + "xyz ":    {4 + len(own) + 4, 0},
		"see " + token:           {4, 43}, // more can follow
		"see " + token + ".":     {4 + len(token) + 1, 0},
		token + " " + own + "q":  {len(token) + 1, 1},
		"github_pat_" + "a_b":    {0, 3},
		"x" + own + own + "abc":  {1 + len(own), 3},
		strings.Repeat("a", 900): {900, 0},
	} {
		if from, after := OpenEnd(in); from != want.from || after != want.after {
			t.Errorf("OpenEnd(%q) = %d, %d, want %d, %d", in, from, after, want.from, want.after)
		}
	}
}

func TestHideGrowing(t *testing.T) {
	for n := range len(token) + 1 {
		got := HideGrowing("a " + token[:n])
		if n > len(own)+ShortForm && got != "a "+Shown {
			t.Errorf("%d characters: %q", n, got)
		} else if n <= len(own)+ShortForm && got != "a "+token[:n] {
			t.Errorf("%d characters tell nothing: %q", n, got)
		}
	}
}

// In copies what holds a token and leaves its argument alone.
func TestIn(t *testing.T) {
	type inner struct {
		Text string
		Raw  json.RawMessage
	}
	type value struct {
		Name  string
		Any   any
		Map   map[string]any
		Inner *inner
		List  []inner
		Bytes []byte
		n     int
	}
	make := func(x string) value {
		return value{Name: x, Any: []any{x, 1}, Map: map[string]any{"a": map[string]any{"b": x}, x: true}, Inner: &inner{Text: x, Raw: json.RawMessage(`{"a":"` + x + `"}`)},
			List: []inner{{Text: "keep"}, {Text: x}}, Bytes: []byte(x), n: 7}
	}
	v := make(token)
	got, want := In(v), make(Shown)
	want.Bytes = []byte(token) // not a text
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
	if !reflect.DeepEqual(v, make(token)) {
		t.Errorf("the argument was changed: %+v", v)
	}
	if v := (value{Inner: &inner{Text: "x"}}); In(v).Inner != v.Inner {
		t.Error("a value without a token was copied")
	}
	if In[any](nil) != nil || In[*inner](nil) != nil {
		t.Error("nil")
	}
}

// However a text is cut, what is sent before and after a cut together is Hide of the whole text.
func TestHideAfterAnyCut(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	parts := []string{token, "ghs_" + strings.Repeat("A1b2", 9), own, "own", "_", "gh", "ghs_ab", " ", "text", "\n", own + "ab12cd", "github_", "日本", "own_ab"}
	for range 20000 {
		var s string
		for range 1 + r.Intn(6) {
			s += parts[r.Intn(len(parts))]
		}
		cut := r.Intn(len(s) + 1)
		from, _ := OpenEnd(s[:cut])
		if got := Hide(s[:from]) + Hide(s[from:]); got != Hide(s) {
			t.Fatalf("%q cut at %d: %q, want %q", s, cut, got, Hide(s))
		}
	}
}

func BenchmarkOpenEnd(b *testing.B) {
	s := strings.Repeat("ordinary output of a build, line after line\n", 100)
	for b.Loop() {
		OpenEnd(s)
	}
}
