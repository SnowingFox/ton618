package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TON-367: the daemon keeps the pairings it replaces, so pairing again with the same server can
// prove it is the same computer.

// pairServer hands out numbered pairings and keeps the device id when it is shown a token it
// issued, like the real server.
type pairServer struct {
	*httptest.Server
	name     string
	issued   []string
	previous []string // the tokens the last pair/start presented
	version  string
	redirect string
	raw      string
	old      bool // a server from before this change
}

func newPairServer(t *testing.T, name string) *pairServer {
	t.Helper()
	p := &pairServer{name: name}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/devices/pair/start":
			p.raw = string(body)
			var in struct {
				PreviousTokens []string `json:"previousTokens"`
				DaemonVersion  string   `json:"daemonVersion"`
			}
			_ = json.Unmarshal(body, &in)
			p.previous, p.version = in.PreviousTokens, in.DaemonVersion
			if p.redirect != "" {
				http.Redirect(w, r, p.redirect+r.URL.Path, http.StatusPermanentRedirect)
				return
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"pairingId":"p","code":"ABCD-2345","pollSecret":"s","approved":true}`))
		case "/api/devices/pair/poll":
			kept := !p.old && slices.ContainsFunc(p.previous, func(tok string) bool { return slices.Contains(p.issued, tok) })
			tok := "ton_nt_" + name + "_" + string(rune('1'+len(p.issued)))
			node := "device-" + name + "-1"
			if !kept {
				node = "device-" + name + "-" + string(rune('1'+len(p.issued)))
			}
			p.issued = append(p.issued, tok)
			out := map[string]any{"status": "approved", "nodeId": node, "token": tok}
			if !p.old {
				out["reconnected"], out["access"] = kept, "personal"
			}
			_ = json.NewEncoder(w).Encode(out)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(p.Close)
	return p
}

func pairNoRun(t *testing.T, cfg string, srv *pairServer, extra ...string) (savedConfig, string) {
	t.Helper()
	t.Setenv("TON618_SETUP_KEY", "")
	var out bytes.Buffer
	if code := runPairTo(append([]string{"--server", srv.URL, "--key", "ton_dk_x", "--config", cfg, "--no-run"}, extra...), &out); code != 0 {
		t.Fatalf("pair with %s: exit %d\n%s", srv.name, code, out.String())
	}
	saved, err := loadSavedConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "ton_nt_") {
		t.Fatalf("pair printed a token:\n%s", out.String())
	}
	return saved, out.String()
}

func TestSwitchingServersAndBackKeepsTheDevice(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "daemon.json")
	a, b := newPairServer(t, "a"), newPairServer(t, "b")
	first, _ := pairNoRun(t, cfg, a)
	if len(a.previous) != 0 || a.version != version {
		t.Fatalf("first pairing sent %v, version %q", a.previous, a.version)
	}
	pairNoRun(t, cfg, b)
	if len(b.previous) != 0 || strings.Contains(b.raw, "ton_nt_a") {
		t.Fatalf("server b was sent server a's token: %s", b.raw)
	}
	back, out := pairNoRun(t, cfg, a)
	if back.NodeID != first.NodeID || back.Token == first.Token {
		t.Fatalf("back on a as %+v, want device %s with a new token", back, first.NodeID)
	}
	if !strings.Contains(out, "same device") {
		t.Fatalf("output doesn't say the device was kept:\n%s", out)
	}
	pairNoRun(t, cfg, b)
	if again, _ := pairNoRun(t, cfg, a); again.NodeID != first.NodeID {
		t.Fatalf("a second round trip lost the device: %s", again.NodeID)
	}
}

func TestForceKeepsTheDevice(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "daemon.json")
	a := newPairServer(t, "a")
	first, _ := pairNoRun(t, cfg, a)
	forced, _ := pairNoRun(t, cfg, a, "--force")
	if forced.NodeID != first.NodeID || forced.Token == first.Token || !slices.Equal(a.previous, []string{first.Token}) {
		t.Fatalf("--force: %+v, sent %v", forced, a.previous)
	}
}

func TestPairingHistoryIsPrivateAndBounded(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "daemon.json")
	path := pairingHistoryPath(cfg)
	for i := range 30 {
		srv := "https://one.example"
		if i%2 == 0 {
			srv = "https://s" + string(rune('a'+i%26)) + ".example"
		}
		if err := rememberPairing(cfg, savedConfig{Server: srv, NodeID: "device-" + string(rune('a'+i)), Token: "ton_nt_" + string(rune('a'+i))}); err != nil {
			t.Fatal(err)
		}
	}
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("history mode = %v (%v), want 0600", st.Mode().Perm(), err)
	}
	if n := len(loadPairingHistory(cfg)); n > maxPairingHistory {
		t.Fatalf("history holds %d pairings, want at most %d", n, maxPairingHistory)
	}
	got := previousTokens(cfg, "https://ONE.example/")
	if len(got) == 0 || len(got) > maxPreviousTokens || got[0] != "ton_nt_"+string(rune('a'+29)) {
		t.Fatalf("tokens for one.example = %v, want the newest first, at most %d", got, maxPreviousTokens)
	}
}

func TestUninstallForgetsEveryPairing(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "daemon.json")
	if err := rememberPairing(cfg, savedConfig{Server: "https://a.example", NodeID: "device-a", Token: "ton_nt_a"}); err != nil {
		t.Fatal(err)
	}
	if err := removePairingFiles(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(pairingHistoryPath(cfg)); !os.IsNotExist(err) {
		t.Fatalf("history left behind: %v", err)
	}
}

// A damaged history never blocks pairing: the computer is then a new device, and says so.
func TestDamagedHistoryStillPairs(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "daemon.json")
	if err := os.WriteFile(pairingHistoryPath(cfg), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if saved, _ := pairNoRun(t, cfg, newPairServer(t, "a")); saved.NodeID == "" {
		t.Fatal("not paired")
	}
}

// Earlier tokens never follow a redirect to another host.
func TestPreviousTokensAreNotSentThroughARedirect(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "daemon.json")
	a, elsewhere := newPairServer(t, "a"), newPairServer(t, "elsewhere")
	first, _ := pairNoRun(t, cfg, a)
	a.redirect = elsewhere.URL
	if code := runPairTo([]string{"--server", a.URL, "--key", "ton_dk_x", "--config", cfg, "--no-run", "--force"}, io.Discard); code == 0 {
		t.Fatal("pairing followed a redirect with an earlier token")
	}
	if elsewhere.raw != "" {
		t.Fatalf("the redirect target received %s", elsewhere.raw)
	}
	if kept, err := loadSavedConfig(cfg); err != nil || kept.Token != first.Token {
		t.Fatalf("the saved pairing changed: %+v (%v)", kept, err)
	}
}

// An older server ignores the new fields; the computer is a new device there, and pair says how
// to connect its projects.
func TestOldServerStillPairs(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "daemon.json")
	a := newPairServer(t, "a")
	a.old = true
	pairNoRun(t, cfg, a)
	if _, out := pairNoRun(t, cfg, a, "--force"); !strings.Contains(out, "new device") || !strings.Contains(out, "Add a machine") {
		t.Fatalf("output doesn't explain the new device:\n%s", out)
	}
}
