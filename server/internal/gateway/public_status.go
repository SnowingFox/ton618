package gateway

import "net/http"

// PublicStatus keeps a model call's error readable behind a public address (TON-422). Cloudflare replaces a 502, a 504 and
// most of its own 52x with a page and "Retry-After: 60" or more. An agent then learns nothing about the reason, and tries
// again once a minute for a long time. A 503 comes through as it is, so it stands in for them. A provider behind Cloudflare
// sends the same header with these, so it goes too. A provider's own 429 or 503 keeps it. What we record is the real status.
func PublicStatus(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { next.ServeHTTP(&publicStatusWriter{w}, r) })
}

type publicStatusWriter struct{ http.ResponseWriter }

func (w *publicStatusWriter) WriteHeader(status int) {
	if status == http.StatusBadGateway || status == http.StatusGatewayTimeout || (status >= 520 && status <= 527) || status == 530 {
		w.Header().Del("Retry-After")
		status = http.StatusServiceUnavailable
	}
	w.ResponseWriter.WriteHeader(status)
}

// Flush and Unwrap keep streams unbuffered, for callers that ask for a Flusher and for http.ResponseController.
func (w *publicStatusWriter) Flush() { _ = http.NewResponseController(w.ResponseWriter).Flush() }

func (w *publicStatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
