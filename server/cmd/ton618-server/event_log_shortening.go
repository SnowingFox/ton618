package main

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
)

const (
	eventLogDaysEnv = "TON618_EVENT_LOG_DAYS"
	// A round ends after eventLogRound. The next one comes soon while there is something left, else after eventLogEvery.
	eventLogRound = 10 * time.Minute
	eventLogSoon  = time.Minute
	eventLogEvery = time.Hour
)

// eventLogDays is how many days after its turn ended the pieces of an answer stay in the event log. 0: for good, which is
// also what an unset or unreadable setting means.
func eventLogDays(raw string) (int, error) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" || raw == "off" || raw == "0" {
		return 0, nil
	}
	days, err := strconv.Atoi(raw)
	if err != nil || days < 1 || days > 36500 {
		return 0, fmt.Errorf("%s has to be a number of days, or off", eventLogDaysEnv)
	}
	return days, nil
}

// startEventLogShortening takes the pieces of answers out of the event log some days after their turn ended (TON-562). It is
// off unless somebody sets the days.
func startEventLogShortening(ctx context.Context, store *db.DB, setting string, logger *log.Logger) {
	days, err := eventLogDays(setting)
	switch {
	case err != nil:
		logger.Printf("event log: kept as it is: %v", err)
		return
	case days == 0:
		logger.Printf("event log: kept as it is (%s is off)", eventLogDaysEnv)
		return
	}
	logger.Printf("event log: pieces of answers go %d days after their turn ended (%s)", days, eventLogDaysEnv)
	go func() {
		wait := 2 * time.Minute // the start comes first
		for {
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			wait = eventLogEvery
			done, _, err := store.ShortenEventLogs(ctx, time.Now().AddDate(0, 0, -days), eventLogRound)
			if err != nil && ctx.Err() == nil {
				logger.Printf("event log: %s", errkind.Of(err))
			}
			if done.Turns > 0 {
				logger.Printf("event log: %d pieces of %d turns are gone, %d turns stay because their blocks differ", done.Pieces, done.Turns, done.Kept)
			}
			if done.Unfinished {
				wait = eventLogSoon
			}
		}
	}()
}
