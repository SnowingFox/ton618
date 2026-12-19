package grants

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// secretBoxVersion prefixes every sealed value so the format can change later.
const secretBoxVersion byte = 1

// ErrSecretCorrupt means a sealed secret failed authentication (wrong key, tampering, or
// a value sealed for another account).
var ErrSecretCorrupt = errors.New("stored secret can't be decrypted")

// SecretBox seals connector secrets with AES-256-GCM. Sealed values are
// version(1) || nonce(12) || ciphertext+tag, and bind additional data (the account id) so a
// value copied to another row doesn't open.
type SecretBox struct {
	aead cipher.AEAD
}

// NewSecretBox builds a box from a 32-byte key.
func NewSecretBox(key []byte) (*SecretBox, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("secret key must be 32 bytes, got %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("aes: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("gcm: %w", err)
	}
	return &SecretBox{aead: aead}, nil
}

// Seal encrypts plaintext bound to aad.
func (b *SecretBox) Seal(plaintext, aad []byte) ([]byte, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("nonce: %w", err)
	}
	out := make([]byte, 0, 1+len(nonce)+len(plaintext)+b.aead.Overhead())
	out = append(out, secretBoxVersion)
	out = append(out, nonce...)
	return b.aead.Seal(out, nonce, plaintext, aad), nil
}

// Open decrypts a value from Seal with the same aad.
func (b *SecretBox) Open(sealed, aad []byte) ([]byte, error) {
	ns := b.aead.NonceSize()
	if len(sealed) < 1+ns+b.aead.Overhead() || sealed[0] != secretBoxVersion {
		return nil, ErrSecretCorrupt
	}
	plain, err := b.aead.Open(nil, sealed[1:1+ns], sealed[1+ns:], aad)
	if err != nil {
		return nil, ErrSecretCorrupt
	}
	return plain, nil
}

// ParseSecretKey turns GALAXIA_SECRET_KEY into a 32-byte key: 64 hex characters or base64 of
// 32 bytes are used as is; any other string is hashed with SHA-256.
func ParseSecretKey(material string) []byte {
	material = strings.TrimSpace(material)
	if len(material) == 64 {
		if k, err := hex.DecodeString(material); err == nil {
			return k
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if k, err := enc.DecodeString(material); err == nil && len(k) == 32 {
			return k
		}
	}
	sum := sha256.Sum256([]byte(material))
	return sum[:]
}

// LoadOrCreateSecretKey returns the key from material (GALAXIA_SECRET_KEY) when set; otherwise
// it reads the base64 key at path, creating it (random 32 bytes, mode 0600, parent 0700) on
// first use.
func LoadOrCreateSecretKey(material, path string) ([]byte, error) {
	if strings.TrimSpace(material) != "" {
		return ParseSecretKey(material), nil
	}
	if path == "" {
		return nil, errors.New("no secret key configured and no key file path")
	}
	if raw, err := os.ReadFile(path); err == nil {
		k, derr := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
		if derr != nil || len(k) != 32 {
			return nil, fmt.Errorf("secret key file %s is not a base64 32-byte key", path)
		}
		return k, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read secret key: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create secret key dir: %w", err)
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generate secret key: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		// Another process created it first; use theirs.
		return LoadOrCreateSecretKey("", path)
	}
	if err != nil {
		return nil, fmt.Errorf("create secret key: %w", err)
	}
	if _, err := f.WriteString(base64.StdEncoding.EncodeToString(key) + "\n"); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("write secret key: %w", err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("write secret key: %w", err)
	}
	return key, nil
}
