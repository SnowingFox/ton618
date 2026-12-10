package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/node"
)

func shortSocket(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "w1cred")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "d.sock")
}

func serveSocket(t *testing.T, sock string, fn node.CredentialRequester) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = node.ServeDaemonSocket(ctx, sock, fn) }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(sock); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("socket never appeared")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestCredentialHelperGet(t *testing.T) {
	sock := shortSocket(t)
	var got node.CredentialRequestPayload
	serveSocket(t, sock, func(_ context.Context, req node.CredentialRequestPayload) (node.CredentialResultPayload, error) {
		got = req
		return node.CredentialResultPayload{Username: "x-access-token", Password: "ghs_abc"}, nil
	})

	var stdout, stderr bytes.Buffer
	code := credentialMain([]string{"get"}, strings.NewReader("protocol=https\nhost=github.com\npath=acme/widgets.git\n\n"), &stdout, &stderr, sock, "thread-9")
	if code != 0 {
		t.Fatalf("exit %d stderr=%s", code, stderr.String())
	}
	if stdout.String() != "username=x-access-token\npassword=ghs_abc\n" {
		t.Fatalf("stdout = %q", stdout.String())
	}
	if got.Host != "github.com" || got.Path != "acme/widgets.git" || got.Protocol != "https" || got.Purpose != "git-credential" || got.ThreadID != "thread-9" {
		t.Fatalf("daemon saw %+v", got)
	}
}

func TestCredentialHelperOperations(t *testing.T) {
	sock := shortSocket(t)
	serveSocket(t, sock, func(context.Context, node.CredentialRequestPayload) (node.CredentialResultPayload, error) {
		return node.CredentialResultPayload{}, node.ErrNotConnected
	})
	run := func(args []string, stdin string) (int, string, string) {
		var out, errb bytes.Buffer
		code := credentialMain(args, strings.NewReader(stdin), &out, &errb, sock, "")
		return code, out.String(), errb.String()
	}

	for _, op := range []string{"store", "erase"} {
		if code, out, _ := run([]string{op}, "protocol=https\nhost=github.com\npassword=x\n\n"); code != 0 || out != "" {
			t.Errorf("%s: exit %d out %q", op, code, out)
		}
	}
	// Non-https remotes fall through silently so git tries other helpers.
	if code, out, _ := run([]string{"get"}, "protocol=ssh\nhost=github.com\n"); code != 0 || out != "" {
		t.Errorf("ssh get: exit %d out %q", code, out)
	}
	// Errors from the daemon surface on stderr with a non-zero exit (git then fails clearly).
	if code, out, errOut := run([]string{"get"}, "protocol=https\nhost=github.com\npath=a/b\n"); code != 1 || out != "" || !strings.Contains(errOut, "no credential for github.com/a/b") {
		t.Errorf("denied get: exit %d out %q err %q", code, out, errOut)
	}
	if code, _, _ := run([]string{"get"}, "not a credential line\n"); code != 1 {
		t.Errorf("malformed input: exit %d", code)
	}
	if code, _, _ := run(nil, ""); code != 2 {
		t.Errorf("no op: exit %d", code)
	}
	if code, _, _ := run([]string{"approve"}, ""); code != 2 {
		t.Errorf("unknown op: exit %d", code)
	}
	// No daemon socket.
	var out, errb bytes.Buffer
	if code := credentialMain([]string{"get"}, strings.NewReader("protocol=https\nhost=github.com\npath=a/b\n"), &out, &errb, filepath.Join(t.TempDir(), "none.sock"), ""); code != 1 || !strings.Contains(errb.String(), "not reachable") {
		t.Errorf("no socket: exit %d err %q", code, errb.String())
	}
}

func TestLoadMachineEnv(t *testing.T) {
	envOf := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

	env, err := loadMachineEnv(envOf(map[string]string{
		"TON618_SERVER_WS":          "ws://host.docker.internal:8651/ws/nodes",
		"TON618_NODE_TOKEN":         " ton_nt_1 ",
		"TON618_MACHINE_ID":         "m1",
		"TON618_MACHINE_GENERATION": "4",
		"TON618_WORKSPACE_ID":       "ws1",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if env.NodeID != "machine-m1" || env.Token != "ton_nt_1" || env.Generation != 4 || env.WorkspaceID != "ws1" || env.Name != "machine-m1" {
		t.Fatalf("env = %+v", env)
	}

	env, err = loadMachineEnv(envOf(map[string]string{"TON618_SERVER_WS": "ws://x/ws/nodes", "TON618_NODE_ID": "machine-test"}))
	if err != nil || env.MachineID != "test" || env.WorkspaceID != "default" {
		t.Fatalf("node id only: %+v %v", env, err)
	}
	if _, err := loadMachineEnv(envOf(map[string]string{"TON618_NODE_ID": "machine-a"})); err == nil {
		t.Error("missing server accepted")
	}
	if _, err := loadMachineEnv(envOf(map[string]string{"TON618_SERVER_WS": "ws://x"})); err == nil {
		t.Error("missing identity accepted")
	}
	if _, err := loadMachineEnv(envOf(map[string]string{"TON618_SERVER_WS": "ws://x", "TON618_MACHINE_ID": "a", "TON618_MACHINE_GENERATION": "two"})); err == nil {
		t.Error("bad generation accepted")
	}
}

func TestDispatch(t *testing.T) {
	var out, errb bytes.Buffer
	if code := dispatch([]string{"help"}, &out, &errb); code != 0 || !strings.Contains(out.String(), "credential") || !strings.Contains(out.String(), "machine") || !strings.Contains(out.String(), "pair") {
		t.Fatalf("help: %d %q", code, out.String())
	}
	out.Reset()
	if code := dispatch([]string{"--version"}, &out, &errb); code != 0 || strings.TrimSpace(out.String()) != version {
		t.Fatalf("--version: %d %q", code, out.String())
	}
	errb.Reset()
	if code := dispatch([]string{"bogus"}, &out, &errb); code != 2 || !strings.Contains(errb.String(), "unknown command") {
		t.Fatalf("unknown: %d %q", code, errb.String())
	}
	if _, ok := commands["checkpoint"]; !ok {
		errb.Reset()
		if code := dispatch([]string{"checkpoint", "capture"}, &out, &errb); code != 2 || !strings.Contains(errb.String(), "not implemented in W1") {
			t.Fatalf("checkpoint stub: %d %q", code, errb.String())
		}
	}
	defer func() {
		if recover() == nil {
			t.Error("duplicate registration must panic")
		}
	}()
	registerCommand("machine", "dup", nil)
}

func TestWSURLFor(t *testing.T) {
	for in, want := range map[string]string{
		"http://127.0.0.1:8651":    "ws://127.0.0.1:8651/ws/nodes",
		"https://ton.example/":     "wss://ton.example/ws/nodes",
		"https://ton.example/base": "wss://ton.example/base/ws/nodes",
		"ws://10.0.0.2:8618":       "ws://10.0.0.2:8618/ws/nodes",
	} {
		if got, err := wsURLFor(in); err != nil || got != want {
			t.Errorf("wsURLFor(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "ton.example", "ftp://x"} {
		if _, err := wsURLFor(bad); err == nil {
			t.Errorf("wsURLFor(%q) accepted", bad)
		}
	}
}

// fakePairServer approves after `approveAfter` polls and hands the token out once.
type fakePairServer struct {
	mu           sync.Mutex
	polls        int
	approveAfter int
	final        string
	started      map[string]string
}

func (f *fakePairServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/api/devices/pair/start":
		_ = json.Unmarshal(body, &f.started)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"pairingId":"p1","code":"ABCD-2345","pollSecret":"s3cret","expiresAt":"2026-12-11T01:00:00Z","approveUrl":"http://x/machines?pair=ABCD-2345"}`))
	case "/api/devices/pair/poll":
		var in map[string]string
		_ = json.Unmarshal(body, &in)
		if in["pairingId"] != "p1" || in["pollSecret"] != "s3cret" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"code":"not_found","message":"pairing not found"}`))
			return
		}
		f.polls++
		switch {
		case f.polls < f.approveAfter:
			_, _ = w.Write([]byte(`{"status":"pending"}`))
		case f.final != "":
			_, _ = w.Write([]byte(`{"status":"` + f.final + `"}`))
		case f.polls == f.approveAfter:
			_, _ = w.Write([]byte(`{"status":"approved","nodeId":"pool-0a1b2c3d","token":"ton_nt_pool"}`))
		default:
			_, _ = w.Write([]byte(`{"status":"claimed","nodeId":"pool-0a1b2c3d"}`))
		}
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func TestPairFlowAndSavedConfig(t *testing.T) {
	fake := &fakePairServer{approveAfter: 3}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	var out bytes.Buffer
	p := pairer{server: srv.URL, http: srv.Client(), out: &out, interval: 5 * time.Millisecond}
	res, err := p.pair(context.Background(), pairStartRequest{Hostname: "vps", OS: "linux", Arch: "amd64", Name: "VPS", Kind: "pool"})
	if err != nil {
		t.Fatalf("pair: %v", err)
	}
	if res.NodeID != "pool-0a1b2c3d" || res.Token != "ton_nt_pool" || fake.polls != 3 {
		t.Fatalf("result %+v after %d polls", res, fake.polls)
	}
	if fake.started["kind"] != "pool" || fake.started["hostname"] != "vps" {
		t.Fatalf("start body = %v", fake.started)
	}
	if !strings.Contains(out.String(), "Pairing code: ABCD-2345") || !strings.Contains(out.String(), "http://x/machines?pair=ABCD-2345") {
		t.Fatalf("output = %q", out.String())
	}

	path := filepath.Join(t.TempDir(), "nested", "daemon.json")
	saved := savedConfig{Server: srv.URL, NodeID: res.NodeID, Token: res.Token, Kind: "pool", Name: "VPS"}
	if err := writeSavedConfig(path, saved); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("saved config mode = %v (%v)", st.Mode().Perm(), err)
	}
	loaded, err := loadSavedConfig(path)
	if err != nil || loaded != saved {
		t.Fatalf("loaded %+v, %v", loaded, err)
	}
	_ = os.WriteFile(path, []byte(`{"server":"http://x"}`), 0o600)
	if _, err := loadSavedConfig(path); err == nil {
		t.Fatal("incomplete config accepted")
	}

	for final, want := range map[string]string{"rejected": "rejected", "expired": "expired"} {
		f := &fakePairServer{approveAfter: 1, final: final}
		s := httptest.NewServer(f)
		_, err := pairer{server: s.URL, http: s.Client(), out: io.Discard, interval: time.Millisecond}.pair(context.Background(), pairStartRequest{})
		s.Close()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("final %s: err = %v", final, err)
		}
	}
}
