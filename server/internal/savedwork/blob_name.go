package savedwork

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
)

// blobName is what Git calls a content, in both formats: the hash of "blob <size>\0" and the content.
type blobName struct {
	sha1   [sha1.Size]byte
	sha256 [sha256.Size]byte
}

// among returns the name that is in objects, "" when none is.
func (n blobName) among(objects map[string]bool) string {
	for _, name := range n.both() {
		if objects[name] {
			return name
		}
	}
	return ""
}

func (n blobName) both() []string {
	return []string{hex.EncodeToString(n.sha1[:]), hex.EncodeToString(n.sha256[:])}
}

// textName is the name of a short content.
func textName(text string) blobName {
	h := newBlobHash(int64(len(text)))
	_, _ = io.WriteString(h, text)
	return h.name()
}

type blobHash struct{ sha1, sha256 hash.Hash }

func newBlobHash(size int64) blobHash {
	h := blobHash{sha1.New(), sha256.New()}
	fmt.Fprintf(h, "blob %d\x00", size)
	return h
}

func (h blobHash) Write(b []byte) (int, error) {
	h.sha1.Write(b)
	return h.sha256.Write(b)
}

func (h blobHash) name() (n blobName) {
	h.sha1.Sum(n.sha1[:0])
	h.sha256.Sum(n.sha256[:0])
	return n
}
