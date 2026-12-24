package db

import (
	"context"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Delete and record attribution in one statement, so a concurrent reader always
// sees the personal route in model_route_owners. Discovery flags are not routes.
func (d *DB) DeleteProviderConfig(ctx context.Context, id string) error {
	var deleted string
	err := d.pool.QueryRow(ctx, `
		WITH removed AS (
			DELETE FROM provider_configs WHERE id = $1
			RETURNING id, workspace_id, owner_user_id, scope, discovered
		), remembered AS (
			INSERT INTO removed_personal_routes (id, workspace_id, owner_user_id)
			SELECT id, workspace_id, owner_user_id FROM removed
			WHERE scope = 'personal' AND NOT discovered
		)
		SELECT id FROM removed`, id).Scan(&deleted)
	return mapNotFound(err)
}

// RouteHiddenFrom checks saved and removed connections without opening secrets.
// Unknown IDs retain normal route resolution. A failed lookup must not grant access.
func (d *DB) RouteHiddenFrom(ctx context.Context, workspaceID, userID, routeID string) bool {
	var hidden bool
	err := d.pool.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM model_route_owners
		WHERE id = $1 AND (workspace_id <> $2
			OR (scope = 'personal' AND (owner_user_id = '' OR owner_user_id <> $3)))
	)`, routeID, workspaceID, userID).Scan(&hidden)
	return err != nil || hidden
}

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
	rows, err := d.pool.Query(ctx, `SELECT id, owner_user_id FROM model_route_owners WHERE scope = 'personal' AND id = ANY($1)`, candidates)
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
		AND NOT EXISTS (SELECT 1 FROM model_route_owners pc
			WHERE pc.id = COALESCE(NULLIF(tr.route_id, ''), th.route_id)
				AND pc.scope = 'personal' AND (pc.owner_user_id = '' OR pc.owner_user_id <> ` + viewer + `))`
}
