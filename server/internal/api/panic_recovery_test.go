package api

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPanicInAHandler(t *testing.T) {
	var out bytes.Buffer
	old := log.Writer()
	log.SetOutput(&out)
	defer log.SetOutput(old)
	serve := func(value any) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		recoverPanic(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(value) })).ServeHTTP(w, httptest.NewRequest("GET", "/x", nil))
		return w
	}
	if w := serve("Dear Ada, my salary"); w.Code != http.StatusInternalServerError {
		t.Errorf("status %d", w.Code)
	}
	if got := out.String(); strings.Contains(got, "salary") || !strings.Contains(got, "recovered panic: string") || !strings.Contains(got, "panic_recovery_test.go") {
		t.Errorf("log = %q", got)
	}
	defer func() {
		if recover() != http.ErrAbortHandler {
			t.Error("a handler can no longer end its response")
		}
	}()
	serve(http.ErrAbortHandler)
}
