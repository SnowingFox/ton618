package selfupdate

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/blake2b"
)

// SigningKey is a parsed Ed25519 public key used to verify release checksum files.
// When parsed from a minisign public key, HasKeyID is true and KeyID pins the 8-byte key ID.
type SigningKey struct {
	Pub      ed25519.PublicKey
	KeyID    [8]byte
	HasKeyID bool
}

// ParsePublicKey parses an Ed25519 release signing public key from:
//   - a minisign public key (single base64 line starting with "RW…" or two-line .pub file),
//   - a PEM-encoded PKIX Ed25519 PUBLIC KEY,
//   - a 64-char hex-encoded raw 32-byte Ed25519 public key, or
//   - a base64-encoded raw 32-byte Ed25519 public key.
func ParsePublicKey(raw string) (SigningKey, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return SigningKey{}, errors.New("empty release public key")
	}
	if strings.Contains(s, "-----BEGIN ") {
		block, _ := pem.Decode([]byte(s))
		if block == nil {
			return SigningKey{}, errors.New("invalid PEM release public key")
		}
		parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return SigningKey{}, fmt.Errorf("parse PEM release public key: %w", err)
		}
		pub, ok := parsed.(ed25519.PublicKey)
		if !ok || len(pub) != ed25519.PublicKeySize {
			return SigningKey{}, errors.New("PEM key is not an Ed25519 public key")
		}
		return SigningKey{Pub: pub}, nil
	}

	// Strip optional minisign "untrusted comment:" header line.
	lines := splitNonEmptyLines(s)
	if len(lines) == 0 {
		return SigningKey{}, errors.New("empty release public key")
	}
	token := lines[0]
	if strings.HasPrefix(strings.ToLower(token), "untrusted comment:") {
		if len(lines) < 2 {
			return SigningKey{}, errors.New("incomplete minisign public key")
		}
		token = lines[1]
	}

	// 64 hex chars -> raw 32-byte Ed25519 public key.
	if len(token) == ed25519.PublicKeySize*2 {
		if b, err := hex.DecodeString(token); err == nil && len(b) == ed25519.PublicKeySize {
			return SigningKey{Pub: ed25519.PublicKey(b)}, nil
		}
	}

	// Base64: either minisign (42 bytes: "Ed" || keyID[8] || pub[32]) or raw 32-byte Ed25519 key.
	dec, err := base64.StdEncoding.DecodeString(token)
	if err != nil {
		return SigningKey{}, fmt.Errorf("decode release public key: %w", err)
	}
	switch len(dec) {
	case ed25519.PublicKeySize:
		return SigningKey{Pub: ed25519.PublicKey(dec)}, nil
	case 2 + 8 + ed25519.PublicKeySize:
		if dec[0] != 'E' || dec[1] != 'd' {
			return SigningKey{}, fmt.Errorf("unsupported minisign public key algorithm %q", string(dec[:2]))
		}
		var keyID [8]byte
		copy(keyID[:], dec[2:10])
		pub := make(ed25519.PublicKey, ed25519.PublicKeySize)
		copy(pub, dec[10:42])
		return SigningKey{Pub: pub, KeyID: keyID, HasKeyID: true}, nil
	default:
		return SigningKey{}, fmt.Errorf("unexpected release public key length %d", len(dec))
	}
}

// VerifySignature verifies sigBytes over message using key.
// It supports both minisign (.minisig) signatures (legacy "Ed" and prehashed "ED" BLAKE2b-512,
// including trusted-comment global signature verification) and raw/hex/base64 Ed25519 signatures.
func VerifySignature(key SigningKey, message, sigBytes []byte) error {
	if len(key.Pub) != ed25519.PublicKeySize {
		return errors.New("invalid Ed25519 public key")
	}
	if len(sigBytes) == 0 {
		return errors.New("empty signature")
	}

	// Detect minisign format ("untrusted comment: ...").
	if looksLikeMinisig(sigBytes) {
		return verifyMinisign(key, message, sigBytes)
	}

	// Raw 64-byte binary signature.
	if len(sigBytes) == ed25519.SignatureSize {
		if !ed25519.Verify(key.Pub, message, sigBytes) {
			return errors.New("Ed25519 signature verification failed")
		}
		return nil
	}

	// Trimmed hex (128 chars) or base64 (64 bytes decoded) Ed25519 signature.
	trimmed := strings.TrimSpace(string(sigBytes))
	if len(trimmed) == ed25519.SignatureSize*2 {
		if raw, err := hex.DecodeString(trimmed); err == nil && len(raw) == ed25519.SignatureSize {
			if !ed25519.Verify(key.Pub, message, raw) {
				return errors.New("Ed25519 signature verification failed")
			}
			return nil
		}
	}
	if raw, err := base64.StdEncoding.DecodeString(trimmed); err == nil && len(raw) == ed25519.SignatureSize {
		if !ed25519.Verify(key.Pub, message, raw) {
			return errors.New("Ed25519 signature verification failed")
		}
		return nil
	}
	return errors.New("unrecognized signature format")
}

func looksLikeMinisig(b []byte) bool {
	trimmed := bytes.TrimSpace(b)
	return bytes.HasPrefix(bytes.ToLower(trimmed), []byte("untrusted comment:"))
}

func verifyMinisign(key SigningKey, message, sigBytes []byte) error {
	rawLines := strings.Split(strings.ReplaceAll(string(sigBytes), "\r\n", "\n"), "\n")
	var lines []string
	for _, l := range rawLines {
		if l == "" && len(lines) >= 4 {
			continue
		}
		lines = append(lines, l)
	}
	if len(lines) < 4 {
		return errors.New("incomplete minisign signature")
	}
	if !strings.HasPrefix(strings.ToLower(lines[0]), "untrusted comment:") {
		return errors.New("minisign signature missing untrusted comment header")
	}
	sigBlock, err := base64.StdEncoding.DecodeString(strings.TrimSpace(lines[1]))
	if err != nil {
		return fmt.Errorf("decode minisign signature block: %w", err)
	}
	if len(sigBlock) != 2+8+ed25519.SignatureSize {
		return fmt.Errorf("unexpected minisign signature length %d", len(sigBlock))
	}
	alg := string(sigBlock[:2])
	keyID := sigBlock[2:10]
	sig := sigBlock[10:74]

	if key.HasKeyID && !bytes.Equal(keyID, key.KeyID[:]) {
		return errors.New("minisign key ID mismatch")
	}

	const trustedPrefix = "trusted comment: "
	if !strings.HasPrefix(lines[2], trustedPrefix) {
		return errors.New("minisign signature missing trusted comment")
	}
	trustedComment := lines[2][len(trustedPrefix):]

	globalSig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(lines[3]))
	if err != nil || len(globalSig) != ed25519.SignatureSize {
		return errors.New("invalid minisign global signature")
	}

	var payload []byte
	switch alg {
	case "Ed":
		payload = message
	case "ED":
		sum := blake2b.Sum512(message)
		payload = sum[:]
	default:
		return fmt.Errorf("unsupported minisign algorithm %q", alg)
	}
	if !ed25519.Verify(key.Pub, payload, sig) {
		return errors.New("minisign signature verification failed")
	}
	globalMsg := make([]byte, 0, len(sig)+len(trustedComment))
	globalMsg = append(globalMsg, sig...)
	globalMsg = append(globalMsg, trustedComment...)
	if !ed25519.Verify(key.Pub, globalMsg, globalSig) {
		return errors.New("minisign global signature verification failed")
	}
	return nil
}

func splitNonEmptyLines(s string) []string {
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if t := strings.TrimSpace(line); t != "" {
			out = append(out, t)
		}
	}
	return out
}
