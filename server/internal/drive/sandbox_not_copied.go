package drive

import (
	"context"
	"slices"

	"github.com/SnowingFox/ton618/server/internal/target"
)

// SandboxFilesNotInDrive names everything in a sandbox's Drive folder that no copy brought to a captain's Drive: new and
// changed files, and what a copy skips, like links and names that Drive doesn't take (TON-362). It reads what the
// copies noted in the folder, so it holds for every reason why a copy did not happen.
func SandboxFilesNotInDrive(ctx context.Context, execTarget target.ExecutionTarget, driveDir string) ([]string, error) {
	scan, exists, err := scanSandboxDriveIfPresent(ctx, execTarget, driveDir)
	if err != nil || !exists {
		return nil, err
	}
	left := append(unsavedSandboxDrivePaths(scan), scan.Skipped...)
	slices.Sort(left)
	return slices.Compact(left), nil
}
