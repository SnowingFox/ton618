package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// crewDefaults are the runtime and model a bot's new crew thread gets when the request leaves
// them out.
type crewDefaults struct {
	machineID, targetID, runOn string
	harness                    protocol.HarnessID
	modelKey, routeID          string
	// modelHarness is the harness modelKey was picked for: the model is only inherited by a
	// crew thread running that harness.
	modelHarness protocol.HarnessID
	effort       protocol.EffortLevel
}

// crewDefaultsFor resolves a bot's crew defaults: each BotConfig.Crew* value when set, else the
// bot thread's own (an empty crew config means "same as the bot"). The crew model and route go
// together: BotConfig.CrewModelKey with CrewRouteID, else the bot's model with the bot's route.
func crewDefaultsFor(bot protocol.Thread) crewDefaults {
	var cfg protocol.BotConfig
	if bot.BotConfig != nil {
		cfg = *bot.BotConfig
	}
	d := crewDefaults{harness: cfg.CrewHarness, effort: cfg.CrewEffort}
	switch {
	case strings.TrimSpace(cfg.CrewMachineID) != "":
		d.machineID = strings.TrimSpace(cfg.CrewMachineID)
	case strings.TrimSpace(cfg.CrewTargetID) != "":
		d.targetID = strings.TrimSpace(cfg.CrewTargetID)
		if isCloudTargetID(d.targetID) {
			d.runOn = "cloud"
		}
	default:
		d.targetID = strings.TrimSpace(bot.TargetID)
		if isCloudTargetID(d.targetID) || (d.targetID == "" && strings.EqualFold(strings.TrimSpace(bot.RunOn), "cloud")) {
			d.runOn = "cloud"
		}
	}
	if d.harness == "" {
		d.harness = bot.Harness
	}
	if m := strings.TrimSpace(cfg.CrewModelKey); m != "" {
		d.modelKey, d.routeID, d.modelHarness = m, strings.TrimSpace(cfg.CrewRouteID), d.harness
	} else {
		d.modelKey, d.routeID, d.modelHarness = strings.TrimSpace(bot.ModelKey), strings.TrimSpace(bot.RouteID), bot.Harness
	}
	if d.effort == "" {
		d.effort = bot.Effort
	}
	return d
}

// crewLimitMessage is the error of a refused crew thread (code crewLimitCode, HTTP 429): the
// bot's running crew count and its BotConfig.MaxConcurrentCrew.
const (
	crewLimitCode    = "crew_limit"
	crewLimitMessage = "bot already has %d running crew (maxConcurrentCrew=%d); wait for one to finish or raise the limit"
)

// crewCreateLocks serializes crew creation per bot so concurrent requests cannot both pass the
// MaxConcurrentCrew check.
var crewCreateLocks sync.Map // bot id -> *sync.Mutex

// crewLimitAllows enforces BotConfig.MaxConcurrentCrew (> 0) on a new crew thread of bot when
// an agent asks for it: a turn token, or the `ton` CLI acting as the bot or one of its crew
// (ActingThreadHeader). The owner's own requests are never limited. Running and awaiting_*
// crew count; idle, error and archived ones do not. On refusal it writes 429 and returns false;
// otherwise the returned unlock must be called once the thread (and its first turn) is started.
func (s *Server) crewLimitAllows(w http.ResponseWriter, r *http.Request, bot protocol.Thread) (func(), bool) {
	return s.crewLimitAllowsExcluding(w, r, bot, "")
}

// botMaxConcurrentCrew is the live-crew cap of bot: botConfig.maxConcurrentCrew, else
// turn.DefaultMaxConcurrentCrew (the cap its preamble tells it about).
func botMaxConcurrentCrew(bot protocol.Thread) int {
	if bot.BotConfig != nil {
		return turn.EffectiveMaxConcurrentCrew(bot.BotConfig.MaxConcurrentCrew)
	}
	return turn.DefaultMaxConcurrentCrew
}

// crewLimitAllowsExcluding is crewLimitAllows for starting a turn on an existing crew thread
// (exclude): that thread is not counted, so a running crew can be steered.
func (s *Server) crewLimitAllowsExcluding(w http.ResponseWriter, r *http.Request, bot protocol.Thread, exclude string) (func(), bool) {
	noop := func() {}
	if s.db == nil || !s.isAgentRequestFor(r, bot) {
		return noop, true
	}
	v, _ := crewCreateLocks.LoadOrStore(bot.ID, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	n, err := s.db.CountActiveCrew(r.Context(), bot.WorkspaceID, bot.ID, exclude)
	if err != nil {
		mu.Unlock()
		handleDBError(w, err, "count crew failed")
		return noop, false
	}
	if limit := botMaxConcurrentCrew(bot); n >= limit {
		mu.Unlock()
		writeError(w, http.StatusTooManyRequests, crewLimitCode, fmt.Sprintf(crewLimitMessage, n, limit))
		return noop, false
	}
	return mu.Unlock, true
}

// isAgentRequestFor reports whether r comes from an agent of bot rather than its owner: any turn token, or a caller with a
// person's sign-in or the local secret whose ActingThreadHeader names the bot or one of its crew.
func (s *Server) isAgentRequestFor(r *http.Request, bot protocol.Thread) bool {
	p := auth.FromContext(r.Context())
	switch p.Kind {
	case auth.PrincipalTurn:
		return true
	case auth.PrincipalLocalOwner, auth.PrincipalUser:
		acting := strings.TrimSpace(r.Header.Get(ActingThreadHeader))
		if acting == "" {
			return false
		}
		if acting == bot.ID {
			return true
		}
		th, err := s.db.GetThread(r.Context(), acting)
		return err == nil && (th.CaptainID == bot.ID || th.IntegrationBotID == bot.ID)
	default:
		return false
	}
}

// turnAllowedTarget reports whether a turn token's thread may spawn a crew thread on targetID:
// always on its own target, and for a Bot (captain) also on its owner-configured BotConfig
// crew target or crew machine (verified within the same workspace).
func (s *Server) turnAllowedTarget(ctx context.Context, own protocol.Thread, targetID string) bool {
	if targetID == own.TargetID {
		return true
	}
	if own.IntegrationBotID != "" && !own.IsCaptain && s.db != nil {
		// An integration thread places crew where its captain may.
		if bot, err := s.db.GetThread(ctx, own.IntegrationBotID); err == nil && bot.IsCaptain && bot.WorkspaceID == own.WorkspaceID {
			return s.turnAllowedTarget(ctx, bot, targetID)
		}
		return false
	}
	if !own.IsCaptain || own.BotConfig == nil || s.db == nil {
		return false
	}
	if crewTgt := strings.TrimSpace(own.BotConfig.CrewTargetID); crewTgt != "" && targetID == crewTgt {
		if tgt, err := s.db.GetTarget(ctx, crewTgt); err == nil && (tgt.WorkspaceID == "" || tgt.WorkspaceID == own.WorkspaceID) {
			return true
		}
	}
	if crewMach := strings.TrimSpace(own.BotConfig.CrewMachineID); crewMach != "" {
		if m, err := s.db.GetMachine(ctx, crewMach); err == nil &&
			m.TargetID == targetID &&
			(m.WorkspaceID == "" || m.WorkspaceID == own.WorkspaceID) &&
			m.State != machines.StateDeleted && m.State != machines.StateDeleting {
			return true
		}
	}
	return false
}

// turnThreadCreate applies the turn-token rules of POST /api/threads (other callers pass):
// an agent may only start subtask threads on the target it already runs on (or, for a Bot, its
// owner-configured crew target/machine within the same workspace), in its own permission mode (no
// escalation to bypassPermissions), never as a captain, and in its own crew (captainId defaults
// to its thread, so it can drive them) or its captain's. Writes 403 and returns false on refusal;
// on success it rewrites permissionMode and captainID.
func (s *Server) turnThreadCreate(w http.ResponseWriter, r *http.Request, targetID string, permissionMode, captainID *string, isCaptain *bool) bool {
	p := auth.FromContext(r.Context())
	if p.Kind != auth.PrincipalTurn {
		return true
	}
	own, ok := s.turnOwnThread(w, r, p)
	if !ok {
		return false
	}
	switch {
	case !s.turnAllowedTarget(r.Context(), own, targetID):
		s.auditDenied(r, p, "turn token thread on another target")
		writeError(w, http.StatusForbidden, "forbidden", "turn tokens can only create threads on their own target")
		return false
	case strings.TrimSpace(*permissionMode) != "" && harness.NormalizePermissionMode(*permissionMode) != harness.NormalizePermissionMode(own.PermissionMode):
		s.auditDenied(r, p, "turn token permission mode escalation")
		writeError(w, http.StatusForbidden, "forbidden", "turn tokens can only create threads in their own permission mode ("+harness.NormalizePermissionMode(own.PermissionMode)+")")
		return false
	case *isCaptain:
		s.auditDenied(r, p, "turn token captain thread")
		writeError(w, http.StatusForbidden, "forbidden", "turn tokens cannot create captains")
		return false
	}
	switch c := strings.TrimSpace(*captainID); {
	case own.IntegrationBotID != "" && (c == "" || c == own.IntegrationBotID):
		// An integration thread starts its captain's crew (handleCreateThread records the origin).
		*captainID = own.IntegrationBotID
	case c == "":
		*captainID = own.ID // recorded as its crew, so the agent may drive it
	case c == own.ID || (own.CaptainID != "" && c == own.CaptainID):
		// Its own crew, or (`ton threads create --crew` from a crew thread) its captain's.
	default:
		s.auditDenied(r, p, "turn token crew for another captain")
		writeError(w, http.StatusForbidden, "forbidden", "turn tokens can only create threads in their own crew")
		return false
	}
	*permissionMode = harness.NormalizePermissionMode(own.PermissionMode)
	return true
}

// turnKeepsPermissionMode refuses a turn token's send that would change the thread's permission
// mode (writes 403 and returns false). Other callers pass.
func (s *Server) turnKeepsPermissionMode(w http.ResponseWriter, r *http.Request, threadID, mode string) bool {
	p := auth.FromContext(r.Context())
	if p.Kind != auth.PrincipalTurn || strings.TrimSpace(mode) == "" {
		return true
	}
	th, err := s.db.GetThread(r.Context(), threadID)
	if err != nil {
		handleDBError(w, err, "thread not found")
		return false
	}
	if harness.NormalizePermissionMode(mode) != harness.NormalizePermissionMode(th.PermissionMode) {
		s.auditDenied(r, p, "turn token permission mode change")
		writeError(w, http.StatusForbidden, "forbidden", "turn tokens cannot change a thread's permission mode")
		return false
	}
	return true
}

// turnOwnThread loads the thread of turn token p (writes 403 when it is gone or in another
// workspace).
func (s *Server) turnOwnThread(w http.ResponseWriter, r *http.Request, p auth.Principal) (protocol.Thread, bool) {
	if s.db != nil && p.ThreadID != "" {
		th, err := s.db.GetThread(r.Context(), p.ThreadID)
		if err == nil && (p.WorkspaceID == "" || th.WorkspaceID == p.WorkspaceID) {
			return th, true
		}
	}
	s.auditDenied(r, p, "turn token thread not found")
	writeError(w, http.StatusForbidden, "forbidden", "this turn token's thread no longer exists")
	return protocol.Thread{}, false
}
