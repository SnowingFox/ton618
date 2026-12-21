package blobstore

import (
	"errors"
	"testing"
	"time"
)

func TestValidateKeyRules(t *testing.T) {
	valid := map[string]string{
		"docs/hello.txt":      "docs/hello.txt",
		"/docs/hello.txt":     "docs/hello.txt",
		"a/b-c_d.e":           "a/b-c_d.e",
		"blobs/sha256/ab/cd":  "blobs/sha256/ab/cd",
		"dir/name..with.dots": "dir/name..with.dots",
	}
	for raw, want := range valid {
		got, err := ValidateKey(raw)
		if err != nil || got != want {
			t.Errorf("ValidateKey(%q) = %q, %v; want %q, nil", raw, got, err, want)
		}
	}

	invalid := []string{
		"",
		"/",
		"trailing/",
		"../escape",
		"a/../b",
		"a/./b",
		"a//b",
		"//a",
		"a\\b",
		"a\x00b",
		"a\nb",
		"a\x7fb",
	}
	for _, raw := range invalid {
		if got, err := ValidateKey(raw); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("ValidateKey(%q) = %q, %v; want ErrInvalidKey", raw, got, err)
		}
	}
}

func TestValidatePrefixRules(t *testing.T) {
	valid := map[string]string{
		"":         "",
		"/":        "",
		"///":      "",
		"docs":     "docs",
		"docs/":    "docs/",
		"/docs/":   "docs/",
		"docs/sub": "docs/sub",
	}
	for raw, want := range valid {
		got, err := ValidatePrefix(raw)
		if err != nil || got != want {
			t.Errorf("ValidatePrefix(%q) = %q, %v; want %q, nil", raw, got, err, want)
		}
	}

	invalid := []string{
		"../escape",
		"a/../b",
		"a/./b",
		"a//b",
		"a\\b",
		"a\x00b",
		"a\tb",
	}
	for _, raw := range invalid {
		if got, err := ValidatePrefix(raw); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("ValidatePrefix(%q) = %q, %v; want ErrInvalidKey", raw, got, err)
		}
	}
}

func TestContentKeyRoundTrip(t *testing.T) {
	digest := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	if got, want := BlobKey(digest), "blobs/sha256/01/"+digest[2:]; got != want {
		t.Fatalf("BlobKey = %q, want %q", got, want)
	}
	if got, want := ContentKey("/drive/ws-1/", digest), "drive/ws-1/sha256/01/"+digest[2:]; got != want {
		t.Fatalf("ContentKey drive = %q, want %q", got, want)
	}
	if got, want := ContentKey("", digest), "blobs/sha256/01/"+digest[2:]; got != want {
		t.Fatalf("ContentKey default namespace = %q, want %q", got, want)
	}
	if got := ContentKey("blobs", "abc"); got != "blobs/sha256/ab/c" {
		t.Fatalf("ContentKey short digest = %q", got)
	}

	key := ContentKey("attachments/ws-1", digest)
	if !IsContentAddressedKey(key) {
		t.Fatalf("IsContentAddressedKey(%q) = false", key)
	}
	if got, ok := SHA256FromContentKey(key); !ok || got != digest {
		t.Fatalf("SHA256FromContentKey(%q) = %q, %v", key, got, ok)
	}
	if IsContentAddressedKey("docs/hello.txt") {
		t.Fatal("docs/hello.txt must not be content-addressed")
	}
	if _, ok := SHA256FromContentKey(ContentKey("blobs", "ABC")); ok {
		t.Fatal("non-hex digest must not parse as content-addressed")
	}
}

func TestResolvePutOptionsDefaultsAndOverrides(t *testing.T) {
	digest := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	caKey := ContentKey("drive/ws-1", digest)

	def := ResolvePutOptions("docs/plain.txt")
	if def.ContentType != "application/octet-stream" || def.CacheControl != "" {
		t.Fatalf("plain defaults = %+v", def)
	}

	immutable := ResolvePutOptions(caKey)
	if immutable.ContentType != "application/octet-stream" || immutable.CacheControl != ImmutableCacheControl {
		t.Fatalf("content-addressed defaults = %+v", immutable)
	}

	overridden := ResolvePutOptions(caKey,
		WithContentType(" text/plain "),
		WithCacheControl(" no-store "),
		WithContentLength(12),
		WithSHA256(" "+digest+" "),
		WithMetadata(map[string]string{
			" Author ": " Ada ",
			"":         "ignored",
		}),
	)
	if overridden.ContentType != "text/plain" || overridden.CacheControl != "no-store" {
		t.Fatalf("overrides = %+v", overridden)
	}
	if !overridden.HasLength || overridden.ContentLength != 12 {
		t.Fatalf("length option = %+v", overridden)
	}
	if overridden.SHA256 != digest {
		t.Fatalf("SHA256 = %q", overridden.SHA256)
	}
	if len(overridden.Metadata) != 1 || overridden.Metadata["author"] != "Ada" {
		t.Fatalf("metadata = %+v", overridden.Metadata)
	}

	ignored := ResolvePutOptions("x", WithContentLength(-1), WithSHA256("not-a-digest"))
	if ignored.HasLength || ignored.SHA256 != "" {
		t.Fatalf("invalid options should be ignored: %+v", ignored)
	}
}

func TestPresignOptionsEffectiveTTL(t *testing.T) {
	cases := []struct {
		name string
		ttl  time.Duration
		want time.Duration
	}{
		{"default", 0, DefaultPresignTTL},
		{"negative default", -time.Minute, DefaultPresignTTL},
		{"minimum clamp", 250 * time.Millisecond, time.Second},
		{"within range", 2 * time.Minute, 2 * time.Minute},
		{"maximum clamp", 3 * time.Hour, MaxPresignTTL},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := (PresignOptions{TTL: tc.ttl}).EffectiveTTL(); got != tc.want {
				t.Fatalf("EffectiveTTL = %v, want %v", got, tc.want)
			}
		})
	}
}
