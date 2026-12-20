package main

import (
	"context"
	"log"
	"net/http"
)

// shutdownHTTPServers gracefully stops the main HTTP server and optional machine listener.
func shutdownHTTPServers(ctx context.Context, httpServer, machineServer *http.Server, logger *log.Logger, label string) {
	if err := httpServer.Shutdown(ctx); err != nil {
		logger.Printf("http server %s shutdown error: %v", label, err)
	}
	if machineServer != nil {
		if err := machineServer.Shutdown(ctx); err != nil {
			logger.Printf("machine listener %s shutdown error: %v", label, err)
		}
	}
}
