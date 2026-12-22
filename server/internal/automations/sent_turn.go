package automations

import "github.com/SnowingFox/ton618/server/internal/turn"

// sentTurnID is the turn a delivered message started or joined.
func sentTurnID(res turn.SendResult) string {
	switch {
	case res.Turn != nil:
		return res.Turn.ID
	case res.Steer != nil:
		return res.Steer.TurnID
	}
	return ""
}
