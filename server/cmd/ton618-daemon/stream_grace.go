package main

import (
	"log"
	"os"
	"strings"
	"time"
)

// streamGraceEnv sets how long running agents continue while the server can't be reached, as a Go
// duration ("90m"); "0" stops them as soon as the connection is lost.
const streamGraceEnv = "TON618_STREAM_GRACE"

// defaultStreamGrace is for personal computers: long enough for a server update, a train ride or
// a lunch with the lid closed.
const defaultStreamGrace = 3 * time.Hour

func deviceStreamGrace(logger *log.Logger) time.Duration {
	raw := strings.TrimSpace(os.Getenv(streamGraceEnv))
	if raw == "" {
		return defaultStreamGrace
	}
	if raw == "0" {
		return 0
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 {
		logger.Printf("%s=%q is not a duration such as 90m; using %s", streamGraceEnv, raw, defaultStreamGrace)
		return defaultStreamGrace
	}
	return d
}
