package auth

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	ssoJWKSTTL                = 15 * time.Minute
	ssoJWKSMinRefreshInterval = 30 * time.Second
	ssoJWKSMaxBodyBytes       = 256 << 10 // 256 KiB
	ssoJWKSMaxKeys            = 128
	ssoMinRSABits             = 2048
)

type rawJWK struct {
	Kty    string   `json:"kty"`
	Use    string   `json:"use"`
	KeyOps []string `json:"key_ops"`
	Alg    string   `json:"alg"`
	Kid    string   `json:"kid"`
	N      string   `json:"n"`
	E      string   `json:"e"`
	Crv    string   `json:"crv"`
	X      string   `json:"x"`
	Y      string   `json:"y"`
}

type parsedJWK struct {
	kid string
	kty string
	alg string
	crv string
	pub any
}

type jwksCacheEntry struct {
	keys               []parsedJWK
	gen                uint64
	fetchedAt          time.Time
	lastRefreshAttempt time.Time
	nextRetryAt        time.Time
}

type jwksFlight struct {
	done chan struct{}
	keys []parsedJWK
	gen  uint64
	err  error
}

type ssoJWKSCache struct {
	mu      sync.Mutex
	entries map[string]*jwksCacheEntry
	flights map[string]*jwksFlight
}

func newSSOJWKSCache() *ssoJWKSCache {
	return &ssoJWKSCache{
		entries: make(map[string]*jwksCacheEntry),
		flights: make(map[string]*jwksFlight),
	}
}

func (s *SSOOAuth) jwksStore() *ssoJWKSCache {
	s.jwksOnce.Do(func() {
		s.jwks = newSSOJWKSCache()
	})
	return s.jwks
}

// verifyAsymmetricSignature resolves the JWKS URI, fetches/caches keys with singleflight work
// sharing, failure backoff, and rate-limited rotation refresh (for both unknown-kid and same-kid
// key replacement, L-5), enforces strict alg/kty/crv/use/key_ops matching, and verifies the JWS.
func (s *SSOOAuth) verifyAsymmetricSignature(ctx context.Context, jwksURI, alg, kid string, signingInput, sigBytes []byte) error {
	if strings.TrimSpace(jwksURI) == "" {
		return errors.New("sso asymmetric id_token requires jwks_uri or TON618_SSO_JWKS_URL")
	}
	keys, seenGen, err := s.getJWKS(ctx, jwksURI)
	if err != nil {
		return err
	}

	candidates := selectCandidateJWKs(keys, alg, kid)
	if len(candidates) > 0 && verifyAgainstCandidates(candidates, alg, signingInput, sigBytes) {
		return nil
	}

	// Unknown kid OR signature mismatch on cached kid (e.g. same-kid rotation): under one lock,
	// reuse a newer generation, join an in-flight refresh, or reserve one rate-limited refresh.
	refreshed, updated, rErr := s.refreshJWKSFromGen(ctx, jwksURI, seenGen)
	if rErr != nil {
		return rErr
	}
	if updated {
		candidates = selectCandidateJWKs(refreshed, alg, kid)
		if len(candidates) > 0 && verifyAgainstCandidates(candidates, alg, signingInput, sigBytes) {
			return nil
		}
	}
	return errors.New("sso id_token asymmetric signature invalid")
}

// getJWKS returns cached keys (if within TTL), joins an in-flight fetch, enforces backoff on
// recently failed cold/expired loads, or performs one singleflight fetch (L-5).
func (s *SSOOAuth) getJWKS(ctx context.Context, uri string) ([]parsedJWK, uint64, error) {
	store := s.jwksStore()
	now := s.now()

	store.mu.Lock()
	entry := store.entries[uri]
	if entry != nil && len(entry.keys) > 0 && now.Sub(entry.fetchedAt) < ssoJWKSTTL {
		keys, gen := entry.keys, entry.gen
		store.mu.Unlock()
		return keys, gen, nil
	}
	if fl, ok := store.flights[uri]; ok {
		store.mu.Unlock()
		return waitJWKSFlight(ctx, fl)
	}
	if entry != nil && !entry.nextRetryAt.IsZero() && now.Before(entry.nextRetryAt) {
		store.mu.Unlock()
		return nil, 0, errors.New("sso jwks temporarily unavailable")
	}
	fl := &jwksFlight{done: make(chan struct{})}
	store.flights[uri] = fl
	store.mu.Unlock()

	s.startJWKSFlight(store, uri, now, fl)
	return waitJWKSFlight(ctx, fl)
}

// refreshJWKSFromGen atomically (under one lock) returns a newer cached generation, joins an
// already-running refresh flight, or reserves a single rate-limited forced refresh (L-5).
func (s *SSOOAuth) refreshJWKSFromGen(ctx context.Context, uri string, seenGen uint64) ([]parsedJWK, bool, error) {
	store := s.jwksStore()
	now := s.now()

	store.mu.Lock()
	entry := store.entries[uri]
	if entry != nil && entry.gen > seenGen && len(entry.keys) > 0 {
		keys := entry.keys
		store.mu.Unlock()
		return keys, true, nil
	}
	if fl, ok := store.flights[uri]; ok {
		store.mu.Unlock()
		keys, gen, err := waitJWKSFlight(ctx, fl)
		if err != nil {
			return nil, false, err
		}
		return keys, gen > seenGen, nil
	}
	if entry != nil {
		if (!entry.lastRefreshAttempt.IsZero() && now.Sub(entry.lastRefreshAttempt) < ssoJWKSMinRefreshInterval) ||
			(!entry.nextRetryAt.IsZero() && now.Before(entry.nextRetryAt)) {
			keys := entry.keys
			store.mu.Unlock()
			return keys, false, nil
		}
	}
	fl := &jwksFlight{done: make(chan struct{})}
	store.flights[uri] = fl
	store.mu.Unlock()

	s.startJWKSFlight(store, uri, now, fl)
	keys, gen, err := waitJWKSFlight(ctx, fl)
	if err != nil {
		return nil, false, err
	}
	return keys, gen > seenGen, nil
}

func waitJWKSFlight(ctx context.Context, fl *jwksFlight) ([]parsedJWK, uint64, error) {
	select {
	case <-fl.done:
		return fl.keys, fl.gen, fl.err
	case <-ctx.Done():
		return nil, 0, ctx.Err()
	}
}

// startJWKSFlight executes the shared upstream JWKS fetch under a bounded service-owned context
// so an initiating caller's browser disconnect/cancellation cannot abort a healthy shared fetch
// or poison subsequent sign-ins with a 30-second failure backoff (L-10).
func (s *SSOOAuth) startJWKSFlight(store *ssoJWKSCache, uri string, startedAt time.Time, fl *jwksFlight) {
	go func() {
		fetchCtx, cancel := context.WithTimeout(context.Background(), ssoDiscoveryTimeout)
		defer cancel()
		keys, err := s.fetchJWKS(fetchCtx, uri)

		store.mu.Lock()
		entry := store.entries[uri]
		if entry == nil {
			entry = &jwksCacheEntry{}
			store.entries[uri] = entry
		}
		doneAt := s.now()
		entry.lastRefreshAttempt = startedAt
		if err == nil {
			entry.gen++
			entry.keys = keys
			entry.fetchedAt = doneAt
			entry.nextRetryAt = time.Time{}
		} else {
			entry.nextRetryAt = doneAt.Add(ssoJWKSMinRefreshInterval)
		}
		fl.keys, fl.gen, fl.err = keys, entry.gen, err
		delete(store.flights, uri)
		close(fl.done)
		store.mu.Unlock()
	}()
}

func (s *SSOOAuth) fetchJWKS(ctx context.Context, uri string) ([]parsedJWK, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, uri, nil)
	if err != nil {
		return nil, errors.New("sso jwks request build failed")
	}
	req.Header.Set("Accept", "application/json")
	resp, err := s.httpClient(ssoDiscoveryTimeout).Do(req)
	if err != nil {
		return nil, errors.New("sso jwks fetch failed")
	}
	defer resp.Body.Close()
	raw, err := readBoundedBody(resp.Body, ssoJWKSMaxBodyBytes)
	if err != nil {
		return nil, errors.New("sso jwks response too large")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("sso jwks status %d", resp.StatusCode)
	}
	return parseJWKS(raw)
}

func parseJWKS(raw []byte) ([]parsedJWK, error) {
	var doc struct {
		Keys []rawJWK `json:"keys"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, errors.New("sso jwks invalid JSON")
	}
	if len(doc.Keys) == 0 {
		return nil, errors.New("sso jwks contains no keys")
	}
	limit := len(doc.Keys)
	if limit > ssoJWKSMaxKeys {
		limit = ssoJWKSMaxKeys
	}
	out := make([]parsedJWK, 0, limit)
	for _, rk := range doc.Keys[:limit] {
		if pk, ok := parseSingleJWK(rk); ok {
			out = append(out, pk)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("sso jwks contains no usable verification keys")
	}
	return out, nil
}

func parseSingleJWK(rk rawJWK) (parsedJWK, bool) {
	if rk.Use != "" && rk.Use != "sig" {
		return parsedJWK{}, false
	}
	if len(rk.KeyOps) > 0 && !containsString(rk.KeyOps, "verify") {
		return parsedJWK{}, false
	}
	switch rk.Kty {
	case "RSA":
		pub, ok := parseRSAJWK(rk)
		if !ok {
			return parsedJWK{}, false
		}
		return parsedJWK{kid: rk.Kid, kty: "RSA", alg: rk.Alg, pub: pub}, true
	case "EC":
		pub, ok := parseECJWK(rk)
		if !ok {
			return parsedJWK{}, false
		}
		return parsedJWK{kid: rk.Kid, kty: "EC", alg: rk.Alg, crv: rk.Crv, pub: pub}, true
	case "OKP":
		pub, ok := parseOKPJWK(rk)
		if !ok {
			return parsedJWK{}, false
		}
		return parsedJWK{kid: rk.Kid, kty: "OKP", alg: rk.Alg, crv: rk.Crv, pub: pub}, true
	default:
		// Never parse symmetric ("oct") or unknown keys into the asymmetric JWKS verifier.
		return parsedJWK{}, false
	}
}

func parseRSAJWK(rk rawJWK) (*rsa.PublicKey, bool) {
	nb, err := base64.RawURLEncoding.DecodeString(rk.N)
	if err != nil || len(nb) == 0 {
		return nil, false
	}
	eb, err := base64.RawURLEncoding.DecodeString(rk.E)
	if err != nil || len(eb) == 0 || len(eb) > 4 {
		return nil, false
	}
	n := new(big.Int).SetBytes(nb)
	if n.BitLen() < ssoMinRSABits {
		return nil, false
	}
	var e int
	for _, b := range eb {
		e = (e << 8) | int(b)
	}
	if e < 3 || e%2 == 0 {
		return nil, false
	}
	return &rsa.PublicKey{N: n, E: e}, true
}

func parseECJWK(rk rawJWK) (*ecdsa.PublicKey, bool) {
	curve, coordSize, ok := ecCurveParams(rk.Crv)
	if !ok {
		return nil, false
	}
	xb, err := base64.RawURLEncoding.DecodeString(rk.X)
	if err != nil || len(xb) != coordSize {
		return nil, false
	}
	yb, err := base64.RawURLEncoding.DecodeString(rk.Y)
	if err != nil || len(yb) != coordSize {
		return nil, false
	}
	x := new(big.Int).SetBytes(xb)
	y := new(big.Int).SetBytes(yb)
	if !curve.IsOnCurve(x, y) {
		return nil, false
	}
	return &ecdsa.PublicKey{Curve: curve, X: x, Y: y}, true
}

func parseOKPJWK(rk rawJWK) (ed25519.PublicKey, bool) {
	if rk.Crv != "Ed25519" {
		return nil, false
	}
	xb, err := base64.RawURLEncoding.DecodeString(rk.X)
	if err != nil || len(xb) != ed25519.PublicKeySize {
		return nil, false
	}
	return ed25519.PublicKey(xb), true
}

func ecCurveParams(crv string) (elliptic.Curve, int, bool) {
	switch crv {
	case "P-256":
		return elliptic.P256(), 32, true
	case "P-384":
		return elliptic.P384(), 48, true
	case "P-521":
		return elliptic.P521(), 66, true
	default:
		return nil, 0, false
	}
}

func selectCandidateJWKs(keys []parsedJWK, alg, kid string) []parsedJWK {
	var out []parsedJWK
	for _, k := range keys {
		if kid != "" && k.kid != kid {
			continue
		}
		if !jwkCompatibleWithAlg(k, alg) {
			continue
		}
		out = append(out, k)
	}
	return out
}

func jwkCompatibleWithAlg(k parsedJWK, alg string) bool {
	if k.alg != "" && k.alg != alg {
		return false
	}
	switch alg {
	case "RS256", "RS384", "RS512", "PS256", "PS384", "PS512":
		_, ok := k.pub.(*rsa.PublicKey)
		return ok && k.kty == "RSA"
	case "ES256":
		_, ok := k.pub.(*ecdsa.PublicKey)
		return ok && k.kty == "EC" && k.crv == "P-256"
	case "ES384":
		_, ok := k.pub.(*ecdsa.PublicKey)
		return ok && k.kty == "EC" && k.crv == "P-384"
	case "ES512":
		_, ok := k.pub.(*ecdsa.PublicKey)
		return ok && k.kty == "EC" && k.crv == "P-521"
	case "EdDSA":
		_, ok := k.pub.(ed25519.PublicKey)
		return ok && k.kty == "OKP" && k.crv == "Ed25519"
	default:
		return false
	}
}

func verifyAgainstCandidates(candidates []parsedJWK, alg string, signingInput, sigBytes []byte) bool {
	for _, k := range candidates {
		if verifyJWKSignature(k, alg, signingInput, sigBytes) {
			return true
		}
	}
	return false
}

func verifyJWKSignature(k parsedJWK, alg string, signingInput, sigBytes []byte) bool {
	switch alg {
	case "RS256":
		return verifyRSA(k.pub.(*rsa.PublicKey), crypto.SHA256, signingInput, sigBytes, false)
	case "RS384":
		return verifyRSA(k.pub.(*rsa.PublicKey), crypto.SHA384, signingInput, sigBytes, false)
	case "RS512":
		return verifyRSA(k.pub.(*rsa.PublicKey), crypto.SHA512, signingInput, sigBytes, false)
	case "PS256":
		return verifyRSA(k.pub.(*rsa.PublicKey), crypto.SHA256, signingInput, sigBytes, true)
	case "PS384":
		return verifyRSA(k.pub.(*rsa.PublicKey), crypto.SHA384, signingInput, sigBytes, true)
	case "PS512":
		return verifyRSA(k.pub.(*rsa.PublicKey), crypto.SHA512, signingInput, sigBytes, true)
	case "ES256":
		return verifyECDSA(k.pub.(*ecdsa.PublicKey), crypto.SHA256, 32, signingInput, sigBytes)
	case "ES384":
		return verifyECDSA(k.pub.(*ecdsa.PublicKey), crypto.SHA384, 48, signingInput, sigBytes)
	case "ES512":
		return verifyECDSA(k.pub.(*ecdsa.PublicKey), crypto.SHA512, 66, signingInput, sigBytes)
	case "EdDSA":
		pub := k.pub.(ed25519.PublicKey)
		return len(sigBytes) == ed25519.SignatureSize && ed25519.Verify(pub, signingInput, sigBytes)
	default:
		return false
	}
}

func verifyRSA(pub *rsa.PublicKey, h crypto.Hash, signingInput, sigBytes []byte, pss bool) bool {
	sum := hashBytes(h, signingInput)
	if pss {
		return rsa.VerifyPSS(pub, h, sum, sigBytes, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash}) == nil
	}
	return rsa.VerifyPKCS1v15(pub, h, sum, sigBytes) == nil
}

func verifyECDSA(pub *ecdsa.PublicKey, h crypto.Hash, coordSize int, signingInput, sigBytes []byte) bool {
	if len(sigBytes) != coordSize*2 {
		return false
	}
	r := new(big.Int).SetBytes(sigBytes[:coordSize])
	sVal := new(big.Int).SetBytes(sigBytes[coordSize:])
	if r.Sign() <= 0 || sVal.Sign() <= 0 {
		return false
	}
	return ecdsa.Verify(pub, hashBytes(h, signingInput), r, sVal)
}

func hashBytes(h crypto.Hash, data []byte) []byte {
	hasher := h.New()
	_, _ = hasher.Write(data)
	return hasher.Sum(nil)
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}
