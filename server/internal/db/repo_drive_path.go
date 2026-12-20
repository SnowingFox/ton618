package db

import (
	"fmt"
	"strings"
)

const (
	driveMaxPathBytes    = 512
	driveMaxSegmentBytes = 255
)

func isReservedDriveSegment(seg string) bool {
	return strings.EqualFold(seg, ".ton618-sync.json") || strings.HasPrefix(strings.ToLower(seg), ".ton618-tmp-")
}

// validateDrivePath enforces canonical Drive path rules (max 512 bytes, segment <= 255 bytes,
// no dot segments, NUL, backslash, control characters, or reserved sandbox sync filenames such as
// .ton618-sync.json and .ton618-tmp-*). Used inside DB writes so neither direct writes nor moved
// folder descendants can become unreachable or brick sandbox Drive sync (TON-277).
func validateDrivePath(p string) error {
	if p == "" {
		return fmt.Errorf("%w: path is required", ErrDriveInvalidPath)
	}
	if len(p) > driveMaxPathBytes {
		return fmt.Errorf("%w: path %q exceeds %d bytes", ErrDriveInvalidPath, p, driveMaxPathBytes)
	}
	if strings.ContainsRune(p, '\x00') || strings.ContainsRune(p, '\\') {
		return fmt.Errorf("%w: path contains forbidden character", ErrDriveInvalidPath)
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%w: path contains control character", ErrDriveInvalidPath)
		}
	}
	if strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") {
		return fmt.Errorf("%w: path must be canonical", ErrDriveInvalidPath)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.TrimSpace(seg) != seg {
			return fmt.Errorf("%w: invalid segment %q", ErrDriveInvalidPath, seg)
		}
		if isReservedDriveSegment(seg) {
			return fmt.Errorf("%w: reserved segment %q", ErrDriveInvalidPath, seg)
		}
		if len(seg) > driveMaxSegmentBytes {
			return fmt.Errorf("%w: segment %q exceeds %d bytes", ErrDriveInvalidPath, seg, driveMaxSegmentBytes)
		}
	}
	return nil
}
