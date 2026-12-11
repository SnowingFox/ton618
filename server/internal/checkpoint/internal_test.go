package checkpoint

import (
	"bytes"
	"testing"
)

// diffHeaders must count each changed file once however the patch bytes are chunked.
func TestDiffHeadersCountsFilesAcrossChunks(t *testing.T) {
	patch := []byte("diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1 +1 @@\n-diff --git a/no b/no\n+y\n" +
		"diff --git a/z b/z\nBinary files differ\n" +
		"diff --git a/x b/x\n" + // the same file in the next patch
		"diff --git a/long" + string(bytes.Repeat([]byte("q"), 40<<10)) + " b/long\n") // over the header cap: ignored
	for _, chunk := range []int{1, 3, 7, 64, len(patch)} {
		d := newDiffHeaders()
		for i := 0; i < len(patch); i += chunk {
			end := i + chunk
			if end > len(patch) {
				end = len(patch)
			}
			_, _ = d.Write(patch[i:end])
		}
		d.endLine()
		if len(d.set) != 2 {
			t.Fatalf("chunk %d: %d files (%v)", chunk, len(d.set), d.set)
		}
	}
	// A patch without a trailing newline still counts its last header.
	d := newDiffHeaders()
	_, _ = d.Write([]byte("diff --git a/only b/only"))
	d.endLine()
	if len(d.set) != 1 {
		t.Fatalf("no trailing newline: %v", d.set)
	}
}
