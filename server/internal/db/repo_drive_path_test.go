package db

import (
	"errors"
	"testing"
)

// TON-277 #4: validateDrivePath must reject reserved sandbox sync paths (.ton618-sync.json and
// .ton618-tmp-*) in any path segment so neither direct DB inserts nor folder moves can brick sync.
func TestValidateDrivePathRejectsReservedSandboxSegments(t *testing.T) {
	badPaths := []string{
		".ton618-sync.json",
		".ton618-sync.json/a.txt",
		"dir/.ton618-sync.json",
		"dir/.ton618-sync.json/nested.txt",
		".TON618-SYNC.JSON/a.txt",
		".ton618-tmp-12345",
		".ton618-tmp-abc/file.txt",
		"dir/.ton618-tmp-999",
		"dir/.TON618-TMP-999/x.txt",
	}
	for _, p := range badPaths {
		if err := validateDrivePath(p); !errors.Is(err, ErrDriveInvalidPath) {
			t.Fatalf("validateDrivePath(%q) = %v; want ErrDriveInvalidPath", p, err)
		}
	}
	for _, okPath := range []string{"report.md", "renders/hero.png", "owner/2026-12-21/shot.png", "notes/.env"} {
		if err := validateDrivePath(okPath); err != nil {
			t.Fatalf("validateDrivePath(%q) unexpectedly failed: %v", okPath, err)
		}
	}
}
