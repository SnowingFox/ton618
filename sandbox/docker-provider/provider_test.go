package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
  "image inspect"*) if grep -q "^commit .* $3\$" "$0.calls"; then echo '[{"Created":"2026-12-28T00:00:00Z","Size":7}]'; else echo "Error: No such image: $3" >&2; exit 1; fi ;;
  pull*missing/*) echo "Error response from daemon: manifest for missing/base:1 not found: manifest unknown: manifest unknown" >&2; exit 1 ;;
  pull*typo.invalid/*) echo 'Error response from daemon: Get "https://typo.invalid/v2/": dial tcp: lookup typo.invalid: no such host' >&2; exit 1 ;;
  pull*full/*) echo "failed to register layer: write /x: no space left on device" >&2; exit 1 ;;
  run*bare/*) echo 'docker: Error response from daemon: exec: "sleep": executable file not found in $PATH' >&2; exit 127 ;;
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

// A caller that lost the answer asks again with the same key, maybe after the sandbox is gone. There is one snapshot.
func TestTheSameKeyGivesTheSameSnapshot(t *testing.T) {
	_, bin := start(t, config{})
	srv := httptest.NewServer(newProvider(config{key: testKey, image: "base:1", network: "bridge"}, docker{bin: bin}))
	defer srv.Close()
	save := func(key, sandbox string) (int, string) {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/snapshots", strings.NewReader(`{"sandboxId":"`+sandbox+`"}`))
		req.Header.Set("Authorization", "Bearer "+testKey)
		req.Header.Set("Idempotency-Key", key)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Error(err)
			return 0, ""
		}
		defer resp.Body.Close()
		var out struct {
			Snapshot struct {
				ID        string
				SizeBytes int64
			}
		}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out.Snapshot.ID
	}
	const box, gone = "aaaaaaaaaaaaaaaaaaaaaaaa", "dddddddddddddddddddddddd"
	ids := make([]string, 4)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, ids[i] = save("k1", box)
		}()
	}
	wg.Wait()
	for _, id := range ids {
		if id == "" || id != ids[0] {
			t.Fatalf("different snapshots: %v", ids)
		}
	}
	if status, id := save("k1", gone); status != http.StatusCreated || id != ids[0] {
		t.Errorf("after the sandbox is gone: %d %s", status, id)
	}
	if n := strings.Count(read1(t, bin+".calls"), "commit "); n != 1 {
		t.Errorf("%d commits", n)
	}
	if status, id := save("k2", box); status != http.StatusCreated || id == ids[0] {
		t.Errorf("another key: %d %s", status, id)
	}
	if status, _ := save("k3", gone); status != http.StatusNotFound {
		t.Errorf("a sandbox that is gone: %d", status)
	}
}

// ton618 hears which error is the image's, so a project's mistake doesn't make the whole provider look broken. The messages are
// those of a real Docker.
func TestAnImageThatDockerCantStart(t *testing.T) {
	call, bin := start(t, config{images: []string{"*"}, diskLimit: true, dataRoot: t.TempDir()})
	create := func(image string) (int, string) {
		t.Helper()
		return call(http.MethodPost, "/v1/sandboxes", `{"vcpu":1,"memoryMb":512,"diskMb":2048,"image":"`+image+`"}`)
	}
	for _, image := range []string{"missing/base:1", "typo.invalid/base:1", "bare/base:1", "--privileged"} {
		if status, out := create(image); status != 422 || !strings.Contains(out, `"code":"image"`) || strings.Contains(out, "daemon") {
			t.Errorf("%s: %d %s", image, status, out)
		}
	}
	if status, out := create("full/base:1"); status != 500 || !strings.Contains(out, `"code":"retry"`) {
		t.Errorf("the provider's own disk is full: %d %s", status, out)
	}
	if calls := read1(t, bin+".calls"); strings.Contains(calls, "missing/base:1 infinity") {
		t.Errorf("it started an image that it doesn't have: %s", calls)
	}
	if status, out := create("team/base:1"); status != http.StatusCreated {
		t.Errorf("a good image: %d %s", status, out)
	}
	if calls := read1(t, bin+".calls"); !strings.Contains(calls, "pull --quiet team/base:1") || !strings.Contains(calls, "--storage-opt size=2048m") {
		t.Errorf("the pull and the size of the disk: %s", calls)
	}
}

func TestCapabilities(t *testing.T) {
	caps := func(cfg config) (out struct {
		Images bool
		Free   *float64 `json:"diskFreePercent"`
	}) {
		call, _ := start(t, cfg)
		_, body := call(http.MethodGet, "/v1/capabilities", "")
		if err := json.Unmarshal([]byte(body), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if c := caps(config{images: []string{"team/"}, dataRoot: t.TempDir()}); !c.Images || c.Free == nil || *c.Free <= 0 || *c.Free > 100 {
		t.Errorf("%+v", c)
	}
	if c := caps(config{dataRoot: "/does/not/exist"}); c.Images || c.Free != nil {
		t.Errorf("only its own image, and a disk that it can't read: %+v", c)
	}
}
