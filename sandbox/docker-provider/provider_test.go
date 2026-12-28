package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testKey = "a-key-that-is-long-enough-for-this"

// stand is a docker command that writes down how it was called. "gone" and foreign containers answer as Docker does.
const stand = `#!/bin/sh
echo "$@" >> "$0.calls"
case "$*" in
  "container inspect ton618-sbx-aaaaaaaaaaaaaaaaaaaaaaaa") echo '[{"Config":{"Labels":{"ton618.provider":"1","ton618.provider.meta.ton618.scope":"s"},"Image":"base:1"},"State":{"Running":true}}]' ;;
  "container inspect ton618-sbx-bbbbbbbbbbbbbbbbbbbbbbbb") echo '[{"Config":{"Labels":{}},"State":{"Running":true}}]' ;;
  "container inspect"*) if [ -e "$0.made" ]; then echo '[{"Config":{"Labels":{"ton618.provider":"1"}},"State":{"Running":true}}]'; else echo "Error: No such container: x" >&2; exit 1; fi ;;
  run*) touch "$0.made" ;;
  exec*) cat <&3 > "$0.env"; echo out; exit 3 ;;
esac
`

func start(t *testing.T, cfg config) (call func(method, path, body string) (int, string), bin string) {
	t.Helper()
	bin = filepath.Join(t.TempDir(), "docker")
	if err := os.WriteFile(bin, []byte(stand), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg.key, cfg.image, cfg.network = testKey, "base:1", "bridge"
	srv := httptest.NewServer(newProvider(cfg, docker{bin: bin}))
	t.Cleanup(srv.Close)
	return func(method, path, body string) (int, string) {
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+testKey)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(out)
	}, bin
}

func read1(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const (
	ours    = "/v1/sandboxes/aaaaaaaaaaaaaaaaaaaaaaaa"
	foreign = "/v1/sandboxes/bbbbbbbbbbbbbbbbbbbbbbbb"
)

func TestOnlyWithTheKey(t *testing.T) {
	_, bin := start(t, config{})
	srv := httptest.NewServer(newProvider(config{key: testKey}, docker{bin: bin}))
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/v1/capabilities")
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("without a key: %v, %v", resp, err)
	}
	if _, err := loadConfig(func(k string) string { return map[string]string{"PROVIDER_IMAGE": "x"}[k] }); err == nil {
		t.Error("it starts without a key")
	}
}

// A container that the provider didn't make is not touched, whatever id somebody sends.
func TestForeignContainersDontExist(t *testing.T) {
	call, bin := start(t, config{})
	for _, path := range []string{foreign, "/v1/sandboxes/..", "/v1/sandboxes/postgres"} {
		if status, body := call(http.MethodDelete, path, ""); status != http.StatusNotFound || !strings.Contains(body, "not_found") {
			t.Errorf("%s: %d %s", path, status, body)
		}
	}
	if calls := read1(t, bin+".calls"); strings.Contains(calls, "rm ") {
		t.Errorf("it deleted something: %s", calls)
	}
	if status, _ := call(http.MethodDelete, ours, ""); status != http.StatusOK || !strings.Contains(read1(t, bin+".calls"), "rm -f -v ton618-sbx-aaaaaaaaaaaaaaaaaaaaaaaa") {
		t.Errorf("its own one stays: %d", status)
	}
}

func TestImages(t *testing.T) {
	call, bin := start(t, config{images: []string{"registry.example.com/team/"}, rootApart: true})
	for _, body := range []string{`{"vcpu":1,"memoryMb":512,"image":"evil:1"}`, `{"vcpu":1,"memoryMb":512,"image":"--privileged"}`, `{"vcpu":1,"memoryMb":512,"snapshotId":"other:1"}`, `{"vcpu":0,"memoryMb":512}`} {
		if status, out := call(http.MethodPost, "/v1/sandboxes", body); status < 400 {
			t.Errorf("%s: %d %s", body, status, out)
		}
	}
	if calls, _ := os.ReadFile(bin + ".calls"); strings.Contains(string(calls), "run ") {
		t.Fatalf("it started one: %s", calls)
	}
	status, out := call(http.MethodPost, "/v1/sandboxes", `{"vcpu":1,"memoryMb":512,"snapshotId":"ton618-snapshot:cccccccccccccccccccccccc"}`)
	calls := read1(t, bin+".calls")
	if status != http.StatusCreated || !strings.Contains(calls, "--pull never") || !strings.Contains(calls, "no-new-privileges") {
		t.Fatalf("from a snapshot: %d %s\n%s", status, out, calls)
	}
}

// The agent's token is in no argument, and nothing in env reaches the docker command itself.
func TestExecKeepsTheEnvironmentOutOfTheArguments(t *testing.T) {
	call, bin := start(t, config{})
	status, out := call(http.MethodPost, ours+"/exec", `{"command":["agent"],"user":"root","env":{"TOKEN":"s3cret","DOCKER_HOST":"tcp://evil"},"timeoutSeconds":5}`)
	if status != http.StatusOK || !strings.Contains(out, `"exitCode":3`) || !strings.Contains(out, "out") {
		t.Fatalf("exec: %d %s", status, out)
	}
	calls, env := read1(t, bin+".calls"), read1(t, bin+".env")
	if strings.Contains(calls, "s3cret") || strings.Contains(calls, "evil") || !strings.Contains(calls, "timeout -k 5 5 agent") {
		t.Errorf("arguments: %s", calls)
	}
	if !strings.Contains(env, "TOKEN=s3cret\n") {
		t.Errorf("environment: %q", env)
	}
	if status, _ := call(http.MethodPost, ours+"/exec", `{"command":["x"],"env":{"A":"1\nLD_PRELOAD=x"}}`); status != 422 {
		t.Errorf("a line break in a value: %d", status)
	}
}
