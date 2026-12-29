package billing

import (
	"context"
	"math"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// What a model call may cost (TON-621). What was paid in is the balance, and when it is used up nothing new starts. A turn
// that began while there were credits may finish: its calls take the balance below zero, down to the floor at most. All of
// this is decided under the account's lock, beyond every open hold, so two turns that end the balance at once share one
// floor.

// creditRoom is what a call of userID may hold now, and what it could if no other call ran. toFloor: its turn began with
// credits. capped is the spending cap that is used up, when that is what stops it.
func (l *Ledger) creditRoom(ctx context.Context, tx *db.BillingTx, a db.BillingAccount, p db.BillingPlan, userID string, toFloor bool, now time.Time) (room, all int64, capped *spentCap, err error) {
	if !l.enforce {
		return math.MaxInt64 / 4, math.MaxInt64 / 4, nil, nil
	}
	held, own, err := tx.OpenModelHoldMicros(ctx, userID, now)
	if err != nil {
		return 0, 0, nil, err
	}
	money, below := remainingModel(a, p)+max(0, a.BalanceMicros), int64(0)
	if toFloor {
		below = -l.floor
		money = remainingModel(a, p) + max(0, a.BalanceMicros+below)
	}
	room, all = money-held, money
	caps, err := l.capsOf(ctx, tx, userID, now)
	if err != nil {
		return 0, 0, nil, err
	}
	for _, c := range caps {
		left, mine := c.capMicros-c.spentMicros+below, held
		if c.code == CodeMemberCap {
			mine = own
		}
		if room, all = min(room, left-mine), min(all, left); left <= 0 && capped == nil {
			capped = &c
		}
	}
	return max(0, room), max(0, all), capped, nil
}
