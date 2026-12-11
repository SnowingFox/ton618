package blobstore_test

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/config"
)

// TestR2Live writes, reads, lists and deletes one object under test/ in the real bucket. It
// runs only with TON618_R2_LIVE_TEST=1 and the TON618_R2_* credentials set.
func TestR2Live(t *testing.T) {
	if os.Getenv("TON618_R2_LIVE_TEST") != "1" {
		t.Skip("set TON618_R2_LIVE_TEST=1 and TON618_R2_* to run against the real R2 bucket")
	}
	cfg := config.R2Config{
		AccountID:       os.Getenv("TON618_R2_ACCOUNT_ID"),
		AccessKeyID:     os.Getenv("TON618_R2_ACCESS_KEY_ID"),
		SecretAccessKey: os.Getenv("TON618_R2_SECRET_ACCESS_KEY"),
		Bucket:          os.Getenv("TON618_R2_BUCKET"),
		Endpoint:        os.Getenv("TON618_R2_ENDPOINT"),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	r2, err := blobstore.NewR2(ctx, cfg)
	if err != nil {
		t.Skipf("R2 is not configured: %v", err)
	}
	prefix := "test/" + uuid.NewString() + "/"
	key := prefix + "live.tar.zst"
	t.Cleanup(func() { _ = r2.Delete(context.Background(), key) })

	body := "ton618 live R2 test " + time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := r2.PutIfAbsent(ctx, key, strings.NewReader(body)); err != nil {
		t.Fatalf("put: %v", err)
	}
	if _, err := r2.PutIfAbsent(ctx, key, strings.NewReader("again")); !errors.Is(err, blobstore.ErrExists) {
		t.Fatalf("conditional put on an existing key: want ErrExists, got %v", err)
	}
	rc, err := r2.Get(ctx, key)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(got) != body {
		t.Fatalf("get = %q, want %q", got, body)
	}
	infos, err := r2.ListInfo(ctx, prefix)
	if err != nil || len(infos) != 1 || infos[0].Key != key || infos[0].Size != int64(len(body)) {
		t.Fatalf("list = %+v %v", infos, err)
	}
	if err := r2.Delete(ctx, key); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if ok, err := r2.Exists(ctx, key); err != nil || ok {
		t.Fatalf("exists after delete: %v %v", ok, err)
	}
}
