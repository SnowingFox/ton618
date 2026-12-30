package githost

import (
	"context"
	"errors"
)

// Reading a pull request without a checkout (TON-631): what it changes, and its checks. A Provider that can do it also is a
// DiffProvider. The caller decides who may ask for which repository.

// DiffProvider reads one pull request or merge request as the person of auth, open or not. Agents use it for the person they
// work for, so auth never stands for anybody else.
type DiffProvider interface {
	// ReadChangeRequest is ErrNoSuchChangeRequest when the repository has none with this number.
	ReadChangeRequest(ctx context.Context, ref RepoRef, auth AuthContext, number int) (ChangeRequestDiff, error)
}

// ErrNoSuchChangeRequest: the repository has no pull request with this number.
var ErrNoSuchChangeRequest = errors.New("no such pull request in the repository")

// ChangeRequestDiff is a pull request with all that a review needs. ChecksState of ChangeRequest sums Checks up.
type ChangeRequestDiff struct {
	ChangeRequest
	Files []ChangedFile
	// FileCount is how many files it changes. More than len(Files) when the host doesn't list all of them.
	FileCount int
	Checks    []Check
	// ChecksUnknown: the host didn't tell, or not all of them. That is never the same as "no checks".
	ChecksUnknown bool
}

// ChangedFile is one file of a diff.
type ChangedFile struct {
	Path      string `json:"path"`
	OldPath   string `json:"oldPath,omitempty"` // of a renamed or copied file
	Status    string `json:"status"`            // added | modified | deleted | renamed | copied
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Patch     string `json:"patch,omitempty"` // its hunks, without the header with the names
	// NoPatch says why the host gives no Patch: NoPatchNoText or NoPatchTooLarge.
	NoPatch string `json:"noPatch,omitempty"`
}

const (
	// NoPatchNoText: no line of text changed. It is a binary file, an empty one, or only its name or mode is new.
	NoPatchNoText = "no_text"
	// NoPatchTooLarge: lines changed, but the host doesn't hand out so many.
	NoPatchTooLarge = "too_large"
)

// Check is one check of the newest commit.
type Check struct {
	Name   string `json:"name"`
	Result string `json:"result"` // passed | failed | running | queued | cancelled | skipped | neutral | unknown
	URL    string `json:"url,omitempty"`
}

// ChecksState sums checks up as a list of pull requests does. One that hasn't ended is never "passing".
func ChecksState(checks []Check) string {
	n := map[string]int{}
	for _, c := range checks {
		n[c.Result]++
	}
	switch {
	case n["failed"]+n["cancelled"] > 0:
		return "failing"
	case n["running"]+n["queued"]+n["unknown"] > 0:
		return "pending"
	case len(checks) > 0:
		return "passing"
	}
	return "none"
}
