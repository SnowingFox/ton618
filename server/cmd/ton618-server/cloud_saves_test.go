package main

import (
	"path/filepath"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

func TestWhereCloudSavesGo(t *testing.T) {
	root := t.TempDir()
	load := func(env map[string]string) sandbox.Config {
		sc, err := sandbox.LoadConfig(func(k string) string { return env[k] })
		if err != nil {
			t.Fatal(err)
		}
		return sc
	}
	cfg := config.Config{BlobDir: filepath.Join(root, "blobs")}
	if k, err := newCloudSaves(cfg, load(nil), &db.DB{}); k != nil || err != nil {
		t.Errorf("without a folder: %+v, %v", k, err)
	}
	k, err := newCloudSaves(cfg, load(map[string]string{"TON618_CLOUD_SAVES_DIR": filepath.Join(root, "saves")}), &db.DB{})
	if err != nil || k.Files.Dir != filepath.Join(root, "saves") || k.Files.MinFree != 15<<30 || k.Limit.Bytes != 500<<20 || k.Limit.FileBytes != 500<<20 || k.All != 5<<30 {
		t.Fatalf("%+v, %v", k, err)
	}
	if n := k.Limit.Packed(); n > k.All/2 {
		t.Errorf("one save reserves %d of %d bytes", n, k.All)
	}
	for _, bad := range []string{"blobs", "blobs/saves", "blobs/../blobs/x"} {
		if k, err := newCloudSaves(cfg, load(map[string]string{"TON618_CLOUD_SAVES_DIR": root + "/" + bad}), &db.DB{}); err == nil {
			t.Errorf("in the folder for attachments (%s): %+v", bad, k)
		}
	}
	if k, err := newCloudSaves(cfg, load(map[string]string{"TON618_CLOUD_SAVES_DIR": filepath.Join(root, "blobs-saves")}), &db.DB{}); err != nil || k == nil {
		t.Errorf("a folder with a similar name: %v", err)
	}
}
