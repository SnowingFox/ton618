package sandbox

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// maxNotSavedNames caps the file names one event carries (an untracked folder of keys can hold
// thousands); not_saved_count has the full number.
const maxNotSavedNames = protocol.MaxCloudFileNames

// recordSavedWork writes the outcome of a save as an event of the sandbox.
func (s *Service) recordSavedWork(ctx context.Context, r db.CloudSandboxRow, saved SavedWork, err error) {
	ev := db.CloudEventRow{SandboxID: r.ID, ActorKind: protocol.CloudActorPolicy, Data: map[string]any{"branch": saved.Branch}}
	if n := len(saved.NotSaved); n > 0 {
		ev.Data["not_saved"] = saved.NotSaved[:min(n, maxNotSavedNames)]
		ev.Data["not_saved_count"] = n
	}
	switch {
	case errors.Is(err, ErrWaitsForPerson) && !errors.Is(err, ErrNotCopied): // nothing was tried
		return
	case err != nil:
		ev.Type = protocol.CloudEventWIPFailed
		ev.Data["error"] = err.Error()
		if saved.Commit != "" { // that much is on the remote
			ev.Data["commit"] = saved.Commit
		}
		s.logSandbox(r, "save work before kill: %v", err)
	case saved.Commit != "" || (saved.Complete && len(saved.NotSaved)+len(saved.Pulls) > 0): // everything but NotSaved is on the remote
		ev.Type = protocol.CloudEventWIPPushed
		if saved.Commit != "" {
			ev.Data["commit"] = saved.Commit
		}
		if len(saved.Pulls) > 0 {
			ev.Data["pulls"] = saved.Pulls
		}
		s.logSandbox(r, "saved work as %s (%d secret files not saved)", shortSHA(saved.Commit), len(saved.NotSaved))
	case len(saved.NotSaved) > 0:
		ev.Type = protocol.CloudEventWIPFailed
		ev.Data["error"] = "not saved: " + FileNames(saved.NotSaved)
		s.logSandbox(r, "nothing saved: only secret files changed (%d)", len(saved.NotSaved))
	default:
		return
	}
	_ = s.db.AppendCloudSandboxEvent(ctx, ev)
}

// SecretsInCommits is why a branch was not pushed: its unpublished commits contain secret files.
func SecretsInCommits(files []string) error {
	return RefusedForTheWork(fmt.Errorf("%w: commits on this branch contain %s", ErrNotPushed, FileNames(files)))
}

// FileNames lists a few file names on one line: ".env, config/id_rsa and 3 more". A name with
// a control character is quoted.
func FileNames(files []string) string {
	const shown = 3
	var names []string
	for _, f := range files[:min(len(files), shown)] {
		if strings.ContainsFunc(f, func(c rune) bool { return !strconv.IsPrint(c) }) {
			f = strconv.Quote(f)
		}
		names = append(names, f)
	}
	list := strings.Join(names, ", ")
	if more := len(files) - shown; more > 0 {
		list += fmt.Sprintf(" and %d more", more)
	}
	return list
}

// marked adds a mark to an error without changing its text.
type marked struct{ error, mark error }

func (e marked) Error() string   { return e.error.Error() }
func (e marked) Unwrap() []error { return []error{e.error, e.mark} }

// RefusedForTheWork marks a refusal whose reason lies in the work itself.
func RefusedForTheWork(err error) error { return marked{err, ErrInTheWork} }

// NoAccess and DiskFull mark why a save can't work now.
func NoAccess(err error) error { return marked{err, ErrNoAccess} }
func DiskFull(err error) error { return marked{err, ErrDiskFull} }

// NotCopied marks a save that left files for Drive only in the sandbox, which another try can copy.
func NotCopied(err error) error { return marked{err, ErrNotCopied} }
