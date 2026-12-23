package turn

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// driveCopy is what a copy of a sandbox's Drive folder left only there. The zero value: nothing (TON-362).
type driveCopy struct {
	failed error  // the copy did not work, another try can
	left   string // why files stay that no copy takes, for the person
}

// driveCopyOf looks what is in the Drive folder dir and not in Drive after a copy that ended with copyErr. It never
// relies on the copy's word: a copy also skips files without an error.
func driveCopyOf(ctx context.Context, tgt target.ExecutionTarget, dir string, copyErr error) driveCopy {
	some, err := hasDriveFiles(ctx, tgt, dir)
	if err == nil && !some {
		return driveCopy{}
	}
	var left []string
	if err == nil {
		left, err = drive.SandboxFilesNotInDrive(ctx, tgt, dir)
	}
	switch {
	case err != nil:
		log.Printf("cloud: look for files that are not in Drive: %s", errkind.Of(err))
		if copyErr != nil {
			return driveCopy{failed: sandbox.NotCopied(errors.New("couldn't copy the files in .drive to Drive" + driveProblem(copyErr)))}
		}
		return driveCopy{failed: sandbox.NotCopied(errors.New("couldn't check whether the files in .drive are in Drive"))}
	case len(left) == 0:
		return driveCopy{}
	}
	why := "couldn't copy " + sandbox.FileNames(left) + " to Drive" + driveProblem(copyErr)
	if copyErr == nil || onlyTooLarge(copyErr) {
		return driveCopy{left: why}
	}
	return driveCopy{failed: sandbox.NotCopied(errors.New(why))}
}

// onlyTooLarge reports whether a copy failed for nothing but the size of files: no other try takes them.
func onlyTooLarge(err error) bool {
	switch e := err.(type) {
	case interface{ Unwrap() []error }:
		return !slices.ContainsFunc(e.Unwrap(), func(e error) bool { return !onlyTooLarge(e) })
	case interface{ Unwrap() error }:
		return onlyTooLarge(e.Unwrap())
	}
	return err == drive.ErrTooLarge
}

// hasDriveFiles needs only a shell: without a Drive folder a sandbox needs no Python to be saved.
func hasDriveFiles(ctx context.Context, tgt target.ExecutionTarget, dir string) (bool, error) {
	q := target.ShellQuote(dir)
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Shell: true, Timeout: 20 * time.Second,
		Command: "if [ -e " + q + " ] || [ -L " + q + " ]; then [ -z \"$(find " + q + " ! -type d 2>&1 || echo unknown)\" ] || echo files; fi; echo checked"})
	switch {
	case err != nil:
		return false, err
	case res.ExitCode != 0 || !strings.HasSuffix(strings.TrimSpace(res.Stdout), "checked"):
		return false, fmt.Errorf("list the Drive folder: exit %d", res.ExitCode)
	}
	return strings.HasPrefix(res.Stdout, "files"), nil
}

// driveProblem is the part of a failed copy that a person can do something about.
func driveProblem(err error) string {
	var why []string
	for _, p := range []struct {
		is   error
		text string
	}{
		{drive.ErrFolderInTheWay, "there is a folder with the same name"},
		{drive.ErrTooLarge, "a file there can have 100 MiB at most"},
		{drive.ErrQuotaExceeded, "the workspace's Drive is full"},
	} {
		if errors.Is(err, p.is) {
			why = append(why, p.text)
		}
	}
	if len(why) == 0 {
		return ""
	}
	return ": " + strings.Join(why, ", ")
}

// also adds the copy's result to that of the rest of the save. Files that no copy takes are a refusal like any other, so
// the sandbox ends at its date when its person was warned. Whatever else is missing has to be in that warning too.
func (d driveCopy) also(saved sandbox.SavedWork, err error) (sandbox.SavedWork, error) {
	if d == (driveCopy{}) {
		return saved, err
	}
	proven := saved.Complete
	saved.Complete = false
	switch {
	case d.failed != nil && err != nil:
		return saved, fmt.Errorf("%w; %w", err, d.failed)
	case d.failed != nil:
		return saved, d.failed
	case err != nil:
		return saved, fmt.Errorf("%w; %s", err, d.left)
	case saved.Doubt != "" || !proven:
		saved.Doubt = strings.TrimPrefix(saved.Doubt+"; "+d.left, "; ")
		return saved, nil
	case len(saved.NotSaved) > 0:
		d.left += "; " + sandbox.FileNames(saved.NotSaved) + " can't be saved"
	}
	return saved, sandbox.RefusedForTheWork(errors.New(d.left))
}
