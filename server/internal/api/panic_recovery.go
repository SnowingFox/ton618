package api

import (
	"log"
	"net/http"
	"runtime/debug"

	"github.com/SnowingFox/ton618/server/internal/errkind"
)

// recoverPanic answers a panic in a handler with a 500, like chi's Recoverer. The log gets the kind of the
// panic and the stack, not its value, which can hold what a person wrote (TON-406).
func recoverPanic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			p := recover()
			if p == nil {
				return
			}
			if p == http.ErrAbortHandler {
				panic(p) // the response ends here on purpose
			}
			log.Printf("api: %s request: recovered panic: %s\n%s", r.Method, errkind.Panic(p), debug.Stack())
			if r.Header.Get("Connection") != "Upgrade" {
				w.WriteHeader(http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}
