package protocol

import (
	"encoding/json"
	"os"
	"testing"
)

func TestSilentReply(t *testing.T) {
	raw, err := os.ReadFile("testdata/silent_replies.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Text   string
		Silent bool
		Note   string
	}
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases) == 0 {
		t.Fatalf("%d cases, %v", len(cases), err)
	}
	for _, tc := range cases {
		if note, silent := SilentReply(tc.Text); silent != tc.Silent || note != tc.Note {
			t.Errorf("SilentReply(%q) = %q, %v, want %q, %v", tc.Text, note, silent, tc.Note, tc.Silent)
		}
	}
}

func TestAnswerOf(t *testing.T) {
	at := func(texts ...string) (out []TurnText) {
		for i, text := range texts {
			out = append(out, TurnText{int64(i+1) * 10, text})
		}
		return out
	}
	const note, marker = "All is out.\n\n[no-reply]", "[no-reply]"
	for name, tc := range map[string]struct {
		ends  []TurnText
		asked int64
		want  string
	}{
		"no text":                              {nil, 0, ""},
		"an answer":                            {at("Yes. "), 0, "Yes."},
		"an answer to crew":                    {at("Told TH-7."), NobodyAsked, "Told TH-7."},
		"an answer after a silent one":         {at(note, "Told TH-7."), NobodyAsked, "Told TH-7."},
		"a note to crew":                       {at(note), NobodyAsked, ""},
		"an answer, then a note to crew":       {at("Told TH-7.", note), NobodyAsked, ""},
		"a person gets only a note":            {at(note), 0, "All is out."},
		"a person gets only the marker":        {at(marker), 0, ""},
		"a person was answered, then a note":   {at("Yes.", note), 0, "Yes."},
		"a person was answered, then a marker": {at("Yes.", marker), 0, "Yes."},
		"a person wrote after the last answer": {at("Told TH-7.", note), 15, "All is out."},
		"a person wrote after everything":      {at("Told TH-7.", note), 25, ""},
		"a person wrote after an answer":       {at("Yes."), 15, "Yes."},
		"two notes":                            {at(note, "Told TH-7.\n[no-reply]", marker), 0, "All is out."},
	} {
		if got, ok := AnswerOf(tc.ends, tc.asked); got.Text != tc.want || ok != (tc.want != "") {
			t.Errorf("%s: %q, %v, want %q", name, got.Text, ok, tc.want)
		}
	}
}
