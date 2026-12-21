package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"sync"
	"time"
)

type pendingToken struct {
	nodeID    string
	token     string
	expiresAt time.Time
}

// pairingState holds approved-but-unclaimed node tokens and the pair/start rate limiter.
type pairingState struct {
	mu     sync.Mutex
	tokens map[string]pendingToken // pairing id → token
	starts map[string][]time.Time  // client ip → recent pair/start times
	fails  map[string][]time.Time  // approving user → recent wrong codes
	now    func() time.Time
}

func newPairingState() *pairingState {
	return &pairingState{tokens: map[string]pendingToken{}, starts: map[string][]time.Time{}, fails: map[string][]time.Time{}, now: time.Now}
}

func (p *pairingState) sweepLocked(now time.Time) {
	for id, t := range p.tokens {
		if now.After(t.expiresAt) {
			delete(p.tokens, id)
		}
	}
	for _, m := range []map[string][]time.Time{p.starts, p.fails} {
		for key, times := range m {
			kept := times[:0]
			for _, at := range times {
				if now.Sub(at) < time.Minute {
					kept = append(kept, at)
				}
			}
			if len(kept) == 0 {
				delete(m, key)
			} else {
				m[key] = kept
			}
		}
	}
}

// approveBlocked reports whether user has typed too many wrong codes in the last minute.
func (p *pairingState) approveBlocked(user string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sweepLocked(p.now())
	return len(p.fails[user]) >= approveFailsPerMin
}

// approveFailed records a wrong code from user.
func (p *pairingState) approveFailed(user string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.fails[user] = append(p.fails[user], p.now())
}

// allowStart records a pair/start from ip and reports whether it is within the rate limit.
func (p *pairingState) allowStart(ip string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	p.sweepLocked(now)
	if len(p.starts[ip]) >= pairStartPerMinute {
		return false
	}
	p.starts[ip] = append(p.starts[ip], now)
	return true
}

func (p *pairingState) putToken(pairingID, nodeID, token string, expiresAt time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sweepLocked(p.now())
	p.tokens[pairingID] = pendingToken{nodeID: nodeID, token: token, expiresAt: expiresAt}
}

// takeToken removes and returns the token held for a pairing.
func (p *pairingState) takeToken(pairingID string) (pendingToken, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	t, ok := p.tokens[pairingID]
	delete(p.tokens, pairingID)
	if ok && p.now().After(t.expiresAt) {
		return pendingToken{}, false
	}
	return t, ok
}

// newPairingCode returns `ABCD-2345`: four unambiguous letters, a dash, four digits.
func newPairingCode() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	var b strings.Builder
	for i, v := range buf {
		if i == 4 {
			b.WriteByte('-')
		}
		if i < 4 {
			b.WriteByte(pairingCodeLetters[int(v)%len(pairingCodeLetters)])
		} else {
			b.WriteByte(pairingCodeDigits[int(v)%len(pairingCodeDigits)])
		}
	}
	return b.String(), nil
}

func randomToken(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// newDeviceNodeID returns `device-<32hex>` or `pool-<32hex>`: 128 random bits (TON-114), so
// a node id that leaks (target ids, pairing events) cannot be guessed for another device.
// Devices paired before keep their old `device-<8hex>` ids.
func newDeviceNodeID(kind string) (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return kind + "-" + hex.EncodeToString(buf), nil
}
