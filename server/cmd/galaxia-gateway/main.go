// Command galaxia-gateway serves Official model calls from operator-owned supply in a
// self-hosted magpie (TON-66). galaxia-server forwards each Official request here with a service
// token and a signed principal (workspace, user, tier); the gateway maps the catalog model to
// the tier's magpie target, reserves and settles credits through galaxia-server, meters usage per
// user, rate-limits per user and classifies errors.
//
// Environment:
//
//	GALAXIA_GATEWAY_ADDR              listen address (default 127.0.0.1:8100)
//	GALAXIA_GATEWAY_TOKEN             service token (both directions with galaxia-server)
//	GALAXIA_GATEWAY_PRINCIPAL_KEY     HMAC key of the signed principal
//	GALAXIA_GATEWAY_MAGPIE_URL        magpie base URL (http://10.86.0.1:3425)
//	GALAXIA_GATEWAY_MAGPIE_KEY_SHARED / _TEAM / _OWNER / _RO   magpie gateway keys per tier
//	GALAXIA_GATEWAY_SERVER_URL        galaxia-server base URL (http://127.0.0.1:8000)
//	GALAXIA_GATEWAY_ROUTES            routes.json path
//
// SIGHUP reloads routes.json and re-reads the env file named by GALAXIA_GATEWAY_ENV_FILE
// (default /etc/ton618/gateway.env) for rotated magpie keys.
//
// SIGUSR2 is a zero-downtime binary upgrade (TON-145): the gateway starts the binary at its
// own path (the deploy put the new one there) with the listening socket, the new process
// takes over new connections and becomes systemd's main process, and this one finishes the
// model streams it is serving (up to GALAXIA_GATEWAY_DRAIN_TIMEOUT, default 30m), then exits.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/handoff"
	"github.com/SnowingFox/ton618/server/internal/officialgw"
	"github.com/SnowingFox/ton618/server/internal/sdnotify"
)

func main() {
	logger := log.New(os.Stderr, "galaxia-gateway ", log.LstdFlags|log.LUTC)
	config.NormalizeLegacyEnv(logger.Printf) // TON618_* env vars still work (TON-187)
	addr := envOr("GALAXIA_GATEWAY_ADDR", "127.0.0.1:8100")
	token := os.Getenv("GALAXIA_GATEWAY_TOKEN")
	pkey := os.Getenv("GALAXIA_GATEWAY_PRINCIPAL_KEY")
	if len(token) < 32 || len(pkey) < 32 {
		logger.Fatal("GALAXIA_GATEWAY_TOKEN and GALAXIA_GATEWAY_PRINCIPAL_KEY must be set (32+ chars)")
	}
	routesPath := envOr("GALAXIA_GATEWAY_ROUTES", "/opt/ton618/current/deploy/lighthouse/gateway/routes.json")
	routes, err := officialgw.LoadRoutes(routesPath)
	if err != nil {
		logger.Fatalf("routes: %v", err)
	}
	client := &http.Client{Transport: &http.Transport{
		MaxIdleConns: 64, MaxIdleConnsPerHost: 32, IdleConnTimeout: 90 * time.Second,
		ResponseHeaderTimeout: 5 * time.Minute,
	}}
	gw := officialgw.New(officialgw.Config{
		MagpieURL:    envOr("GALAXIA_GATEWAY_MAGPIE_URL", "http://10.86.0.1:3425"),
		Keys:         keysFromEnv(os.Getenv),
		ServiceToken: token,
		PrincipalKey: []byte(pkey),
		Routes:       routes,
		Ledger: &officialgw.HTTPLedger{
			BaseURL: envOr("GALAXIA_GATEWAY_SERVER_URL", "http://127.0.0.1:8000"), Token: token,
			Client: &http.Client{Timeout: 15 * time.Second},
		},
		Client: client,
		Logger: logger,
	})

	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	go func() {
		for range hup {
			r, err := officialgw.LoadRoutes(routesPath)
			if err != nil {
				logger.Printf("reload: routes: %v (kept the old ones)", err)
				continue
			}
			env := readEnvFile(envOr("GALAXIA_GATEWAY_ENV_FILE", "/etc/ton618/gateway.env"))
			k := keysFromEnv(func(n string) string {
				if v, ok := env[n]; ok {
					return v
				}
				return os.Getenv(n)
			})
			gw.Reload(r, k)
			logger.Printf("reloaded routes (%d models) and keys", len(r.Models))
		}
	}()

	execPath := handoff.ResolveExecutable()
	ln, inherited, err := handoff.AcquireListener(addr)
	if err != nil {
		logger.Fatalf("listen %s: %v", addr, err)
	}
	srv := &http.Server{Handler: gw.Handler(), ReadHeaderTimeout: 10 * time.Second}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	logger.Printf("listening on %s (pid %d, inherited=%v), %d Official routes", addr, os.Getpid(), inherited, len(routes.Models))
	if err := sdnotify.Ready(fmt.Sprintf("serving on %s (pid %d)", addr, os.Getpid())); err != nil {
		logger.Printf("sd_notify: %v", err)
	}
	handoff.SignalReady()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	upgrade := make(chan os.Signal, 1)
	signal.Notify(upgrade, syscall.SIGUSR2)
	for {
		select {
		case err := <-served:
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Fatal(err)
			}
			return
		case <-stop:
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			_ = srv.Shutdown(ctx)
			cancel()
			return
		case <-upgrade:
			pid, err := handoff.SpawnAndHandoff(execPath, os.Args[1:], ln, nil, 20*time.Second)
			if err != nil {
				logger.Printf("upgrade failed, still serving: %v", err)
				continue
			}
			// The successor accepts new connections; finish the streams we already serve.
			drain := envDuration("GALAXIA_GATEWAY_DRAIN_TIMEOUT", 30*time.Minute)
			logger.Printf("handed the listener to pid %d; draining in-flight requests (cap %s)", pid, drain)
			ctx, cancel := context.WithTimeout(context.Background(), drain)
			go func() {
				select {
				case <-stop: // a stop while draining ends the remaining streams now
					cancel()
				case <-ctx.Done():
				}
			}()
			if err := srv.Shutdown(ctx); err != nil {
				logger.Printf("drain ended with requests still open: %v", err)
			}
			cancel()
			logger.Printf("drained; exiting")
			return
		}
	}
}

func envDuration(k string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(strings.TrimSpace(os.Getenv(k))); err == nil && d > 0 {
		return d
	}
	return def
}

func keysFromEnv(get func(string) string) officialgw.Keys {
	return officialgw.Keys{
		Shared:   get("GALAXIA_GATEWAY_MAGPIE_KEY_SHARED"),
		Team:     get("GALAXIA_GATEWAY_MAGPIE_KEY_TEAM"),
		Owner:    get("GALAXIA_GATEWAY_MAGPIE_KEY_OWNER"),
		ReadOnly: get("GALAXIA_GATEWAY_MAGPIE_KEY_RO"),
	}
}

// readEnvFile parses KEY=VALUE lines (the gateway may not be able to read the root-only file
// on reload; it then keeps the environment's values).
func readEnvFile(path string) map[string]string {
	out := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out
}

func envOr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}
