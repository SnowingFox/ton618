package db

import (
	"context"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (d *DB) fillAdminTurnsAndErrors(
	ctx context.Context,
	q AdminUsageQuery,
	out *protocol.AdminUsageOverview,
	ensurePerson func(id, name, avatar string) *adminPersonAcc,
	ensureDay func(day string) *protocol.AdminUsageDay,
) error {
	rows, err := d.pool.Query(ctx, `
		SELECT
			COALESCE(NULLIF(tr.user_id, ''), NULLIF(th.created_by_user_id, ''), '') AS uid,
			COALESCE(MAX(NULLIF(us.name, '')), '') AS uname,
			COALESCE(MAX(NULLIF(us.avatar_url, '')), '') AS uavatar,
			COALESCE(MAX(NULLIF(w.name, '')), '') AS wname,
			COUNT(*)::bigint AS total_turns,
			COUNT(*) FILTER (WHERE tr.status = 'completed')::bigint AS completed_turns,
			COUNT(*) FILTER (WHERE tr.status = 'failed')::bigint AS failed_turns,
			MAX(tr.created_at) AS last_at
		FROM turns tr
		JOIN threads th ON th.id = tr.thread_id
		LEFT JOIN users us ON us.id = COALESCE(NULLIF(tr.user_id, ''), th.created_by_user_id)
		LEFT JOIN workspaces w ON w.id = th.workspace_id
		WHERE ($1 = '' OR th.workspace_id = $1)
			AND ($2::timestamptz IS NULL OR tr.created_at >= $2)
			AND tr.created_at < $3
		GROUP BY uid, th.workspace_id
	`, q.WorkspaceID, q.From, q.To.UTC())
	if err != nil {
		return fmt.Errorf("admin usage turns by person: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var uid, uname, uavatar, wname string
		var total, completed, failed int64
		var lastAt time.Time
		if err := rows.Scan(&uid, &uname, &uavatar, &wname, &total, &completed, &failed, &lastAt); err != nil {
			return fmt.Errorf("scan admin usage turns: %w", err)
		}
		out.Totals.Turns += total
		out.Totals.CompletedTurns += completed
		out.Totals.FailedTurns += failed
		if uid != "" {
			p := ensurePerson(uid, uname, uavatar)
			p.turns += total
			p.failedTurns += failed
			p.touch(lastAt)
			if total > p.workspaceTurns && wname != "" {
				p.workspaceTurns = total
				p.workspaceName = wname
			}
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate admin usage turns: %w", err)
	}

	dRows, err := d.pool.Query(ctx, `
		SELECT
			TO_CHAR(tr.created_at AT TIME ZONE $4::text, 'YYYY-MM-DD') AS day,
			COUNT(*)::bigint,
			COUNT(*) FILTER (WHERE tr.status = 'failed')::bigint
		FROM turns tr
		JOIN threads th ON th.id = tr.thread_id
		WHERE ($1 = '' OR th.workspace_id = $1)
			AND ($2::timestamptz IS NULL OR tr.created_at >= $2)
			AND tr.created_at < $3
		GROUP BY 1
		ORDER BY 1
	`, q.WorkspaceID, q.From, q.To.UTC(), q.Location.String())
	if err != nil {
		return fmt.Errorf("admin usage daily turns: %w", err)
	}
	defer dRows.Close()
	for dRows.Next() {
		var day string
		var turns, failed int64
		if err := dRows.Scan(&day, &turns, &failed); err != nil {
			return fmt.Errorf("scan admin usage daily turns: %w", err)
		}
		pt := ensureDay(day)
		pt.Turns += turns
		pt.FailedTurns += failed
	}
	if err := dRows.Err(); err != nil {
		return fmt.Errorf("iterate admin usage daily turns: %w", err)
	}

	eRows, err := d.pool.Query(ctx, `
		SELECT
			COALESCE(NULLIF(tr.error_code, ''), 'turn_failed') AS code,
			COUNT(*)::bigint AS cnt,
			MAX(tr.created_at) AS last_at
		FROM turns tr
		JOIN threads th ON th.id = tr.thread_id
		WHERE tr.status = 'failed'
			AND ($1 = '' OR th.workspace_id = $1)
			AND ($2::timestamptz IS NULL OR tr.created_at >= $2)
			AND tr.created_at < $3
		GROUP BY 1
		ORDER BY cnt DESC, last_at DESC
		LIMIT 8
	`, q.WorkspaceID, q.From, q.To.UTC())
	if err != nil {
		return fmt.Errorf("admin usage errors: %w", err)
	}
	defer eRows.Close()
	for eRows.Next() {
		var code string
		var cnt int64
		var lastAt time.Time
		if err := eRows.Scan(&code, &cnt, &lastAt); err != nil {
			return fmt.Errorf("scan admin usage error: %w", err)
		}
		out.Errors = append(out.Errors, protocol.AdminUsageError{
			Code:       code,
			Count:      cnt,
			LastSeenAt: lastAt.UTC().Format(time.RFC3339),
		})
	}
	return eRows.Err()
}

const (
	hiddenPersonalModelKey   = "personal_model"
	hiddenPersonalModelLabel = "Personal models"
)

func (d *DB) fillAdminTurnUsage(
	ctx context.Context,
	q AdminUsageQuery,
	out *protocol.AdminUsageOverview,
	ensurePerson func(id, name, avatar string) *adminPersonAcc,
	ensureDay func(day string) *protocol.AdminUsageDay,
) error {
	fallbackUSD := func(modelKey string, inTok, outTok, crTok, cwTok int64) float64 {
		if q.Price == nil || modelKey == "" || (inTok == 0 && outTok == 0 && crTok == 0 && cwTok == 0) {
			return 0
		}
		if usd, ok := q.Price(modelKey, inTok, outTok, crTok, cwTok); ok && usd > 0 {
			return usd
		}
		return 0
	}

	rows, err := d.pool.Query(ctx, `
		SELECT
			TO_CHAR(u.created_at AT TIME ZONE $4::text, 'YYYY-MM-DD') AS day,
			COALESCE(NULLIF(tr.user_id, ''), NULLIF(th.created_by_user_id, ''), '') AS uid,
			COALESCE(MAX(NULLIF(us.name, '')), '') AS uname,
			COALESCE(MAX(NULLIF(us.avatar_url, '')), '') AS uavatar,
			COALESCE(NULLIF(u.model_key, ''), NULLIF(tr.model_key, ''), '') AS model_key,
			EXISTS (
				SELECT 1 FROM model_route_owners pc
				WHERE pc.id = COALESCE(NULLIF(tr.route_id, ''), th.route_id)
					AND pc.scope = 'personal'
					AND (pc.owner_user_id = '' OR pc.owner_user_id <> $5)
			) AS hide_personal_model,
			COALESCE(NULLIF(tr.harness, ''), 'unknown') AS harness_key,
			COALESCE(SUM(u.input_tokens), 0)::bigint,
			COALESCE(SUM(u.output_tokens), 0)::bigint,
			COALESCE(SUM(u.cache_read_tokens), 0)::bigint,
			COALESCE(SUM(u.cache_write_tokens), 0)::bigint,
			COALESCE(SUM(GREATEST(u.total_tokens, u.input_tokens + u.output_tokens + u.cache_read_tokens + u.cache_write_tokens)), 0)::bigint,
			COALESCE(SUM(u.cost_usd) FILTER (WHERE u.cost_usd > 0), 0),
			COALESCE(SUM(u.input_tokens) FILTER (WHERE u.cost_usd <= 0), 0)::bigint,
			COALESCE(SUM(u.output_tokens) FILTER (WHERE u.cost_usd <= 0), 0)::bigint,
			COALESCE(SUM(u.cache_read_tokens) FILTER (WHERE u.cost_usd <= 0), 0)::bigint,
			COALESCE(SUM(u.cache_write_tokens) FILTER (WHERE u.cost_usd <= 0), 0)::bigint,
			COUNT(DISTINCT u.turn_id)::bigint,
			MAX(u.created_at)
		FROM turn_usage u
		JOIN turns tr ON tr.id = u.turn_id
		JOIN threads th ON th.id = u.thread_id
		LEFT JOIN users us ON us.id = COALESCE(NULLIF(tr.user_id, ''), th.created_by_user_id)
		WHERE ($1 = '' OR th.workspace_id = $1)
			AND ($2::timestamptz IS NULL OR u.created_at >= $2)
			AND u.created_at < $3
		GROUP BY 1, 2, 5, 6, 7
	`, q.WorkspaceID, q.From, q.To.UTC(), q.Location.String(), q.ViewerUserID)
	if err != nil {
		return fmt.Errorf("admin turn usage: %w", err)
	}
	defer rows.Close()

	models := map[string]*protocol.AdminUsageBreakdown{}
	harnesses := map[string]*protocol.AdminUsageBreakdown{}
	for rows.Next() {
		var day, uid, uname, uavatar, modelKey, harnessKey string
		var hidePersonal bool
		var inTok, outTok, crTok, cwTok, totTok, turns int64
		var unpIn, unpOut, unpCR, unpCW int64
		var recordedUSD float64
		var lastAt time.Time
		if err := rows.Scan(&day, &uid, &uname, &uavatar, &modelKey, &hidePersonal, &harnessKey,
			&inTok, &outTok, &crTok, &cwTok, &totTok,
			&recordedUSD, &unpIn, &unpOut, &unpCR, &unpCW, &turns, &lastAt); err != nil {
			return fmt.Errorf("scan admin turn usage: %w", err)
		}
		usd := recordedUSD + fallbackUSD(modelKey, unpIn, unpOut, unpCR, unpCW)
		out.Totals.InputTokens += inTok
		out.Totals.OutputTokens += outTok
		out.Totals.CacheReadTokens += crTok
		out.Totals.CacheWriteTokens += cwTok
		out.Totals.TotalTokens += totTok
		out.Totals.ModelSpendUSD += usd

		pt := ensureDay(day)
		pt.Tokens += totTok
		pt.ModelSpendUSD += usd

		if uid != "" {
			p := ensurePerson(uid, uname, uavatar)
			p.tokens += totTok
			p.modelSpendUSD += usd
			p.touch(lastAt)
		}

		mKey := modelKey
		if hidePersonal {
			mKey = hiddenPersonalModelKey
		} else if mKey == "" {
			mKey = "unknown"
		}
		mb := models[mKey]
		if mb == nil {
			label := mKey
			if hidePersonal {
				label = hiddenPersonalModelLabel
			} else if q.ModelName != nil && modelKey != "" {
				if pretty := q.ModelName(modelKey); pretty != "" {
					label = pretty
				}
			}
			mb = &protocol.AdminUsageBreakdown{Key: mKey, Label: label}
			models[mKey] = mb
		}
		mb.Tokens += totTok
		mb.SpendUSD += usd
		mb.Turns += turns

		hb := harnesses[harnessKey]
		if hb == nil {
			hb = &protocol.AdminUsageBreakdown{Key: harnessKey, Label: harnessDisplayName(harnessKey)}
			harnesses[harnessKey] = hb
		}
		hb.Tokens += totTok
		hb.SpendUSD += usd
		hb.Turns += turns
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate admin turn usage: %w", err)
	}

	if err := d.fillBreakdownSessions(ctx, q, models, harnesses); err != nil {
		return err
	}

	out.ByModel = sortedBreakdown(models)
	out.ByHarness = sortedBreakdown(harnesses)
	return nil
}

func (d *DB) fillBreakdownSessions(
	ctx context.Context,
	q AdminUsageQuery,
	models, harnesses map[string]*protocol.AdminUsageBreakdown,
) error {
	if len(models) == 0 && len(harnesses) == 0 {
		return nil
	}
	mRows, err := d.pool.Query(ctx, `
		SELECT
			CASE
				WHEN EXISTS (
					SELECT 1 FROM model_route_owners pc
					WHERE pc.id = COALESCE(NULLIF(tr.route_id, ''), th.route_id)
						AND pc.scope = 'personal'
						AND (pc.owner_user_id = '' OR pc.owner_user_id <> $4)
				) THEN $5
				ELSE COALESCE(NULLIF(u.model_key, ''), NULLIF(tr.model_key, ''), 'unknown')
			END AS mkey,
			COUNT(DISTINCT u.thread_id)::bigint
		FROM turn_usage u
		JOIN turns tr ON tr.id = u.turn_id
		JOIN threads th ON th.id = u.thread_id
		WHERE ($1 = '' OR th.workspace_id = $1)
			AND ($2::timestamptz IS NULL OR u.created_at >= $2)
			AND u.created_at < $3
		GROUP BY 1
	`, q.WorkspaceID, q.From, q.To.UTC(), q.ViewerUserID, hiddenPersonalModelKey)
	if err != nil {
		return fmt.Errorf("admin model sessions: %w", err)
	}
	defer mRows.Close()
	for mRows.Next() {
		var key string
		var cnt int64
		if err := mRows.Scan(&key, &cnt); err != nil {
			return err
		}
		if b := models[key]; b != nil {
			b.Sessions = cnt
		}
	}
	if err := mRows.Err(); err != nil {
		return err
	}

	hRows, err := d.pool.Query(ctx, `
		SELECT COALESCE(NULLIF(tr.harness, ''), 'unknown'), COUNT(DISTINCT u.thread_id)::bigint
		FROM turn_usage u
		JOIN turns tr ON tr.id = u.turn_id
		JOIN threads th ON th.id = u.thread_id
		WHERE ($1 = '' OR th.workspace_id = $1)
			AND ($2::timestamptz IS NULL OR u.created_at >= $2)
			AND u.created_at < $3
		GROUP BY 1
	`, q.WorkspaceID, q.From, q.To.UTC())
	if err != nil {
		return fmt.Errorf("admin harness sessions: %w", err)
	}
	defer hRows.Close()
	for hRows.Next() {
		var key string
		var cnt int64
		if err := hRows.Scan(&key, &cnt); err != nil {
			return err
		}
		if b := harnesses[key]; b != nil {
			b.Sessions = cnt
		}
	}
	return hRows.Err()
}
