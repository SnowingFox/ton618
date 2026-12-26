package githost

import (
	"context"
	"errors"
)

// Reading a repository without a checkout: the page of a project that has no computer, or whose computer is away. A Provider
// that can do it also is a ContentProvider. The others are read from a thread or a checkout only.

// ContentProvider reads a branch of a repository ("" = its default branch) as the person of auth. It is only asked for a person
// who looks at a project themself (auth.Confirmed) and whom the host's Access has let read the repository, never for an agent or
// an API key.
type ContentProvider interface {
	// Overview is the README and the latest commits. What the host didn't tell is missing in it; an error means that it told
	// nothing.
	Overview(ctx context.Context, ref RepoRef, auth AuthContext, q OverviewQuery) (Overview, error)
	// File is one file, cut at max bytes. ErrNoSuchFile when there is none, also for a folder.
	File(ctx context.Context, ref RepoRef, auth AuthContext, branch, path string, max int) (File, error)
}

// FileListProvider is a ContentProvider that lists the files of a branch too.
type FileListProvider interface {
	// Files are at most limit files whose path has query in it, whatever its case. In a very large repository only the first
	// ones are looked through.
	Files(ctx context.Context, ref RepoRef, auth AuthContext, branch, query string, limit int) ([]FileEntry, error)
}

// ErrNoSuchFile: the branch has no such file.
var ErrNoSuchFile = errors.New("no such file in the repository")

// OverviewQuery says how much of an overview is needed.
type OverviewQuery struct {
	Branch    string
	MaxReadme int // bytes
	Commits   int // 0 = none
}

// Overview is what a project's page shows of its repository. ReadmePath is "" when there is none.
type Overview struct {
	Branch     string
	ReadmePath string
	Readme     []byte
	Commits    []Commit
}

// Commit is one entry of a branch's history.
type Commit struct {
	SHA, Subject, AuthorName, AuthorEmail, AuthoredAt string
}

// File is the beginning of a file, and its whole size.
type File struct {
	Content   []byte
	Size      int64
	Truncated bool
}

// FileEntry is one file of a list.
type FileEntry struct {
	Path string
	Size *int64 // nil: the host doesn't tell
}
