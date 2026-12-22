package node

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// streamJournal keeps a running process's output on the daemon's disk, from its first message, so
// that a server process that did not start it can read it from the beginning and take it over
// (TON-374). Neither the start request nor any input is in it: they carry tokens. The file belongs
// to the daemon's user only and is deleted once the server is done with the process.
type streamJournal struct {
	mu   sync.Mutex
	f    *os.File
	size int64
	max  int64
	err  error // why it takes nothing more
}

// maxJournalBytes bounds one process's journal.
const maxJournalBytes = 256 << 20

var errJournalFull = errors.New("the process printed more than its journal holds")

// journalPos is where a message is in the journal.
type journalPos struct {
	at int64
	n  int
}

func createStreamJournal(dir, id string, max int64) (*streamJournal, error) {
	if id == "" || filepath.Base(id) != id || id == "." || id == ".." {
		return nil, fmt.Errorf("bad stream id %q", id)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, id+".journal"), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	return &streamJournal{f: f, max: max}, nil
}

func (j *streamJournal) append(f Frame) (journalPos, error) {
	raw, err := json.Marshal(f)
	if err != nil {
		return journalPos{}, err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.err == nil && j.size+int64(len(raw)) > j.max {
		j.err = errJournalFull
	}
	if j.err != nil {
		return journalPos{}, j.err
	}
	if _, err := j.f.WriteAt(raw, j.size); err != nil {
		j.err = err
		return journalPos{}, err
	}
	pos := journalPos{at: j.size, n: len(raw)}
	j.size += int64(len(raw))
	return pos, nil
}

func (j *streamJournal) read(p journalPos) (Frame, error) {
	raw := make([]byte, p.n)
	var f Frame
	if _, err := j.f.ReadAt(raw, p.at); err != nil {
		return f, err
	}
	return f, json.Unmarshal(raw, &f)
}

// takes reports whether the journal still takes messages.
func (j *streamJournal) takes() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.err == nil
}

func (j *streamJournal) remove() {
	j.mu.Lock()
	if j.err == nil {
		j.err = os.ErrClosed
	}
	j.mu.Unlock()
	_ = j.f.Close()
	_ = os.Remove(j.f.Name())
}

// removeOldJournals deletes what an earlier daemon process left behind: its processes are gone.
func removeOldJournals(dir string) {
	old, _ := filepath.Glob(filepath.Join(dir, "*.journal"))
	for _, p := range old {
		_ = os.Remove(p)
	}
}
