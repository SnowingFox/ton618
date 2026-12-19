package main

import (
	"bytes"
	"context"
	"encoding/json"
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
