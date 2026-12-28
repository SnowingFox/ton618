package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"
)

func (p *provider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id := r.Header.Get("X-Request-Id")
	given, want := sha256.Sum256([]byte(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))), sha256.Sum256([]byte(p.cfg.key))
	if subtle.ConstantTimeCompare(given[:], want[:]) != 1 {
		answer(w, 0, nil, &refusal{http.StatusUnauthorized, "unauthorized", "wrong API key"})
		return
	}
	t0 := time.Now()
	status, out, err := p.route(r)
	status = answer(w, status, out, err)
	log.Printf("%s %s %d %s request_id=%.80q", r.Method, r.URL.Path, status, time.Since(t0).Round(time.Millisecond), id)
}

func (p *provider) route(r *http.Request) (int, any, error) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if parts[0] != "v1" || len(parts) < 2 {
		return 0, nil, errNoRoute
	}
	// A caller that hangs up doesn't stop what it has begun: the next request finds a clear state.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 15*time.Minute)
	defer cancel()
	switch route := r.Method + " " + parts[1]; {
	case route == "GET capabilities" && len(parts) == 2:
		return http.StatusOK, map[string]any{"protocol": protocolVersion, "pause": true, "memoryPause": false, "keepsPaused": true, "snapshots": true,
			"images": true, "files": true, "rootApart": p.cfg.rootApart, "isolation": p.isolation(), "defaultImage": p.cfg.image}, nil
	case parts[1] == "sandboxes":
		return p.sandboxes(ctx, r, parts[2:])
	case parts[1] == "snapshots":
		return p.snapshots(ctx, r, parts[2:])
	}
	return 0, nil, errNoRoute
}

var errNoRoute = &refusal{http.StatusNotImplemented, "unsupported", "this provider has no such call"}

func (p *provider) isolation() string {
	if p.cfg.runtime == "runsc" {
		return "gvisor"
	}
	return "container"
}

func (p *provider) sandboxes(ctx context.Context, r *http.Request, rest []string) (int, any, error) {
	one := func(v sandboxView, err error) (int, any, error) {
		return http.StatusOK, map[string]any{"sandbox": v}, err
	}
	action := r.Method
	if len(rest) == 2 && r.Method == http.MethodPut && rest[1] == "files" {
		return http.StatusOK, map[string]any{}, p.writeFile(ctx, rest[0], r.URL.Query().Get("path"), r.URL.Query().Get("user"), http.MaxBytesReader(nil, r.Body, maxFile))
	}
	if len(rest) == 2 && r.Method == http.MethodPost {
		action = rest[1]
	} else if len(rest) > 1 {
		return 0, nil, errNoRoute
	}
	if len(rest) == 0 {
		switch r.Method {
		case http.MethodGet:
			all, err := p.list(ctx, r.URL.Query().Get("scope"))
			return http.StatusOK, map[string]any{"sandboxes": all}, err
		case http.MethodPost:
			var in createRequest
			if err := read(r, &in); err != nil {
				return 0, nil, err
			}
			v, err := p.create(ctx, r.Header.Get("Idempotency-Key"), in)
			return http.StatusCreated, map[string]any{"sandbox": v}, err
		}
		return 0, nil, errNoRoute
	}
	var in struct {
		TimeoutSeconds int64 `json:"timeoutSeconds"`
	}
	id := rest[0]
	switch action {
	case http.MethodGet:
		c, err := p.find(ctx, id)
		return one(p.view(id, c), err)
	case http.MethodDelete:
		return http.StatusOK, map[string]any{}, p.remove(ctx, id)
	case "pause":
		return one(p.pause(ctx, id))
	case "resume", "renew":
		if err := read(r, &in); err != nil {
			return 0, nil, err
		}
		if action == "resume" {
			return one(p.resume(ctx, id, in.TimeoutSeconds))
		}
		return one(p.renew(ctx, id, in.TimeoutSeconds))
	case "exec":
		var e execRequest
		if err := read(r, &e); err != nil {
			return 0, nil, err
		}
		out, err := p.exec(ctx, id, e)
		return http.StatusOK, map[string]any{"exitCode": out.exitCode, "stdout": out.stdout, "stderr": out.stderr}, err
	}
	return 0, nil, errNoRoute
}

func (p *provider) snapshots(ctx context.Context, r *http.Request, rest []string) (int, any, error) {
	switch {
	case r.Method == http.MethodPost && len(rest) == 0:
		var in struct {
			SandboxID string `json:"sandboxId"`
		}
		if err := read(r, &in); err != nil {
			return 0, nil, err
		}
		if _, err := p.find(ctx, in.SandboxID); err != nil {
			return 0, nil, err
		}
		ref := snapshotRepo + ":" + randomID()
		if _, err := p.d.run(ctx, "commit", "--change", "LABEL "+labelOurs+"=1", namePrefix+in.SandboxID, ref); err != nil {
			return 0, nil, err
		}
		return http.StatusCreated, map[string]any{"snapshot": map[string]any{"id": ref, "createdAt": time.Now().UTC().Format(time.RFC3339)}}, nil
	case r.Method == http.MethodGet && len(rest) == 0:
		out, err := p.d.run(ctx, "images", snapshotRepo, "--format", "{{.Repository}}:{{.Tag}}")
		list := []map[string]string{}
		for _, ref := range strings.Fields(out) {
			list = append(list, map[string]string{"id": ref})
		}
		return http.StatusOK, map[string]any{"snapshots": list}, err
	case r.Method == http.MethodDelete && len(rest) == 1:
		if !snapshotRe.MatchString(rest[0]) {
			return 0, nil, &refusal{404, "not_found", "no such snapshot"}
		}
		_, err := p.d.run(ctx, "rmi", rest[0])
		if errors.Is(err, errNoSuch) {
			err = &refusal{404, "not_found", "no such snapshot"}
		}
		return http.StatusOK, map[string]any{}, err
	}
	return 0, nil, errNoRoute
}

func read(r *http.Request, into any) error {
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 8<<20)).Decode(into); err != nil {
		return &refusal{http.StatusBadRequest, "invalid", "the body is not the JSON that this call needs"}
	}
	return nil
}

func answer(w http.ResponseWriter, status int, out any, err error) int {
	var ref *refusal
	if err != nil && !errors.As(err, &ref) {
		log.Printf("docker-provider: %v", err)
		ref = &refusal{http.StatusInternalServerError, "retry", "Docker didn't do it. The provider's log says why"}
	}
	if ref != nil {
		status, out = ref.status, map[string]any{"error": map[string]string{"code": ref.code, "message": ref.message}}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(out)
	return status
}
