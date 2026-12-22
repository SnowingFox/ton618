package automations

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// tickOn runs one round and keeps using the lock's connection meanwhile. A round can take minutes,
// and a server that starts takes a leader with a quiet connection for dead (TON-374). Nothing else
// may use conn until it returns.
func (s *Service) tickOn(ctx context.Context, conn *pgxpool.Conn) {
	done, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		beat := time.NewTicker(s.tick)
		defer beat.Stop()
		for {
			select {
			case <-done:
				return
			case <-beat.C:
				if _, err := conn.Exec(ctx, `SELECT 1`); err != nil {
					return // the loop finds out after the round
				}
			}
		}
	}()
	s.Tick(ctx)
	close(done)
	<-stopped
}
