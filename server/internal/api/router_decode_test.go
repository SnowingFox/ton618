package api

import (
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecodeJSONEmptyBodyIsNotAnError(t *testing.T) {
	r := httptest.NewRequest("POST", "/", strings.NewReader(""))
	var dst map[string]any
	if err := decodeJSON(r, &dst); err != nil {
		t.Fatalf("empty body: want nil error, got %v", err)
	}
}

func TestDecodeJSONValidBody(t *testing.T) {
	r := httptest.NewRequest("POST", "/", strings.NewReader(`{"title":"foo"}`))
	var dst struct {
		Title string `json:"title"`
	}
	if err := decodeJSON(r, &dst); err != nil {
		t.Fatalf("valid body: want nil error, got %v", err)
	}
	if dst.Title != "foo" {
		t.Fatalf("want title %q, got %q", "foo", dst.Title)
	}
}

func TestDecodeJSONTruncatedBodyIsAnError(t *testing.T) {
	r := httptest.NewRequest("POST", "/", strings.NewReader(`{"title":"foo`))
	var dst struct {
		Title string `json:"title"`
	}
	err := decodeJSON(r, &dst)
	if err == nil {
		t.Fatal("truncated body: want an error, got nil")
	}
	if errors.Is(err, io.EOF) {
		t.Fatalf("truncated body: want io.ErrUnexpectedEOF, got plain io.EOF (%v)", err)
	}
}
