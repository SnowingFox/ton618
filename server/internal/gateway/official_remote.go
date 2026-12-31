package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/gatewayapi"
	"github.com/SnowingFox/ton618/server/internal/provider"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// Remote Official (TON-66): with TON618_OFFICIAL_GATEWAY_URL set, ton618-server authenticates
// the caller and stream-proxies Official calls to ton618-gateway, which serves them from
// operator-owned supply in magpie. The server signs who the call is for (workspace, user,
// tier) and stays the only writer of the credit ledger: the gateway reserves, extends and
// settles through /internal/gateway/*.
//
// Official never uses a user's credentials. This path forwards only the request body and the
// signed principal: the caller's own subscriptions and BYOK keys are separate routes
// (/gateway/r/{routeId}) and are never consulted, merged or used as a fallback here.

// RemoteOfficial configures the remote Official gateway.
type RemoteOfficial struct {
	URL          string // http://127.0.0.1:8100
	Token        string // service token, both directions
	PrincipalKey []byte
	// Tier picks the caller's supply tier (owner / team / shared). Nil: everyone is shared.
	Tier func(ctx context.Context, workspaceID, userID string) gatewayapi.Tier
	// Ledger reserves and settles credits (billing.Ledger).
	Ledger RemoteLedger
}

// RemoteLedger is the part of billing.Ledger the remote gateway needs.
type RemoteLedger interface {
	ReserveModel(ctx context.Context, workspaceID, userID, turnID, reqID string, wantMicros, minMicros int64) (billing.ModelHold, billing.Admission)
	ExtendModelReservation(ctx context.Context, workspaceID, reqID string, totalMicros int64) (int64, error)
	SettleModel(ctx context.Context, reqID string, u billing.ModelUsage) (int64, error)
	ReleaseModel(ctx context.Context, workspaceID, reqID string) error
	WriteOffModel(ctx context.Context, reqID string, u billing.ModelUsage) error
	RecordModelEstimate(ctx context.Context, u billing.ModelUsage) error
}

// Configured reports whether Official goes to ton618-gateway.
func (r *RemoteOfficial) Configured() bool {
	return r != nil && strings.TrimSpace(r.URL) != "" && len(r.Token) >= 32 && len(r.PrincipalKey) >= 32 // same minimums as ton618-gateway
}

type remoteState struct {
	mu     sync.Mutex
	at     time.Time
	status gatewayapi.Status
	err    error
}

// SetRemoteOfficial switches Official to ton618-gateway.
func (g *ModelGateway) SetRemoteOfficial(r *RemoteOfficial) {
	g.remote = r
	g.remoteState = &remoteState{}
}

// RemoteOfficialConfigured reports whether Official is served by ton618-gateway.
func (g *ModelGateway) RemoteOfficialConfigured() bool { return g.remote.Configured() }

// remoteStatus reads the gateway's per-tier supply (cached 10 s, refreshed in the background
// once stale so callers never block on it after the first read).
func (g *ModelGateway) remoteStatus(ctx context.Context) (gatewayapi.Status, error) {
	st := g.remoteState
	st.mu.Lock()
	fresh := !st.at.IsZero() && g.now().Sub(st.at) < 10*time.Second
	first := st.at.IsZero()
	cur, curErr := st.status, st.err
	st.mu.Unlock()
	if fresh {
		return cur, curErr
	}
	refresh := func(ctx context.Context) {
		s, err := g.fetchRemoteStatus(ctx)
		st.mu.Lock()
		st.status, st.err, st.at = s, err, g.now()
		st.mu.Unlock()
	}
	if first {
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		refresh(c)
		st.mu.Lock()
		defer st.mu.Unlock()
		return st.status, st.err
	}
	go func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		refresh(c)
	}()
	return cur, curErr
}

func (g *ModelGateway) fetchRemoteStatus(ctx context.Context) (gatewayapi.Status, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(g.remote.URL, "/")+"/internal/status", nil)
	if err != nil {
		return gatewayapi.Status{}, err
	}
	req.Header.Set("Authorization", "Bearer "+g.remote.Token)
	resp, err := g.client.Do(req)
	if err != nil {
		return gatewayapi.Status{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return gatewayapi.Status{}, fmt.Errorf("ton618-gateway status: %d", resp.StatusCode)
	}
	var s gatewayapi.Status
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&s); err != nil {
		return gatewayapi.Status{}, err
	}
	return s, nil
}

// MayServeUnbilled reports whether a call of this person can cost nothing: accounts of the operator serve the operator and their
// workspace. Which supply serves a call is known only when it is made, so nobody else decides about its credits before.
func (g *ModelGateway) MayServeUnbilled(ctx context.Context, workspaceID, userID string) bool {
	return g != nil && g.remote.Configured() && g.tierFor(ctx, workspaceID, userID) != gatewayapi.TierShared
}

// tierFor is the caller's supply tier.
func (g *ModelGateway) tierFor(ctx context.Context, workspaceID, userID string) gatewayapi.Tier {
	if g.remote == nil || g.remote.Tier == nil {
		return gatewayapi.TierShared
	}
	t := g.remote.Tier(ctx, workspaceID, userID)
	if !t.Valid() {
		return gatewayapi.TierShared
	}
	return t
}

// RemoteModelsFor lists the Official catalog ids the caller has supply for (nil, false when
// the gateway can't say).
func (g *ModelGateway) RemoteModelsFor(ctx context.Context, workspaceID, userID string) (map[string]bool, bool) {
	if !g.remote.Configured() {
		return nil, false
	}
	st, err := g.remoteStatus(ctx)
	if err != nil || !st.OK {
		return nil, false
	}
	out := map[string]bool{}
	for _, id := range st.Models[g.tierFor(ctx, workspaceID, userID)] {
		out[id] = true
	}
	return out, true
}

// remoteOfficialStatus answers OfficialStatus for the remote gateway.
func (g *ModelGateway) remoteOfficialStatus(maker string) (bool, string) {
	st, err := g.remoteStatus(context.Background())
	if err != nil || !st.OK {
		return false, OfficialReasonUnreachable
	}
	if maker == "" {
		return len(st.Models[gatewayapi.TierShared])+len(st.Models[gatewayapi.TierTeam])+len(st.Models[gatewayapi.TierOwner]) > 0, ""
	}
	mk, ok := st.Makers[maker]
	if !ok || !(mk.Shared || mk.Team || mk.Owner) {
		return false, OfficialReasonNoSupply
	}
	return true, ""
}

// OfficialReasonNoSupply: the gateway runs but has no operator supply for the maker.
const OfficialReasonNoSupply = "No Official supply for this model"

// serveRemoteOfficial forwards an authenticated Official call to ton618-gateway.
func (g *ModelGateway) serveRemoteOfficial(w http.ResponseWriter, r *http.Request, p auth.Principal, reqID string, start time.Time, endpoint string) {
	if endpoint == "/models" {
		g.serveRemoteModels(w, r, p)
		return
	}
	if endpoint == "/messages/count_tokens" {
		writeGatewayError(w, http.StatusNotFound, "not_found", "count_tokens is not available on Official")
		return
	}
	body, info, ok := readModelRequest(w, r)
	if !ok {
		return
	}
	if _, found := provider.LookupOfficialModel(info.Model); !found {
		writeGatewayError(w, http.StatusNotFound, gatewayapi.CodeModelNotAvailable, fmt.Sprintf("%s is not available on Official", info.Model))
		return
	}
	prin := gatewayapi.Principal{
		WorkspaceID: p.WorkspaceID, UserID: p.UserID, APIKeyID: p.APIKeyID, ThreadID: p.ThreadID, TurnID: p.TurnID,
		Tier: g.tierFor(r.Context(), p.WorkspaceID, p.UserID), RequestID: reqID,
		Expires: g.now().Add(gatewayapi.PrincipalTTL).Unix(), RateLimitRPM: p.RateLimitRPM,
	}
	signed, err := gatewayapi.SignPrincipal(prin, g.remote.PrincipalKey)
	if err != nil {
		writeGatewayError(w, http.StatusInternalServerError, "internal_error", "could not sign the request")
		return
	}
	upReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, strings.TrimRight(g.remote.URL, "/")+"/v1"+endpoint, strings.NewReader(string(body)))
	if err != nil {
		writeGatewayError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	// Only the body's own headers go on: never the caller's credentials or cookies.
	upReq.Header.Set("Content-Type", "application/json")
	if v := r.Header.Get("Anthropic-Version"); v != "" {
		upReq.Header.Set("Anthropic-Version", v)
	}
	if v := r.Header.Get("Anthropic-Beta"); v != "" {
		upReq.Header.Set("Anthropic-Beta", v)
	}
	upReq.Header.Set("Authorization", "Bearer "+g.remote.Token)
	upReq.Header.Set(gatewayapi.PrincipalHeader, signed)
	resp, err := g.client.Do(upReq)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		g.officialFailed(p, gatewayapi.CodeOfficialUnavailable, "Official models are temporarily unavailable")
		writeGatewayError(w, http.StatusServiceUnavailable, gatewayapi.CodeOfficialUnavailable, "Official models are temporarily unavailable")
		g.recordRemote(p, reqID, start, endpoint, info, http.StatusServiceUnavailable, "ton618-gateway unreachable")
		return
	}
	defer resp.Body.Close()
	code := resp.Header.Get(gatewayapi.ErrorCodeHeader)
	switch code {
	case gatewayapi.CodeOutOfCredits, gatewayapi.CodeMemberCap, gatewayapi.CodeOrganizationCap, gatewayapi.CodeFreeModelsUsedUp, gatewayapi.CodeFreeModelsTooLittle:
		refusal, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body = io.NopCloser(bytes.NewReader(refusal))
		if code == gatewayapi.CodeOutOfCredits {
			g.officialFailed(p, "model_out_of_credits", refusalText(refusal))
		} else {
			g.officialFailed(p, code, refusalText(refusal))
		}
	case gatewayapi.CodeOfficialUnavailable, gatewayapi.CodeSupplyExhausted:
		g.officialFailed(p, "official_unavailable", "Official models are temporarily unavailable. Pick another model.")
	}
	h := w.Header()
	for k, vs := range resp.Header {
		if skipResponseHeader(k) || strings.EqualFold(k, "Content-Length") {
			continue
		}
		h[k] = vs
	}
	h.Set(RequestIDHeader, reqID)
	w = g.tellTurn(w, p, endpoint)
	w.WriteHeader(resp.StatusCode)
	rc := http.NewResponseController(w)
	_ = rc.Flush()
	buf := make([]byte, 32<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				break
			}
			_ = rc.Flush()
		}
		if rerr != nil {
			break
		}
	}
	g.recordRemote(p, reqID, start, endpoint, info, resp.StatusCode, code)
}

// refusalText is the message in a refusal of ton618-gateway.
func refusalText(body []byte) string {
	var env struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &env) != nil || strings.TrimSpace(env.Error.Message) == "" {
		return "Out of credits"
	}
	return env.Error.Message
}

// officialFailed tells a running turn why its Official call failed, so the thread shows the
// Official copy (never "connect your own key") instead of a raw harness error.
func (g *ModelGateway) officialFailed(p auth.Principal, code, msg string) {
	if p.Kind == auth.PrincipalTurn && p.ThreadID != "" && g.onTurnAdmissionDenied != nil {
		g.onTurnAdmissionDenied(p.ThreadID, p.TurnID, code, msg)
	}
}

func (g *ModelGateway) recordRemote(p auth.Principal, reqID string, start time.Time, endpoint string, info modelRequestInfo, status int, errMsg string) {
	g.sink.Gateway(telemetry.GatewayRequest{
		ID: reqID, Time: start, WorkspaceID: p.WorkspaceID, PrincipalKind: string(p.Kind), APIKeyID: p.APIKeyID,
		ThreadID: p.ThreadID, TurnID: p.TurnID, Route: "official", Endpoint: "/v1" + endpoint, Model: info.Model,
		Status: status, Stream: info.Stream, LatencyMS: g.now().Sub(start).Milliseconds(), Error: errMsg,
	})
}

// serveRemoteModels lists the Official catalog models the caller has supply for.
func (g *ModelGateway) serveRemoteModels(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	allowed, ok := g.RemoteModelsFor(r.Context(), p.WorkspaceID, p.UserID)
	if !ok {
		writeGatewayError(w, http.StatusServiceUnavailable, gatewayapi.CodeOfficialUnavailable, "Official models are temporarily unavailable")
		return
	}
	type item struct {
		ID            string `json:"id"`
		Object        string `json:"object"`
		OwnedBy       string `json:"owned_by"`
		DisplayName   string `json:"display_name"`
		ContextLength int    `json:"context_length"`
	}
	data := []item{}
	for _, m := range provider.OfficialCatalog() {
		if allowed[m.ID] {
			data = append(data, item{ID: m.ID, Object: "model", OwnedBy: m.Maker, DisplayName: m.Name, ContextLength: m.ContextWindow})
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data})
}

// --- /internal/gateway/* (called by ton618-gateway over loopback with the service token) ---

// MountInternal registers the gateway's ledger endpoints.
func (g *ModelGateway) MountInternal(mux interface {
	Handle(pattern string, h http.Handler)
}) {
	mux.Handle("/internal/gateway/reserve", g.internalOnly(g.serveReserve))
	mux.Handle("/internal/gateway/extend", g.internalOnly(g.serveExtend))
	mux.Handle("/internal/gateway/usage", g.internalOnly(g.serveUsage))
}

func (g *ModelGateway) internalOnly(next func(http.ResponseWriter, *http.Request)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !g.remote.Configured() || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		// Loopback peers only (the tunnel's own requests are loopback too, so the token is
		// what really gates it).
		if !auth.IsLoopback(r) {
			http.NotFound(w, r)
			return
		}
		tok := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		if !constantTimeEq(tok, g.remote.Token) {
			writeGatewayError(w, http.StatusUnauthorized, "unauthorized", "invalid service token")
			return
		}
		next(w, r)
	})
}

func (g *ModelGateway) serveReserve(w http.ResponseWriter, r *http.Request) {
	var in gatewayapi.ReserveRequest
	if json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&in) != nil {
		writeGatewayError(w, http.StatusBadRequest, "invalid_json", "bad request")
		return
	}
	hold, adm := g.remote.Ledger.ReserveModel(r.Context(), in.WorkspaceID, in.UserID, in.TurnID, in.RequestID, in.Micros, in.MinMicros)
	writeRelayJSON(w, http.StatusOK, gatewayapi.ReserveResponse{Allowed: adm.Allowed, Micros: hold.Micros, Code: adm.Code,
		Message: adm.Message, MaxOutputTokens: hold.MaxOutputTokens})
}

func (g *ModelGateway) serveExtend(w http.ResponseWriter, r *http.Request) {
	var in gatewayapi.ExtendRequest
	if json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&in) != nil {
		writeGatewayError(w, http.StatusBadRequest, "invalid_json", "bad request")
		return
	}
	got, err := g.remote.Ledger.ExtendModelReservation(r.Context(), in.WorkspaceID, in.RequestID, in.Micros)
	if err != nil && !errors.Is(err, billing.ErrHoldNotFound) {
		writeGatewayError(w, http.StatusServiceUnavailable, "billing_unavailable", err.Error())
		return
	}
	writeRelayJSON(w, http.StatusOK, gatewayapi.ExtendResponse{Micros: got})
}

func (g *ModelGateway) serveUsage(w http.ResponseWriter, r *http.Request) {
	var in gatewayapi.UsageReport
	if json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&in) != nil || in.WorkspaceID == "" || in.RequestID == "" {
		writeGatewayError(w, http.StatusBadRequest, "invalid_json", "bad request")
		return
	}
	u := billing.ModelUsage{
		WorkspaceID: in.WorkspaceID, UserID: in.UserID, APIKeyID: in.APIKeyID, ThreadID: in.ThreadID, TurnID: in.TurnID,
		ModelKey: provider.OfficialModelKey(in.ModelKey), Provider: "official", InputTokens: in.InputTokens, OutputTokens: in.OutputTokens,
		CacheReadTokens: in.CacheReadTokens, CacheWriteTokens: in.CacheWriteTokens, CostMicros: in.ListCostMicros,
		IdempotencyKey: "gw:" + in.RequestID,
	}
	var charged int64
	var err error
	switch in.Kind {
	case gatewayapi.UsageBilled:
		if in.UpstreamMicros != nil {
			u.CostMicros = *in.UpstreamMicros // people pay what the call cost us
		}
		charged, err = g.remote.Ledger.SettleModel(r.Context(), in.RequestID, u)
	case gatewayapi.UsageEstimate:
		if in.Tier == gatewayapi.TierShared {
			// A shared caller can never be served by a subscription; refuse to record it as one.
			err = errors.New("estimate reported for a shared-tier call")
			break
		}
		_ = g.remote.Ledger.ReleaseModel(r.Context(), in.WorkspaceID, in.RequestID)
		err = g.remote.Ledger.RecordModelEstimate(r.Context(), u)
	case gatewayapi.UsageUnknown:
		err = g.remote.Ledger.WriteOffModel(r.Context(), in.RequestID, u)
	case gatewayapi.UsageRelease:
		err = g.remote.Ledger.ReleaseModel(r.Context(), in.WorkspaceID, in.RequestID)
	default:
		err = fmt.Errorf("unknown usage kind %q", in.Kind)
	}
	if err != nil {
		writeGatewayError(w, http.StatusBadRequest, "usage_rejected", err.Error())
		return
	}
	g.sink.Gateway(telemetry.GatewayRequest{
		ID: in.RequestID + ":settle", Time: in.Started, WorkspaceID: in.WorkspaceID, PrincipalKind: "gateway", APIKeyID: in.APIKeyID,
		ThreadID: in.ThreadID, TurnID: in.TurnID, Route: "official:" + string(in.Tier), Endpoint: in.Endpoint, Model: in.ModelKey,
		Status: in.Status, Stream: in.Stream, LatencyMS: in.LatencyMS, TTFBMS: in.TTFBMS, InputTokens: in.InputTokens,
		OutputTokens: in.OutputTokens, CacheReadTokens: in.CacheReadTokens, CacheWriteTokens: in.CacheWriteTokens,
		CostMicros: charged, Error: strings.TrimSpace(in.ErrorCode + " " + in.ServedBy),
	})
	g.sink.Audit(telemetry.AuditEntry{
		Time: g.now(), WorkspaceID: in.WorkspaceID, ActorKind: "user", ActorID: in.UserID, Action: "official.call",
		Resource: "model:" + in.ModelKey, Outcome: in.Kind,
		Detail: map[string]any{"requestId": in.RequestID, "tier": in.Tier, "servedBy": in.ServedBy, "status": in.Status,
			"listCostMicros": in.ListCostMicros, "upstreamMicros": in.UpstreamMicros, "chargedMicros": charged},
	})
	writeRelayJSON(w, http.StatusOK, gatewayapi.UsageResponse{ChargedMicros: charged})
}

func constantTimeEq(a, b string) bool {
	if len(a) != len(b) || a == "" {
		return false
	}
	var v byte
	for i := 0; i < len(a); i++ {
		v |= a[i] ^ b[i]
	}
	return v == 0
}
