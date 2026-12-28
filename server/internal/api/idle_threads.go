package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
)

const (
	idleThreadDaysEnv     = "TON618_IDLE_THREAD_DAYS"
	defaultIdleThreadDays = 30
	idleThreadsEvery      = 6 * time.Hour
	idleThreadsPerRound   = 200
)

// idleThreadDays is how many days without activity a thread is kept. 0: for good. An unset setting means the default. One that
// can't be read deletes nothing.
func idleThreadDays(raw string) (int, error) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	switch raw {
	case "":
		return defaultIdleThreadDays, nil
	case "off", "0":
		return 0, nil
	}
	days, err := strconv.Atoi(raw)
	if err != nil || days < 1 || days > 36500 {
		return 0, fmt.Errorf("%s has to be a number of days, or off", idleThreadDaysEnv)
	}
	return days, nil
}

// StartIdleThreadSweep deletes threads that nobody used for 30 days (TON-610). TON618_IDLE_THREAD_DAYS changes the days, "off"
// keeps every thread. db.ListIdleThreads says which threads never go.
func (s *Server) StartIdleThreadSweep(ctx context.Context) {
	if s.db == nil {
		return
	}
	days, err := idleThreadDays(os.Getenv(idleThreadDaysEnv))
	if err != nil {
		log.Printf("idle threads: all are kept: %s has to be a number of days, or off", idleThreadDaysEnv)
		return
	}
	if days == 0 {
		log.Printf("idle threads: all are kept (%s is off)", idleThreadDaysEnv)
		return
	}
	log.Printf("idle threads: deleted after %d days without activity (%s)", days, idleThreadDaysEnv)
	go func() {
		wait := 5 * time.Minute // the start comes first
		for {
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			wait = idleThreadsEvery
			_, err := s.db.AsOnlyIdleSweep(ctx, func(ctx context.Context) {
				n, err := s.deleteIdleThreads(ctx, time.Now().UTC().AddDate(0, 0, -days))
				if n > 0 {
					log.Printf("idle threads: %d deleted", n)
				}
				if err != nil && ctx.Err() == nil {
					log.Printf("idle threads: %s", errkind.Of(err))
				}
			})
			if err != nil && ctx.Err() == nil {
				log.Printf("idle threads: lock: %s", errkind.Of(err))
			}
		}
	}()
}

// deleteIdleThreads deletes the threads without activity since before. One that can't go now stays for the next round.
func (s *Server) deleteIdleThreads(ctx context.Context, before time.Time) (deleted int, err error) {
	ids, err := s.db.ListIdleThreads(ctx, before, idleThreadsPerRound)
	if err != nil {
		return 0, err
	}
	var failed []error
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		th, err := s.db.GetThread(ctx, id)
		if errors.Is(err, db.ErrNotFound) {
			continue
		}
		if err != nil {
			failed = append(failed, err)
			continue
		}
		gone, err := s.db.DeleteIdleThread(ctx, id, before)
		var disks *db.CloudDisksInUse
		var shared *db.SharedWorkUnsavedError
		switch {
		case errors.Is(err, db.ErrThreadInUse), errors.Is(err, db.ErrNotFound), errors.As(err, &disks), errors.As(err, &shared):
			continue
		case err != nil:
			failed = append(failed, err)
			continue
		}
		deleted++
		s.afterThreadDeletion(context.WithoutCancel(ctx), th, gone)
	}
	return deleted, errors.Join(failed...)
}
