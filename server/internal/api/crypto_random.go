package api

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
)

// apiRandReader defaults to crypto/rand.Reader and may be overridden in unit tests to verify
// fail-closed behavior when OS randomness is unavailable.
var apiRandReader io.Reader = rand.Reader

func secureRandomBytes(n int) ([]byte, error) {
	if n <= 0 {
		return nil, errors.New("invalid random byte length")
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(apiRandReader, b); err != nil {
		return nil, err
	}
	return b, nil
}

func secureRandomHex(n int) (string, error) {
	b, err := secureRandomBytes(n)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func secureRandomBase64URL(n int) (string, error) {
	b, err := secureRandomBytes(n)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
