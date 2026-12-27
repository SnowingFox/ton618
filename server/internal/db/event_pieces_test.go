package db

import (
	"strings"
	"testing"
)

// Whatever these call equal may leave the log one day, so in doubt it is different (TON-562).
func TestPiecesSurviveOnlyWhenTheRowSaysTheSame(t *testing.T) {
	for _, c := range []struct {
		pieces, stored string
		want           bool
	}{
		{`{"command":"ls"}`, `{"command":"ls"}`, true},
		{`{"command":"ls"}`, `{"command":"ls","replace_all":false}`, true}, // the agent program added a default
		{`{"command":"ls"}`, `{"description":"List","_partialInput":"{\"command\":\"ls\"}"}`, true},
		{`{"command":"ls`, `{"_partialInput":"{\"command\":\"ls"}`, true}, // never finished, and kept as it was
		{`{"n":5.0,"a":[1,{"b":null}]}`, `{"a":[1,{"b":null}],"n":5}`, true},
		{`{}`, `{}`, true},
		{`{"command":"ls"}`, `{"description":"List"}`, false},
		{`{"command":"ls"}`, `{"description":"List","_partialInput":"{\"command\":\"rm\"}"}`, false},
		{`{"command":"ls`, `{"description":"List"}`, false},
		{`{"command":"ls`, `{"command":"ls"}`, false},
		{`{"command":"ls"} {"command":"rm"}`, `{"command":"ls"}`, false},
		{`{"id":9007199254740993}`, `{"id":9007199254740992}`, false},
		{`{"a":[1,2]}`, `{"a":[1]}`, false},
		{`{"a":{"b":1}}`, `{"a":{"b":1,"c":2}}`, false},
		{`{"a":null}`, `{}`, false},
		{`{"a":"1"}`, `{"a":1}`, false},
		{`{"a":1e2}`, `{"a":100}`, false}, // the same number, but not looked into
		{`{"command":"rm","command":"ls"}`, `{"command":"ls"}`, false},
		{`{"a":[{"b":1,"b":2}]}`, `{"a":[{"b":2}]}`, false},
		{`{"command":"rm","command":"ls"}`, `{"command":"ls","_partialInput":"{\"command\":\"rm\",\"command\":\"ls\"}"}`, true},
		{`{"a":{"b":1},"c":{"b":1}}`, `{"a":{"b":1},"c":{"b":1}}`, true}, // the same name in two objects
		{`{"a":"\ud800"}`, `{"a":"\ufffd"}`, false},
		{strings.Repeat(`{"a":`, 600) + `1` + strings.Repeat(`}`, 600), strings.Repeat(`{"a":`, 600) + `1` + strings.Repeat(`}`, 600), false},
		{`{"a":1`, `{"a":1}`, false},
		{`{"a":1}`, `null`, false},
		{`null`, `{}`, false},
		{`"ls"`, `{"command":"ls"}`, false},
	} {
		if got := piecesSurvive(c.pieces, []byte(c.stored)); got != c.want {
			t.Errorf("%.80s in %.80s: %t, want %t", c.pieces, c.stored, got, c.want)
		}
	}
}
