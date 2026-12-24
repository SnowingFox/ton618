package db

import (
	"context"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// PersonalRouteOwners looks up only IDs, never the sealed connection data.
// On a read error, withhold all potentially personal routes from the response.
func (d *DB) PersonalRouteOwners(ctx context.Context, ids []string) protocol.PersonalRoutes {
	unknown := protocol.PersonalRoutes{}
	var candidates []string
	for _, id := range ids {
		if id == "" || id == "official" || id == "magpie" || strings.HasPrefix(id, "subscription:") {
			continue
		}
		if _, found := unknown[id]; !found {
			unknown[id] = ""
			candidates = append(candidates, id)
		}
	}
	if len(candidates) == 0 || d == nil {
		return nil
	}
	rows, err := d.pool.Query(ctx, `SELECT id, owner_user_id FROM provider_configs WHERE scope = 'personal' AND id = ANY($1)`, candidates)
	if err != nil {
		return unknown
	}
	defer rows.Close()
	owners := protocol.PersonalRoutes{}
	for rows.Next() {
		var id, owner string
		if rows.Scan(&id, &owner) != nil {
			return unknown
		}
		owners[id] = owner
	}
	if rows.Err() != nil {
		return unknown
	}
	return owners
}

// The same audience for totals, breakdowns and recent rows. A shared thread
// can contain turns run on different people's private endpoints.
func visibleUsageSQL(viewer string) string {
	return `(` + viewer + ` = '' OR th.visibility = 'workspace' OR th.created_by_user_id = ` + viewer + ` OR ` + viewer + ` = ANY(th.editor_user_ids))
		AND NOT EXISTS (SELECT 1 FROM provider_configs pc
			WHERE pc.id = COALESCE(NULLIF(tr.route_id, ''), th.route_id)
				AND pc.scope = 'personal' AND (pc.owner_user_id = '' OR pc.owner_user_id <> ` + viewer + `))`
}
