package githubapp

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"time"
)

// AppJWTLifetime is how long an app JWT is valid (GitHub allows at most 10 minutes).
const AppJWTLifetime = 9 * time.Minute

// ParsePrivateKey reads the app's PEM private key (PKCS#1 as GitHub issues it, or PKCS#8).
func ParsePrivateKey(pemBytes []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, errors.New("github app private key is not PEM")
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("github app private key: %w", err)
	}
	k, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("github app private key is not RSA")
	}
	return k, nil
}

// SignAppJWT signs the RS256 JWT a GitHub App authenticates with: iat 60 s in the past
// (clock drift), exp AppJWTLifetime ahead, iss the client ID (or app ID).
func SignAppJWT(key *rsa.PrivateKey, issuer string, now time.Time) (string, error) {
	if key == nil || issuer == "" {
		return "", errors.New("app JWT needs a key and an issuer")
	}
	header := b64url([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, err := json.Marshal(map[string]any{
		"iat": now.Add(-60 * time.Second).Unix(),
		"exp": now.Add(AppJWTLifetime).Unix(),
		"iss": issuer,
	})
	if err != nil {
		return "", err
	}
	input := header + "." + b64url(claims)
	sum := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", fmt.Errorf("sign app JWT: %w", err)
	}
	return input + "." + b64url(sig), nil
}

// VerifyAppJWT checks an RS256 JWT against pub and returns its claims (tests, diagnostics).
func VerifyAppJWT(pub *rsa.PublicKey, token string) (map[string]any, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errors.New("not a JWT")
	}
	var header struct {
		Alg string `json:"alg"`
	}
	rawHeader, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil || json.Unmarshal(rawHeader, &header) != nil || header.Alg != "RS256" {
		return nil, errors.New("JWT header is not RS256")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, errors.New("bad JWT signature encoding")
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], sig); err != nil {
		return nil, fmt.Errorf("JWT signature: %w", err)
	}
	rawClaims, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errors.New("bad JWT claims encoding")
	}
	claims := map[string]any{}
	if err := json.Unmarshal(rawClaims, &claims); err != nil {
		return nil, err
	}
	return claims, nil
}

func b64url(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
