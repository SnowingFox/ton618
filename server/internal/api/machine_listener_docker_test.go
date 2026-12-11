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

	"github.com/SnowingFox/ton618/server/internal/config"
)

const w12ContainerImage = "node:22-bookworm"

// TestContainerCannotActAsOwner runs the main and the machine listener on real loopback ports
// and calls them from a docker container through host.docker.internal. On Colima and Docker
// Desktop that traffic reaches the host from 127.0.0.1, which used to make any container the
// local owner. Gated: TON618_DOCKER_TESTS=1, image node:22-bookworm present locally.
func TestContainerCannotActAsOwner(t *testing.T) {
	if os.Getenv("TON618_DOCKER_TESTS") != "1" {
		t.Skip("set TON618_DOCKER_TESTS=1 to run docker tests")
	}
	if err := exec.Command("docker", "image", "inspect", w12ContainerImage).Run(); err != nil {
		t.Skipf("%s not available locally (not pulling)", w12ContainerImage)
	}
	f := newListenerFixtureWith(t, config.LocalTrustSecret)
	mainPort, machinePort := serveOnLoopback(t, f.main), serveOnLoopback(t, f.machine)

	name := fmt.Sprintf("ton618-w12-%d", time.Now().UnixNano())
	out, err := exec.Command("docker", "run", "-d", "--rm", "--name", name, "--label", "ton618.test=w12", "--memory", "512m",
		"--add-host", "host.docker.internal:host-gateway", "--entrypoint", "sleep", w12ContainerImage, "300").CombinedOutput()
	if err != nil {
		t.Fatalf("docker run: %v\n%s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", name).Run() })

	// curlStatus returns the HTTP status a container request gets (000 = no connection).
	curlStatus := func(url string, headers ...string) string {
		t.Helper()
		args := []string{"exec", name, "curl", "-s", "-o", "/dev/null", "-w", "%{http_code}", "--max-time", "10"}
		for _, h := range headers {
			if h == "X-Body: targetId" {
				args = append(args, "-X", "POST", "--data", `{"targetId":"local-target","title":"escape"}`)
				continue
			}
			args = append(args, "-H", h)
		}
		if strings.Contains(url, "/decide") || strings.Contains(url, "/gateway/v1/") {
			args = append(args, "-X", "POST", "--data", "{}")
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
		// W12: forging the Host header no longer makes a container the owner (secret trust).
		{"main listener, forged local host", main + "/api/api-keys", []string{fmt.Sprintf("Host: 127.0.0.1:%d", mainPort)}, "401"},
		{"main listener, forged localhost", main + "/api/auth/whoami", []string{fmt.Sprintf("Host: localhost:%d", mainPort)}, "401"},
		{"main listener, forged host + guessed secret", main + "/api/auth/whoami", []string{fmt.Sprintf("Host: 127.0.0.1:%d", mainPort), "Authorization: Bearer ton_ls_guess"}, "401"},
		// W12: the agent's own turn token cannot escape or self-approve.
		{"turn token, thread on local target", machine + "/api/threads", []string{"Authorization: Bearer " + f.routelessTurn, "Content-Type: application/json", "X-Body: targetId"}, "403"},
		{"turn token, approval", machine + "/api/threads/th-1/approvals/a1/decide", []string{"Authorization: Bearer " + f.routelessTurn}, "403"},
		{"turn token, official route on the relay", machine + "/gateway/v1/messages", []string{"Authorization: Bearer " + f.turnTok}, "403"},
	} {
		if got := curlStatus(tc.url, tc.headers...); got != tc.want {
			t.Fatalf("%s: %s → %s, want %s", tc.name, tc.url, got, tc.want)
		}
		t.Logf("container %-48s → %s", tc.name, tc.want)
	}
	// The host is the local owner with the secret file's content (CLI, desktop, Vite proxy).
	req, _ := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/api/auth/whoami", mainPort), nil)
	req.Header.Set("Authorization", "Bearer "+f.localSecret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("host whoami: %d", resp.StatusCode)
	}
	t.Logf("host      %-48s → 200", "main listener, local secret whoami (local owner)")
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
