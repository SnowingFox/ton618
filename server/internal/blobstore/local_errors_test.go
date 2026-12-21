package blobstore

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalFSMissingKeyErrors(t *testing.T) {
	ctx := context.Background()
	store, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}

	if _, err := store.Get(ctx, "missing/blob.bin"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get missing: err=%v want ErrNotFound", err)
	}
	if _, err := store.GetRange(ctx, "missing/blob.bin", ByteRange{0, 0}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetRange missing: err=%v want ErrNotFound", err)
	}
	if _, err := store.Head(ctx, "missing/blob.bin"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Head missing: err=%v want ErrNotFound", err)
	}
	if ok, err := store.Exists(ctx, "missing/blob.bin"); err != nil || ok {
		t.Fatalf("Exists missing = %v, %v; want false, nil", ok, err)
	}
	if err := store.Delete(ctx, "missing/blob.bin"); err != nil {
		t.Fatalf("Delete missing should be idempotent: %v", err)
	}

	if _, err := store.Put(ctx, "/nested/file.txt", strings.NewReader("payload")); err != nil {
		t.Fatalf("Put with leading slash: %v", err)
	}
	rc, err := store.Get(ctx, "nested/file.txt")
	if err != nil {
		t.Fatalf("Get normalized key: %v", err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(got) != "payload" {
		t.Fatalf("Get normalized key body = %q", got)
	}
}

func TestLocalFSInvalidKeysAndTraversalContainment(t *testing.T) {
	ctx := context.Background()
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	store, err := NewLocalFS(root)
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}

	badKeys := []string{"../escape.txt", "a/../b", "a\\b", "a\x00b", "trailing/"}
	for _, key := range badKeys {
		if _, err := store.Put(ctx, key, strings.NewReader("x")); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("Put(%q): err=%v want ErrInvalidKey", key, err)
		}
		if _, err := store.Get(ctx, key); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("Get(%q): err=%v want ErrInvalidKey", key, err)
		}
		if _, err := store.GetRange(ctx, key, ByteRange{0, 0}); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("GetRange(%q): err=%v want ErrInvalidKey", key, err)
		}
		if _, err := store.Head(ctx, key); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("Head(%q): err=%v want ErrInvalidKey", key, err)
		}
		if _, err := store.Exists(ctx, key); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("Exists(%q): err=%v want ErrInvalidKey", key, err)
		}
		if err := store.Delete(ctx, key); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("Delete(%q): err=%v want ErrInvalidKey", key, err)
		}
	}

	if _, err := store.List(ctx, "../escape"); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("List traversal prefix: err=%v want ErrInvalidKey", err)
	}
	if _, err := os.Stat(filepath.Join(parent, "escape.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("traversal key must not create a file outside root: stat err=%v", err)
	}

	if _, err := store.Put(ctx, "dir/child.txt", strings.NewReader("child")); err != nil {
		t.Fatalf("Put child: %v", err)
	}
	if _, err := store.Get(ctx, "dir"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get directory key: err=%v want ErrNotFound", err)
	}
	if _, err := store.GetRange(ctx, "dir", ByteRange{0, 0}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetRange directory key: err=%v want ErrNotFound", err)
	}
	if _, err := store.Head(ctx, "dir"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Head directory key: err=%v want ErrNotFound", err)
	}
	if ok, err := store.Exists(ctx, "dir"); err != nil || ok {
		t.Fatalf("Exists directory key = %v, %v; want false, nil", ok, err)
	}
}

func TestLocalFSDeleteRemovesObject(t *testing.T) {
	ctx := context.Background()
	store, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}
	if _, err := store.Put(ctx, "a/b.txt", strings.NewReader("delete-me")); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if err := store.Delete(ctx, "a/b.txt"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := store.Delete(ctx, "a/b.txt"); err != nil {
		t.Fatalf("second Delete: %v", err)
	}
	if _, err := store.Get(ctx, "a/b.txt"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get after Delete: err=%v want ErrNotFound", err)
	}
	if _, err := store.Head(ctx, "a/b.txt"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Head after Delete: err=%v want ErrNotFound", err)
	}
	if _, err := store.GetRange(ctx, "a/b.txt", ByteRange{0, 0}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetRange after Delete: err=%v want ErrNotFound", err)
	}
	if ok, err := store.Exists(ctx, "a/b.txt"); err != nil || ok {
		t.Fatalf("Exists after Delete = %v, %v; want false, nil", ok, err)
	}
}

func TestLocalFSCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	store, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}

	if _, err := store.Put(ctx, "k", strings.NewReader("v")); !errors.Is(err, context.Canceled) {
		t.Errorf("Put: err=%v want context.Canceled", err)
	}
	if _, err := store.Get(ctx, "k"); !errors.Is(err, context.Canceled) {
		t.Errorf("Get: err=%v want context.Canceled", err)
	}
	if _, err := store.GetRange(ctx, "k", ByteRange{0, 0}); !errors.Is(err, context.Canceled) {
		t.Errorf("GetRange: err=%v want context.Canceled", err)
	}
	if _, err := store.Head(ctx, "k"); !errors.Is(err, context.Canceled) {
		t.Errorf("Head: err=%v want context.Canceled", err)
	}
	if _, err := store.Exists(ctx, "k"); !errors.Is(err, context.Canceled) {
		t.Errorf("Exists: err=%v want context.Canceled", err)
	}
	if err := store.Delete(ctx, "k"); !errors.Is(err, context.Canceled) {
		t.Errorf("Delete: err=%v want context.Canceled", err)
	}
	if _, err := store.List(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Errorf("List: err=%v want context.Canceled", err)
	}
	if res := store.Health(ctx); res.OK || res.Error == "" {
		t.Errorf("Health with canceled ctx = %+v", res)
	}
}
