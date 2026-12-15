package api

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestDecodeJSON (TON-16): an empty body is "no input", a truncated one is an error.
func TestDecodeJSON(t *testing.T) {
	type payload struct {
		Title string `json:"title"`
	}

	t.Run("empty body", func(t *testing.T) {
		var dst payload
		if err := decodeJSON(httptest.NewRequest(http.MethodPost, "/", strings.NewReader("")), &dst); err != nil {
			t.Fatalf("empty body: want nil, got %v", err)
		}
	})

	t.Run("valid body", func(t *testing.T) {
		var dst payload
		if err := decodeJSON(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"title":"foo"}`)), &dst); err != nil {
			t.Fatalf("valid body: %v", err)
		}
		if dst.Title != "foo" {
			t.Fatalf("title = %q, want foo", dst.Title)
		}
	})

	for _, body := range []string{`{"title":"foo`, `{"title":`, `{`} {
		t.Run("truncated "+body, func(t *testing.T) {
			var dst payload
			err := decodeJSON(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)), &dst)
			if err == nil {
				t.Fatalf("truncated body %q: want an error, got nil (title=%q)", body, dst.Title)
			}
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("truncated body %q: want io.ErrUnexpectedEOF, got %v", body, err)
			}
		})
	}
}
