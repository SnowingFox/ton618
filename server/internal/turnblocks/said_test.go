package turnblocks

import (
	"reflect"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestSaid(t *testing.T) {
	text := func(s string) protocol.ChatBlock { return protocol.ChatBlock{Kind: protocol.BlockKindText, Content: s} }
	steer := func(kind protocol.MessageSourceKind) protocol.ChatBlock {
		return protocol.ChatBlock{Kind: protocol.BlockKindSteer, Source: &protocol.MessageSource{Kind: kind}}
	}
	mark := func(via string) protocol.ChatBlock {
		return protocol.ChatBlock{Kind: protocol.BlockKindToolCall, ToolName: protocol.ForOwnerToolName, Input: map[string]any{"via": via}}
	}
	for name, tc := range map[string]struct {
		blocks []protocol.ChatBlock
		person bool
		ends   []protocol.TurnText
		asked  int64
		marked bool
	}{
		"nothing":            {nil, true, nil, 0, false},
		"the last of a part": {[]protocol.ChatBlock{text("a"), text("b"), text(" "), steer("thread"), text("c")}, false, []protocol.TurnText{{Seq: 2, Text: "b"}, {Seq: 5, Text: "c"}}, protocol.NobodyAsked, false},
		"a person wrote":     {[]protocol.ChatBlock{text("a"), steer("connector"), text("b\n[no-reply]")}, false, []protocol.TurnText{{Seq: 1, Text: "a"}, {Seq: 3, Text: "b\n[no-reply]"}}, 2, true},
		"marked":             {[]protocol.ChatBlock{mark("mark"), text("a")}, false, []protocol.TurnText{{Seq: 2, Text: "a"}}, 1, false},
		"a question asked":   {[]protocol.ChatBlock{mark("ask"), text("a")}, false, []protocol.TurnText{{Seq: 2, Text: "a"}}, protocol.NobodyAsked, false},
	} {
		for i := range tc.blocks {
			tc.blocks[i].ID, tc.blocks[i].Seq = string(rune('a'+i)), int64(i+1)
		}
		ends, asked, marked := Load("th", tc.blocks).Said(tc.person)
		if !reflect.DeepEqual(ends, tc.ends) || asked != tc.asked || marked != tc.marked {
			t.Errorf("%s: %v, %d, %v, want %v, %d, %v", name, ends, asked, marked, tc.ends, tc.asked, tc.marked)
		}
	}
}
