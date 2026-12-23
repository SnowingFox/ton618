package harness

import (
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestSharedRefsBecomeCommandsAndNothingElse(t *testing.T) {
	got := FormatPromptWithFileAttachments("Brief", []protocol.TurnAttachment{QuoteRef("cap-1", "t-4/s-1"), DriveRef("cap-1", "drv-9", 3)})
	for _, want := range []string{"Brief\n\nHanded over", "`ton threads chat cap-1 --ref t-4/s-1`", "`ton drive get --captain cap-1 --entry drv-9 --rev 3 -o"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	// A ref is put into a shell command: one that isn't an id is left out.
	for _, ref := range []string{"cap-1:x; rm -rf /", "$(id):t-1", "cap-1", "cap-1:t`id`"} {
		for _, kind := range []string{KindQuote, KindDriveFile} {
			if got := SharedRefsText([]protocol.TurnAttachment{{Kind: kind, Ref: ref}}); got != "" {
				t.Errorf("%s %q became %s", kind, ref, got)
			}
		}
	}
}
