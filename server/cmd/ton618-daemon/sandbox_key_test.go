package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/sandbox/agentkey"
)

// The key lies in a new folder that only its owner can open, and is gone once it was read.
func TestSandboxKeyIsReadOnce(t *testing.T) {
	full := filepath.Join(t.TempDir(), "missing") // a place that doesn't work is passed over
	place := t.TempDir()
	k, err := makeSandboxKey([]string{full, place})
	if err != nil || !agentkey.Valid(k.Token) || filepath.Dir(filepath.Dir(k.File)) != place {
		t.Fatalf("file %s, valid %v, %v", k.File, agentkey.Valid(k.Token), err)
	}
	for path, want := range map[string]os.FileMode{k.File: 0o600, filepath.Dir(k.File): 0o700 | os.ModeDir} {
		if st, err := os.Stat(path); err != nil || st.Mode() != want {
			t.Errorf("%s: %v %v, want %v", path, st.Mode(), err, want)
		}
	}
	left := k
	if k, err = makeSandboxKey([]string{full, place}); err != nil || k.Token == left.Token || k.File == left.File {
		t.Fatalf("two keys are the same, %v", err)
	}
	if _, err := os.Stat(filepath.Dir(left.File)); !os.IsNotExist(err) {
		t.Errorf("the key of a start that failed is still there: %v", err)
	}
	if tok, err := takeSandboxKey(k.File); err != nil || tok != k.Token {
		t.Fatalf("read: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(k.File)); !os.IsNotExist(err) {
		t.Errorf("the key is still there: %v", err)
	}
	if _, err := takeSandboxKey(k.File); err == nil {
		t.Error("a key was read twice")
	}
	other, err := makeSandboxKey([]string{place})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other.File, []byte("something else"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := takeSandboxKey(other.File); err == nil {
		t.Error("something else was taken for a key")
	}
	mine := filepath.Join(place, "key") // a real key, in a folder that holds other things
	if err := os.WriteFile(mine, []byte(k.Token), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := takeSandboxKey(mine); err == nil {
		t.Error("a key outside a key folder was used")
	}
	if _, err := os.Stat(mine); err != nil {
		t.Errorf("a folder that is not a key folder was deleted: %v", err)
	}
	if _, err := makeSandboxKey([]string{full}); err == nil {
		t.Error("a key without a place")
	}
}

func TestSandboxKeyNeedsAUser(t *testing.T) {
	if tok, err := (sandboxKeyFlags{}).take(); err != nil || tok != "" {
		t.Errorf("without a key: %v", err)
	}
	if _, err := (sandboxKeyFlags{file: "/nowhere/key"}).take(); err == nil {
		t.Error("the agent would stay root")
	}
}
