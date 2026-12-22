package node

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestJournalKeepsMessages(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "streams")
	j, err := createStreamJournal(dir, "s1", maxJournalBytes)
	if err != nil {
		t.Fatal(err)
	}
	var at []journalPos
	for i := 1; i <= 50; i++ {
		f := must(marshalFrame("s1", FrameExecStreamStdout, StreamChunkPayload{Data: []byte(fmt.Sprintf("line %d", i))}, ""))
		f.Seq = uint64(i)
		pos, err := j.append(f)
		if err != nil {
			t.Fatal(err)
		}
		at = append(at, pos)
	}
	for _, i := range []int{50, 1, 25} {
		f, err := j.read(at[i-1])
		if err != nil || f.Seq != uint64(i) || f.Type != FrameExecStreamStdout {
			t.Fatalf("message %d = %+v, %v", i, f, err)
		}
	}
	name := j.f.Name()
	if st, err := os.Stat(name); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("journal mode = %v, %v", st.Mode(), err)
	}
	if st, err := os.Stat(dir); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("directory mode = %v, %v", st.Mode(), err)
	}
	j.remove()
	if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the journal is still there")
	}
}

// A full journal takes nothing more, but what is in it can still be sent.
func TestFullJournalStaysReadable(t *testing.T) {
	j, err := createStreamJournal(t.TempDir(), "s1", 1<<10)
	if err != nil {
		t.Fatal(err)
	}
	defer j.remove()
	f := must(marshalFrame("s1", FrameExecStreamStdout, StreamChunkPayload{Data: make([]byte, 64)}, ""))
	first, err := j.append(f)
	for err == nil {
		_, err = j.append(f)
	}
	if !errors.Is(err, errJournalFull) || j.takes() {
		t.Fatalf("a full journal = %v", err)
	}
	if got, err := j.read(first); err != nil || got.Type != f.Type {
		t.Fatalf("read from a full journal = %+v, %v", got, err)
	}
}

func TestJournalRejectsABadID(t *testing.T) {
	for _, id := range []string{"", ".", "..", "../x", "a/b"} {
		if _, err := createStreamJournal(t.TempDir(), id, 1); err == nil {
			t.Fatalf("id %q was accepted", id)
		}
	}
}

func TestOldJournalsAreRemoved(t *testing.T) {
	dir := t.TempDir()
	if _, err := createStreamJournal(dir, "old", 1<<10); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(dir, "notes.txt")
	_ = os.WriteFile(keep, nil, 0o600)
	removeOldJournals(dir)
	left, _ := os.ReadDir(dir)
	if len(left) != 1 || left[0].Name() != "notes.txt" {
		t.Fatalf("left behind: %v", left)
	}
}
