package selfupdate

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/blake2b"
)

func makeMinisignPub(pub ed25519.PublicKey, keyID [8]byte) string {
	buf := make([]byte, 2+8+ed25519.PublicKeySize)
	buf[0], buf[1] = 'E', 'd'
	copy(buf[2:10], keyID[:])
	copy(buf[10:42], pub)
	return base64.StdEncoding.EncodeToString(buf)
}

func makeMinisignSig(priv ed25519.PrivateKey, keyID [8]byte, alg string, msg []byte, trustedComment string) []byte {
	var payload []byte
	if alg == "ED" {
		sum := blake2b.Sum512(msg)
		payload = sum[:]
	} else {
		payload = msg
	}
	sig := ed25519.Sign(priv, payload)
	block := make([]byte, 2+8+ed25519.SignatureSize)
	copy(block[:2], alg)
	copy(block[2:10], keyID[:])
	copy(block[10:74], sig)
	globalMsg := append(append([]byte{}, sig...), trustedComment...)
	globalSig := ed25519.Sign(priv, globalMsg)
	return []byte(fmt.Sprintf(
		"untrusted comment: signature from ton618 release key\n%s\ntrusted comment: %s\n%s\n",
		base64.StdEncoding.EncodeToString(block),
		trustedComment,
		base64.StdEncoding.EncodeToString(globalSig),
	))
}

func TestVerifySignatureEd25519Formats(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)
	msg := []byte("8854fd25968e2c01196d33edba0de8619cc11ec4d869eb9af174b142372b12b7  ton618-daemon-linux-amd64\n")
	rawSig := ed25519.Sign(priv, msg)

	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))

	keyFormats := map[string]string{
		"hex":    hex.EncodeToString(pub),
		"base64": base64.StdEncoding.EncodeToString(pub),
		"pem":    pemKey,
	}
	sigFormats := map[string][]byte{
		"raw":    rawSig,
		"hex":    []byte(hex.EncodeToString(rawSig) + "\n"),
		"base64": []byte(base64.StdEncoding.EncodeToString(rawSig) + "\n"),
	}

	for kName, kRaw := range keyFormats {
		key, err := ParsePublicKey(kRaw)
		if err != nil {
			t.Fatalf("ParsePublicKey(%s): %v", kName, err)
		}
		for sName, sig := range sigFormats {
			if err := VerifySignature(key, msg, sig); err != nil {
				t.Fatalf("VerifySignature(%s, %s) failed: %v", kName, sName, err)
			}
			if err := VerifySignature(key, []byte("tampered"), sig); err == nil {
				t.Fatalf("VerifySignature(%s, %s) accepted tampered message", kName, sName)
			}
		}
	}

	wrongKey, _ := ParsePublicKey(hex.EncodeToString(otherPub))
	if err := VerifySignature(wrongKey, msg, rawSig); err == nil {
		t.Fatal("VerifySignature accepted signature from wrong key")
	}
	if _, err := ParsePublicKey(""); err == nil {
		t.Fatal("ParsePublicKey accepted empty string")
	}
	if _, err := ParsePublicKey("not-a-valid-key"); err == nil {
		t.Fatal("ParsePublicKey accepted garbage")
	}
}

func TestVerifySignatureMinisign(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyID := [8]byte{0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88}
	otherID := [8]byte{0x99, 0x88, 0x77, 0x66, 0x55, 0x44, 0x33, 0x22}
	pubLine := makeMinisignPub(pub, keyID)
	pubFile := "untrusted comment: minisign public key\n" + pubLine + "\n"
	msg := []byte("8854fd25968e2c01196d33edba0de8619cc11ec4d869eb9af174b142372b12b7  SHA256SUMS.txt\n")

	for _, rawKey := range []string{pubLine, pubFile} {
		key, err := ParsePublicKey(rawKey)
		if err != nil {
			t.Fatalf("ParsePublicKey minisign: %v", err)
		}
		if !key.HasKeyID || key.KeyID != keyID {
			t.Fatalf("keyID = %x (has=%v), want %x", key.KeyID, key.HasKeyID, keyID)
		}
		for _, alg := range []string{"Ed", "ED"} {
			sig := makeMinisignSig(priv, keyID, alg, msg, "timestamp:1700000000\tfile:SHA256SUMS.txt")
			if err := VerifySignature(key, msg, sig); err != nil {
				t.Fatalf("VerifySignature(minisign %s): %v", alg, err)
			}
			if err := VerifySignature(key, append(msg, 'x'), sig); err == nil {
				t.Fatalf("VerifySignature(minisign %s) accepted tampered message", alg)
			}
			// Tamper trusted comment while keeping valid global signature from original comment -> must fail.
			tamperedComment := strings.Replace(string(sig), "file:SHA256SUMS.txt", "file:evil.txt", 1)
			if err := VerifySignature(key, msg, []byte(tamperedComment)); err == nil {
				t.Fatalf("VerifySignature(minisign %s) accepted tampered trusted comment", alg)
			}
		}
		wrongIDSig := makeMinisignSig(priv, otherID, "ED", msg, "timestamp:1700000000")
		if err := VerifySignature(key, msg, wrongIDSig); err == nil {
			t.Fatal("VerifySignature accepted minisign key ID mismatch")
		}
	}
}

func TestReleasePopulatesChecksumsSigURL(t *testing.T) {
	gh := GitHubRelease{TagName: "v0.2.6", Assets: []GitHubAsset{
		{Name: "ton618-daemon-linux-amd64", URL: "https://github.com/SnowingFox/ton618/releases/download/v0.2.6/ton618-daemon-linux-amd64"},
		{Name: "ton618-daemon-checksums.txt", URL: "https://github.com/SnowingFox/ton618/releases/download/v0.2.6/ton618-daemon-checksums.txt"},
		{Name: "ton618-daemon-checksums.txt.minisig", URL: "https://github.com/SnowingFox/ton618/releases/download/v0.2.6/ton618-daemon-checksums.txt.minisig"},
	}}
	got := gh.For("linux", "amd64")
	if got.ChecksumsSigURL != "https://github.com/SnowingFox/ton618/releases/download/v0.2.6/ton618-daemon-checksums.txt.minisig" {
		t.Fatalf("ChecksumsSigURL = %q", got.ChecksumsSigURL)
	}

	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "ton618-daemon-linux-amd64"), []byte("bin"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "ton618-daemon-checksums.txt"), []byte(strings.Repeat("a", 64)+"  ton618-daemon-linux-amd64\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "ton618-daemon-checksums.txt.sig"), []byte("sig"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "ton618-daemon-version.txt"), []byte("v0.2.6\n"), 0o644)
	rel, ok := FromDir(dir, "https://ton.example/downloads/daemon", "linux", "amd64")
	if !ok || rel.ChecksumsSigURL != "https://ton.example/downloads/daemon/ton618-daemon-checksums.txt.sig" {
		t.Fatalf("FromDir ChecksumsSigURL = %q (ok=%v)", rel.ChecksumsSigURL, ok)
	}
}

func TestGitHubLatestReleaseBlocksCrossHostRedirect(t *testing.T) {
	evilHit := false
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		evilHit = true
		fmt.Fprint(w, `{"tag_name":"v9.9.9"}`)
	}))
	defer evil.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evil.URL+"/fake", http.StatusFound)
	}))
	defer api.Close()

	_, err := GitHub{APIBase: api.URL, Repo: DefaultRepo}.LatestRelease(context.Background())
	if err == nil {
		t.Fatal("LatestRelease followed cross-host redirect")
	}
	if evilHit {
		t.Fatal("LatestRelease contacted evil redirect host")
	}
}
