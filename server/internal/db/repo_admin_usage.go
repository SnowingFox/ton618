package db

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// AdminUsagePriceFunc estimates USD cost for a model's token counts when turn_usage.cost_usd is 0.
type AdminUsagePriceFunc func(modelKey string, input, output, cacheRead, cacheWrite int64) (usd float64, ok bool)

// AdminUsageQuery scopes GET /api/admin/usage-overview. Empty WorkspaceID means platform-wide ("all").
type AdminUsageQuery struct {
	WorkspaceID  string
	ViewerUserID string
	RangeLabel   string
	From         *time.Time
	To           time.Time
	Location     *time.Location
	Price        AdminUsagePriceFunc
	ModelName    func(modelKey string) string
}

type adminPersonAcc struct {
	userID           string
	name             string
	avatarURL        string
	workspaceName    string
	workspaceTurns   int64
	turns            int64
	failedTurns      int64
	tokens           int64
	modelSpendUSD    float64
	cloudSeconds     int64
	cloudCostMicros  int64
	runningSandboxes int
	pausedSandboxes  int
	lastActive       time.Time
}

func (p *adminPersonAcc) touch(at time.Time) {
	if at.After(p.lastActive) {
		p.lastActive = at
	}
}

// WorkspaceKindAndMemberCount returns a workspace's kind ("personal" | "team") and its member count.
func (d *DB) WorkspaceKindAndMemberCount(ctx context.Context, workspaceID string) (kind string, members int, err error) {
	if workspaceID == "" {
		return "", 0, nil
	}
	err = d.pool.QueryRow(ctx, `
		SELECT COALESCE(w.kind, 'personal'),
			(SELECT COUNT(*)::int FROM workspace_members wm WHERE wm.workspace_id = w.id)
		FROM workspaces w
		WHERE w.id = $1
	`, workspaceID).Scan(&kind, &members)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", 0, nil
	}
	if err != nil {
		return "", 0, fmt.Errorf("workspace kind and members: %w", err)
	}
	return kind, members, nil
}

// AdminUsageOverview aggregates real usage across users, turns, tokens, models, harnesses,
// cloud sandboxes, daily activity and failure codes for one workspace or the whole server.
func (d *DB) AdminUsageOverview(ctx context.Context, q AdminUsageQuery) (protocol.AdminUsageOverview, error) {
	loc := q.Location
	if loc == nil {
		loc = time.UTC
	}
	scope := "workspace"
	if q.WorkspaceID == "" {
		scope = "all"
	}
	out := protocol.AdminUsageOverview{
		Range:     q.RangeLabel,
		Scope:     scope,
		TimeZone:  loc.String(),
		To:        q.To.UTC().Format(time.RFC3339),
		Daily:     []protocol.AdminUsageDay{},
		People:    []protocol.AdminUsagePerson{},
		ByModel:   []protocol.AdminUsageBreakdown{},
		ByHarness: []protocol.AdminUsageBreakdown{},
		Errors:    []protocol.AdminUsageError{},
	}
	if q.From != nil {
		out.From = q.From.UTC().Format(time.RFC3339)
	}

	if err := d.fillAdminUsageCounts(ctx, q, &out.Totals); err != nil {
		return protocol.AdminUsageOverview{}, err
	}

	peopleByID := map[string]*adminPersonAcc{}
	ensurePerson := func(id, name, avatar string) *adminPersonAcc {
		p := peopleByID[id]
		if p == nil {
			p = &adminPersonAcc{userID: id, name: name, avatarURL: avatar}
			peopleByID[id] = p
		} else {
			if p.name == "" && name != "" {
				p.name = name
			}
			if p.avatarURL == "" && avatar != "" {
				p.avatarURL = avatar
			}
		}
		return p
	}
	dayMap := map[string]*protocol.AdminUsageDay{}
	ensureDay := func(day string) *protocol.AdminUsageDay {
		pt := dayMap[day]
		if pt == nil {
			pt = &protocol.AdminUsageDay{Day: day}
			dayMap[day] = pt
		}
		return pt
	}

	if err := d.fillAdminTurnsAndErrors(ctx, q, &out, ensurePerson, ensureDay); err != nil {
		return protocol.AdminUsageOverview{}, err
	}
	if err := d.fillAdminTurnUsage(ctx, q, &out, ensurePerson, ensureDay); err != nil {
		return protocol.AdminUsageOverview{}, err
	}
	if err := d.fillAdminSandboxes(ctx, q, &out.Totals, ensurePerson, ensureDay); err != nil {
		return protocol.AdminUsageOverview{}, err
	}

	activeUsers := 0
	for id, p := range peopleByID {
		if id != "" && (p.turns > 0 || p.tokens > 0 || p.cloudSeconds > 0 || p.runningSandboxes > 0 || p.pausedSandboxes > 0) {
			activeUsers++
		}
	}
	out.Totals.ActiveUsers = activeUsers
	if q.WorkspaceID != "" && (out.Totals.Turns > 0 || out.Totals.CloudMinutes > 0 || out.Totals.RunningSandboxes > 0) {
		out.Totals.ActiveWorkspaces = 1
	}
	if out.Totals.Turns > 0 {
		out.Totals.SuccessRate = float64(out.Totals.CompletedTurns) / float64(out.Totals.Turns)
	}
	out.Totals.ModelSpendUSD = roundUSD(out.Totals.ModelSpendUSD)
	out.Totals.CloudMinutes = round1(out.Totals.CloudMinutes)
	out.Totals.CloudCostUSD = roundUSD(out.Totals.CloudCostUSD)

	out.People, out.TotalPeople = buildAdminPeople(peopleByID, q.WorkspaceID == "")
	out.Daily = buildAdminDailySeries(dayMap, q.From, q.To, loc)
	return out, nil
}

func buildAdminPeople(peopleByID map[string]*adminPersonAcc, includeWorkspace bool) ([]protocol.AdminUsagePerson, int) {
	people := make([]*adminPersonAcc, 0, len(peopleByID))
	for _, p := range peopleByID {
		if p.turns == 0 && p.tokens == 0 && p.cloudSeconds == 0 && p.runningSandboxes == 0 && p.pausedSandboxes == 0 {
			continue
		}
		people = append(people, p)
	}
	sort.Slice(people, func(i, j int) bool {
		si := people[i].modelSpendUSD + float64(people[i].cloudCostMicros)/1e6
		sj := people[j].modelSpendUSD + float64(people[j].cloudCostMicros)/1e6
		if math.Abs(si-sj) > 1e-9 {
			return si > sj
		}
		if people[i].turns != people[j].turns {
			return people[i].turns > people[j].turns
		}
		if people[i].cloudSeconds != people[j].cloudSeconds {
			return people[i].cloudSeconds > people[j].cloudSeconds
		}
		return people[i].userID < people[j].userID
	})
	total := len(people)
	const maxPeople = 100
	if len(people) > maxPeople {
		people = people[:maxPeople]
	}
	out := make([]protocol.AdminUsagePerson, 0, len(people))
	for _, p := range people {
		name := p.name
		if name == "" {
			name = "Member"
		}
		row := protocol.AdminUsagePerson{
			UserID:           p.userID,
			Name:             name,
			AvatarURL:        p.avatarURL,
			Turns:            p.turns,
			FailedTurns:      p.failedTurns,
			Tokens:           p.tokens,
			ModelSpendUSD:    roundUSD(p.modelSpendUSD),
			CloudMinutes:     round1(float64(p.cloudSeconds) / 60.0),
			RunningSandboxes: p.runningSandboxes,
			PausedSandboxes:  p.pausedSandboxes,
		}
		if includeWorkspace {
			row.WorkspaceName = p.workspaceName
		}
		if !p.lastActive.IsZero() {
			row.LastActiveAt = p.lastActive.UTC().Format(time.RFC3339)
		}
		out = append(out, row)
	}
	return out, total
}

func (d *DB) fillAdminUsageCounts(ctx context.Context, q AdminUsageQuery, totals *protocol.AdminUsageTotals) error {
	if q.WorkspaceID != "" {
		totals.TotalWorkspaces = 1
		if err := d.pool.QueryRow(ctx, `SELECT COUNT(DISTINCT user_id)::int FROM workspace_members WHERE workspace_id = $1`,
			q.WorkspaceID).Scan(&totals.TotalUsers); err != nil {
			return fmt.Errorf("admin usage total workspace users: %w", err)
		}
		return nil
	}
	if err := d.pool.QueryRow(ctx, `SELECT (SELECT COUNT(*)::int FROM users), (SELECT COUNT(*)::int FROM workspaces)`).
		Scan(&totals.TotalUsers, &totals.TotalWorkspaces); err != nil {
		return fmt.Errorf("admin usage total users and workspaces: %w", err)
	}
	if err := d.pool.QueryRow(ctx, `
		SELECT COUNT(DISTINCT ws)::int FROM (
			SELECT th.workspace_id AS ws
			FROM turns tr
			JOIN threads th ON th.id = tr.thread_id
			WHERE ($1::timestamptz IS NULL OR tr.created_at >= $1) AND tr.created_at < $2
			UNION
			SELECT l.workspace_id AS ws
			FROM billing_ledger l
			WHERE ($1::timestamptz IS NULL OR l.created_at >= $1) AND l.created_at < $2
				AND l.entry_type = 'sandbox_time'
		) active_ws
	`, q.From, q.To.UTC()).Scan(&totals.ActiveWorkspaces); err != nil {
		return fmt.Errorf("admin usage active workspaces: %w", err)
	}
	return nil
}

func buildAdminDailySeries(byDay map[string]*protocol.AdminUsageDay, from *time.Time, to time.Time, loc *time.Location) []protocol.AdminUsageDay {
	var days []string
	if from != nil {
		days = daysOfRange(from, &to, loc)
	}
	var out []protocol.AdminUsageDay
	if days != nil {
		out = make([]protocol.AdminUsageDay, len(days))
		for i, day := range days {
			if pt := byDay[day]; pt != nil {
				out[i] = *pt
			} else {
				out[i] = protocol.AdminUsageDay{Day: day}
			}
		}
	} else {
		keys := make([]string, 0, len(byDay))
		for k := range byDay {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out = make([]protocol.AdminUsageDay, 0, len(keys))
		for _, k := range keys {
			out = append(out, *byDay[k])
		}
	}
	var maxActivity float64
	for _, pt := range out {
		score := float64(pt.Tokens)
		if score == 0 {
			score = float64(pt.Turns)*1000 + pt.CloudMinutes*100
		}
		if score > maxActivity {
			maxActivity = score
		}
	}
	for i := range out {
		out[i].ModelSpendUSD = roundUSD(out[i].ModelSpendUSD)
		out[i].CloudMinutes = round1(out[i].CloudMinutes)
		score := float64(out[i].Tokens)
		if score == 0 {
			score = float64(out[i].Turns)*1000 + out[i].CloudMinutes*100
		}
		if maxActivity > 0 && score > 0 {
			out[i].Intensity = computeUsageIntensity(int64(math.Ceil(score)), int64(math.Ceil(maxActivity)))
		}
	}
	return out
}

func sortedBreakdown(m map[string]*protocol.AdminUsageBreakdown) []protocol.AdminUsageBreakdown {
	out := make([]protocol.AdminUsageBreakdown, 0, len(m))
	for _, b := range m {
		b.SpendUSD = roundUSD(b.SpendUSD)
		out = append(out, *b)
	}
	sort.Slice(out, func(i, j int) bool {
		if math.Abs(out[i].SpendUSD-out[j].SpendUSD) > 1e-9 {
			return out[i].SpendUSD > out[j].SpendUSD
		}
		if out[i].Tokens != out[j].Tokens {
			return out[i].Tokens > out[j].Tokens
		}
		if out[i].Turns != out[j].Turns {
			return out[i].Turns > out[j].Turns
		}
		return out[i].Key < out[j].Key
	})
	return out
}

func harnessDisplayName(key string) string {
	switch key {
	case "claude-code":
		return "Claude Code"
	case "codex":
		return "Codex"
	case "opencode":
		return "OpenCode"
	default:
		return key
	}
}

func roundUSD(v float64) float64 { return math.Round(v*10000) / 10000 }
func round1(v float64) float64   { return math.Round(v*10) / 10 }
