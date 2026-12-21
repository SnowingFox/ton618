package blobstore

import (
	"path/filepath"
	"testing"
)

func TestNormalizeDriverAliases(t *testing.T) {
	cases := map[string]string{
		"":              DriverLocal,
		"local":         DriverLocal,
		" FS ":          DriverLocal,
		"file":          DriverLocal,
		"s3":            DriverS3,
		"R2":            DriverS3,
		"aws":           DriverS3,
		"cloudflare-r2": DriverS3,
		" GCS ":         "gcs",
	}
	for raw, want := range cases {
		if got := NormalizeDriver(raw); got != want {
			t.Errorf("NormalizeDriver(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestOpenDriverSelection(t *testing.T) {
	root := t.TempDir()
	store, err := Open(OpenConfig{LocalDir: root})
	if err != nil {
		t.Fatalf("Open default or local: %v", err)
	}
	if store.Kind() != DriverLocal {
		t.Fatalf("Kind = %q, want %q", store.Kind(), DriverLocal)
	}
	if got, want := store.Info().Root, filepath.Clean(root); got != want {
		t.Fatalf("Info().Root = %q, want %q", got, want)
	}

	if _, err := Open(OpenConfig{Driver: "gcs", LocalDir: root}); err == nil {
		t.Fatal("Open unsupported driver should fail")
	}
	if _, err := Open(OpenConfig{Driver: DriverS3, S3: S3Config{}}); err == nil {
		t.Fatal("Open s3 without bucket/credentials should fail")
	}
}
