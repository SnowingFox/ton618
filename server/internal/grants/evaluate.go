package grants

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Grant is one permission grant (JSON: @galaxia/core/protocol PermissionGrant). AccountID ""
// means any connected account of the connector.
type Grant struct {
	ID            string      `json:"id"`
	WorkspaceID   string      `json:"workspaceId"`
	Connector     ConnectorID `json:"connector"`
	AccountID     string      `json:"accountId,omitempty"`
	PrincipalType string      `json:"principalType"`
	PrincipalID   string      `json:"principalId"`
	Resource      string      `json:"resource"`
	Actions       []Action    `json:"actions"`
	ExpiresAt     *time.Time  `json:"expiresAt,omitempty"`
	CreatedBy     string      `json:"createdBy,omitempty"`
	CreatedAt     time.Time   `json:"createdAt"`
}

// Expired reports whether the grant has expired at now.
func (g Grant) Expired(now time.Time) bool {
	return g.ExpiresAt != nil && !now.Before(*g.ExpiresAt)
}

// Principal types, most specific first.
const (
	PrincipalThread    = "thread"
	PrincipalMachine   = "machine"
	PrincipalAPIKey    = "api_key"
	PrincipalProject   = "project"
	PrincipalUser      = "user"
	PrincipalWorkspace = "workspace"
)

// principalRank orders principal types from most to least specific.
var principalRank = map[string]int{
	PrincipalThread:    0,
	PrincipalMachine:   1,
	PrincipalAPIKey:    2,
	PrincipalProject:   3,
	PrincipalUser:      4,
	PrincipalWorkspace: 5,
}

// ValidPrincipalType reports whether t is a known principal type.
func ValidPrincipalType(t string) bool {
	_, ok := principalRank[t]
	return ok
}

// SortPrincipals orders refs most specific first (stable within a type) and drops duplicates
// and unknown types.
func SortPrincipals(refs []PrincipalRef) []PrincipalRef {
	seen := make(map[PrincipalRef]bool, len(refs))
	out := make([]PrincipalRef, 0, len(refs))
	for _, r := range refs {
		r.Type, r.ID = strings.TrimSpace(r.Type), strings.TrimSpace(r.ID)
		if !ValidPrincipalType(r.Type) || r.ID == "" || seen[r] {
			continue
		}
		seen[r] = true
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool { return principalRank[out[i].Type] < principalRank[out[j].Type] })
	return out
}

// actionRank: admin implies write, write implies read.
var actionRank = map[Action]int{ActionRead: 1, ActionWrite: 2, ActionAdmin: 3}

// ValidAction reports whether a is a known action.
func ValidAction(a Action) bool { return actionRank[a] > 0 }

// Allows reports whether a grant's actions cover want (admin ⊇ write ⊇ read).
func Allows(actions []Action, want Action) bool {
	need := actionRank[want]
	if need == 0 {
		return false
	}
	for _, a := range actions {
		if actionRank[a] >= need {
			return true
		}
	}
	return false
}

// MatchResource reports whether resource matches pattern. `*` matches any run of characters
// (including `/`), so `*`, `repo:*` and `repo:owner/*` work as expected. Matching is
// case-insensitive (GitHub owners and repositories are).
func MatchResource(pattern, resource string) bool {
	return globMatch(strings.ToLower(strings.TrimSpace(pattern)), strings.ToLower(strings.TrimSpace(resource)))
}

func globMatch(p, s string) bool {
	// Iterative wildcard match with backtracking to the last star.
	pi, si, star, mark := 0, 0, -1, 0
	for si < len(s) {
		switch {
		case pi < len(p) && p[pi] == '*':
			star, mark = pi, si
			pi++
		case pi < len(p) && p[pi] == s[si]:
			pi++
			si++
		case star >= 0:
			pi = star + 1
			mark++
			si = mark
		default:
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}

// resourceSpecificity ranks patterns: exact > glob (longer literal prefix first) > `*`.
func resourceSpecificity(pattern string) int {
	switch {
	case pattern == "*":
		return 0
	case strings.Contains(pattern, "*"):
		return 1 + len(strings.SplitN(pattern, "*", 2)[0])
	default:
		return 1 << 20
	}
}

// ImplicitGrant is what a connector allows the whole workspace while it has no explicit
// grants (GitHub: read and write on every repo its connected accounts can reach, like
// installing an app).
type ImplicitGrant struct {
	Resource string
	Actions  []Action
}

// Decision is the outcome of evaluating a request against grants.
type Decision struct {
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason"`
	// GrantID is the grant that allowed it ("" for the implicit default).
	GrantID  string `json:"grantId,omitempty"`
	Implicit bool   `json:"implicit,omitempty"`
	// AccountID is the account the deciding grant is bound to ("" = any connected account);
	// the store fills in the account actually used.
	AccountID string `json:"accountId,omitempty"`
	// AccountBound: the deciding grant names its account, so the connector must mint from
	// exactly that account (no source fallback).
	AccountBound bool `json:"accountBound,omitempty"`
	// Principal is the principal whose grants decided.
	Principal *PrincipalRef `json:"principal,omitempty"`
}

// Evaluate decides req against grants (all of the request's workspace and connector,
// expired ones included). Principals must be sorted most specific first (SortPrincipals).
//
//   - No grants at all for the connector: the implicit default applies to the workspace
//     principal (when the connector has one); otherwise deny.
//   - Otherwise the most specific principal that has at least one live grant decides: allowed
//     if one of its grants matches the resource and covers the action, denied if not. A
//     specific principal's grants therefore narrow what broader principals allow.
//   - No principal has a live grant: deny. Expired grants still count as "grants exist", so
//     a lapsed grant never reopens the implicit default.
//
// A grant applies to a principal when its type matches and its id is the principal's id or
// `*`.
func Evaluate(req Request, grants []Grant, implicit *ImplicitGrant, now time.Time) Decision {
	resource, action := req.Resource, req.Action
	if !ValidAction(action) {
		return Decision{Reason: fmt.Sprintf("unknown action %q", action)}
	}
	relevant := make([]Grant, 0, len(grants))
	for _, g := range grants {
		if g.Connector == req.Connector && (g.WorkspaceID == "" || g.WorkspaceID == req.WorkspaceID) {
			relevant = append(relevant, g)
		}
	}

	if len(relevant) == 0 {
		if implicit == nil {
			return Decision{Reason: fmt.Sprintf("no grants allow %s to be used; add a grant", req.Connector)}
		}
		for _, p := range req.Principals {
			if p.Type != PrincipalWorkspace {
				continue
			}
			ws := p
			if !MatchResource(implicit.Resource, resource) {
				return Decision{Principal: &ws, Reason: fmt.Sprintf("%s is outside the default %s access (%s)", resource, req.Connector, implicit.Resource)}
			}
			if !Allows(implicit.Actions, action) {
				return Decision{Principal: &ws, Reason: fmt.Sprintf("the default %s access doesn't include %s; add a grant", req.Connector, action)}
			}
			return Decision{Allowed: true, Implicit: true, Principal: &ws,
				Reason: fmt.Sprintf("workspace default: connected %s accounts may %s %s", req.Connector, actionList(implicit.Actions), implicit.Resource)}
		}
		return Decision{Reason: "the request names no workspace"}
	}

	for _, p := range req.Principals {
		var live []Grant
		for _, g := range relevant {
			if g.PrincipalType == p.Type && (g.PrincipalID == "*" || g.PrincipalID == p.ID) && !g.Expired(now) {
				live = append(live, g)
			}
		}
		if len(live) == 0 {
			continue
		}
		sort.SliceStable(live, func(i, j int) bool {
			ei, ej := live[i].PrincipalID != "*", live[j].PrincipalID != "*"
			if ei != ej {
				return ei
			}
			return resourceSpecificity(live[i].Resource) > resourceSpecificity(live[j].Resource)
		})
		who := p
		for _, g := range live {
			if MatchResource(g.Resource, resource) && Allows(g.Actions, action) {
				return Decision{Allowed: true, GrantID: g.ID, AccountID: g.AccountID, Principal: &who,
					Reason: fmt.Sprintf("grant %s: %s %s may %s %s", shortID(g.ID), p.Type, principalLabel(g.PrincipalID), actionList(g.Actions), g.Resource)}
			}
		}
		return Decision{Principal: &who,
			Reason: fmt.Sprintf("%s %s has %s grants, but none allows %s on %s", p.Type, p.ID, req.Connector, action, resource)}
	}
	return Decision{Reason: fmt.Sprintf("no %s grant applies to this request (explicit grants replace the workspace default)", req.Connector)}
}

func actionList(actions []Action) string {
	parts := make([]string, 0, len(actions))
	for _, a := range actions {
		parts = append(parts, string(a))
	}
	return strings.Join(parts, "+")
}

func principalLabel(id string) string {
	if id == "*" {
		return "(any)"
	}
	return id
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}
