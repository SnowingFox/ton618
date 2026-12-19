package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// Device pairing (approval codes) for `galaxia-daemon pair`:
//
//  1. The daemon calls POST /devices/pair/start (unauthenticated, rate-limited per IP) and
//     shows the code; it keeps the pollSecret (only its sha256 is stored).
//  2. A signed-in user approves the code (POST /devices/pairings/{code}/approve). TON-121: the
//     code is the proof that the approver is looking at the computer being added. It is shown
//     only by the daemon and never listed to other users, and an approval must name it (a
//     pairing id alone is refused). A keyless pairing belongs to no workspace until then: the
//     user who types its code adds the device to their own workspace as theirs. Single use,
//     5 minutes, wrong guesses rate-limited per user. The server picks node id
//     `device-<32hex>` / `pool-<32hex>`, registers the node row and mints a node token through
//     auth.Authenticator.
//  3. The daemon's next POST /devices/pair/poll claims the pairing (exactly once, CAS in the
//     DB) and receives the token. Later polls see status "claimed" and no token.
//
// The plaintext token lives only in process memory (pairingState) between approval and claim,
// at most until the code's expiry. If the server restarts in between, the claiming poll
// revokes the lost token and mints a fresh one, so nothing secret is ever written to the DB.

const (
	pairingTTL          = 5 * time.Minute
	pairStartPerMinute  = 10                        // keyless pair/start per client IP
	approveFailsPerMin  = 10                        // wrong codes per approving user (and per client IP) before a minute's pause
	maxPendingPairings  = 1000                      // keyless, server-wide; each client IP holds at most 10/min × 5 min
	pairingCodeLetters  = "ABCDEFGHJKMNPQRSTUVWXYZ" // no I, L, O
	pairingCodeDigits   = "23456789"                // no 0, 1
	deviceAccessShared  = "shared"
	deviceAccessPrivate = "personal"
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

// normalizePairKind accepts only devices: pool hosts ran the docker machines, which are retired
// (TON-207). Existing pool nodes keep working as shared devices; no new ones are paired.
func normalizePairKind(kind string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", "device":
		return "device", true
	}
	return "", false
}

func normalizeAccess(access string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(access)) {
	case "", deviceAccessPrivate:
		return deviceAccessPrivate, true
	case deviceAccessShared:
		return deviceAccessShared, true
	}
	return "", false
}

// clientIP is the client address of r for rate limits: the TCP peer (auth.PeerAddr, captured
// before chi's RealIP rewrites RemoteAddr from client-controlled X-Forwarded-For / X-Real-IP
// headers, which would let a caller pick a fresh "IP" per request). Behind the Cloudflare
// tunnel every request's peer is the local cloudflared, so one bucket would hold every user
// (TON-121): when the peer is loopback, CF-Connecting-IP (set by cloudflared from the edge;
// Cloudflare overwrites any client-sent value) names the real client. A non-loopback peer's
// header is ignored, so a direct caller cannot pick its own bucket.
func clientIP(r *http.Request) string {
	addr := auth.PeerAddr(r)
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil && ip.IsLoopback() {
		if cf := net.ParseIP(strings.TrimSpace(r.Header.Get("CF-Connecting-IP"))); cf != nil {
			return "cf:" + cf.String()
		}
	}
	return host
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n]
	}
	return s
}

// principal returns the caller: the auth middleware's principal when present, else the
// configured authenticator's view of the request (local owner with NoopAuthenticator).
func (s *Server) principal(r *http.Request) (auth.Principal, error) {
	if p := auth.FromContext(r.Context()); p.Kind != auth.PrincipalAnonymous {
		return p, nil
	}
	return s.auth.Resolve(r)
}

// requireUser returns the calling user (local owner or API-key user) or writes 401/403.
func (s *Server) requireUser(w http.ResponseWriter, r *http.Request) (auth.Principal, bool) {
	p, err := s.principal(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in to manage devices")
		return auth.Principal{}, false
	}
	switch p.Kind {
	case auth.PrincipalLocalOwner, auth.PrincipalUser:
		return p, true
	}
	writeError(w, http.StatusForbidden, "forbidden", "only users can manage devices")
	return auth.Principal{}, false
}

func isWorkspaceAdmin(p auth.Principal) bool {
	return p.Kind == auth.PrincipalLocalOwner || p.Role.AtLeast(auth.RoleAdmin)
}

func (s *Server) broadcastPairing(p db.DevicePairing) {
	if s.realtimeHub == nil {
		return
	}
	// A keyless pairing (and its code) belongs to no tenant on a multi-tenant server: its code
	// is the only proof of presence, so it is never pushed to anyone (TON-121).
	if s.cfg.AuthMode == "jwt" && p.WorkspaceID == s.workspaceID {
		return
	}
	cp := p
	s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
		WorkspaceID: p.WorkspaceID,
		Type:        "device.pairing",
		Pairing:     &cp,
		Status:      p.Status,
	})
}

func (s *Server) approveURL(r *http.Request, code string) string {
	base := strings.TrimRight(strings.TrimSpace(s.cfg.PublicURL), "/")
	if base == "" {
		scheme := "http"
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			scheme = "https"
		}
		base = scheme + "://" + r.Host
	}
	// The link opens the approve dialog without the code: the approver types the code the
	// device shows (TON-121), so a shared or leaked link alone approves nothing. In local mode
	// (one human, pairings listed) the code is kept so the link opens that request.
	if s.cfg.AuthMode == "jwt" {
		return base + "/devices?approve=code"
	}
	return base + "/devices?pair=" + url.QueryEscape(code)
}

// POST /api/devices/pair/start (unauthenticated)
func (s *Server) handlePairStart(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Hostname string `json:"hostname"`
		OS       string `json:"os"`
		Arch     string `json:"arch"`
		Name     string `json:"name"`
		Kind     string `json:"kind"`
		SetupKey string `json:"setupKey"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	// Rate limits are per real client (CF-Connecting-IP behind the tunnel). A setup key has its
	// own bucket, so anonymous keyless starts never block someone adding a device with a key.
	bucket := clientIP(r)
	if strings.TrimSpace(in.SetupKey) != "" {
		bucket = "key:" + bucket
	}
	if !s.pairing.allowStart(bucket) {
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many pairing requests; try again in a minute")
		return
	}
	kind, ok := normalizePairKind(in.Kind)
	if !ok {
		msg := "kind must be device"
		if strings.EqualFold(strings.TrimSpace(in.Kind), "pool") {
			msg = "pool hosts are retired with the docker machines; pair it as a shared device instead"
		}
		writeError(w, http.StatusBadRequest, "validation_error", msg)
		return
	}
	if s.db == nil {
		writeError(w, http.StatusServiceUnavailable, "db_unavailable", "database unavailable")
		return
	}
	ctx := r.Context()
	now := time.Now().UTC()
	expired, _ := s.db.ExpireDevicePairings(ctx, now)
	for _, p := range expired {
		s.broadcastPairing(p)
	}
	// A setup key (minted in the Add a device dialog) carries who is adding the device, to
	// which workspace and with what scope: the pairing is approved on the spot. A keyless
	// pairing is parked in the server's own workspace (the row needs one) but belongs to no
	// tenant: it is never listed to anyone in jwt mode and is approved only by its code.
	var key *setupKeyGrant
	pairWS := s.workspaceID
	if raw := strings.TrimSpace(in.SetupKey); raw != "" {
		grant, err := s.consumeSetupKey(ctx, raw)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "invalid_setup_key", "this setup key expired or was already used; copy a fresh command from Add a device")
			return
		}
		// The grant is re-checked against the minter's membership now (TON-105): a key minted
		// by someone removed since, or demoted from admin, does not add their device.
		role, err := s.db.GetWorkspaceMemberRole(ctx, grant.WorkspaceID, grant.UserID)
		if err != nil && !(errors.Is(err, db.ErrNotFound) && s.cfg.AuthMode != "jwt" && grant.UserID == s.userID) {
			writeError(w, http.StatusUnauthorized, "invalid_setup_key", "this setup key's owner is no longer a member of the workspace; copy a fresh command from Add a device")
			return
		}
		if err == nil && !auth.Role(role).AtLeast(auth.RoleAdmin) {
			grant.Admin = false
			if grant.Access == deviceAccessShared {
				grant.Access = deviceAccessPrivate
			}
		}
		if kind == "pool" && !grant.Admin {
			writeError(w, http.StatusForbidden, "forbidden", "only admins can add hosts for cloud machines")
			return
		}
		key = &grant
		pairWS = grant.WorkspaceID
	} else if pending, err := s.db.ListPendingDevicePairings(ctx, s.workspaceID, now); err == nil && len(pending) >= maxPendingPairings {
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many pending pairings")
		return
	}

	pollSecret, err := randomToken(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	var created db.DevicePairing
	for attempt := 0; ; attempt++ {
		code, err := newPairingCode()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		created, err = s.db.CreateDevicePairing(ctx, db.DevicePairing{
			ID:             uuid.NewString(),
			WorkspaceID:    pairWS,
			Code:           code,
			PollSecretHash: sha256Hex(pollSecret),
			Hostname:       clip(in.Hostname, 255),
			OS:             clip(in.OS, 64),
			Arch:           clip(in.Arch, 64),
			RequestedName:  clip(in.Name, 255),
			Kind:           kind,
			ExpiresAt:      now.Add(pairingTTL),
		})
		if errors.Is(err, db.ErrPairingCodeTaken) && attempt < 5 {
			continue
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		break
	}
	if key != nil {
		access := key.Access
		if kind == "pool" {
			access = deviceAccessShared // pool hosts run everyone's machines
		}
		caller := auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: key.WorkspaceID, UserID: key.UserID}
		if _, err := s.approvePairing(ctx, caller, created, key.WorkspaceID, "", access); err != nil {
			writePairingDecisionError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{
			"pairingId":  created.ID,
			"code":       created.Code,
			"pollSecret": pollSecret,
			"expiresAt":  created.ExpiresAt.UTC().Format(time.RFC3339),
			"approved":   true,
		})
		return
	}
	s.broadcastPairing(created)
	writeJSON(w, http.StatusCreated, map[string]any{
		"pairingId":  created.ID,
		"code":       created.Code,
		"pollSecret": pollSecret,
		"expiresAt":  created.ExpiresAt.UTC().Format(time.RFC3339),
		"approveUrl": s.approveURL(r, created.Code),
	})
}

// POST /api/devices/pair/poll (unauthenticated; proves possession of the poll secret)
func (s *Server) handlePairPoll(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PairingID  string `json:"pairingId"`
		PollSecret string `json:"pollSecret"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	ctx := r.Context()
	p, err := s.db.GetDevicePairing(ctx, strings.TrimSpace(in.PairingID))
	if err != nil || subtle.ConstantTimeCompare([]byte(sha256Hex(in.PollSecret)), []byte(p.PollSecretHash)) != 1 {
		// Same answer for unknown ids and wrong secrets.
		writeError(w, http.StatusNotFound, "not_found", "pairing not found")
		return
	}

	now := time.Now().UTC()
	switch p.Status {
	case db.PairingPending:
		if !now.Before(p.ExpiresAt) {
			if expired, _ := s.db.ExpireDevicePairings(ctx, now); len(expired) > 0 {
				for _, e := range expired {
					s.broadcastPairing(e)
				}
			}
			writeJSON(w, http.StatusOK, map[string]any{"status": db.PairingExpired})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": db.PairingPending})
	case db.PairingApproved:
		claimed, ok, err := s.db.ClaimDevicePairing(ctx, p.ID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		if !ok {
			// Another poll claimed it first.
			writeJSON(w, http.StatusOK, map[string]any{"status": db.PairingClaimed, "nodeId": p.NodeID})
			return
		}
		token, err := s.claimToken(ctx, claimed)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "token_unavailable", err.Error())
			return
		}
		s.broadcastPairing(claimed)
		// The device shows who added it and where, so a person who sees a stranger's name
		// knows at once that someone else typed their code (TON-121).
		approvedBy, workspaceName := "", ""
		if u, err := s.db.GetUser(ctx, claimed.ApprovedBy); err == nil {
			approvedBy = strings.TrimSpace(u.Email)
			if approvedBy == "" {
				approvedBy = strings.TrimSpace(u.Name)
			}
		}
		if ws, err := s.db.GetWorkspace(ctx, claimed.WorkspaceID); err == nil {
			workspaceName = strings.TrimSpace(ws.Name)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status": db.PairingApproved, "nodeId": claimed.NodeID, "token": token,
			"approvedBy": approvedBy, "workspaceName": workspaceName,
		})
	case db.PairingClaimed:
		writeJSON(w, http.StatusOK, map[string]any{"status": db.PairingClaimed, "nodeId": p.NodeID})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"status": p.Status})
	}
}

// claimToken hands out the token minted at approval, or (after a server restart lost it)
// revokes whatever was minted for the node and mints a fresh one.
func (s *Server) claimToken(ctx context.Context, p db.DevicePairing) (string, error) {
	if t, ok := s.pairing.takeToken(p.ID); ok && t.nodeID == p.NodeID {
		return t.token, nil
	}
	if err := s.auth.RevokeNodeTokens(ctx, p.NodeID); err != nil {
		return "", err
	}
	return s.auth.IssueNodeToken(ctx, p.WorkspaceID, p.NodeID, p.Kind, "", 0, 0)
}

// errPairingCodeRequired: an approval named a pairing by id instead of the code shown on the
// device (TON-121: the code is what proves the approver sees the computer being added).
var errPairingCodeRequired = errors.New("approve with the code shown on the device")

// errPairingTooManyGuesses: the caller typed too many wrong codes in the last minute.
var errPairingTooManyGuesses = errors.New("too many wrong codes; wait a minute and check the code on the device")

// findPairingForDecision resolves the pairing an approve/reject names, for caller.
//   - By code (what the daemon prints, case-insensitive, dash optional): a keyless pairing
//     (parked in the server's workspace) or one in the caller's own workspace.
//   - By id: only a pairing already in the caller's own workspace, and in jwt mode never a
//     keyless one (ids appear in links and events; the code alone proves presence).
//
// Anything else is ErrNotFound, and a code miss counts toward the caller's guess limit.
func (s *Server) findPairingForDecision(ctx context.Context, r *http.Request, caller auth.Principal, callerWS, idOrCode string) (db.DevicePairing, error) {
	idOrCode = strings.TrimSpace(idOrCode)
	who := strings.TrimSpace(caller.UserID)
	if who == "" {
		who = "ws:" + callerWS
	}
	// Wrong codes count per user and per real client address, so many throwaway accounts on
	// one machine don't multiply the guesses.
	ip := "ip:" + clientIP(r)
	if s.pairing.approveBlocked(who) || s.pairing.approveBlocked(ip) {
		return db.DevicePairing{}, errPairingTooManyGuesses
	}
	keyless := func(p db.DevicePairing) bool { return p.WorkspaceID == s.workspaceID }
	ownWS := func(p db.DevicePairing) bool { return callerWS != "" && p.WorkspaceID == callerWS }
	if _, err := uuid.Parse(idOrCode); err == nil {
		p, err := s.db.GetDevicePairing(ctx, idOrCode)
		if err != nil {
			return db.DevicePairing{}, err
		}
		if ownWS(p) && !(s.cfg.AuthMode == "jwt" && keyless(p)) {
			return p, nil
		}
		if keyless(p) {
			return db.DevicePairing{}, errPairingCodeRequired
		}
		return db.DevicePairing{}, db.ErrNotFound
	}
	p, err := s.db.FindDevicePairingByCode(ctx, idOrCode)
	if err == nil && (keyless(p) || ownWS(p)) {
		return p, nil
	}
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		return db.DevicePairing{}, err
	}
	s.pairing.approveFailed(who)
	s.pairing.approveFailed(ip)
	return db.DevicePairing{}, db.ErrNotFound
}

// GET /api/devices/pairings → pending pairings the caller may decide. In jwt mode keyless
// pairings are never listed (TON-121: anyone could otherwise approve a stranger's computer);
// they are approved by typing the code the device shows. In local mode the one human owns
// the server, so its own pending pairings are listed as before.
func (s *Server) handleListPairings(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireUser(w, r); !ok {
		return
	}
	now := time.Now().UTC()
	expired, _ := s.db.ExpireDevicePairings(r.Context(), now)
	for _, p := range expired {
		s.broadcastPairing(p)
	}
	ws := s.callerWorkspaceID(r)
	if s.cfg.AuthMode == "jwt" && (ws == "" || ws == s.workspaceID) {
		writeJSON(w, http.StatusOK, []db.DevicePairing{})
		return
	}
	list, err := s.db.ListPendingDevicePairings(r.Context(), ws, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func writePairingDecisionError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errPairingCodeRequired):
		writeError(w, http.StatusBadRequest, "pairing_code_required", "Type the code shown on the computer you're adding.")
	case errors.Is(err, errPairingTooManyGuesses):
		writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many wrong codes. Wait a minute, then type the code shown on the device.")
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "No device is waiting with that code. Check the code on the device; codes expire after 5 minutes.")
	case errors.Is(err, db.ErrPairingNotPending):
		writeError(w, http.StatusConflict, "pairing_not_pending", "this pairing was already decided or has expired")
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
	}
}

// POST /api/devices/pairings/{id}/approve  {name?, access?}
func (s *Server) handleApprovePairing(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var in struct {
		Name   string `json:"name"`
		Access string `json:"access"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	access, valid := normalizeAccess(in.Access)
	if !valid {
		writeError(w, http.StatusBadRequest, "validation_error", "access must be personal or shared")
		return
	}
	ctx := r.Context()
	wsID := s.callerWorkspaceID(r)
	p, err := s.findPairingForDecision(ctx, r, caller, wsID, chi.URLParam(r, "id"))
	if err != nil {
		writePairingDecisionError(w, err)
		return
	}
	// Approve into the approving user's own workspace (a keyless pair/start has none).
	targetWS := wsID
	if targetWS == "" {
		if s.cfg.AuthMode == "jwt" {
			writeError(w, http.StatusNotFound, "not_found", "workspace not found")
			return
		}
		targetWS = p.WorkspaceID
	}
	if p.Kind == "pool" && access != deviceAccessShared {
		// Pool hosts run everyone's machines.
		access = deviceAccessShared
	}
	if access == deviceAccessShared && !isWorkspaceAdmin(caller) {
		writeError(w, http.StatusForbidden, "forbidden", "only admins can add shared devices and pool hosts")
		return
	}
	res, err := s.approvePairing(ctx, caller, p, targetWS, in.Name, access)
	if err != nil {
		writePairingDecisionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

type approvedPairing struct {
	Pairing db.DevicePairing `json:"pairing"`
	Device  pairedDevice     `json:"device"`
}

// approvePairing approves pending pairing p into targetWS as caller: it mints the node token
// (held in memory until the daemon's next poll), registers the device node and, for a device
// (not a pool host), its execution target. Callers check permissions and the access first.
func (s *Server) approvePairing(ctx context.Context, caller auth.Principal, p db.DevicePairing, targetWS, requestedName, access string) (approvedPairing, error) {
	now := time.Now().UTC()
	if p.Status != db.PairingPending || !now.Before(p.ExpiresAt) {
		return approvedPairing{}, db.ErrPairingNotPending
	}

	nodeID, err := newDeviceNodeID(p.Kind)
	if err != nil {
		return approvedPairing{}, err
	}
	token, err := s.auth.IssueNodeToken(ctx, targetWS, nodeID, p.Kind, "", 0, 0)
	if err != nil {
		return approvedPairing{}, fmt.Errorf("issue node token: %w", err)
	}
	decided, err := s.db.DecideDevicePairing(ctx, p.ID, db.PairingApproved, nodeID, caller.UserID, targetWS, now)
	if err != nil {
		_ = s.auth.RevokeNodeTokens(context.WithoutCancel(ctx), nodeID)
		return approvedPairing{}, err
	}
	s.pairing.putToken(decided.ID, nodeID, token, decided.ExpiresAt)

	name := clip(requestedName, 255)
	if name == "" {
		name = decided.RequestedName
	}
	if name == "" {
		name = decided.Hostname
	}
	if name == "" {
		name = nodeID
	}
	device, err := s.db.CreatePairedDevice(ctx, db.PairedDeviceRow{
		NodeID:      nodeID,
		WorkspaceID: targetWS,
		Name:        name,
		Hostname:    decided.Hostname,
		OS:          decided.OS,
		Arch:        decided.Arch,
		Kind:        decided.Kind,
		Access:      access,
		OwnerUserID: caller.UserID,
	})
	if err != nil {
		return approvedPairing{}, err
	}
	s.ensureDeviceTarget(ctx, device)
	s.telemetry.Audit(telemetry.AuditEntry{
		Time: now, WorkspaceID: targetWS, ActorKind: string(caller.Kind), ActorID: caller.UserID,
		Action: "node.pair", Resource: "node:" + nodeID, Outcome: "allowed",
		Detail: map[string]any{"kind": decided.Kind, "access": access, "hostname": decided.Hostname, "pairingId": decided.ID},
	})
	s.broadcastPairing(decided)
	return approvedPairing{Pairing: decided, Device: s.pairedDeviceJSON(device)}, nil
}

// ensureDeviceTarget gives a device node its execution target (best effort: the device is
// paired either way, and the next approve/enroll/rename retries).
func (s *Server) ensureDeviceTarget(ctx context.Context, device db.PairedDeviceRow) {
	if device.Kind != "device" || s.db == nil {
		return
	}
	tgt, err := s.db.EnsureDeviceTarget(ctx, device)
	if err != nil {
		return
	}
	s.broadcastDeviceTarget(tgt, device)
}

// broadcastDeviceTarget tells clients a device target changed. A personal device's target
// goes only to its owner.
func (s *Server) broadcastDeviceTarget(tgt protocol.ExecutionTarget, device db.PairedDeviceRow) {
	if s.realtimeHub == nil {
		return
	}
	cp := tgt
	ev := protocol.WorkspaceEvent{
		WorkspaceID: tgt.WorkspaceID,
		Type:        "target.status",
		TargetID:    tgt.ID,
		Status:      string(tgt.Status),
		Target:      &cp,
	}
	if device.Access != deviceAccessShared {
		ev.OnlyUserID = device.OwnerUserID
	}
	s.realtimeHub.BroadcastWorkspaceEvent(ev)
}

// POST /api/devices/pairings/{id}/reject
func (s *Server) handleRejectPairing(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	p, err := s.findPairingForDecision(ctx, r, caller, s.callerWorkspaceID(r), chi.URLParam(r, "id"))
	if err != nil {
		writePairingDecisionError(w, err)
		return
	}
	decided, err := s.db.DecideDevicePairing(ctx, p.ID, db.PairingRejected, "", caller.UserID, "", time.Now().UTC())
	if err != nil {
		writePairingDecisionError(w, err)
		return
	}
	s.broadcastPairing(decided)
	writeJSON(w, http.StatusOK, decided)
}

// pairedDevice is the PairedDevice wire shape (packages/core/protocol/machines.ts).
type pairedDevice struct {
	NodeID      string `json:"nodeId"`
	Name        string `json:"name"`
	Hostname    string `json:"hostname"`
	OS          string `json:"os"`
	Arch        string `json:"arch"`
	Kind        string `json:"kind"`
	Access      string `json:"access"`
	OwnerUserID string `json:"ownerUserId,omitempty"`
	Online      bool   `json:"online"`
	LastSeenAt  string `json:"lastSeenAt,omitempty"`
	CreatedAt   string `json:"createdAt"`
	RevokedAt   string `json:"revokedAt,omitempty"`
	// RunsAs is how the device is kept online (TON-143): what its daemon reports while
	// connected (service | desktop | terminal); while offline, "desktop" for a computer the
	// desktop app added, else empty. "ssh" for an SSH host (TON-160).
	RunsAs string `json:"runsAs,omitempty"`
	// SSH is set for an SSH host (kind "ssh").
	SSH *pairedDeviceSSH `json:"ssh,omitempty"`
	// Version is the daemon version (live while connected, else the last one it connected
	// with); Update is its self-update state and the latest version (TON-198).
	Version string              `json:"version,omitempty"`
	Update  *pairedDeviceUpdate `json:"update,omitempty"`
}

// pairedDeviceSSH is what an SSH host's row shows. The private key itself is never returned.
type pairedDeviceSSH struct {
	TargetID           string `json:"targetId,omitempty"`
	Host               string `json:"host"`
	Port               int    `json:"port,omitempty"`
	User               string `json:"user,omitempty"`
	HostKeyFingerprint string `json:"hostKeyFingerprint,omitempty"`
	KeyFingerprint     string `json:"keyFingerprint,omitempty"`
	// NeedsKey: no key is stored (a host added from ~/.ssh/config before TON-160).
	NeedsKey bool   `json:"needsKey,omitempty"`
	Error    string `json:"error,omitempty"`
}

func (s *Server) pairedDeviceJSON(n db.PairedDeviceRow) pairedDevice {
	out := pairedDevice{
		NodeID:      n.NodeID,
		Name:        n.Name,
		Hostname:    n.Hostname,
		OS:          n.OS,
		Arch:        n.Arch,
		Kind:        n.Kind,
		Access:      n.Access,
		OwnerUserID: n.OwnerUserID,
		CreatedAt:   n.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
	if !n.LastSeenAt.IsZero() {
		out.LastSeenAt = n.LastSeenAt.UTC().Format(time.RFC3339Nano)
	}
	if n.Desktop {
		out.RunsAs = "desktop"
	}
	if n.Kind == "ssh" {
		out.RunsAs = "ssh"
		if n.RevokedAt != nil {
			out.RevokedAt = n.RevokedAt.UTC().Format(time.RFC3339Nano)
		}
		s.sshHostDeviceFields(context.Background(), &out, n)
		return out
	}
	var live *protocol.NodeInfo
	if n.RevokedAt != nil {
		out.RevokedAt = n.RevokedAt.UTC().Format(time.RFC3339Nano)
	} else if s.nodeHub != nil {
		if rt, ok := s.nodeHub.GetNode(n.NodeID); ok {
			info := rt.Info()
			live = &info
			out.Online = info.Status == protocol.NodeStatusOnline
			out.LastSeenAt = info.LastSeenAt
			if info.RunsAs != "" {
				out.RunsAs = info.RunsAs
			}
		}
	}
	if n.RevokedAt == nil {
		s.deviceVersionFields(&out, n, live)
	}
	return out
}

// personalDevice reports whether n is someone's personal device: usable, visible and
// manageable only by the person who added it, workspace admins included (TON-89, TON-105).
// Shared devices and pool hosts are the workspace's; a legacy device without an owner is
// treated as the workspace's too.
func personalDevice(n db.PairedDeviceRow) bool {
	return n.Kind != "pool" && n.Access != deviceAccessShared && n.OwnerUserID != ""
}

// canSeeDevice: the workspace's devices are visible to every member; a personal device only
// to its owner (sessions and API keys alike; an admin sees only their own).
func canSeeDevice(p auth.Principal, n db.PairedDeviceRow) bool {
	if personalDevice(n) {
		return p.UserID != "" && n.OwnerUserID == p.UserID
	}
	return true
}

// canManageDevice: a personal device is renamed, shared or revoked by its owner only (an admin
// cannot turn someone's computer into a shared one); the workspace's devices by admins (and
// whoever added them).
func canManageDevice(p auth.Principal, n db.PairedDeviceRow) bool {
	if personalDevice(n) {
		return p.UserID != "" && n.OwnerUserID == p.UserID
	}
	return isWorkspaceAdmin(p) || (n.OwnerUserID != "" && n.OwnerUserID == p.UserID)
}

// GET /api/devices[?includeRevoked=true]
func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	includeRevoked := r.URL.Query().Get("includeRevoked") == "true"
	wsID := s.callerWorkspaceID(r)
	rows, err := s.db.ListPairedDevices(r.Context(), wsID, includeRevoked)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	out := make([]pairedDevice, 0, len(rows))
	for _, n := range rows {
		if canSeeDevice(caller, n) {
			out = append(out, s.pairedDeviceJSON(n))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// POST /api/devices/enroll { name?, hostname, os, arch, fingerprint }
// Authenticated Desktop auto-enrollment: idempotently registers a personal desktop node for the
// signed-in user and mints a fresh ton_nt_ token so Desktop can immediately start its relay daemon.
func (s *Server) handleEnrollDesktopDevice(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireUser(w, r)
	if !ok || s.db == nil {
		return
	}
	var in struct {
		Name        string `json:"name"`
		Hostname    string `json:"hostname"`
		OS          string `json:"os"`
		Arch        string `json:"arch"`
		Fingerprint string `json:"fingerprint"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	fp := clip(in.Fingerprint, 128)
	if fp == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "fingerprint is required")
		return
	}
	hostname := clip(in.Hostname, 255)
	name := clip(in.Name, 255)
	if name == "" {
		name = hostname
	}
	if name == "" {
		name = "Desktop"
	}
	wsID := s.callerWorkspaceID(r)
	candidateID, err := newDeviceNodeID("device")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	ctx := r.Context()
	dev, err := s.db.EnrollDesktopDevice(ctx, wsID, caller.UserID, fp, candidateID, name, hostname, clip(in.OS, 64), clip(in.Arch, 64))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "enroll_failed", err.Error())
		return
	}
	s.ensureDeviceTarget(ctx, dev)
	_ = s.auth.RevokeNodeTokens(ctx, dev.NodeID)
	token, err := s.auth.IssueNodeToken(ctx, dev.WorkspaceID, dev.NodeID, "device", "", 0, 0)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "token_failed", err.Error())
		return
	}
	wsURL := strings.Replace(strings.Replace(s.requestOrigin(r), "https://", "wss://", 1), "http://", "ws://", 1) + "/ws/nodes"
	writeJSON(w, http.StatusOK, map[string]any{
		"nodeId":      dev.NodeID,
		"nodeToken":   token,
		"wsUrl":       wsURL,
		"workspaceId": dev.WorkspaceID,
		"device":      s.pairedDeviceJSON(dev),
	})
}

func (s *Server) loadManagedDevice(w http.ResponseWriter, r *http.Request, caller auth.Principal) (db.PairedDeviceRow, bool) {
	n, err := s.db.GetPairedDevice(r.Context(), strings.TrimSpace(chi.URLParam(r, "nodeId")))
	if err != nil {
		handleDBError(w, err, "device not found")
		return db.PairedDeviceRow{}, false
	}
	if ws := s.callerWorkspaceID(r); ws != "" && n.WorkspaceID != ws {
		writeError(w, http.StatusNotFound, "not_found", "device not found")
		return db.PairedDeviceRow{}, false
	}
	if !canSeeDevice(caller, n) {
		writeError(w, http.StatusNotFound, "not_found", "device not found")
		return db.PairedDeviceRow{}, false
	}
	if !canManageDevice(caller, n) {
		writeError(w, http.StatusForbidden, "forbidden", "only the device owner or an admin can change it")
		return db.PairedDeviceRow{}, false
	}
	return n, true
}

// PATCH /api/devices/{nodeId}  {name?, access?}
func (s *Server) handleUpdateDevice(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var in struct {
		Name   *string `json:"name"`
		Access *string `json:"access"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	n, ok := s.loadManagedDevice(w, r, caller)
	if !ok {
		return
	}
	name, access := "", ""
	if in.Name != nil {
		if name = clip(*in.Name, 255); name == "" {
			writeError(w, http.StatusBadRequest, "validation_error", "name cannot be empty")
			return
		}
	}
	if in.Access != nil {
		a, valid := normalizeAccess(*in.Access)
		if !valid || strings.TrimSpace(*in.Access) == "" {
			writeError(w, http.StatusBadRequest, "validation_error", "access must be personal or shared")
			return
		}
		if n.Kind == "pool" && a != deviceAccessShared {
			writeError(w, http.StatusBadRequest, "validation_error", "pool hosts are always shared")
			return
		}
		if a == deviceAccessShared && !isWorkspaceAdmin(caller) {
			writeError(w, http.StatusForbidden, "forbidden", "only admins can share devices")
			return
		}
		access = a
	}
	updated, err := s.db.UpdatePairedDevice(r.Context(), n.NodeID, name, access)
	if err != nil {
		handleDBError(w, err, "device not found")
		return
	}
	if updated.Kind == "device" {
		// The device's target follows its name; access changes who sees it.
		_ = s.db.RenameDeviceTarget(r.Context(), updated.NodeID, name)
		s.ensureDeviceTarget(r.Context(), updated)
	}
	if updated.Kind == "ssh" {
		if tgt, err := s.db.SSHTargetForNode(r.Context(), updated.NodeID); err == nil {
			if name != "" {
				tgt.Name = name
				if renamed, err := s.db.UpdateTarget(r.Context(), tgt); err == nil {
					tgt = renamed
				}
			}
			s.broadcastSSHHost(tgt, updated)
		}
	}
	writeJSON(w, http.StatusOK, s.pairedDeviceJSON(updated))
}

// DELETE /api/devices/{nodeId}: revoke its node tokens, mark it revoked and disconnect it.
func (s *Server) handleRevokeDevice(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	n, ok := s.loadManagedDevice(w, r, caller)
	if !ok {
		return
	}
	if n.Kind == "ssh" {
		s.deleteSSHHost(w, r, caller, n)
		return
	}
	ctx := r.Context()
	if err := s.auth.RevokeNodeTokens(ctx, n.NodeID); err != nil {
		writeError(w, http.StatusInternalServerError, "revoke_failed", err.Error())
		return
	}
	revoked, err := s.db.RevokePairedDevice(ctx, n.NodeID)
	if err != nil {
		handleDBError(w, err, "device not found")
		return
	}
	if s.nodeHub != nil {
		s.nodeHub.Disconnect(n.NodeID)
	}
	s.telemetry.Audit(telemetry.AuditEntry{
		Time: time.Now().UTC(), WorkspaceID: revoked.WorkspaceID, ActorKind: string(caller.Kind), ActorID: caller.UserID,
		Action: "node.revoke", Resource: "node:" + n.NodeID, Outcome: "allowed",
		Detail: map[string]any{"kind": n.Kind},
	})
	writeJSON(w, http.StatusOK, s.pairedDeviceJSON(revoked))
}
