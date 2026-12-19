package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/config"
)

func TestRunStorageHealthCommandLocal(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Config{
		Storage: config.StorageConfig{
			Driver:   "local",
			LocalDir: dir,
		},
	}
	var out, errBuf bytes.Buffer
	code := runStorageCommand([]string{"health", "--json"}, cfg, &out, &errBuf)
	if code != 0 {
		t.Fatalf("storage health exit=%d stderr=%s", code, errBuf.String())
	}
	var res blobstore.HealthResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal health json: %v (%s)", err, out.String())
	}
	if !res.OK || res.Info.Driver != "local" || res.Info.Root != dir {
		t.Fatalf("unexpected health result: %+v", res)
	}
}

func TestRunStorageMigrateCommandLocalToLocal(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()
	src, err := blobstore.NewLocalFS(srcDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := blobstore.PutContentAddressed(context.Background(), src, "attachments/ws-1", strings.NewReader("payload-1"), 1024); err != nil {
		t.Fatal(err)
	}

	// Same source and destination refused.
	sameCfg := config.Config{Storage: config.StorageConfig{Driver: "local", LocalDir: srcDir}}
	var out, errBuf bytes.Buffer
	if code := runStorageCommand([]string{"migrate", "--from-dir", srcDir}, sameCfg, &out, &errBuf); code != 2 {
		t.Fatalf("same dir migrate exit=%d want 2", code)
	}

	// Migrating to a distinct target dir succeeds and is idempotent.
	dstCfg := config.Config{Storage: config.StorageConfig{Driver: "local", LocalDir: dstDir}}
	stateFile := filepath.Join(t.TempDir(), "state.txt")
	out.Reset()
	errBuf.Reset()
	if code := runStorageCommand([]string{"migrate", "--from-dir", srcDir, "--state-file", stateFile, "--json"}, dstCfg, &out, &errBuf); code != 0 {
		t.Fatalf("migrate 1 exit=%d stderr=%s", code, errBuf.String())
	}
	var rep1 blobstore.MigrateReport
	if err := json.Unmarshal(out.Bytes(), &rep1); err != nil {
		t.Fatalf("unmarshal report 1: %v", err)
	}
	if rep1.CopiedKeys != 1 || rep1.SkippedKeys != 0 {
		t.Fatalf("unexpected report 1: %+v", rep1)
	}

	out.Reset()
	errBuf.Reset()
	if code := runStorageCommand([]string{"migrate", "--from-dir", srcDir, "--state-file", stateFile, "--json"}, dstCfg, &out, &errBuf); code != 0 {
		t.Fatalf("migrate 2 exit=%d stderr=%s", code, errBuf.String())
	}
	var rep2 blobstore.MigrateReport
	if err := json.Unmarshal(out.Bytes(), &rep2); err != nil {
		t.Fatalf("unmarshal report 2: %v", err)
	}
	if rep2.CopiedKeys != 0 || rep2.SkippedKeys != 1 {
		t.Fatalf("unexpected report 2: %+v", rep2)
	}
}

func TestRunStorageMigrateRejectsSymlinkAndOverlappingLocalRoots(t *testing.T) {
	ctx := context.Background()
	parentDir := t.TempDir()
	srcDir := filepath.Join(parentDir, "src")
	src, err := blobstore.NewLocalFS(srcDir)
	if err != nil {
		t.Fatal(err)
	}
	putRes, err := blobstore.PutContentAddressed(ctx, src, "attachments/ws-1", strings.NewReader("only-copy-bytes"), 1024)
	if err != nil {
		t.Fatal(err)
	}

	// Destination symlink aliasing srcDir.
	dstSymlink := filepath.Join(parentDir, "dst-link")
	if err := os.Symlink(srcDir, dstSymlink); err != nil {
		t.Fatalf("symlink dst: %v", err)
	}

	// Existing nested subdir inside srcDir.
	existingNestedDst := filepath.Join(srcDir, "nested-existing")
	if err := os.MkdirAll(existingNestedDst, 0o700); err != nil {
		t.Fatal(err)
	}
	// Non-existent nested subdir inside srcDir (must not even be created!).
	nonExistentNestedDst := filepath.Join(srcDir, "nested-not-created")
	// Subdir through symlink to srcDir.
	nestedThroughSymlink := filepath.Join(dstSymlink, "sub-via-link")
	// Dangling symlink pointing inside srcDir.
	danglingNestedLink := filepath.Join(parentDir, "dangling-nested")
	if err := os.Symlink(filepath.Join(srcDir, "dangling-target"), danglingNestedLink); err != nil {
		t.Fatalf("dangling symlink: %v", err)
	}

	cases := []struct {
		name    string
		fromDir string
		dstDir  string
	}{
		{name: "dst symlink to src", fromDir: srcDir, dstDir: dstSymlink},
		{name: "src symlink to dst", fromDir: dstSymlink, dstDir: srcDir},
		{name: "dst nested inside src (existing)", fromDir: srcDir, dstDir: existingNestedDst},
		{name: "dst nested inside src (new)", fromDir: srcDir, dstDir: nonExistentNestedDst},
		{name: "src nested inside dst", fromDir: srcDir, dstDir: parentDir},
		{name: "dst nested via symlink", fromDir: srcDir, dstDir: nestedThroughSymlink},
		{name: "dst dangling symlink into src", fromDir: srcDir, dstDir: danglingNestedLink},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Config{Storage: config.StorageConfig{Driver: "local", LocalDir: tc.dstDir}}
			var out, errBuf bytes.Buffer
			code := runStorageCommand([]string{"migrate", "--from-dir", tc.fromDir, "--delete-source"}, cfg, &out, &errBuf)
			if code != 2 {
				t.Fatalf("case %q: exit=%d want 2 (stdout=%s stderr=%s)", tc.name, code, out.String(), errBuf.String())
			}
			// Source object must still be intact!
			ok, err := src.Exists(ctx, putRes.Key)
			if err != nil || !ok {
				t.Fatalf("case %q: source object was deleted or unreadable: ok=%v err=%v", tc.name, ok, err)
			}
		})
	}

	if _, err := os.Stat(nonExistentNestedDst); !os.IsNotExist(err) {
		t.Fatalf("expected non-existent nested dst %s not to be created, stat err=%v", nonExistentNestedDst, err)
	}
}
