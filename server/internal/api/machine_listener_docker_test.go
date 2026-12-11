package api

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

const w11ContainerImage = "node:22-bookworm"

// TestContainerCannotActAsOwner runs the main and the machine listener on real loopback ports
// and calls them from a docker container through host.docker.internal. On Colima and Docker
// Desktop that traffic reaches the host from 127.0.0.1, which used to make any container the
// local owner. Gated: TON618_DOCKER_TESTS=1, image node:22-bookworm present locally.
func TestContainerCannotActAsOwner(t *testing.T) {
	if os.Getenv("TON618_DOCKER_TESTS") != "1" {
		t.Skip("set TON618_DOCKER_TESTS=1 to run docker tests")
	}
	if err := exec.Command("docker", "image", "inspect", w11ContainerImage).Run(); err != nil {
		t.Skipf("%s not available locally (not pulling)", w11ContainerImage)
	}
	f := newListenerFixture(t)
	mainPort, machinePort := serveOnLoopback(t, f.main), serveOnLoopback(t, f.machine)

	name := fmt.Sprintf("ton618-w11-%d", time.Now().UnixNano())
	out, err := exec.Command("docker", "run", "-d", "--rm", "--name", name, "--label", "ton618.test=w11", "--memory", "512m",
		"--add-host", "host.docker.internal:host-gateway", "--entrypoint", "sleep", w11ContainerImage, "300").CombinedOutput()
	if err != nil {
		t.Fatalf("docker run: %v\n%s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", name).Run() })

	// curlStatus returns the HTTP status a container request gets (000 = no connection).
	curlStatus := func(url string, headers ...string) string {
		t.Helper()
		args := []string{"exec", name, "curl", "-s", "-o", "/dev/null", "-w", "%{http_code}", "--max-time", "10"}
		for _, h := range headers {
			args = append(args, "-H", h)
		}
		out, err := exec.Command("docker", append(args, url)...).CombinedOutput()
		if err != nil && len(out) == 0 {
			t.Fatalf("docker exec curl %s: %v", url, err)
		}
		return strings.TrimSpace(string(out))
	}
	main := fmt.Sprintf("http://host.docker.internal:%d", mainPort)
	machine := fmt.Sprintf("http://host.docker.internal:%d", machinePort)
	gatewayIP := strings.TrimSpace(dockerExec(t, name, "getent hosts host.docker.internal | awk '{print $1}'"))
	for _, tc := range []struct {
		name, url string
		headers   []string
		want      string
	}{
		{"main listener, tokenless api-keys", main + "/api/api-keys", nil, "401"},
		{"main listener, tokenless whoami", main + "/api/auth/whoami", nil, "401"},
		{"main listener, gateway ip", fmt.Sprintf("http://%s:%d/api/api-keys", gatewayIP, mainPort), nil, "401"},
		{"main listener, events socket", main + "/ws/events", []string{"Connection: Upgrade", "Upgrade: websocket", "Sec-WebSocket-Version: 13", "Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ=="}, "401"},
		{"machine listener, tokenless api-keys", machine + "/api/api-keys", nil, "401"},
		{"machine listener, tokenless, spoofed local host", machine + "/api/api-keys", []string{fmt.Sprintf("Host: 127.0.0.1:%d", machinePort)}, "401"},
		{"machine listener, api key", machine + "/api/auth/whoami", []string{"Authorization: Bearer " + f.readKey}, "200"},
		{"machine listener, turn token", machine + "/api/auth/whoami", []string{"Authorization: Bearer " + f.turnTok}, "200"},
		{"machine listener, spa", machine + "/", nil, "404"},
	} {
		if got := curlStatus(tc.url, tc.headers...); got != tc.want {
			t.Fatalf("%s: %s → %s, want %s", tc.name, tc.url, got, tc.want)
		}
		t.Logf("container %-48s → %s", tc.name, tc.want)
	}
	// The host itself is still the local owner on the main listener.
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/api/auth/whoami", mainPort))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("host whoami: %d", resp.StatusCode)
	}
	t.Logf("host      %-48s → 200", "main listener, tokenless whoami (local owner)")
}

func serveOnLoopback(t *testing.T, h http.Handler) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("serve: %v", err)
		}
	}()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().(*net.TCPAddr).Port
}

func dockerExec(t *testing.T, container, script string) string {
	t.Helper()
	out, err := exec.Command("docker", "exec", container, "sh", "-c", script).CombinedOutput()
	if err != nil {
		t.Fatalf("docker exec %q: %v\n%s", script, err, out)
	}
	return string(out)
}
