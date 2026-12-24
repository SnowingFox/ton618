package protocol

// PersonalRoutes maps saved route IDs to their owner for a batch of outgoing
// records. Thread visibility never implies visibility of somebody else's key.
type PersonalRoutes map[string]string

func (owners PersonalRoutes) Hidden(routeID, viewer string) bool {
	owner, personal := owners[routeID]
	return personal && (owner == "" || owner != viewer)
}

func (owners PersonalRoutes) HideModel(viewer string, routeID, modelKey *string) {
	if owners.Hidden(*routeID, viewer) {
		*routeID, *modelKey = "", ""
	}
}

func (owners PersonalRoutes) UsageFor(viewer string, usage *ThreadUsageSummary) *ThreadUsageSummary {
	if usage == nil || len(owners) == 0 {
		return usage
	}
	copy := *usage
	copy.ByModel = nil
	for _, row := range usage.ByModel {
		if !owners.Hidden(row.RouteID, viewer) {
			copy.ByModel = append(copy.ByModel, row)
		}
	}
	return &copy
}

// ThreadFor returns a copy. The original may still be used to launch a turn,
// or sent to another viewer by the realtime hub.
func (owners PersonalRoutes) ThreadFor(viewer string, t Thread) Thread {
	owners.HideModel(viewer, &t.RouteID, &t.ModelKey)
	if t.BotConfig != nil && owners.Hidden(t.BotConfig.CrewRouteID, viewer) {
		cfg := *t.BotConfig
		cfg.CrewRouteID, cfg.CrewModelKey = "", ""
		t.BotConfig = &cfg
	}
	t.UsageSummary = owners.UsageFor(viewer, t.UsageSummary)
	return t
}

func (t Thread) AppendRouteIDs(ids []string) []string {
	ids = append(ids, t.RouteID)
	if t.BotConfig != nil {
		ids = append(ids, t.BotConfig.CrewRouteID)
	}
	if t.UsageSummary != nil {
		for _, row := range t.UsageSummary.ByModel {
			ids = append(ids, row.RouteID)
		}
	}
	return ids
}
