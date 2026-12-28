// Command docker-provider runs ton618's Cloud sandboxes as containers of one Docker host. It is the reference for the open
// provider protocol (docs/cloud/PROVIDER-PROTOCOL.md): standard library only, and Docker itself holds all state.
//
// Containers share the host's kernel. Use it for people you trust, not for a server with open sign-up.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

type config struct {
	addr, key, image, network, runtime string
	dataRoot                           string   // where Docker keeps containers and images: its free space is what ton618 hears
	rootApart                          bool     // nobody in a sandbox can become root, also not with sudo
	diskLimit                          bool     // Docker's storage can limit the disk of one container
	images                             []string // prefixes of images that a request may name ("*" = every one)
}

func loadConfig(get func(string) string) (config, error) {
	c := config{addr: firstOf(get("PROVIDER_ADDR"), "127.0.0.1:8700"), key: get("PROVIDER_API_KEY"), image: get("PROVIDER_IMAGE"),
		network: firstOf(get("PROVIDER_NETWORK"), "bridge"), runtime: get("PROVIDER_RUNTIME"), rootApart: get("PROVIDER_ROOT_APART") == "true",
		dataRoot: firstOf(get("PROVIDER_DATA_ROOT"), "/var/lib/docker"), diskLimit: get("PROVIDER_DISK_LIMIT") == "true"}
	for _, p := range strings.Split(get("PROVIDER_ALLOWED_IMAGES"), ",") {
		if p = strings.TrimSpace(p); p != "" {
			c.images = append(c.images, p)
		}
	}
	switch {
	case len(c.key) < 24:
		return c, errors.New("PROVIDER_API_KEY needs at least 24 characters")
	case c.image == "":
		return c, errors.New("PROVIDER_IMAGE is not set: the base image of new sandboxes")
	case c.network == "host" || strings.HasPrefix(c.network, "container:"):
		return c, errors.New("PROVIDER_NETWORK must not be the host's network")
	}
	return c, nil
}

func (c config) allows(image string) bool {
	if image == c.image {
		return true
	}
	for _, p := range c.images {
		if p == "*" || strings.HasPrefix(image, p) {
			return true
		}
	}
	return false
}

func main() {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		log.Fatal(err)
	}
	p := newProvider(cfg, docker{bin: "docker"})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go p.stopExpired(ctx, 15*time.Second)
	srv := &http.Server{Addr: cfg.addr, Handler: p, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		end, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = srv.Shutdown(end)
	}()
	log.Printf("docker-provider: listening on %s, base image %s", cfg.addr, cfg.image)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
