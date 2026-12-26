package githost

import (
	"context"
	"errors"
)

// Reading a repository without a checkout: the page of a project that has no computer, or whose computer is away. A Provider
// that can do it also is a ContentProvider. The others are read from a thread or a checkout only.

// ContentProvider reads a branch of a repository ("" = its default branch) as the person of auth. It is only asked for a person
// who looks at a project themself, in the web or the desktop app (auth.Confirmed and auth.SignIn; on a server without sign-in its
// owner, with SignIn ""), and whom the host's Access has let read the repository. Never for an agent, an API key or the sign-in of
// the command line, which an agent on that computer can use.
type ContentProvider interface {
	// Overview is the README and the latest commits. What the host didn't tell is missing in it; an error means that it told
	// nothing.
	Overview(ctx context.Context, ref RepoRef, auth AuthContext, q OverviewQuery) (Overview, error)
	// File is one file, cut at max bytes. ErrNoSuchFile when there is none, also for a folder, and ErrFileTooLarge when the
	// host doesn't hand out one of that size.
	File(ctx context.Context, ref RepoRef, auth AuthContext, branch, path string, max int) (File, error)
}

// FileListProvider is a ContentProvider that lists the files of a branch too.
type FileListProvider interface {
	// Files are at most limit files whose path has query in it, whatever its case. In a very large repository only the first
	// ones are looked through.
	Files(ctx context.Context, ref RepoRef, auth AuthContext, branch, query string, limit int) ([]FileEntry, error)
}

var (
	// ErrNoSuchFile: the branch has no such file.
	ErrNoSuchFile = errors.New("no such file in the repository")
	// ErrFileTooLarge: the file is there, and asking again doesn't help.
	ErrFileTooLarge = errors.New("the Git host doesn't hand out a file of this size")
)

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
