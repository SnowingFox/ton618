package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/blake2b"

	"github.com/SnowingFox/ton618/server/internal/selfupdate"
)

func TestTON285AllowedPinsGitHubRepoAndRejectsTraversal(t *testing.T) {
	src := newReleaseSource("https://ton.example")
	cases := []struct {
		url  string
		want bool
	}{
		{"https://github.com/SnowingFox/ton618/releases/download/v0.2.6/ton618-daemon-linux-amd64", true},
		{"https://github.com/SnowingFox/ton618/releases/download/v0.2.6/SHA256SUMS.txt", true},
		{"https://ton.example/downloads/daemon/ton618-daemon-linux-amd64", true},
		// Arbitrary GitHub repos MUST be rejected (TON-285).
		{"https://github.com/attacker/evil/releases/download/v0.2.6/ton618-daemon-linux-amd64", false},
		{"https://github.com/SnowingFox/ton618-evil/releases/download/v0.2.6/ton618-daemon-linux-amd64", false},
		{"https://github.com/SnowingFox/ton618/../attacker/evil/releases/download/v0.2.6/bin", false},
		{"https://github.com/SnowingFox/ton618/releases/download/v0.2.6/../../evil", false},
		{"https://github.com/SnowingFox/ton618/releases/download/v0.2.6/%2e%2e/evil", false},
		{"https://github.com/SnowingFox/ton618/releases/download/v0.2.6/sub/extra", false},
		{"http://github.com/SnowingFox/ton618/releases/download/v0.2.6/ton618-daemon-linux-amd64", false},
		{"https://user@github.com/SnowingFox/ton618/releases/download/v0.2.6/ton618-daemon-linux-amd64", false},
		{"https://github.com:8443/SnowingFox/ton618/releases/download/v0.2.6/ton618-daemon-linux-amd64", false},
		{"https://ton.example/api/other", false},
		{"https://ton.example/downloads/../../etc/passwd", false},
		{"http://ton.example/downloads/daemon/ton618-daemon-linux-amd64", false},
	}
	for _, tc := range cases {
		if got := src.allowed(tc.url); got != tc.want {
			t.Errorf("allowed(%q) = %v, want %v", tc.url, got, tc.want)
		}
	}

	// Custom configured repo pins strictly to that repo, rejecting others.
	custom := newReleaseSource("https://ton.example")
	custom.github.Repo = "acme/fork"
	if !custom.allowed("https://github.com/acme/fork/releases/download/v1.0.0/ton618-daemon-linux-amd64") {
		t.Fatal("custom repo should allow its own releases")
	}
	if custom.allowed("https://github.com/SnowingFox/ton618/releases/download/v1.0.0/ton618-daemon-linux-amd64") {
		t.Fatal("custom repo should reject other repos")
	}
	if custom.allowed("https://github.com/attacker/evil/releases/download/v1.0.0/ton618-daemon-linux-amd64") {
		t.Fatal("custom repo should reject attacker repos")
	}
}

func TestTON285CheckRedirectPolicy(t *testing.T) {
	serverOrigin := parseOriginURL("https://ton.example")
	httpsInit, _ := http.NewRequest(http.MethodGet, "https://github.com/SnowingFox/ton618/releases/download/v0.2.6/bin", nil)
	httpsInit.Header.Set("Authorization", "Bearer secret")

	allowed := []string{
		"https://objects.githubusercontent.com/github-production-release-asset-123/bin?sig=abc",
		"https://release-assets.githubusercontent.com/github-production-release-asset-123/bin",
		"https://github.com/SnowingFox/ton618/releases/download/v0.2.6/ton618-daemon-linux-amd64",
		"https://ton.example/downloads/daemon/ton618-daemon-linux-amd64",
	}
	for _, raw := range allowed {
		req, err := http.NewRequest(http.MethodGet, raw, nil)
		if err != nil {
			t.Fatalf("new req %s: %v", raw, err)
		}
		req.Header.Set("Authorization", "Bearer secret")
		if err := checkUpdateRedirect(req, []*http.Request{httpsInit}, serverOrigin, selfupdate.DefaultRepo, true); err != nil {
			t.Errorf("redirect to %s rejected unexpectedly: %v", raw, err)
		}
		if !strings.EqualFold(req.URL.Host, httpsInit.URL.Host) && req.Header.Get("Authorization") != "" {
			t.Errorf("Authorization header was not stripped on cross-host redirect to %s", raw)
		}
	}

	rejected := []string{
		"http://objects.githubusercontent.com/bin",
		"http://release-assets.githubusercontent.com/bin",
		"http://ton.example/downloads/daemon/bin",
		"https://evil.attacker.com/bin",
		"https://github.com/attacker/evil/releases/download/v0.2.6/bin",
		"https://github.com/SnowingFox/ton618/archive/main.zip",
		"https://objects.githubusercontent.com:8443/bin",
		"https://user:pass@objects.githubusercontent.com/bin",
		"file:///etc/passwd",
	}
	for _, raw := range rejected {
		req, err := http.NewRequest(http.MethodGet, raw, nil)
		if err != nil {
			continue
		}
		if err := checkUpdateRedirect(req, []*http.Request{httpsInit}, serverOrigin, selfupdate.DefaultRepo, true); err == nil {
			t.Errorf("redirect to %s was allowed, want error", raw)
		}
	}

	// Non-asset server client rejects GitHub redirect too.
	ghReq, _ := http.NewRequest(http.MethodGet, "https://objects.githubusercontent.com/x", nil)
	srvInit, _ := http.NewRequest(http.MethodGet, "https://ton.example/api/daemon/release", nil)
	if err := checkUpdateRedirect(ghReq, []*http.Request{srvInit}, serverOrigin, "", false); err == nil {
		t.Fatal("server metadata client should not redirect to GitHub asset host")
	}

	// HTTP->HTTPS same-host upgrade is permitted, HTTPS->HTTP downgrade is rejected.
	httpServerOrigin, _ := url.Parse("http://lan.local:8618")
	httpInit, _ := http.NewRequest(http.MethodGet, "http://lan.local:8618/downloads/daemon/bin", nil)
	httpsUpgrade, _ := http.NewRequest(http.MethodGet, "https://lan.local:8618/downloads/daemon/bin", nil)
	if err := checkUpdateRedirect(httpsUpgrade, []*http.Request{httpInit}, httpServerOrigin, selfupdate.DefaultRepo, true); err != nil {
		t.Fatalf("same-host HTTP->HTTPS upgrade rejected: %v", err)
	}
	httpDowngrade, _ := http.NewRequest(http.MethodGet, "http://lan.local:8618/downloads/daemon/bin", nil)
	if err := checkUpdateRedirect(httpDowngrade, []*http.Request{httpsUpgrade}, httpServerOrigin, selfupdate.DefaultRepo, true); err == nil {
		t.Fatal("HTTPS->HTTP downgrade redirect was allowed")
	}
}

func TestTON285InstallRejectsUntrustedRedirect(t *testing.T) {
	asset := []byte("daemon v0.2.2")
	sum := sha256.Sum256(asset)
	sums := hex.EncodeToString(sum[:]) + "  " + selfupdate.AssetName("ton618", "linux", "amd64") + "\n"

	var evilHits atomic.Int32
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		evilHits.Add(1)
		_, _ = w.Write(asset)
	}))
	defer evil.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/daemon/release":
			fmt.Fprintf(w, `{"source":"server","version":"v0.2.2","assetName":%q,"url":%q,"checksumsUrl":%q}`,
				selfupdate.AssetName("ton618", "linux", "amd64"),
				"http://"+r.Host+"/downloads/daemon/bin",
				"http://"+r.Host+"/downloads/daemon/sums")
		case "/downloads/daemon/sums":
			_, _ = w.Write([]byte(sums))
		case "/downloads/daemon/bin":
			http.Redirect(w, r, evil.URL+"/evil-bin", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	tu := newTestUpdater(t, srv.URL, "v0.2.1")
	tu.cycle(context.Background(), false)
	if evilHits.Load() != 0 {
		t.Fatalf("updater followed redirect to untrusted host (%d hits)", evilHits.Load())
	}
	if got, _ := os.ReadFile(tu.bin); string(got) != "old binary v0.2.1" {
		t.Fatalf("binary modified despite untrusted redirect: %q", got)
	}
}

func makeTestMinisignKeyAndSig(t *testing.T, msg []byte) (pubStr string, sigBytes []byte) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyID := [8]byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08}
	pbuf := make([]byte, 2+8+ed25519.PublicKeySize)
	pbuf[0], pbuf[1] = 'E', 'd'
	copy(pbuf[2:10], keyID[:])
	copy(pbuf[10:42], pub)
	pubStr = base64.StdEncoding.EncodeToString(pbuf)

	digest := blake2b.Sum512(msg)
	sig := ed25519.Sign(priv, digest[:])
	sbuf := make([]byte, 2+8+ed25519.SignatureSize)
	sbuf[0], sbuf[1] = 'E', 'D'
	copy(sbuf[2:10], keyID[:])
	copy(sbuf[10:74], sig)
	tc := "timestamp:1700000000\tfile:ton618-daemon-checksums.txt"
	gmsg := append(append([]byte{}, sig...), tc...)
	gsig := ed25519.Sign(priv, gmsg)
	sigBytes = []byte(fmt.Sprintf("untrusted comment: test\n%s\ntrusted comment: %s\n%s\n",
		base64.StdEncoding.EncodeToString(sbuf), tc, base64.StdEncoding.EncodeToString(gsig)))
	return pubStr, sigBytes
}

func TestTON285SignatureVerificationBeforeExec(t *testing.T) {
	asset := []byte("daemon v0.2.2")
	sum := sha256.Sum256(asset)
	sums := hex.EncodeToString(sum[:]) + "  " + selfupdate.AssetName("ton618", "linux", "amd64") + "\n"
	pubStr, validSig := makeTestMinisignKeyAndSig(t, []byte(sums))

	var serveSig atomic.Value
	serveSig.Store(validSig)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/daemon/release":
			fmt.Fprintf(w, `{"source":"server","version":"v0.2.2","assetName":%q,"url":%q,"checksumsUrl":%q,"checksumsSigUrl":%q}`,
				selfupdate.AssetName("ton618", "linux", "amd64"),
				"http://"+r.Host+"/downloads/daemon/bin",
				"http://"+r.Host+"/downloads/daemon/sums",
				"http://"+r.Host+"/downloads/daemon/sums.minisig")
		case "/downloads/daemon/bin":
			_, _ = w.Write(asset)
		case "/downloads/daemon/sums":
			_, _ = w.Write([]byte(sums))
		case "/downloads/daemon/sums.minisig":
			sig := serveSig.Load().([]byte)
			if len(sig) == 0 {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(sig)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// 1. Valid minisign signature succeeds.
	tu := newTestUpdater(t, srv.URL, "v0.2.1")
	tu.verifyKey = pubStr
	tu.cycle(context.Background(), false)
	if got, _ := os.ReadFile(tu.bin); string(got) != "daemon v0.2.2" {
		t.Fatalf("valid signature did not install: binary = %q, logs:\n%s", got, tu.logText())
	}

	// 2. Tampered signature fails BEFORE running the downloaded binary.
	badSig := append([]byte{}, validSig...)
	badSig[len(badSig)-5] ^= 0xff
	serveSig.Store(badSig)
	tuBad := newTestUpdater(t, srv.URL, "v0.2.1")
	tuBad.verifyKey = pubStr
	var execCalls atomic.Int32
	origRun := tuBad.runVersion
	tuBad.runVersion = func(p string) (string, error) {
		execCalls.Add(1)
		return origRun(p)
	}
	tuBad.cycle(context.Background(), false)
	if execCalls.Load() != 0 {
		t.Fatalf("downloaded binary was executed (%d times) despite invalid signature", execCalls.Load())
	}
	if got, _ := os.ReadFile(tuBad.bin); string(got) != "old binary v0.2.1" {
		t.Fatalf("binary modified despite invalid signature: %q", got)
	}

	// 3. Missing signature fails closed when verifyKey is configured.
	serveSig.Store([]byte(nil))
	tuMissing := newTestUpdater(t, srv.URL, "v0.2.1")
	tuMissing.verifyKey = pubStr
	execCalls.Store(0)
	tuMissing.runVersion = func(p string) (string, error) {
		execCalls.Add(1)
		return origRun(p)
	}
	tuMissing.cycle(context.Background(), false)
	if execCalls.Load() != 0 {
		t.Fatalf("downloaded binary was executed despite missing signature")
	}
	if got, _ := os.ReadFile(tuMissing.bin); string(got) != "old binary v0.2.1" {
		t.Fatalf("binary modified despite missing signature: %q", got)
	}

	// 4. Pinned build-time releaseVerifyKey cannot be overridden by env var.
	prevPinned := releaseVerifyKey
	releaseVerifyKey = pubStr
	t.Cleanup(func() { releaseVerifyKey = prevPinned })
	t.Setenv(releasePublicKeyEnv, "")
	if got := resolveReleaseVerifyKey(); got != pubStr {
		t.Fatalf("resolveReleaseVerifyKey() = %q, want pinned key", got)
	}
}

func TestTON285PersistsInstalledBeforeRenameAndRevertsOnFailure(t *testing.T) {
	rel := newFakeRelease(t, "v0.2.2", []byte("daemon v0.2.2"))
	tu := newTestUpdater(t, rel.srv.URL, "v0.2.1")

	// Deterministically verify r.Installed is ALREADY persisted before os.Rename runs.
	var sawRecordBeforeRename bool
	tu.renameBinary = func(oldpath, newpath string) error {
		rec := tu.store.load()
		if rec.Installed != nil && rec.Installed.Version == "v0.2.2" && rec.Installed.Previous == "v0.2.1" && rec.Installed.SHA256 != "" {
			sawRecordBeforeRename = true
		}
		return os.Rename(oldpath, newpath)
	}
	tu.cycle(context.Background(), false)
	if !sawRecordBeforeRename {
		t.Fatal("r.Installed was NOT persisted to daemon.update.json before os.Rename")
	}

	// When os.Rename fails, r.Installed MUST be reverted so no phantom trial record remains.
	tuFail := newTestUpdater(t, rel.srv.URL, "v0.2.1")
	tuFail.renameBinary = func(oldpath, newpath string) error {
		rec := tuFail.store.load()
		if rec.Installed == nil || rec.Installed.Version != "v0.2.2" {
			t.Errorf("expected r.Installed persisted prior to rename attempt, got %+v", rec.Installed)
		}
		return errors.New("simulated EACCES")
	}
	tuFail.cycle(context.Background(), false)
	if rec := tuFail.store.load(); rec.Installed != nil {
		t.Fatalf("r.Installed was not reverted after os.Rename failure: %+v", rec.Installed)
	}
	if got, _ := os.ReadFile(tuFail.bin); string(got) != "old binary v0.2.1" {
		t.Fatalf("binary changed after failed rename: %q", got)
	}
}

func TestTON285BinaryWatcherSeesInstalledRecordDuringConcurrentSwap(t *testing.T) {
	rel := newFakeRelease(t, "v0.2.2", []byte("daemon v0.2.2"))
	tu := newTestUpdater(t, rel.srv.URL, "v0.2.1")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	restarted := make(chan *installRecord, 1)
	go binaryWatcher{
		path:     tu.bin,
		interval: time.Millisecond,
		idle:     func() bool { return true },
		verify:   func(string) error { return nil },
		restart: func() {
			// Verify directly from disk (like a separate process reading daemon.update.json),
			// without needing swapMu, proving r.Installed was already durable before os.Rename.
			in := (&updateStore{path: tu.store.path}).load().Installed
			restarted <- in
		},
	}.run(ctx)

	// Give binaryWatcher a moment to stat the original binary before swapping.
	time.Sleep(5 * time.Millisecond)
	tu.cycle(ctx, false)

	select {
	case in := <-restarted:
		if in == nil || in.Version != "v0.2.2" || in.Previous != "v0.2.1" {
			t.Fatalf("binaryWatcher saw missing/wrong trial record during swap: %+v", in)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("binaryWatcher did not observe the binary swap")
	}
}
